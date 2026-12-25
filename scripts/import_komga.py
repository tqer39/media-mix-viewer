"""Import genres, and on request reading data, from Komga into the viewer database.

Komga is read once into a private file with GET requests. Everything else works
from that file: counting without writing, trying a few books, the whole import.
Genres go to imported_fields, never to tags, so an import can be taken back.

Names only ever appear in the files the caller asks for. Standard output and
errors carry numbers and fixed text. See docs/komga-import.md.
"""
import argparse
import getpass
import hashlib
import json
import os
import re
import sqlite3
import sys
import unicodedata
import uuid
import warnings
from base64 import b64encode
from collections import Counter, defaultdict
from contextlib import closing
from datetime import datetime, timezone
from html import escape
from pathlib import Path, PurePosixPath
from urllib.parse import unquote, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

SOURCE = "komga"
READ_FORMAT = "mmv-komga-read-1"
CHOICE_FORMAT = "mmv-komga-names-1"
IMPORTED = "imported"  # a list of names made from the database, not from a read
MAX_NAME = 200  # the server's limit for one name


class Stop(Exception):
    """A refusal. Its text is fixed or a number and safe to print."""


# --- reading Komga ---

class NoRedirect(HTTPRedirectHandler):
    # Prevent forwarding the API key to a different host.
    def redirect_request(self, *args):
        return None


def get_page(base, key, resource, sort, page):
    request = Request(f"{base}/api/v1/{resource}?page={page}&size=100&sort={sort},asc", method="GET",
                      headers={"X-API-Key": key})
    # A proxy from the environment would see the key.
    with build_opener(NoRedirect(), ProxyHandler({})).open(request, timeout=30) as response:
        return json.load(response)


def pages(base, key, resource, sort):
    """Every row of a list, or Stop if the list changed while it was read."""
    changed = Stop("The list in Komga changed while it was read. Nothing written. Read again.")
    page, total, seen, rows = 0, None, set(), []
    while True:
        result = get_page(base, key, resource, sort, page)
        total = result["totalElements"] if total is None else total
        ids = {row["id"] for row in result["content"]}
        if result["totalElements"] != total or len(ids) != len(result["content"]) or ids & seen:
            raise changed
        seen |= ids
        rows += result["content"]
        if result["last"]:
            break
        if not ids:
            raise changed
        page += 1
    if len(seen) != total:
        raise changed
    return rows


def read_komga(base, key, reading):
    """The parts of Komga an import needs. No titles, no host name, no key."""
    if urlsplit(base).scheme not in {"http", "https"} or not key:
        raise Stop("A Komga URL (http or https) and an API key are needed.")
    base = base.rstrip("/")
    lists = {"books": "url", "series": "createdDate"}
    if reading:
        lists |= {"collections": "name", "readlists": "name"}
    raw = {resource: pages(base, key, resource, sort) for resource, sort in lists.items()}
    for resource, sort in lists.items():
        # The lists are read one after another, so look at each once more.
        if get_page(base, key, resource, sort, 0)["totalElements"] != len(raw[resource]):
            raise Stop("The list in Komga changed while it was read. Nothing written. Read again.")
    body = {"readAt": datetime.now(timezone.utc).isoformat(timespec="seconds"), "reading": reading, "books": [],
            "series": {s["id"]: {k: s["metadata"].get(k) or [] for k in ("tags", "genres")} for s in raw["series"]}}
    for b in raw["books"]:
        book = {"id": b["id"], "url": b["url"], "seriesId": b["seriesId"], "deleted": bool(b.get("deleted")),
                "tags": b["metadata"].get("tags") or []}
        if reading:
            book["number"] = b["metadata"].get("numberSort", 0)
            if progress := b.get("readProgress"):
                book["progress"] = {k: progress[k] for k in ("page", "completed", "lastModified")}
        body["books"].append(book)
    if reading:
        for resource, members in (("collections", "seriesIds"), ("readlists", "bookIds")):
            body[resource] = [{k: row[k] for k in ("id", "name", members)} for row in raw[resource]]
    return body


# --- private files ---

def digest(value):
    text = json.dumps(value, ensure_ascii=True, sort_keys=True, separators=(",", ":"))
    return hashlib.sha256(text.encode()).hexdigest()


def write_private(path, text):
    """Create a file only its owner can read. Never replaces a file."""
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        raise Stop("The output file already exists. Nothing written.") from None
    try:
        with open(fd, "w", encoding="utf8", newline="\n") as file:
            file.write(text)
    except BaseException:
        os.unlink(path)
        raise


def load_json(path, broken):
    try:
        value = json.loads(Path(path).read_text(encoding="utf8"))
    except (UnicodeDecodeError, ValueError, RecursionError):
        raise Stop(broken) from None
    if not isinstance(value, dict):
        raise Stop(broken)
    return value


def load_read(path):
    broken = "The file read from Komga is damaged or of another kind. Nothing written."
    value = load_json(path, broken)
    if value.get("format") != READ_FORMAT or "body" not in value or value.get("id") != digest(value["body"]):
        raise Stop(broken)
    return value["id"], value["body"]


