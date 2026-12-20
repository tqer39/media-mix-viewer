import argparse
import json
import os
import sqlite3
import sys
import uuid
from collections import Counter, defaultdict
from contextlib import closing
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath
from urllib.parse import unquote, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    # Prevent forwarding the API key to a different host.
    def redirect_request(self, *args):
        return None


def get_page(resource, page):
    base = os.environ["KOMGA_URL"].rstrip("/")
    if urlsplit(base).scheme not in {"http", "https"}:
        raise ValueError("invalid KOMGA_URL")
    request = Request(f"{base}/api/v1/{resource}?page={page}&size=100",
                      headers={"X-API-Key": os.environ["KOMGA_API_KEY"]})
    with build_opener(NoRedirect()).open(request, timeout=30) as response:
        return json.load(response)


def pages(resource):
    page = 0
    while True:
        result = get_page(resource, page)
        yield from result["content"]
        if result["last"]:
            return
        if not result["content"]:
            raise ValueError("empty intermediate page")
        page += 1


def relative(url, prefix):
    if url.startswith("file:"):
        url = unquote(urlsplit(url).path)
    if len(url) > 3 and url[0] == "/" and url[2:4] == ":/":
        url = url[1:]
    path = PurePosixPath(url.replace("\\", "/"))
    if ".." in path.parts or not path.is_relative_to(prefix):
        return None
    return str(path.relative_to(prefix))


def timestamp(value):
    date = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if date.tzinfo is None:
        date = date.replace(tzinfo=timezone.utc)
    return date.astimezone(timezone.utc).replace(microsecond=0)


# Komga tags have no kinds. A prefix such as "character:Name" or "原作:Name"
# picks one; every other tag is content.
KIND_PREFIXES = {
    "character": "character", "chara": "character", "キャラ": "character", "キャラクター": "character",
    "original": "original", "parody": "original", "原作": "original",
}


def tag_kind(name):
    head, sep, rest = name.replace("：", ":").partition(":")
    kind = KIND_PREFIXES.get(head.strip().lower())
    if sep and kind and rest.strip():
        return kind, rest.strip()
    return "content", name


def plan(db, root, prefix, data):
    totals = dict(matched=0, unmatched=0, komga=0, viewer=0, tags=0, collections=0, readlists=0)
    series = {s["id"]: s["metadata"] for s in data["series"]}
    paths = {b["id"]: relative(b["url"], prefix) for b in data["books"] if not b.get("deleted")}
    counts = Counter(paths.values())
    matched, progress = {}, []
    by_series, tags = defaultdict(list), defaultdict(set)
    for book in data["books"]:
        path = paths.get(book["id"])
        row = None
        if path and counts[path] == 1:
            row = db.execute('''
                SELECT b.id,b.page_count,p.updated_at FROM visible_books b
                LEFT JOIN progress p ON p.book_id=b.id WHERE b.root=? AND b.rel_path=?
            ''', (root, path)).fetchone()
        if not row:
            totals["unmatched"] += 1
            continue
        totals["matched"] += 1
        local, count, updated = row
        matched[book["id"]] = local
        by_series[book["seriesId"]].append((book["metadata"].get("numberSort", 0), path, local))
        for meta in (book["metadata"], series.get(book["seriesId"], {})):
            for key in ("tags", "genres"):
                for name in meta.get(key, []):
                    if name.strip():
                        tags[tag_kind(name.strip())].add(local)
        source = book.get("readProgress")
        if source and (not updated or timestamp(source["lastModified"]) > timestamp(updated)):
            totals["komga"] += 1
            page = max(0, min(count - 1, source["page"] - 1))
            when = timestamp(source["lastModified"]).isoformat().replace("+00:00", "Z")
            progress.append((local, page, source["completed"], when))
        elif updated:
            totals["viewer"] += 1

    groups = []
    totals["tags"] = len(tags)
    for (kind, name), ids in tags.items():
        groups.append(("tag", name, sorted(ids), kind))
    for resource in ("collections", "readlists"):
        for entry in data[resource]:
            if resource == "collections":
                ids = [item[2] for sid in entry["seriesIds"] for item in sorted(by_series[sid])]
            else:
                ids = [matched[i] for i in entry["bookIds"] if i in matched]
            if ids:
                totals[resource] += 1
                key = json.dumps([root, resource, entry["id"]])
                groups.append(("collection", entry["name"].strip(), list(dict.fromkeys(ids)),
                               uuid.uuid5(uuid.NAMESPACE_URL, key).hex))
    if any(not name or len(name) > 200 for _, name, _, _ in groups):
        raise ValueError("invalid group name")
    return totals, progress, groups


