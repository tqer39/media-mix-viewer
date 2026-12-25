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
CHOICE_FORMAT = "mmv-komga-names-2"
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


class Choice:
    """What somebody chose on a page of names.

    An entry is [section, name, stamp]. The sections are the shown roles, and
    "title" for genres that wait because a book or its series has that name.
    stamp says since when the name was left out when the page was made, or "".
    "in" holds what to import and "out" what not to; both together are what
    the page showed, whose digest it copies. So a changed, cut or mixed file is
    refused, while moving a name between the two is what the page is for.
    """

    def __init__(self, path, origin):
        broken = "The file with the chosen names is damaged. Nothing written. Save it from the page again."
        value = load_json(path, broken)
        if value.get("format") == "mmv-komga-names-1":
            raise Stop("The chosen names were saved by an earlier version. Nothing written. Make a new list.")
        lists = [value.get("in"), value.get("out")]
        if value.get("format") != CHOICE_FORMAT or not all(isinstance(entries, list) and all(
                isinstance(e, list) and len(e) == 3 and all(isinstance(text, str) for text in e) and e[0] in SECTIONS
                for e in entries) for entries in lists):
            raise Stop(broken)
        if value.get("origin") != origin:
            raise Stop("The chosen names belong to another read of Komga or another list. Nothing written.")
        if value.get("list") != list_id(origin, lists[0] + lists[1]):
            raise Stop(broken)
        taken = [{(section, fold(name)) for section, name, _ in entries} for entries in lists]
        self.listed = taken[0] | taken[1]
        self.admitted = {key for section, key in taken[0] if section == "title"}
        self.out = {(section, key) for section, key in taken[1] if section != "title"}
        # Names to import as [role, name], with the stamp the page knew.
        self.wanted = {("genre" if section == "title" else section, fold(name)): stamp for section, name, stamp in lists[0]}
        if taken[0] & taken[1] or self.out & self.wanted.keys():
            raise Stop("A name is both left out and imported in the chosen names. Nothing written. Save them from the page again.")


def list_id(origin, entries):
    return digest([origin, sorted(entries)])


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
SECTIONS = (*SHOWN_ROLES, "title")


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
        # What earlier imports settled: names left out, and since when, and genres let in despite a title.
        self.left_out = {(role, name): added for role, name, added in db.execute(
            "SELECT role,name,added FROM import_exclusions WHERE source=?", (SOURCE,))}
        # A genre that came in before its book got that title was not let in by anybody.
        self.shown, self.admitted = set(), set()
        for work, role, name, admitted in db.execute(
                "SELECT work_id,role,name,admitted FROM imported_fields WHERE source=? AND held=''", (SOURCE,)):
            key = (work, role, fold(name))
            self.shown.add(key)
            if admitted and self.same_as_title(key):
                self.admitted.add(key[2])

    def same_as_title(self, key):
        """Whether this is a genre that waits because the book or its series has that name."""
        return key[1] == "genre" and key in self.rows and self.rows[key][1] == "title_or_series"

    def sections(self):
        """Books by (section, folded name) of everything a person can choose."""
        out = defaultdict(set)
        for (work, role, key), (_, held, _) in self.rows.items():
            if role in SHOWN_ROLES and not held:
                out[role, key].add(work)
            elif role == "genre" and held == "title_or_series":
                out["title", key].add(work)
        return out

    def settle(self, choice):
        """Names left out, names coming back and admitted titles, by the choice or as they were."""
        if not choice:
            return set(self.left_out), set(), self.admitted
        # A new name that only waits is not imported, so it can wait for the next list.
        if fresh := len({k for k in self.sections() if k[0] != "title"} - choice.listed):
            raise Stop(f"{fresh} names are not in the list that was looked at. Nothing written. Make a new list.")
        back = self.left_out.keys() & choice.wanted.keys()
        if unseen := sum(self.left_out[k] != choice.wanted[k] for k in back):
            # Only somebody who saw the mark on the page can have taken it away.
            raise Stop(f"{unseen} names were left out after the list was made. Nothing written. Make a new list.")
        return self.left_out.keys() - back | choice.out, back, choice.admitted

    def choose(self, out, admitted, limit=None):
        """The rows without the names left out, for at most limit books."""
        rows = {}
        for (work, role, key), (field, held, position) in self.rows.items():
            if (role, key) in out:
                continue
            if role == "genre" and held == "title_or_series" and key in admitted:
                held = ""
            rows[work, role, key] = (field, held, position)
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


def going_away(plan, rows, out):
    """Values imported before that this import takes out or makes wait."""
    return {k for k in plan.shown if k[1:] in out or k in rows and rows[k][1]}