def load_choice(path, origin):
    """The names to keep and to leave out, in folded form.

    The page copies the digest of its names, so a changed, cut or mixed file
    is refused; moving a name between the two lists is what the page is for.
    """
    broken = "The file with the chosen names is damaged. Nothing written. Save it from the page again."
    value = load_json(path, broken)
    lists = [value.get("keep"), value.get("out")]
    if value.get("format") != CHOICE_FORMAT or not all(
            isinstance(names, list) and all(isinstance(n, str) for n in names) for names in lists):
        raise Stop(broken)
    if value.get("origin") != origin:
        raise Stop("The chosen names belong to another read of Komga or another list. Nothing written.")
    if value.get("list") != list_id(origin, lists[0] + lists[1]):
        raise Stop(broken)
    return {fold(n) for n in lists[0]}, {fold(n) for n in lists[1]}


def list_id(origin, names):
    return digest([origin, sorted(names)])


# --- names ---

BIDI = set("\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069")


def clean(name):
    """The server's metadata.Clean: compatible forms, no control characters."""
    name = unicodedata.normalize("NFKC", name)
    name = "".join(" " if unicodedata.category(c) == "Cc" else c for c in name
                   if c not in BIDI and unicodedata.category(c) != "Cs")
    return " ".join(name.split())


def fold(name):
    return clean(clean(name).casefold())


def loose(name):
    """For titles: also ignores spaces, brackets and punctuation."""
    folded = fold(name)
    return "".join(c for c in folded if c.isalnum()) or folded


ROLE_PREFIXES = {
    "character": ("character", "chara", "キャラ", "キャラクター"),
    "original": ("original", "parody", "原作"),
    "author": ("author", "artist", "作者"),
    "circle": ("circle", "group", "サークル"),
    "publisher": ("publisher", "出版社"),
    "label": ("label", "レーベル"),
    "series": ("series", "シリーズ"),
}
PREFIX_ROLE = {fold(word): role for role, words in ROLE_PREFIXES.items() for word in words}
SHOWN_ROLES = ("genre", "character", "original")


def split_role(name):
    """The role a known prefix states and the rest of a cleaned name."""
    head, sep, rest = name.partition(":")
    role = PREFIX_ROLE.get(fold(head))
    return (role, rest.strip()) if sep and role and rest.strip() else (None, name)


LANGUAGE = re.compile(r"(日本|英|中国|韓国|朝鮮|台湾|フランス|ドイツ|スペイン|イタリア|ロシア|ポルトガル|タイ|ベトナム|外国)語?(版|訳|翻訳|翻訳版|語)"
                      r"|.*(翻訳|漢化|汉化|中文).*|(translated|translation|speechless|textless)"
                      r"|(japanese|english|chinese|korean|french|german|spanish|italian|russian|portuguese|thai|vietnamese)"
                      r"( (translated|version))?|(ja|jp|en|zh|ko|kr|fr|de|es|it|ru|pt)(-[a-z]{2,4})?")


def looks_like_language(folded):
    return LANGUAGE.fullmatch(folded) is not None


def looks_like_number(folded):
    return re.fullmatch(r"[a-z0-9_ :\-]+", folded) is not None and sum(c.isdigit() for c in folded) >= 5


# --- planning ---

def relative(url, prefix):
    if url.startswith("file:"):
        url = unquote(urlsplit(url).path)
    if len(url) > 3 and url[0] == "/" and url[2:4] == ":/":
        url = url[1:]
    path = PurePosixPath(url.replace("\\", "/"))
    if ".." in path.parts or not path.is_relative_to(prefix):
        return None
    return str(path.relative_to(prefix))


def match_books(db, maps, body):
    """Komga books by viewer book ID. A path shared by several Komga books is left out."""
    local = {(root, rel): book for book, root, rel in db.execute("SELECT id,root,rel_path FROM visible_books")}
    found = defaultdict(list)
    for book in body["books"]:
        if book["deleted"]:
            continue
        for root, prefix in maps:
            rel = relative(book["url"], prefix)
            if rel and (root, rel) in local:
                found[local[root, rel]].append(book)
    matched = {i: books[0] for i, books in found.items() if len(books) == 1}
    roots = {root for root, _ in maps}
    totals = {"komga_books": len(body["books"]), "deleted": sum(b["deleted"] for b in body["books"]),
              "viewer_books": sum(root in roots for root, _ in local), "matched": len(matched),
              "shared_path": len(found) - len(matched),
              "series_missing": sum(b["seriesId"] not in body["series"] for b in matched.values())}
    return matched, totals