def find_tag(db, kind, name):
    """The tag of this kind with the name or the alias, as the server finds it."""
    row = db.execute("SELECT id FROM library_groups WHERE kind='tag' AND tag_kind=? AND name=? COLLATE NOCASE",
                     (kind, name)).fetchone()
    if not row and db.execute("SELECT 1 FROM sqlite_master WHERE name='tag_aliases'").fetchone():
        row = db.execute("SELECT group_id FROM tag_aliases WHERE tag_kind=? AND alias=?", (kind, name)).fetchone()
    return row[0] if row else None


def write(db, progress, groups):
    db.executemany("INSERT OR REPLACE INTO progress(book_id,page,completed,updated_at) VALUES(?,?,?,?)",
                   progress)
    for kind, name, ids, key in groups:
        if kind == "tag":
            tag = key  # the tag kind for tags
            key = find_tag(db, tag, name)
            if not key:
                key = uuid.uuid4().hex
                db.execute("INSERT INTO library_groups(id,kind,name,tag_kind) VALUES(?,?,?,?)", (key, kind, name, tag))
            db.executemany("INSERT OR IGNORE INTO group_members(group_id,book_id) VALUES(?,?)",
                           [(key, local) for local in ids])
            continue
        if not db.execute("SELECT 1 FROM library_groups WHERE id=?", (key,)).fetchone():
            if db.execute("SELECT 1 FROM library_groups WHERE kind='collection' AND name=?", (name,)).fetchone():
                name = f"{name[:180]} (Komga {key[:10]})"
            db.execute("INSERT INTO library_groups(id,kind,name) VALUES(?,?,?)", (key, kind, name))
        existing = [r[0] for r in db.execute(
            "SELECT book_id FROM group_members WHERE group_id=? ORDER BY position", (key,))]
        incoming = set(ids)
        ordered = ids + [i for i in existing if i not in incoming]
        if ordered != existing:
            db.executemany('''
                INSERT INTO group_members(group_id,book_id,position) VALUES(?,?,?)
                ON CONFLICT(group_id,book_id,segment_id) DO UPDATE SET position=excluded.position
            ''', [(key, local, i) for i, local in enumerate(ordered, 1)])


def transfer(path, root, prefix, data, apply, timeout=5):
    mode = "rw" if apply else "ro"
    uri = path.resolve().as_uri() + "?mode=" + mode
    with closing(sqlite3.connect(uri, uri=True, timeout=timeout)) as db, db:
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("BEGIN IMMEDIATE" if apply else "BEGIN")
        db.execute("SELECT id FROM library_groups LIMIT 0")
        result, progress, groups = plan(db, root, prefix.replace("\\", "/"), data)
        if apply:
            write(db, progress, groups)
        return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--db", type=Path, required=True)
    parser.add_argument("--root", required=True)
    parser.add_argument("--prefix", required=True)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    if not all(os.getenv(k) for k in ("KOMGA_URL", "KOMGA_API_KEY")):
        parser.error("set KOMGA_URL and KOMGA_API_KEY")
    try:
        data = {k: list(pages(k)) for k in ("books", "series", "collections", "readlists")}
        totals = transfer(args.db, args.root, args.prefix, data, args.apply)
    except sqlite3.Error as exc:
        if "locked" in str(exc).lower() or "busy" in str(exc).lower():
            sys.exit("Database locked after busy timeout. Nothing written. Retry later.")
        sys.exit(f"Database error. Nothing written: {exc}")
    except (OSError, ValueError, KeyError, TypeError) as exc:
        sys.exit(f"Komga request or data error ({type(exc).__name__}). Nothing written.")
    print("apply" if args.apply else "dry-run", json.dumps(totals))


if __name__ == "__main__":
    main()