def report(db, plan, rows, out, back, admitted, changes):
    shown = [k for k, (_, held, _) in rows.items() if not held]
    held_tags = {(book, fold(name)) for book, name in db.execute(
        "SELECT r.book_id,g.name FROM tag_field_review r JOIN library_groups g ON g.id=r.group_id")}
    return plan.totals | {
        "all_names": tally((w, "", k) for w, k in {(w, k) for w, _, k in plan.rows}),
        "visible": grouped((k[1], k) for k in shown if k[:2] not in plan.filled),
        "behind_comicinfo": grouped((k[1], k) for k in shown if k[:2] in plan.filled),
        "held": grouped((f"{held}/{k[1]}", k) for k, (_, held, _) in rows.items() if held),
        # Of all books, with or without a limit, and always there: these need a look before writing.
        "waiting_same_as_title": tally(k for k, (_, held, _) in plan.rows.items() if k[1] == "genre" and held == "title_or_series"
                                       and k[1:] not in out and k[2] not in admitted),
        "admitted_same_as_title": tally(k for k, (_, held, _) in plan.rows.items() if k[1] == "genre" and held == "title_or_series"
                                        and k[1:] not in out and k[2] in admitted),
        "left_out": tally(k for k in plan.rows if k[1:] in out),
        "coming_back": tally(k for k in plan.rows if k[1:] in back),
        "going_away": tally(going_away(plan, rows, out)),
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


def suspicions(role, key, name, library):
    roles = library.roles.get(key, ())
    out = [f"{label}と同じ名前" for other, label in ROLE_LABELS.items() if other in roles and other != role]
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
:root{color-scheme:light dark;--line:#8886;--out:#c62828;--in:#1b7f3b;--bg:Canvas}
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
.title li:has(:checked) bdi{text-decoration:none;color:inherit}.title .state{color:var(--in)}
.title input[type=checkbox]{accent-color:var(--in)}li:has(:disabled){opacity:.5}
section{scroll-margin-top:9rem}
input[type=checkbox]{width:1.1rem;height:1.1rem;accent-color:var(--out);align-self:center;flex:none}
[hidden]{display:none!important}
@media(prefers-color-scheme:dark){:root{--out:#ff8a80;--in:#7ddc9a}}
"""

SCRIPT = """
"use strict";
const $ = (id) => document.getElementById(id);
const boxes = [...document.querySelectorAll("input[data-name]")];
const page = { ...document.body.dataset };
const isTitle = (b) => b.dataset.section === "title";
// A genre that is left out cannot also be let in from the waiting ones.
const twins = new Map(boxes.filter(isTitle).map((b) => [b.dataset.name, b]));
// The page cannot see whether a download worked, so only the person can say so.
let kept = true;
let exported = false;
let url;
const fold = (s) => s.normalize("NFKC").toLowerCase();
const texts = boxes.map((b) => fold(b.dataset.name));
function show() {
  for (const b of boxes) {
    const twin = b.dataset.section === "genre" && twins.get(b.dataset.name);
    if (!twin) continue;
    twin.disabled = b.checked;
    if (b.checked) twin.checked = false;
  }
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
  const plain = boxes.filter((b) => !isTitle(b));
  const admitted = boxes.filter((b) => isTitle(b) && b.checked).length;
  const back = new Set(boxes.filter((b) => b.dataset.stamp && b.checked === isTitle(b))
    .map((b) => `${isTitle(b) ? "genre" : b.dataset.section}/${b.dataset.name}`)).size;
  $("count").textContent = `外す ${plain.filter((b) => b.checked).length} / ${plain.length} 種類`
    + (admitted ? `・保留から入れる ${admitted}` : "") + (back ? `・入れ直す ${back}` : "");
  $("after").hidden = !exported;
  $("erase").disabled = !$("sure").checked;
}
function changed(isKept, isExported, message) {
  kept = isKept;
  exported = isExported;
  $("sure").checked = false;
  $("message").textContent = message;
}
document.addEventListener("change", (e) => {
  if (e.target.dataset.name !== undefined) {
    changed(false, false, "まだ保存していません。");
  }
  if (e.target.id === "sure") kept = e.target.checked;
  if (e.target.type === "checkbox") show();
});
$("find").addEventListener("input", show);
$("save").addEventListener("click", () => {
  // A mark takes a name out, but lets a waiting one in.
  const pick = (into) => boxes.filter((b) => (b.checked === isTitle(b)) === into)
    .map((b) => [b.dataset.section, b.dataset.name, b.dataset.stamp]);
  const text = JSON.stringify({ format: page.format, origin: page.origin, list: page.list, in: pick(true), out: pick(false) });
  if (url) URL.revokeObjectURL(url);
  url = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = "komga-names.json";
  link.click();
  changed(false, true, `${$("count").textContent}。komga-names.json を書き出しています。保存できたかは、この画面からは分かりません。ダウンロードのフォルダーで確かめてください。`);
  show();
});
$("load").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  try {
    const value = JSON.parse(await file.text());
    if (value.format !== page.format || value.list !== page.list) throw new Error();
    const into = new Set(value.in.map((entry) => JSON.stringify(entry.slice(0, 2))));
    for (const b of boxes) b.checked = into.has(JSON.stringify([b.dataset.section, b.dataset.name])) === isTitle(b);
    changed(true, false, "前の選択を読み込みました。");
  } catch {
    $("message").textContent = "この一覧から保存したファイルではありません。";
  }
  show();
});
$("erase").addEventListener("click", () => {
  if (!exported || !$("sure").checked) return;
  URL.revokeObjectURL(url);
  const rest = $("rest").content.cloneNode(true);
  boxes.length = texts.length = 0;
  twins.clear();
  document.body.replaceChildren(rest);
  scrollTo(0, 0);
});
addEventListener("beforeunload", (e) => {
  if (!kept) e.preventDefault();
});
show();
"""


def inline_hash(text):
    return "'sha256-" + b64encode(hashlib.sha256(text.encode()).digest()).decode() + "'"


class Row:
    """One line of the page: a name in a section, with the books it is on."""

    def __init__(self, section, name, books, visible, reasons=(), stamp="", marked=False):
        self.section, self.name, self.books, self.visible = section, name, books, visible
        self.reasons, self.stamp, self.marked = list(reasons), stamp, marked

    def html(self):
        why = f'<span class="why">{escape("、".join(self.reasons))}</span>' if self.reasons else ""
        count = f"{self.books}冊" + (f"（表示 {self.visible}）" if self.visible != self.books else "")
        state = "入れる" if self.section == "title" else "外す"
        return (f'<li><label><input type="checkbox" autocomplete="off" data-section="{self.section}" data-name="{escape(self.name)}"'
                f' data-stamp="{escape(self.stamp)}"{" checked" if self.marked else ""}>'
                f'<span class="name"><bdi>{escape(self.name)}</bdi>{why}</span>'
                f'<span class="state">{state}</span><span class="books">{count}</span></label></li>')


def names_page(origin, names, held=()):
    """One self-contained page with a Row for each name, and the ones nobody can choose here."""
    ordered = sorted(names, key=lambda row: (-row.books, row.name))
    genres = [r for r in ordered if r.section == "genre"]
    parts, links = [], []
    for key, title, note, css, rows in (
            ("check", "確かめたい名前", "", "", [r for r in genres if r.reasons]),
            ("others", "そのほかの名前", "", "grid", [r for r in genres if not r.reasons]),
            ("character", "キャラクターとして入る名前", "Komga で「キャラ:」などの印が付いていた名前です。", "grid",
             [r for r in ordered if r.section == "character"]),
            ("original", "原作として入る名前", "Komga で「原作:」などの印が付いていた名前です。", "grid",
             [r for r in ordered if r.section == "original"]),
            ("title", "保留のジャンル: 題名やシリーズ名と同じ名前",
             "このままなら入りません。ジャンルとして正しい名前だけ、印を付けると入ります。冊数は保留の本の数です。", "title",
             [r for r in ordered if r.section == "title"])):
        if not rows:
            continue
        if key not in ("check", "others"):
            links.append(f'<a href="#{key}">{title}（{len(rows)}種類）</a>')
        parts.append(f'<section id="{key}" class="{key}"><h2>{title}（{len(rows)}種類）</h2>' + (f'<p class="note">{note}</p>' if note else "")
                     + f'<ul class="{css}">{"".join(r.html() for r in rows)}</ul></section>')
    if held:
        lines = "".join(f'<li><bdi>{escape(name)}</bdi> <span class="note">{escape(why)}・{books}冊</span></li>'
                        for name, why, books in held)
        parts.append(f"<details><summary>そのほかの保留（{len(held)}件）。ここでは選べず、画面にも出ません</summary><ul>{lines}</ul></details>")
    jump = f'<p class="note">下の別の欄: {" / ".join(links)}</p>' if links else ""
    policy = (f"default-src 'none'; script-src {inline_hash(SCRIPT)}; style-src {inline_hash(STYLE)}; "
              "base-uri 'none'; form-action 'none'")
    return f"""<!doctype html>
<html lang="ja"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="{policy}">
<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer">
<title>Komga から入れる名前を確かめる</title><style>{STYLE}</style></head>
<body data-format="{CHOICE_FORMAT}" data-origin="{escape(origin)}" data-list="{list_id(origin, [[r.section, r.name, r.stamp] for r in names])}">
<h1>Komga から入れる名前を確かめる</h1>
<p>入れたくない名前にだけ「外す」印を付けて、最後に「選択を保存」を押してください。印のない名前は入れます。</p>
<p class="note">冊数は、その名前が付く本の数です。「表示」は、書庫の作品情報に値がなく、画面に出る本の数です。</p>
{jump}<header><div class="bar"><input type="search" id="find" placeholder="名前で探す" aria-label="名前で探す" autocomplete="off">
<label><input type="checkbox" id="only" autocomplete="off"> 印を付けた名前だけ</label>
<span id="count" role="status"></span><button type="button" id="save">選択を保存</button></div>
<p class="note" id="message" role="status"></p>
<div class="bar" id="after" hidden><label><input type="checkbox" id="sure" autocomplete="off"> ファイルが保存されたのを確かめた</label>
<button type="button" id="erase" disabled>画面の名前を消す</button></div></header>
{"".join(parts)}
<p id="none" hidden>当てはまる名前はありません。</p>
<p class="note"><label>前に保存した選択を読み込む <input type="file" id="load" accept=".json,application/json"></label></p>
<template id="rest"><h1>画面の名前を消しました</h1>
<p>この画面からは、ファイルを消せません。取り込みが終わったら、次も消してください。</p>
<ol><li>ダウンロードのフォルダーの komga-names.json（「komga-names (1).json」のような写しも）</li>
<li>この一覧の HTML ファイル（ほかの機械から写したなら、両方）</li>
<li>ブラウザーのダウンロードの履歴と、この一覧の閲覧の履歴</li><li>ごみ箱に入れたなら、ごみ箱の中</li></ol>
<p>このタブを閉じてください。一覧のファイルを消すまでは、開き直すと名前がまた出ます。</p></template>
<script>{SCRIPT}</script></body></html>
"""


def list_plan(plan, origin):
    rows, sections = [], plan.sections()
    for (section, key), works in sections.items():
        role = "genre" if section == "title" else section
        name, stamp = plan.spelling[role, key], plan.left_out.get((role, key), "")
        reasons = ["前に外した名前"] if stamp else []
        if section == "title":
            marked = key in plan.admitted and not stamp
            reasons += ["前に保留から入れた名前"] if marked else []
            if not marked and (now := sum((w, role, key) in plan.shown for w in works)):
                reasons.append(f"いま{now}冊に入っていて、印を付けないと外れる")
            reasons += ["ほかの本ではジャンルとして入る名前"] if ("genre", key) in sections else []
        else:
            marked = bool(stamp)
            reasons += suspicions(role, key, name, plan.library)
        rows.append(Row(section, name, len(works), sum((w, role) not in plan.filled for w in works), reasons, stamp, marked))
    held = Counter((plan.spelling[role, key], reason) for (_, role, key), (_, reason, _) in plan.rows.items()
                   if reason and (role, reason) != ("genre", "title_or_series"))
    return names_page(origin, rows, [(name, HELD_LABELS[reason], n) for (name, reason), n in
                                     sorted(held.items(), key=lambda item: (item[0][1], -item[1], item[0][0]))])


def list_imported(db):
    """The page of the names now imported, and how many there are."""
    library, works = Library(db), defaultdict(list)
    filled = set(db.execute("SELECT work_id,role FROM work_facets"))
    for role, name, work in imported_names(db):
        works[role, fold(name)].append((name, work))
    return names_page(IMPORTED, [
        Row(role, rows[0][0], len(rows), sum((work, role) not in filled for _, work in rows),
            suspicions(role, key, rows[0][0], library)) for (role, key), rows in works.items()]), len(works)


def imported_names(db):
    return db.execute("""SELECT role,name,work_id FROM imported_fields
        WHERE source=? AND held='' AND role IN ('genre','character','original') ORDER BY rowid""", (SOURCE,)).fetchall()


# --- writing ---

def new_run(db):
    base = run = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    n = 1
    while db.execute("SELECT 1 FROM imported_fields WHERE run=?", (run,)).fetchone():
        n += 1
        run = f"{base}-{n}"
    return run


def take_out(db, names):
    """Remember (role, folded name) pairs as left out and delete what was imported under them."""
    now = datetime.now(timezone.utc).isoformat(timespec="microseconds")
    db.executemany("INSERT OR IGNORE INTO import_exclusions(source,role,name,added) VALUES(?,?,?,?)",
                   [(SOURCE, role, name, now) for role, name in sorted(names)])
    gone = [(rowid,) for rowid, role, name in db.execute(
        "SELECT rowid,role,name FROM imported_fields WHERE source=?", (SOURCE,)).fetchall() if (role, fold(name)) in names]
    db.executemany("DELETE FROM imported_fields WHERE rowid=?", gone)
    return len(gone)


def save_fields(db, plan, rows, out, back, whole, apply):
    """Bring imported_fields to the planned rows. Values gone from Komga stay and are counted."""
    current = {(work, role, fold(name)): (rowid, name, field, held, admitted) for rowid, work, role, name, field, held, admitted in db.execute(
        "SELECT rowid,work_id,role,name,field,held,admitted FROM imported_fields WHERE source=?", (SOURCE,))}
    removed = {k for k in current if k[1:] in out}
    add, change = [], []
    for key, (field, held, position) in rows.items():
        work, role, folded = key
        name = plan.spelling[role, folded]
        admitted = int(not held and plan.same_as_title(key))
        if key not in current:
            add.append((SOURCE, work, role, name, field, held, admitted, position))
        elif current[key][1:] != (name, field, held, admitted):
            change.append((name, field, held, admitted, current[key][0]))
    result = {"added": len(add), "changed": len(change), "unchanged": len(rows) - len(add) - len(change),
              "taken_out": len(removed)}
    if whole:
        result["no_longer_in_komga"] = len(current.keys() - rows.keys() - removed)
    if apply:
        db.executemany("DELETE FROM import_exclusions WHERE source=? AND role=? AND name=?", [(SOURCE, *k) for k in back])
        take_out(db, out)
        run = new_run(db)
        db.executemany("UPDATE imported_fields SET name=?,field=?,held=?,admitted=? WHERE rowid=?", change)
        db.executemany("INSERT INTO imported_fields(source,work_id,role,name,field,held,admitted,position,run) VALUES(?,?,?,?,?,?,?,?,?)",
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


def transfer(path, maps, read, names_to=None, choice=None, limit=None, apply=False, reading=False, timeout=5):
    """Count, list the names or import. read is what load_read returns."""
    origin, body = read
    maps = [(root, prefix.replace("\\", "/")) for root, prefix in maps]
    if reading and (not body["reading"] or len(maps) != 1 or limit is not None):
        raise Stop("Reading data needs a read made with --with-reading, a single --map and no --limit.")

    def work(db):
        plan = Plan(db, maps, body)
        if not plan.matched and (apply or names_to):
            raise Stop("No book matches. Check --map. Nothing written.")
        out, back, admitted = plan.settle(Choice(choice, origin) if choice else None)
        rows = plan.choose(out, admitted, limit)
        if apply and back:
            print(f"names coming back that were left out before: {len(back)}", file=sys.stderr, flush=True)
        if apply and (away := going_away(plan, rows, out)):
            print(f"values imported before that go away: {len(away)}", file=sys.stderr, flush=True)
        result = report(db, plan, rows, out, back, admitted, save_fields(db, plan, rows, out, back, limit is None, apply))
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
            chosen = Choice(choice, IMPORTED)
            if fresh := len({(role, fold(name)) for role, name, _ in imported_names(db)} - chosen.listed):
                raise Stop(f"{fresh} imported names are not in the list that was looked at. Nothing written. Make a new list.")
            removed = take_out(db, chosen.out)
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
    parser.add_argument("--with-reading", action="store_true", help="also progress, collections and reading lists")
    parser.add_argument("--undo", metavar="RUN|all|names", help="take back an import, or the names marked in --choice")
    parser.add_argument("--runs", action="store_true", help="list the imports that can be taken back")
    args = parser.parse_args()
    imports = args.read or args.map or args.apply or args.limit
    if args.read_to:
        valid = not (args.db or imports or args.names_to or args.choice or args.undo or args.runs)
    elif args.undo or args.runs:
        valid = args.db and not (imports or args.names_to or args.with_reading or args.undo and args.runs)
        valid = valid and (args.undo == "names") == bool(args.choice)
    elif args.read:
        valid = args.db and args.map and not (args.apply and (args.names_to or not args.choice))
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
        page, count = in_database(args.db, False, list_imported)
        write_private(args.names_to, page)
        return "names", {"names": count}
    return "apply" if args.apply else "dry-run", transfer(
        args.db, args.map, load_read(args.read), args.names_to, args.choice, args.limit, args.apply, args.with_reading)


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