class Library:
    """What the viewer knows about its books, except their genres and content tags."""

    def __init__(self, db):
        self.names = defaultdict(set)   # work ID -> folded names with another role
        self.titles = defaultdict(set)  # work ID -> loose titles of the work and its series
        self.roles = defaultdict(set)   # folded name -> the roles it has anywhere
        self.series = dict(db.execute("SELECT id,series_id FROM visible_books"))
        by_series = defaultdict(list)
        for book, series in self.series.items():
            by_series[series].append(book)
        people = "SELECT work_id,role,name,source='manual' FROM effective_people"
        others = """SELECT work_id,role,name FROM work_facets WHERE role<>'genre'
            UNION SELECT work_id,'publisher',name FROM book_publishers
            UNION SELECT work_id,role,name FROM tag_field_fallback WHERE role<>'genre'
            UNION SELECT m.book_id,g.tag_kind,n.name FROM group_members m JOIN library_groups g ON g.id=m.group_id
             JOIN (SELECT id,name FROM library_groups UNION ALL SELECT group_id,alias FROM tag_aliases) n ON n.id=g.id
             WHERE g.kind='tag' AND g.tag_kind IN ('character','original','language')"""
        for work, role, name, manual in db.execute(people):
            self.roles[fold(name)].add(role)
            for book in by_series[work] if manual and work in by_series else [work]:
                self.names[book].add(fold(name))
        for work, role, name in db.execute(others):
            self.roles[fold(name)].add(role)
            self.names[work].add(fold(name))
        titles = """SELECT id,title,'title' FROM visible_books
            UNION ALL SELECT w.work_id,t.value,'title' FROM work_meta w,json_each(json_array(w.auto_title,w.manual_title)) t
             WHERE w.kind='book' AND t.value<>''
            UNION ALL SELECT work_id,json_extract(comicinfo,'$.series'),'series' FROM work_meta
             WHERE kind='book' AND CASE WHEN json_valid(comicinfo) THEN json_extract(comicinfo,'$.series') END<>''"""
        series = """SELECT id,title FROM visible_series
            UNION ALL SELECT w.work_id,t.value FROM work_meta w,json_each(json_array(w.auto_title,w.manual_title)) t
             WHERE w.kind='series' AND t.value<>''"""
        for work, title, role in db.execute(titles):
            self.roles[fold(title)].add(role)
            self.titles[work].add(loose(title))
        for work, title in db.execute(series):
            # Only the last folder is a name; "/" is the library itself.
            title = title.replace("\\", "/").strip("/").rpartition("/")[2]
            if title:
                self.roles[fold(title)].add("series")
                for book in by_series[work]:
                    self.titles[book].add(loose(title))


def book_values(book, series, library, work):
    """The rows of one book: {(role, folded name): [name, fields, held]}, and names too long to keep."""
    rows, plain, too_long = {}, {}, 0
    for field, names in (("genre", series.get("genres", [])), ("tag", series.get("tags", [])), ("tag", book["tags"])):
        for name in map(clean, names):
            if not name:
                continue
            role, name = split_role(name)
            if len(name) > MAX_NAME:
                too_long += 1
            elif role:
                rows.setdefault((role, fold(name)), [name, set(), ""])[1].add(field)
            else:
                plain.setdefault(fold(name), [name, set(), ""])[1].add(field)
    for (role, key), row in rows.items():
        if role not in SHOWN_ROLES:
            row[2] = "prefix"  # names the role, but importing it is not decided
        elif role == "original" and loose(key) in library.titles[work]:
            row[2] = "title_or_series"
    stated = {key for _, key in rows}
    for key, row in plain.items():
        if "genre" not in row[1]:
            rows["unknown", key] = [row[0], row[1], "tag_only"]
            continue
        if key in stated or key in library.names[work]:
            row[2] = "multiple_roles"
        elif loose(key) in library.titles[work]:
            row[2] = "title_or_series"
        rows["genre", key] = row
    return rows, too_long


class Plan:
    """The rows an import would have, before anybody chose names or a limit."""

    def __init__(self, db, maps, body):
        self.matched, self.totals = match_books(db, maps, body)
        self.library = Library(db)
        self.rows, self.too_long = {}, 0
        spellings = defaultdict(Counter)
        for work, book in sorted(self.matched.items()):
            rows, too_long = book_values(book, body["series"].get(book["seriesId"], {}), self.library, work)
            self.too_long += too_long
            for position, ((role, key), (name, fields, held)) in enumerate(rows.items()):
                spellings[role, key][name] += 1
                field = "both" if len(fields) == 2 else next(iter(fields))
                self.rows[work, role, key] = (field, held, position)
        # Komga keeps tags and genres in lower case; the archives know better.
        known, self.filled = defaultdict(Counter), set()
        for work, role, name in db.execute("SELECT work_id,role,name FROM work_facets"):
            known[role, fold(name)][name] += 1
            self.filled.add((work, role))
        self.spelling = {k: min((known.get(k) or found).items(), key=lambda item: (-item[1], item[0]))[0]
                         for k, found in spellings.items()}
        self.taken_out = {name for name, in db.execute(
            "SELECT name FROM import_exclusions WHERE source=? AND role='genre'", (SOURCE,))}

    def genres(self):
        """Folded genre names somebody has to look at, with the books they are on."""
        out = defaultdict(set)
        for (work, role, key), (_, held, _) in self.rows.items():
            if role == "genre" and not held:
                out[key].add(work)
        return out

    def choose(self, out, limit=None):
        """The rows without the names left out, for at most limit books."""
        rows = {k: v for k, v in self.rows.items() if not (k[1] == "genre" and k[2] in out)}
        if limit is not None:
            # The first books on which something becomes visible, the same ones every time.
            books = sorted({work for (work, role, _), (_, held, _) in rows.items()
                            if not held and role in SHOWN_ROLES and (work, role) not in self.filled})
            chosen = set(books[:limit])
            rows = {k: v for k, v in rows.items() if k[0] in chosen}
        return rows


def tally(keys):
    keys = list(keys)
    return {"kinds": len({(role, key) for _, role, key in keys}), "books": len({work for work, _, _ in keys}),
            "links": len(keys)}


def grouped(items):
    """tally per label of (label, key) pairs."""
    groups = defaultdict(list)
    for label, key in items:
        groups[label].append(key)
    return {label: tally(keys) for label, keys in sorted(groups.items())}


def report(db, plan, rows, out, changes):
    shown = [k for k, (_, held, _) in rows.items() if not held]
    held_tags = {(book, fold(name)) for book, name in db.execute(
        "SELECT r.book_id,g.name FROM tag_field_review r JOIN library_groups g ON g.id=r.group_id")}
    return plan.totals | {
        "all_names": tally((w, "", k) for w, k in {(w, k) for w, _, k in plan.rows}),
        "visible": grouped((k[1], k) for k in shown if k[:2] not in plan.filled),
        "behind_comicinfo": grouped((k[1], k) for k in shown if k[:2] in plan.filled),
        "held": grouped((f"{held}/{k[1]}", k) for k, (_, held, _) in rows.items() if held),
        "genres_left_out": tally(k for k in plan.rows if k[1] == "genre" and k[2] in out),
        "same_as_held_tag": sum((k[0], k[2]) in held_tags for k in shown),
        "language_like_kinds": len({k[2] for k in shown if looks_like_language(k[2])}),
        "number_like_kinds": len({k[2] for k in shown if looks_like_number(k[2])}),
        "too_long": plan.too_long,
    } | changes


# --- the list of names ---

ROLE_LABELS = {"author": "作者", "circle": "サークル", "character": "キャラクター", "original": "原作",
               "publisher": "出版社", "label": "レーベル", "series": "シリーズ名", "title": "題名", "language": "言語"}
HELD_LABELS = {"prefix": "接頭辞が別の役割を示す", "title_or_series": "題名かシリーズ名と同じ",
               "multiple_roles": "同じ本の別の欄にもある", "tag_only": "タグの側だけにある"}


def suspicions(key, name, library, taken_out):
    out = ["前に外した名前"] if key in taken_out else []
    roles = library.roles.get(key, ())
    out += [f"{label}と同じ名前" for role, label in ROLE_LABELS.items() if role in roles]
    if looks_like_language(key) and "language" not in roles:
        out.append("言語のよう")
    if looks_like_number(key):
        out.append("番号のよう")
    if ":" in name:
        out.append("「:」がある")
    if re.search(r"[,、;/|]", name):
        out.append("複数の名前のよう")
    if len(name) >= 30:
        out.append("長い")
    return out


STYLE = """
:root{color-scheme:light dark;--line:#8886;--out:#c62828;--bg:Canvas}
*{box-sizing:border-box}
body{margin:0 auto;max-width:60rem;padding:0 1rem 4rem;font:1rem/1.5 system-ui,sans-serif;background:var(--bg);color:CanvasText}
header{position:sticky;top:0;background:var(--bg);border-bottom:1px solid var(--line);padding:.6rem 0;z-index:1}
h1{font-size:1.2rem;margin:1rem 0 .3rem}h2{font-size:1rem;margin:1.5rem 0 .3rem}
p{margin:.3rem 0}.note{opacity:.75;font-size:.9rem}
.bar{display:flex;flex-wrap:wrap;gap:.5rem 1rem;align-items:center}
input[type=search]{flex:1 1 14rem;font:inherit;padding:.45rem .6rem}
button{font:inherit;padding:.45rem 1rem;cursor:pointer}
#count{font-weight:700}
ul{list-style:none;margin:0;padding:0}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(19rem,1fr));column-gap:1.5rem}
li label{display:flex;gap:.6rem;align-items:baseline;padding:.4rem .3rem;border-bottom:1px solid var(--line);cursor:pointer}
li label:hover{background:#8882}
.name{flex:1;overflow-wrap:anywhere}.why{display:block;font-size:.85rem;opacity:.8}
.books{white-space:nowrap;font-variant-numeric:tabular-nums;font-size:.9rem}
.state{color:var(--out);font-size:.85rem;font-weight:700;visibility:hidden}
li:has(:checked) .state{visibility:visible}li:has(:checked) bdi{text-decoration:line-through;color:var(--out)}
input[type=checkbox]{width:1.1rem;height:1.1rem;accent-color:var(--out);align-self:center;flex:none}
[hidden]{display:none!important}
@media(prefers-color-scheme:dark){:root{--out:#ff8a80}}
"""

SCRIPT = """
"use strict";
const $ = (id) => document.getElementById(id);
const boxes = [...document.querySelectorAll("input[data-name]")];
const page = document.body.dataset;
let saved = true;
const fold = (s) => s.normalize("NFKC").toLowerCase();
const texts = boxes.map((b) => fold(b.dataset.name));
function show() {
  const words = fold($("find").value).split(/\\s+/).filter(Boolean);
  const only = $("only").checked;
  boxes.forEach((b, i) => {
    b.closest("li").hidden = (only && !b.checked) || !words.every((w) => texts[i].includes(w));
  });
  let left = 0;
  for (const part of document.querySelectorAll("section")) {
    const n = part.querySelectorAll("li:not([hidden])").length;
    part.hidden = n === 0;
    left += n;
  }
  $("none").hidden = left > 0;
  $("count").textContent = `外す ${boxes.filter((b) => b.checked).length} / ${boxes.length} 種類`;
}
document.addEventListener("change", (e) => {
  if (e.target.dataset.name !== undefined) {
    saved = false;
    $("message").textContent = "まだ保存していません。";
  }
  if (e.target.type === "checkbox") show();
});
$("find").addEventListener("input", show);
$("save").addEventListener("click", () => {
  const pick = (on) => boxes.filter((b) => b.checked === on).map((b) => b.dataset.name);
  const out = pick(true);
  const text = JSON.stringify({ format: page.format, origin: page.origin, list: page.list, keep: pick(false), out });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  link.download = "komga-names.json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 60000);
  saved = true;
  $("message").textContent = `外す ${out.length} 種類で komga-names.json を書き出しました。`;
});
$("load").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  try {
    const value = JSON.parse(await file.text());
    if (value.list !== page.list) throw new Error();
    const out = new Set(value.out);
    for (const b of boxes) b.checked = out.has(b.dataset.name);
    saved = true;
    $("message").textContent = "前の選択を読み込みました。";
  } catch {
    $("message").textContent = "この一覧から保存したファイルではありません。";
  }
  show();
});
addEventListener("beforeunload", (e) => {
  if (!saved) e.preventDefault();
});
show();
"""


def inline_hash(text):
    return "'sha256-" + b64encode(hashlib.sha256(text.encode()).digest()).decode() + "'"


def names_page(origin, names, held=()):
    """One self-contained page. names: (name, books, visible books, reasons, taken out before)."""
    def item(row):
        name, books, visible, reasons, out = row
        why = f'<span class="why">{escape("、".join(reasons))}</span>' if reasons else ""
        count = f"{books}冊" + (f"（表示 {visible}）" if visible != books else "")
        return (f'<li><label><input type="checkbox" autocomplete="off" data-name="{escape(name)}"{" checked" if out else ""}>'
                f'<span class="name"><bdi>{escape(name)}</bdi>{why}</span>'
                f'<span class="state">外す</span><span class="books">{count}</span></label></li>')

    ordered = sorted(names, key=lambda row: (-row[1], row[0]))
    parts = []
    for title, grid, rows in (("確かめたい名前", "", [r for r in ordered if r[3]]),
                              ("そのほかの名前", ' class="grid"', [r for r in ordered if not r[3]])):
        parts.append(f"<section><h2>{title}（{len(rows)}種類）</h2><ul{grid}>{''.join(map(item, rows))}</ul></section>")
    if held:
        lines = "".join(f'<li><bdi>{escape(name)}</bdi> <span class="note">{escape(why)}・{books}冊</span></li>'
                        for name, why, books in held)
        parts.append(f"<details><summary>保留（{len(held)}件）。ここでは選べず、画面にも出ません</summary><ul>{lines}</ul></details>")
    policy = (f"default-src 'none'; script-src {inline_hash(SCRIPT)}; style-src {inline_hash(STYLE)}; "
              "base-uri 'none'; form-action 'none'")
    return f"""<!doctype html>
<html lang="ja"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="{policy}">
<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer">
<title>Komga のジャンルを確かめる</title><style>{STYLE}</style></head>
<body data-format="{CHOICE_FORMAT}" data-origin="{escape(origin)}" data-list="{list_id(origin, [r[0] for r in names])}">
<h1>Komga のジャンルを確かめる</h1>
<p>ジャンルとして入れたくない名前にだけ印を付けて、最後に「選択を保存」を押してください。印のない名前は入れます。</p>
<p class="note">冊数は、その名前が付く本の数です。「表示」は、書庫の作品情報にジャンルがなく、画面に出る本の数です。</p>
<header><div class="bar"><input type="search" id="find" placeholder="名前で探す" aria-label="名前で探す" autocomplete="off">
<label><input type="checkbox" id="only" autocomplete="off"> 外す名前だけ</label>
<span id="count" role="status"></span><button type="button" id="save">選択を保存</button></div>
<p class="note" id="message" role="status"></p></header>
{"".join(parts)}
<p id="none" hidden>当てはまる名前はありません。</p>
<p class="note"><label>前に保存した選択を読み込む <input type="file" id="load" accept=".json,application/json"></label></p>
<script>{SCRIPT}</script></body></html>
"""


def list_plan(plan, origin):
    names = [(plan.spelling["genre", key], len(works), sum((w, "genre") not in plan.filled for w in works),
              suspicions(key, plan.spelling["genre", key], plan.library, plan.taken_out), key in plan.taken_out)
             for key, works in plan.genres().items()]
    held = Counter((plan.spelling[role, key], reason) for (_, role, key), (_, reason, _) in plan.rows.items() if reason)
    return names_page(origin, names, [(name, HELD_LABELS[reason], n) for (name, reason), n in
                                      sorted(held.items(), key=lambda item: (item[0][1], -item[1], item[0][0]))])


def list_imported(db):
    library, works = Library(db), defaultdict(list)
    filled = {work for work, in db.execute("SELECT work_id FROM work_facets WHERE role='genre'")}
    for name, work in db.execute(
            "SELECT name,work_id FROM imported_fields WHERE source=? AND role='genre' AND held='' ORDER BY rowid", (SOURCE,)):
        works[fold(name)].append((name, work))
    return names_page(IMPORTED, [
        (rows[0][0], len(rows), sum(work not in filled for _, work in rows),
         suspicions(key, rows[0][0], library, ()), False) for key, rows in works.items()])


# --- writing ---

def new_run(db):
    base = run = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    n = 1
    while db.execute("SELECT 1 FROM imported_fields WHERE run=?", (run,)).fetchone():
        n += 1
        run = f"{base}-{n}"
    return run


def take_out(db, names):
    """Remember names left out and delete what was imported under them."""
    db.executemany("INSERT OR IGNORE INTO import_exclusions(source,role,name) VALUES(?,'genre',?)",
                   [(SOURCE, name) for name in sorted(names)])
    gone = [(rowid,) for rowid, name in db.execute(
        "SELECT rowid,name FROM imported_fields WHERE source=? AND role='genre'", (SOURCE,)).fetchall() if fold(name) in names]
    db.executemany("DELETE FROM imported_fields WHERE rowid=?", gone)
    return len(gone)


def save_fields(db, plan, rows, out, whole, apply):
    """Bring imported_fields to the planned rows. Values gone from Komga stay and are counted."""
    current = {(work, role, fold(name)): (rowid, name, field, held) for rowid, work, role, name, field, held in db.execute(
        "SELECT rowid,work_id,role,name,field,held FROM imported_fields WHERE source=?", (SOURCE,))}
    removed = {k for k in current if k[1] == "genre" and k[2] in out}
    add, change = [], []
    for key, (field, held, position) in rows.items():
        work, role, folded = key
        name = plan.spelling[role, folded]
        if key not in current:
            add.append((SOURCE, work, role, name, field, held, position))
        elif current[key][1:] != (name, field, held):
            change.append((name, field, held, current[key][0]))
    result = {"added": len(add), "changed": len(change), "unchanged": len(rows) - len(add) - len(change),
              "taken_out": len(removed)}
    if whole:
        result["no_longer_in_komga"] = len(current.keys() - rows.keys() - removed)
    if apply:
        take_out(db, out)
        run = new_run(db)
        db.executemany("UPDATE imported_fields SET name=?,field=?,held=? WHERE rowid=?", change)
        db.executemany("INSERT INTO imported_fields(source,work_id,role,name,field,held,position,run) VALUES(?,?,?,?,?,?,?,?)",
                       [(*row, run) for row in add])
        result["run"] = run if add else None
    return result


def timestamp(value):
    date = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if date.tzinfo is None:
        date = date.replace(tzinfo=timezone.utc)
    return date.astimezone(timezone.utc).replace(microsecond=0)


def plan_reading(db, root, matched, body):
    """Progress newer than the viewer's, collections and reading lists."""
    totals = dict(komga=0, viewer=0, collections=0, readlists=0)
    progress, by_series, ids = [], defaultdict(list), {}
    local = {book: (path, count, updated) for book, path, count, updated in db.execute(
        "SELECT b.id,b.rel_path,b.page_count,p.updated_at FROM visible_books b LEFT JOIN progress p ON p.book_id=b.id")}
    for work, book in matched.items():
        path, count, updated = local[work]
        ids[book["id"]] = work
        by_series[book["seriesId"]].append((book["number"], path, work))
        source = book.get("progress")
        if source and (not updated or timestamp(source["lastModified"]) > timestamp(updated)):
            totals["komga"] += 1
            page = max(0, min(count - 1, source["page"] - 1))
            when = timestamp(source["lastModified"]).isoformat().replace("+00:00", "Z")
            progress.append((work, page, source["completed"], when))
        elif updated:
            totals["viewer"] += 1
    groups = []
    for resource in ("collections", "readlists"):
        for entry in body[resource]:
            if resource == "collections":
                members = [item[2] for sid in entry["seriesIds"] for item in sorted(by_series[sid])]
            else:
                members = [ids[i] for i in entry["bookIds"] if i in ids]
            if members:
                totals[resource] += 1
                key = json.dumps([root, resource, entry["id"]])
                groups.append((uuid.uuid5(uuid.NAMESPACE_URL, key).hex, entry["name"].strip(), list(dict.fromkeys(members))))
    if any(not name or len(name) > MAX_NAME for _, name, _ in groups):
        raise Stop("A collection or reading list has no name or one that is too long. Nothing written.")
    return totals, progress, groups


def save_reading(db, progress, groups):
    db.executemany("INSERT OR REPLACE INTO progress(book_id,page,completed,updated_at) VALUES(?,?,?,?)", progress)
    for key, name, ids in groups:
        if not db.execute("SELECT 1 FROM library_groups WHERE id=?", (key,)).fetchone():
            if db.execute("SELECT 1 FROM library_groups WHERE kind='collection' AND name=?", (name,)).fetchone():
                name = f"{name[:180]} (Komga {key[:10]})"
            db.execute("INSERT INTO library_groups(id,kind,name) VALUES(?,'collection',?)", (key, name))
        existing = [r[0] for r in db.execute(
            "SELECT book_id FROM group_members WHERE group_id=? ORDER BY position", (key,))]
        incoming = set(ids)
        ordered = ids + [i for i in existing if i not in incoming]
        if ordered != existing:
            db.executemany('''
                INSERT INTO group_members(group_id,book_id,position) VALUES(?,?,?)
                ON CONFLICT(group_id,book_id,segment_id) DO UPDATE SET position=excluded.position
            ''', [(key, local, i) for i, local in enumerate(ordered, 1)])


# --- commands ---

def in_database(path, apply, work, timeout=5):
    """Run work in one transaction: all of it is kept or none."""
    uri = Path(path).resolve().as_uri() + ("?mode=rw" if apply else "?mode=ro")
    with closing(sqlite3.connect(uri, uri=True, timeout=timeout)) as db, db:
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("BEGIN IMMEDIATE" if apply else "BEGIN")
        if db.execute("SELECT count(*) FROM sqlite_master WHERE name IN ('imported_fields','import_exclusions')").fetchone()[0] != 2:
            raise Stop("Start a viewer version that supports this import on the database once. Nothing written.")
        return work(db)


def transfer(path, maps, read, names_to=None, choice=None, limit=None, apply=False, reading=False, readmit=False, timeout=5):
    """Count, list the names or import. read is what load_read returns."""
    origin, body = read
    maps = [(root, prefix.replace("\\", "/")) for root, prefix in maps]
    if reading and (not body["reading"] or len(maps) != 1 or limit is not None):
        raise Stop("Reading data needs a read made with --with-reading, a single --map and no --limit.")

    def work(db):
        plan = Plan(db, maps, body)
        if not plan.matched and (apply or names_to):
            raise Stop("No book matches. Check --map. Nothing written.")
        out = set(plan.taken_out)
        if choice:
            keep, chosen = load_choice(choice, origin)
            if fresh := len(plan.genres().keys() - keep - chosen):
                raise Stop(f"{fresh} names are not in the list that was looked at. Nothing written. Make a new list.")
            if readmit:
                out -= keep
                if apply:
                    db.executemany("DELETE FROM import_exclusions WHERE source=? AND role='genre' AND name=?",
                                   [(SOURCE, name) for name in keep])
            out |= chosen
        rows = plan.choose(out, limit)
        result = report(db, plan, rows, out, save_fields(db, plan, rows, out, limit is None, apply))
        if reading:
            totals, progress, groups = plan_reading(db, maps[0][0], plan.matched, body)
            result["reading"] = totals
            if apply:
                save_reading(db, progress, groups)
        return result, list_plan(plan, origin) if names_to else None

    result, page = in_database(path, apply, work, timeout)
    if names_to:
        write_private(names_to, page)
    return result


def undo(path, what, choice=None, timeout=5):
    """Take back one run, everything, or the names marked in a list of imported names."""
    def work(db):
        rows = "SELECT count(*) FROM imported_fields WHERE source=?"
        if what == "names":
            keep, out = load_choice(choice, IMPORTED)
            imported = {fold(name) for name, in db.execute(
                "SELECT DISTINCT name FROM imported_fields WHERE source=? AND role='genre' AND held=''", (SOURCE,))}
            if fresh := len(imported - keep - out):
                raise Stop(f"{fresh} imported names are not in the list that was looked at. Nothing written. Make a new list.")
            removed = take_out(db, out)
        elif what == "all":
            removed = db.execute("DELETE FROM imported_fields WHERE source=?", (SOURCE,)).rowcount
        else:
            removed = db.execute("DELETE FROM imported_fields WHERE source=? AND run=?", (SOURCE, what)).rowcount
            if not removed:
                raise Stop("There is no such run. Nothing written. --runs lists them.")
        return {"removed": removed, "left": db.execute(rows, (SOURCE,)).fetchone()[0],
                "names_left_out": db.execute("SELECT count(*) FROM import_exclusions WHERE source=?", (SOURCE,)).fetchone()[0]}

    return in_database(path, True, work, timeout)


def runs(db):
    return [dict(run=run, values=n, books=books) for run, n, books in db.execute(
        "SELECT run,count(*),count(DISTINCT work_id) FROM imported_fields WHERE source=? GROUP BY run ORDER BY run", (SOURCE,))]


def ask(prompt, secret=False):
    """From the terminal, or one line of standard input. Never an argument or the environment."""
    if not sys.stdin.isatty():
        return sys.stdin.readline().strip()
    if not secret:
        return input(prompt).strip()
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)  # rather stop than show the key
        return getpass.getpass(prompt).strip()


def mapping(value):
    root, sep, prefix = value.partition("=")
    if not (root and sep and prefix):
        raise argparse.ArgumentTypeError("use MOUNT=KOMGA_FOLDER")
    return root, prefix


def positive(value):
    if int(value) < 1:
        raise ValueError
    return int(value)


def arguments():
    parser = argparse.ArgumentParser(description="Import genres from Komga. Without --apply or --undo the database is only read.")
    parser.add_argument("--read-to", type=Path, metavar="FILE", help="read Komga once into a new private file")
    parser.add_argument("--db", type=Path, help="viewer database, on the machine that serves it")
    parser.add_argument("--from", type=Path, metavar="FILE", dest="read", help="file written by --read-to")
    parser.add_argument("--map", type=mapping, action="append", metavar="MOUNT=KOMGA_FOLDER", help="may be repeated")
    parser.add_argument("--names-to", type=Path, metavar="FILE",
                        help="write the page to choose names on; without --from, of the names already imported")
    parser.add_argument("--choice", type=Path, metavar="FILE", help="file saved from that page")
    parser.add_argument("--apply", action="store_true", help="write to the database")
    parser.add_argument("--limit", type=positive, metavar="N", help="only N books")
    parser.add_argument("--readmit", action="store_true", help="import names again that were left out before and are kept now")
    parser.add_argument("--with-reading", action="store_true", help="also progress, collections and reading lists")
    parser.add_argument("--undo", metavar="RUN|all|names", help="take back an import, or the names marked in --choice")
    parser.add_argument("--runs", action="store_true", help="list the imports that can be taken back")
    args = parser.parse_args()
    imports = args.read or args.map or args.apply or args.limit or args.readmit
    if args.read_to:
        valid = not (args.db or imports or args.names_to or args.choice or args.undo or args.runs)
    elif args.undo or args.runs:
        valid = args.db and not (imports or args.names_to or args.with_reading or args.undo and args.runs)
        valid = valid and (args.undo == "names") == bool(args.choice)
    elif args.read:
        valid = args.db and args.map and not (args.apply and (args.names_to or not args.choice))
        valid = valid and not (args.readmit and not args.choice)
    else:
        valid = args.db and args.names_to and not (imports or args.choice or args.with_reading)
    if not valid:
        parser.error("these options do not go together; see docs/komga-import.md")
    return args


def run(args):
    if args.read_to:
        if args.read_to.exists():
            raise Stop("The output file already exists. Nothing written.")
        base = os.environ.get("KOMGA_URL") or ask("Komga URL: ")
        body = read_komga(base, ask("API key (not shown): ", secret=True), args.with_reading)
        write_private(args.read_to, json.dumps({"format": READ_FORMAT, "id": digest(body), "body": body}, ensure_ascii=True))
        return "read", {"books": len(body["books"]), "series": len(body["series"])}
    if args.undo:
        return "undo", undo(args.db, args.undo, args.choice)
    if args.runs:
        return "runs", in_database(args.db, False, runs)
    if not args.read:
        page = in_database(args.db, False, list_imported)
        write_private(args.names_to, page)
        return "names", {"names": page.count("data-name=")}
    return "apply" if args.apply else "dry-run", transfer(
        args.db, args.map, load_read(args.read), args.names_to, args.choice, args.limit, args.apply, args.with_reading, args.readmit)


def main():
    args = arguments()
    try:
        what, result = run(args)
    except Stop as exc:
        sys.exit(str(exc))
    except sqlite3.Error as exc:
        # The text of an error may hold a name or a path.
        code = getattr(exc, "sqlite_errorname", "") or type(exc).__name__
        if code.startswith(("SQLITE_BUSY", "SQLITE_LOCKED")):
            sys.exit("Database locked after busy timeout. Nothing written. Retry later.")
        sys.exit(f"Database error ({code}). Nothing written.")
    except Exception as exc:
        sys.exit(f"Komga request, file or data error ({type(exc).__name__}). Nothing written.")
    except KeyboardInterrupt:
        sys.exit("Interrupted. Nothing written.")
    print(what, json.dumps(result, indent=1))


if __name__ == "__main__":
    main()
