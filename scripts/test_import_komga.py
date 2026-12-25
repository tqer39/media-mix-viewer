import contextlib
import io
import json
import os
import re
import sqlite3
import stat
import tempfile
import threading
import unittest
from html.parser import HTMLParser
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import import_komga as importer

SERVER = Path(__file__).resolve().parents[1] / "server/internal/library"
# The columns the script reads. The Go test runs it on a database the server made.
TABLES = '''
CREATE TABLE visible_books(id TEXT PRIMARY KEY,series_id TEXT,root TEXT,rel_path TEXT,title TEXT,page_count INTEGER);
CREATE TABLE visible_series(id TEXT PRIMARY KEY,title TEXT);
CREATE TABLE progress(book_id TEXT PRIMARY KEY,page INTEGER,completed INTEGER,updated_at TEXT);
CREATE TABLE segments(id TEXT PRIMARY KEY,book_id TEXT);
CREATE TABLE work_meta(work_id TEXT PRIMARY KEY,kind TEXT,comicinfo TEXT,auto_title TEXT DEFAULT '',manual_title TEXT);
CREATE TABLE effective_people(work_id TEXT,role TEXT,name TEXT,source TEXT);
CREATE TABLE work_facets(work_id TEXT,role TEXT,name TEXT,position INTEGER);
CREATE TABLE book_publishers(name TEXT,work_id TEXT);
CREATE TABLE tag_field_fallback(work_id TEXT,role TEXT,name TEXT);
CREATE TABLE tag_aliases(group_id TEXT,alias TEXT);
CREATE TABLE tag_field_review(group_id TEXT,book_id TEXT,segment_id TEXT DEFAULT '',role TEXT,reason TEXT);
'''


def go_constant(file, name):
    return (SERVER / file).read_text(encoding="utf8").split(f"const {name} = `")[1].split("`")[0]


def komga(books, series, **more):
    return {"readAt": "2026-01-01T00:00:00+00:00", "reading": bool(more), "series": series, "books": [
        {"deleted": False, "tags": [], "number": 0} | b for b in books]} | more


class Page(HTMLParser):
    """The names, marks and other text of a page of names."""

    def __init__(self, text):
        super().__init__()
        self.names, self.marked, self.entries, self.tags, self.text = [], [], [], [], ""
        self.feed(text)

    def handle_starttag(self, tag, attrs):
        self.tags.append(tag)
        attrs = dict(attrs)
        if tag == "body":
            self.body = attrs
        if "data-name" in attrs:
            self.names.append(attrs["data-name"])
            self.entries.append([attrs["data-section"], attrs["data-name"], attrs["data-stamp"]])
            if "checked" in attrs:
                self.marked.append(attrs["data-name"])

    def saved(self, *marked):
        """The file the page saves once exactly these [section, name] are marked."""
        out = [e for e in self.entries if (e[:2] in list(marked)) == (e[0] != "title")]
        return dict(format=self.body["data-format"], origin=self.body["data-origin"], list=self.body["data-list"],
                    out=out, **{"in": [e for e in self.entries if e not in out]})

    def handle_data(self, data):
        self.text += data


class DatabaseTest(unittest.TestCase):
    maps = [("library", "/demo")]

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = Path(folder.name)
        self.path = self.folder / "sample.db"
        self.db = sqlite3.connect(self.path)
        self.addCleanup(self.db.close)
        self.db.executescript(TABLES + go_constant("groups.go", "groupSchema") + go_constant("imported.go", "importedSchema"))
        self.db.executescript('''
            INSERT INTO visible_series VALUES ('S','Shelf/架空シリーズ'),('T','Other');
            INSERT INTO visible_books VALUES ('a','S','library','One A.cbz','本A',5),('b','S','library','B.cbz','本B',5),
                                             ('c','T','extra','B.cbz','本C',5);
        ''')
        self.count = 0

    def one_book(self, genres=(), tags=(), book_tags=()):
        """The planned row of each name when book a has these."""
        body = komga([dict(id="1", url="/demo/One A.cbz", seriesId="s", tags=list(book_tags))],
                     {"s": {"genres": list(genres), "tags": list(tags)}})
        plan = importer.Plan(self.db, [("library", "/demo")], body)
        return {(role, plan.spelling[role, key]): (field, held) for (_, role, key), (field, held, _) in plan.rows.items()}

    def two_books(self, genres=("alpha", "beta"), **more):
        return komga([dict(id="0", url="file:///demo/One%20A.cbz", seriesId="s"), dict(id="1", url="/demo/B.cbz", seriesId="s"),
                      dict(id="2", url="/other/B.cbz", seriesId="s")], {"s": {"genres": list(genres), "tags": []}}, **more)

    def run_import(self, body, choice=None, **options):
        read = (importer.digest(body), body)
        return importer.transfer(self.path, self.maps, read, choice=choice, timeout=0.02, **options)

    def apply_saying(self, body, choice):
        """Import and return what was said before writing."""
        said = io.StringIO()
        with contextlib.redirect_stderr(said):
            self.run_import(body, choice, apply=True)
        return said.getvalue()

    def file(self, value):
        self.count += 1
        path = self.folder / f"file{self.count}.json"
        path.write_text(value if isinstance(value, str) else json.dumps(value), encoding="utf8")
        return path

    def choice(self, body, keep, out=(), origin=None):
        """A file that keeps and leaves out these names; plain ones are genres never left out before."""
        origin = origin or importer.digest(body)
        keep, out = ([["genre", e, ""] if isinstance(e, str) else e for e in names] for names in (keep, out))
        return self.file(dict(format=importer.CHOICE_FORMAT, origin=origin, out=out, list=importer.list_id(origin, keep + out),
                              **{"in": keep}))

    def page(self, body=None):
        """The page of a read, or of the imported names."""
        if not body:
            return Page(importer.in_database(self.path, False, importer.list_imported)[0])
        self.count += 1
        path = self.folder / f"names{self.count}.html"
        self.run_import(body, names_to=path)
        return Page(path.read_text(encoding="utf8"))

    def fields(self):
        return self.db.execute("SELECT work_id,role,name FROM imported_fields WHERE held='' ORDER BY 1,2,3").fetchall()


class PlanTest(DatabaseTest):
    def test_roles(self):
        self.assertEqual(self.one_book(genres=["alpha", "both", "female:x"], tags=["BOTH", "loose", "time:12:00"], book_tags=["own"]), {
            ("genre", "alpha"): ("genre", ""), ("genre", "both"): ("both", ""), ("genre", "female:x"): ("genre", ""),
            ("unknown", "loose"): ("tag", "tag_only"), ("unknown", "own"): ("tag", "tag_only"),
            ("unknown", "time:12:00"): ("tag", "tag_only")})

    def test_every_prefix(self):
        shown = {"character": "character chara キャラ キャラクター", "original": "original parody 原作"}
        waiting = {"author": "author artist 作者", "circle": "circle group サークル", "publisher": "publisher 出版社",
                   "label": "label レーベル", "series": "series シリーズ"}
        for roles, held in ((shown, ""), (waiting, "prefix")):
            for role, words in roles.items():
                for word in words.split():
                    for column in ("genres", "tags", "book_tags"):
                        with self.subTest(word=word, column=column):
                            rows = self.one_book(**{column: [f"{word.upper()}： 名前"]})
                            self.assertEqual(rows, {(role, "名前"): ("genre" if column == "genres" else "tag", held)})
        # A prefix without a name is an ordinary name.
        self.assertEqual(self.one_book(genres=["character:"]), {("genre", "character:"): ("genre", "")})

    def test_conflicts_wait(self):
        self.db.executescript('''
            INSERT INTO effective_people VALUES ('a','author','Writer','comicinfo'),('S','circle','Club','manual'),
                                                ('S','author','Automatic','folder'),('b','author','Elsewhere','comicinfo');
            INSERT INTO work_facets VALUES ('a','character','Iris',0),('a','label','Print',0),('a','genre','Alpha',0);
            INSERT INTO book_publishers VALUES ('Press','a');
            INSERT INTO tag_field_fallback VALUES ('a','original','Source');
            INSERT INTO library_groups VALUES ('g','tag','Leo','character'),('n','tag','Plain','content');
            INSERT INTO tag_aliases VALUES ('g','Lion');
            INSERT INTO group_members(group_id,book_id) VALUES ('g','a'),('n','a');
            INSERT INTO work_meta VALUES ('a','book','{"series":"Saga"}','題名','手動の題名'),('S','series',NULL,'','棚');
        ''')
        for name in ("writer", "ＣＬＵＢ", "iris", "print", "press", "source", "leo", "lion"):
            self.assertEqual([*self.one_book(genres=[name]).values()], [("genre", "multiple_roles")], name)
        for name in ("saga", "「題名」", "手動の題名", "架空シリーズ", "棚", "本A"):
            self.assertEqual([*self.one_book(genres=[name]).values()], [("genre", "title_or_series")], name)
            self.assertEqual([*self.one_book(tags=["原作:" + name]).values()], [("tag", "title_or_series")], name)
        for name in ("elsewhere", "automatic", "alpha", "plain", "本B", "shelf"):
            self.assertEqual([*self.one_book(genres=[name]).values()], [("genre", "")], name)
        self.assertEqual(self.one_book(genres=["zoe"], tags=["chara:Zoe"]), {
            ("character", "Zoe"): ("tag", ""), ("genre", "zoe"): ("genre", "multiple_roles")})

    def test_spelling_and_length(self):
        self.db.executescript("INSERT INTO work_facets VALUES ('b','genre','Alpha',0),('c','genre','Alpha',0),('c','genre','ALPHA',1)")
        self.assertEqual(self.one_book(genres=["ＡＬＰＨＡ", "alpha ", "x\u202ey\n z", " ", "\ud800"]),
                         {("genre", "Alpha"): ("genre", ""), ("genre", "xy z"): ("genre", "")})
        body = self.two_books(genres=["n" * 200, "n" * 201])
        result = self.run_import(body)
        self.assertEqual((result["visible"]["genre"]["books"], result["too_long"], result["all_names"]["kinds"]), (1, 2, 1))

    def test_paths(self):
        body = komga([dict(id="1", url="/demo/B.cbz", seriesId="s"), dict(id="2", url="/demo/B.cbz", seriesId="s"),
                      dict(id="3", url="/demo/One A.cbz", seriesId="gone", deleted=True), dict(id="4", url="/more/B.cbz", seriesId="gone"),
                      dict(id="5", url="/demo/../demo/One A.cbz", seriesId="s")], {})
        maps = [("library", "/demo"), ("extra", "/more")]
        plan = importer.Plan(self.db, maps, body)
        self.assertEqual(plan.totals, dict(komga_books=5, deleted=1, viewer_books=3, matched=1, shared_path=1, series_missing=1))
        self.assertEqual(importer.relative("file:///C:/demo/x.cbz", "C:/demo"), "x.cbz")


class ImportTest(DatabaseTest):
    def test_apply_twice_and_undo(self):
        self.db.executescript('''
            INSERT INTO library_groups VALUES ('t','tag','alpha','content');
            INSERT INTO group_members(group_id,book_id) VALUES ('t','a');
        ''')
        empty = list(self.db.iterdump())
        body = self.two_books()
        choice = self.choice(body, ["alpha", "beta"])
        self.assertEqual(self.run_import(body)["added"], 4)
        self.assertEqual(list(self.db.iterdump()), empty)
        first = self.run_import(body, choice, apply=True, limit=1)
        self.assertEqual((first["added"], self.fields()), (2, [("a", "genre", "alpha"), ("a", "genre", "beta")]))
        self.assertEqual(self.run_import(body, choice, apply=True, limit=1)["added"], 0)
        second = self.run_import(body, choice, apply=True)
        self.assertEqual((second["added"], second["unchanged"]), (2, 2))
        full = list(self.db.iterdump())
        self.assertEqual(self.run_import(body, choice, apply=True)["run"], None)
        self.assertEqual(list(self.db.iterdump()), full)
        self.assertNotEqual(first["run"], second["run"])
        self.assertEqual(importer.undo(self.path, first["run"]), dict(removed=2, left=2, names_left_out=0))
        with self.assertRaises(importer.Stop):
            importer.undo(self.path, first["run"])
        self.assertEqual([r["run"] for r in importer.in_database(self.path, False, importer.runs)], [second["run"]])
        importer.undo(self.path, "all")
        self.assertEqual(list(self.db.iterdump()), empty)

    def test_later_archive_values(self):
        body = self.two_books(genres=["alpha"])
        choice = self.choice(body, ["alpha"])
        self.run_import(body, choice, apply=True)
        self.db.executescript("INSERT INTO work_facets VALUES ('c','genre','Alpha',0); INSERT INTO effective_people VALUES ('b','author','ALPHA','comicinfo')")
        result = self.run_import(body, choice, apply=True)
        self.assertEqual((result["added"], result["changed"]), (0, 2))
        self.assertEqual(self.db.execute("SELECT work_id,name,held FROM imported_fields ORDER BY 1").fetchall(),
                         [("a", "Alpha", ""), ("b", "Alpha", "multiple_roles")])
        self.assertEqual(self.run_import(komga([], {}))["no_longer_in_komga"], 2)
        for options in (dict(apply=True), dict(names_to=self.folder / "x.html")):
            with self.assertRaisesRegex(importer.Stop, "No book matches"):
                self.run_import(komga([], {}), self.choice(komga([], {}), []), **options)

    def test_names_left_out(self):
        body = self.two_books()
        keep_all, no_beta = self.choice(body, ["alpha", "beta"]), self.choice(body, ["alpha"], ["beta"])
        alpha = [("a", "genre", "alpha"), ("b", "genre", "alpha")]
        self.assertEqual(self.run_import(body, no_beta)["left_out"], dict(kinds=1, books=2, links=2))
        self.run_import(body, no_beta, apply=True)
        self.run_import(body, no_beta, apply=True)
        self.assertEqual(self.fields(), alpha)
        # Neither an older file nor taking everything back brings it in, and neither is silent about it.
        importer.undo(self.path, "all")
        before = list(self.db.iterdump())
        for apply in (False, True):
            with self.assertRaisesRegex(importer.Stop, "^1 names were left out after the list was made"):
                self.run_import(body, keep_all, apply=apply)
        self.assertEqual(list(self.db.iterdump()), before)
        self.assertEqual(self.run_import(body)["left_out"]["kinds"], 1)

        # The next list shows it marked. Leaving the mark keeps it out, taking it away brings it back.
        page = self.page(body)
        self.assertEqual(page.marked, ["beta"])
        self.assertIn("前に外した名前", page.text)
        still, again = self.file(page.saved(["genre", "beta"])), self.file(page.saved())
        self.assertEqual(self.run_import(body, still)["coming_back"]["kinds"], 0)
        self.run_import(body, still, apply=True)
        self.assertEqual(self.fields(), alpha)
        self.assertEqual(self.run_import(body, again)["coming_back"], dict(kinds=1, books=2, links=2))
        self.assertEqual(self.fields(), alpha)
        self.assertEqual(self.apply_saying(body, again), "names coming back that were left out before: 1\n")
        self.assertEqual(len(self.fields()), 4)
        self.assertEqual(self.run_import(body, again, apply=True)["added"], 0)
        # Left out once more, the file that brought it back before is an older one.
        self.run_import(body, no_beta, apply=True)
        with self.assertRaisesRegex(importer.Stop, "^1 names were left out after"):
            self.run_import(body, again, apply=True)

    def test_names_with_a_prefix(self):
        body = self.two_books(genres=["alpha", "iris"])
        body["series"]["s"]["tags"] = ["character:iris", "キャラ:leo", "原作:source", "作者:someone"]
        page = self.page(body)
        self.assertEqual(sorted(page.entries), [["character", "iris", ""], ["character", "leo", ""], ["genre", "alpha", ""], ["original", "source", ""]])
        for heading in ("キャラクターとして入る名前（2種類）", "原作として入る名前（1種類）"):
            self.assertIn(heading, page.text)
        self.run_import(body, self.file(page.saved(["character", "iris"])), apply=True)
        rest = [("genre", "alpha"), ("character", "leo"), ("original", "source")]
        self.assertEqual({f[1:] for f in self.fields()}, set(rest))
        imported = self.page()
        self.assertEqual({tuple(e[:2]) for e in imported.entries}, set(rest))
        importer.undo(self.path, "names", self.file(imported.saved(["original", "source"])))
        self.assertEqual({f[1:] for f in self.fields()}, set(rest[:2]))
        self.assertEqual(self.page(body).marked, ["iris", "source"])
        # The same name in another field is another choice.
        self.run_import(body, self.file(self.page(body).saved(["genre", "alpha"], ["character", "iris"])), apply=True)
        self.assertEqual({f[1:] for f in self.fields()}, set(rest[1:]))
        body["series"]["s"]["tags"].append("character:new")
        page.body["data-origin"] = importer.digest(body)
        with self.assertRaisesRegex(importer.Stop, "^1 names are not in the list"):
            self.run_import(body, self.choice(body, [["genre", "alpha", ""], ["character", "iris", ""], ["character", "leo", ""],
                                                     ["original", "source", ""]]))

    def test_genres_named_like_the_title(self):
        # The series of a and b has this name; c is elsewhere.
        self.maps = [("library", "/demo"), ("extra", "/more")]
        body = self.two_books(genres=["架空シリーズ", "alpha"])
        body["books"][2]["url"] = "/more/B.cbz"
        page = self.page(body)
        self.assertEqual((sorted(page.entries), page.marked),
                         ([["genre", "alpha", ""], ["genre", "架空シリーズ", ""], ["title", "架空シリーズ", ""]], []))
        for text in ("保留のジャンル: 題名やシリーズ名と同じ名前（1種類）", "ほかの本ではジャンルとして入る名前", "2冊"):
            self.assertIn(text, page.text)
        wait = self.file(page.saved())
        for result in (self.run_import(body), self.run_import(body, wait), self.run_import(body, wait, apply=True, limit=1)):
            self.assertEqual((result["waiting_same_as_title"], result["admitted_same_as_title"]["kinds"]), (dict(kinds=1, books=2, links=2), 0))
        self.run_import(body, wait, apply=True)
        named = lambda: [f[0] for f in self.fields() if f[2] == "架空シリーズ"]
        self.assertEqual(named(), ["c"])
        let_in = self.file(page.saved(["title", "架空シリーズ"]))
        result = self.run_import(body, let_in)
        self.assertEqual((result["waiting_same_as_title"]["kinds"], result["admitted_same_as_title"]["books"], result["changed"]), (0, 2, 2))
        self.run_import(body, let_in, apply=True)
        self.assertEqual(named(), ["a", "b", "c"])
        # The next list remembers it, and a count without a file does not undo it.
        self.assertEqual(self.page(body).marked, ["架空シリーズ"])
        self.assertEqual(self.run_import(body)["changed"], 0)
        # Taking the mark away is said before it is written, and is remembered too.
        self.assertEqual(self.run_import(body, wait)["going_away"], dict(kinds=1, books=2, links=2))
        self.assertEqual(self.apply_saying(body, wait), "values imported before that go away: 2\n")
        self.assertEqual((named(), self.page(body).marked), (["c"], []))
        self.run_import(body, let_in, apply=True)
        # Left out by name, it is out everywhere, until its waiting line is marked again.
        importer.undo(self.path, "names", self.file(self.page().saved(["genre", "架空シリーズ"])))
        self.assertEqual(named(), [])
        with self.assertRaisesRegex(importer.Stop, "^1 names were left out after"):
            self.run_import(body, let_in, apply=True)
        page = self.page(body)
        self.assertEqual([e[0] for e in page.entries if e[2]], ["genre", "title"])
        with self.assertRaisesRegex(importer.Stop, "both left out and imported"):
            self.run_import(body, self.file(page.saved(["genre", "架空シリーズ"], ["title", "架空シリーズ"])))
        self.run_import(body, self.file(page.saved(["title", "架空シリーズ"])), apply=True)
        self.assertEqual(named(), ["a", "b", "c"])
        self.assertEqual(self.run_import(self.two_books(genres=["x"]))["waiting_same_as_title"], dict(kinds=0, books=0, links=0))

    def test_title_changed_after_the_import(self):
        # b waits from the start; a got the genre as an ordinary one.
        self.db.executescript("INSERT INTO visible_series VALUES ('U','beta'); UPDATE visible_books SET series_id='U' WHERE id='b'")
        body = self.two_books()
        first = self.file(self.page(body).saved())
        self.assertEqual(self.apply_saying(body, first), "")
        shown = [("a", "genre", "alpha"), ("a", "genre", "beta"), ("b", "genre", "alpha")]
        self.assertEqual(self.fields(), shown)
        self.db.executescript("UPDATE visible_books SET title='Beta' WHERE id='a'")
        page = self.page(body)
        self.assertEqual(page.marked, [])
        self.assertIn("いま1冊に入っていて、印を付けないと外れる", page.text)
        self.assertNotIn("前に保留から入れた名前", page.text)
        untouched, let_in = self.file(page.saved()), self.file(page.saved(["title", "beta"]))
        one = dict(kinds=1, books=1, links=1)
        for choice in (None, untouched):
            self.assertEqual(self.run_import(body, choice)["going_away"], one)
        self.assertEqual(self.run_import(body, let_in)["going_away"]["links"], 0)
        self.assertEqual(self.fields(), shown)
        self.assertEqual(self.apply_saying(body, untouched), "values imported before that go away: 1\n")
        self.assertEqual(self.fields(), [("a", "genre", "alpha"), ("b", "genre", "alpha")])
        self.assertEqual(self.apply_saying(body, let_in), "")
        self.assertEqual(len(self.fields()), 4)
        page = self.page(body)
        self.assertEqual(page.marked, ["beta"])
        self.assertIn("前に保留から入れた名前", page.text)
        # Names left out count as well, and are said before writing.
        self.assertEqual(self.run_import(body, self.file(page.saved(["genre", "alpha"], ["title", "beta"])))["going_away"]["links"], 2)

    def test_take_out_one_imported_name(self):
        self.db.executescript('''
            INSERT INTO work_facets VALUES ('c','genre','Beta',0);
            INSERT INTO library_groups VALUES ('t','tag','beta','content');
            INSERT INTO group_members(group_id,book_id) VALUES ('t','a');
        ''')
        body = self.two_books()
        self.run_import(body, self.choice(body, ["alpha", "beta"]), apply=True)
        page = self.page()
        self.assertEqual((sorted(page.names), page.marked), (["Beta", "alpha"], []))
        choice = self.file(page.saved(["genre", "Beta"]))
        self.assertEqual(importer.undo(self.path, "names", choice), dict(removed=2, left=2, names_left_out=1))
        self.assertEqual(self.db.execute("SELECT name FROM work_facets").fetchall(), [("Beta",)])
        self.assertEqual(self.db.execute("SELECT count(*) FROM group_members").fetchone(), (1,))
        with self.assertRaisesRegex(importer.Stop, "^1 imported names"):
            importer.undo(self.path, "names", self.choice(body, ["Beta"], [], importer.IMPORTED))
        with self.assertRaisesRegex(importer.Stop, "another"):
            importer.undo(self.path, "names", self.choice(body, ["alpha", "beta"]))

    def test_refused_choices(self):
        body = self.two_books()
        good = json.loads(self.choice(body, ["alpha"], ["beta"]).read_text())
        entry = good["in"][0]
        bad = ["", "[]", "{}", "\x00", json.dumps(good)[:-9], good | {"in": []}, good | {"in": [["genre", "alphb", ""]]}, good | {"in": "alpha"},
               good | {"in": ["alpha"]}, good | {"in": [entry[:2]]}, good | {"in": [["genre", "alpha", "2026"]]}, good | {"in": [["title", "alpha", ""]]},
               good | {"in": [["author", "alpha", ""]]}, good | {"in": [["genre", "alpha", None]]}, good | {"in": [entry, entry]},
               good | {"out": good["out"] + [entry]}, good | {"out": [1]}, good | {"format": "x"}, good | {"list": None}, good | {"origin": "0"}]
        before = list(self.db.iterdump())
        for value in bad:
            with self.subTest(value=value), self.assertRaises(importer.Stop):
                self.run_import(body, self.file(value), apply=True)
        # A consistent file of the earlier format, and one that wants a name both ways.
        old = dict(format="mmv-komga-names-1", origin=good["origin"], keep=["alpha"], out=["beta"],
                   list=importer.digest([good["origin"], ["alpha", "beta"]]))
        with self.assertRaisesRegex(importer.Stop, "earlier version"):
            self.run_import(body, self.file(old), apply=True)
        with self.assertRaisesRegex(importer.Stop, "earlier version"):
            importer.undo(self.path, "names", self.file(old | {"origin": importer.IMPORTED}))
        with self.assertRaisesRegex(importer.Stop, "both left out and imported"):
            self.run_import(body, self.choice(body, ["alpha", "beta"], ["alpha"]), apply=True)
        other = self.two_books()
        other["readAt"] = "2026-01-02T00:00:00+00:00"
        with self.assertRaisesRegex(importer.Stop, "another read"):
            self.run_import(other, self.choice(body, ["alpha", "beta"]), apply=True)
        with self.assertRaisesRegex(importer.Stop, "^1 names are not in the list"):
            self.run_import(body, self.choice(body, ["alpha"]), apply=True)
        self.assertEqual(list(self.db.iterdump()), before)
        # Names that are gone since the list was made do no harm.
        self.run_import(body, self.choice(body, ["alpha", "beta", "gone"]), apply=True)

    def test_all_or_nothing(self):
        body = self.two_books()
        choice = self.choice(body, ["alpha"], ["beta"])
        self.db.execute("CREATE TRIGGER reject BEFORE INSERT ON imported_fields WHEN NEW.work_id='b' BEGIN SELECT RAISE(ABORT,'fixture'); END")
        before = list(self.db.iterdump())
        with self.assertRaises(sqlite3.IntegrityError):
            self.run_import(body, choice, apply=True)
        self.db.execute("BEGIN IMMEDIATE")
        with self.assertRaisesRegex(sqlite3.OperationalError, "locked"):
            self.run_import(body, choice, apply=True)
        self.db.rollback()
        self.assertEqual(list(self.db.iterdump()), before)
        self.db.executescript("DROP TABLE imported_fields")
        with self.assertRaisesRegex(importer.Stop, "Start a viewer version"):
            self.run_import(body)

    def test_reading(self):
        self.db.execute("INSERT INTO progress VALUES ('b',3,0,'2026-04-01T00:00:00Z')")
        self.db.commit()
        body = self.two_books(collections=[dict(id="g", name="Set", seriesIds=["s"])], readlists=[dict(id="l", name="Set", bookIds=["1", "0"])])
        for number, book in enumerate(body["books"]):
            book |= dict(number=number, progress=dict(page=2, completed=False, lastModified="2026-03-01T01:00:00+01:00"))
        choice = self.choice(body, ["alpha", "beta"])
        self.run_import(body, choice, apply=True)
        self.assertEqual(self.db.execute("SELECT count(*) FROM library_groups").fetchone(), (0,))
        result = self.run_import(body, choice, apply=True, reading=True)
        self.assertEqual(result["reading"], dict(komga=1, viewer=1, collections=1, readlists=1))
        before = list(self.db.iterdump())
        self.run_import(body, choice, apply=True, reading=True)
        self.assertEqual(before, list(self.db.iterdump()))
        self.assertEqual(self.db.execute("SELECT book_id,page FROM progress ORDER BY 1").fetchall(), [("a", 1), ("b", 3)])
        rows = self.db.execute("SELECT book_id FROM group_members WHERE position>0 ORDER BY group_id,position")
        self.assertIn("".join(row[0] for row in rows), ["baab", "abba"])
        for options in (dict(limit=1), {}):
            with self.assertRaises(importer.Stop):
                self.run_import(body if options else self.two_books(), choice, apply=True, reading=True, **options)


class NamesPageTest(DatabaseTest):
    nasty = ['<script>alert(1)</script>', '"><img src=x onerror=alert(1)>', "a&amp;b' --> </style>", "{{x}} %s {0}", "\u202eabc"]

    def test_page(self):
        self.db.executescript('''
            INSERT INTO effective_people VALUES ('c','author','Beta','comicinfo');
            INSERT INTO work_facets VALUES ('b','genre','Other',0);
            INSERT INTO import_exclusions VALUES ('komga','genre','gone','2026-01-01');
        ''')
        body = self.two_books(genres=["beta", "gone", "plain", "12345-6", "日本語", "x:y", "本A", *self.nasty, "series:z", "キャラ:" + self.nasty[1]])
        path = self.folder / "names.html"
        self.run_import(body, names_to=path)
        text = path.read_text(encoding="utf8")
        page = Page(text)
        self.assertEqual(page.marked, ["gone"])
        self.assertEqual(set(page.names), {"beta", "gone", "plain", "12345-6", "日本語", "x:y", "本A", "abc", *self.nasty[:4]})
        self.assertEqual((page.tags.count("script"), page.tags.count("style"), page.tags.count("img")), (1, 1, 0))
        for reason in ("作者と同じ名前", "前に外した名前", "番号のよう", "言語のよう", "「:」がある", "題名やシリーズ名と同じ名前（1種類）", "そのほかの保留（2件）"):
            self.assertIn(reason, page.text)
        self.assertLess(page.text.index("beta"), page.text.index("そのほかの名前"))
        self.assertGreater(page.text.index("plain"), page.text.index("そのほかの名前"))
        self.assertIn("2冊（表示 1）", page.text)
        # The names can only be erased once somebody has seen the file.
        self.assertRegex(text, r'id="after" hidden>.*id="sure" autocomplete="off">(.|\n)*id="erase" disabled>')
        # Nothing on the page can reach the network.
        self.assertIn("default-src 'none'", text)
        self.assertNotRegex(text, r"https?://|url\(|@import|fetch\(|XMLHttpRequest")
        # What the page copies into its file is accepted.
        self.run_import(body, self.file(page.saved(["genre", "gone"])), apply=True)
        if os.name == "posix":
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        with self.assertRaisesRegex(importer.Stop, "already exists"):
            self.run_import(body, names_to=path)

    def test_order(self):
        rows = [importer.Row("genre", "few", 1, 1), importer.Row("genre", "many", 9, 9), importer.Row("genre", "odd", 2, 2, ["長い"]),
                importer.Row("title", "held", 99, 99), importer.Row("original", "o", 5, 5), importer.Row("character", "c", 5, 5)]
        page = Page(importer.names_page("o", rows))
        self.assertEqual(page.names, ["odd", "many", "few", "c", "o", "held"])
        self.assertNotIn("別の欄", Page(importer.names_page("o", rows[:3])).text)


class Komga(BaseHTTPRequestHandler):
    """A stand-in that keeps every request and serves two rows a page."""

    def do_GET(self):
        server = self.server
        url = urlsplit(self.path)
        query = {k: v[0] for k, v in parse_qs(url.query).items()}
        server.seen.append((self.command, url.path, query["sort"], self.headers["X-API-Key"]))
        rows, at = server.lists[url.path.rpartition("/")[2]], int(query["page"]) * 2
        body = json.dumps(server.change(len(server.seen), dict(
            content=rows[at:at + 2], totalElements=len(rows), last=at + 2 >= len(rows)))).encode()
        self.send_response(server.status)
        self.send_header("Location", "http://127.0.0.1:1/")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class ReadTest(unittest.TestCase):
    key = "not-a-real-key"

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.out = Path(folder.name) / "read.json"
        self.server = HTTPServer(("127.0.0.1", 0), Komga)
        self.addCleanup(self.server.server_close)
        self.server.seen, self.server.status, self.server.change = [], 200, lambda n, page: page
        progress = dict(page=1, completed=True, lastModified="2026-01-01T00:00:00Z", deviceName="Secret device")
        self.server.lists = {
            "books": [dict(id=str(i), url=f"/demo/{i}.cbz", seriesId="s", name="Secret title", readProgress=progress,
                           metadata=dict(tags=["t"], numberSort=i, title="Secret title")) for i in range(5)],
            "series": [dict(id="s", metadata=dict(tags=["t"], genres=["g"], title="Secret title"))],
            "collections": [dict(id="c", name="Set", seriesIds=["s"])], "readlists": []}
        thread = threading.Thread(target=self.server.serve_forever, args=(0.01,))
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(self.server.shutdown)

    def main(self, *args, key=None):
        """Run the command with the URL and the key on standard input."""
        given = io.StringIO(f"http://127.0.0.1:{self.server.server_port}/\n{key or self.key}\n")
        out, err, code = io.StringIO(), io.StringIO(), 0
        with patch.dict(os.environ, {"HTTP_PROXY": "http://127.0.0.1:1", "http_proxy": "http://127.0.0.1:1"}), \
                patch("sys.stdin", given), patch("sys.argv", ["import_komga.py", *map(str, args)]), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            os.environ.pop("KOMGA_URL", None)
            try:
                importer.main()
            except SystemExit as exc:
                code = exc.code
        text = f"{out.getvalue()}{err.getvalue()}{code}"
        for secret in (self.key, "127.0.0.1", "Secret", "/demo"):
            self.assertNotIn(secret, text)
        return text

    def test_read(self):
        self.main("--read-to", self.out)
        saved = self.out.read_text(encoding="utf8")
        for secret in (self.key, "127.0.0.1", "Secret", "progress"):
            self.assertNotIn(secret, saved)
        origin, body = importer.load_read(self.out)
        self.assertEqual((origin, len(body["books"]), body["series"]), (importer.digest(body), 5, {"s": dict(tags=["t"], genres=["g"])}))
        self.assertEqual({(m, p, s) for m, p, s, _ in self.server.seen},
                         {("GET", "/api/v1/books", "url,asc"), ("GET", "/api/v1/series", "createdDate,asc")})
        self.assertEqual({k for *_, k in self.server.seen}, {self.key})
        if os.name == "posix":
            self.assertEqual(stat.S_IMODE(self.out.stat().st_mode), 0o600)
        self.assertIn("already exists", self.main("--read-to", self.out))
        self.assertEqual(self.out.read_text(encoding="utf8"), saved)
        self.out.write_text(saved.replace('"g"', '"h"'), encoding="utf8")
        with self.assertRaisesRegex(importer.Stop, "damaged"):
            importer.load_read(self.out)

    def test_reading_is_asked_for(self):
        self.main("--read-to", self.out, "--with-reading")
        _, body = importer.load_read(self.out)
        self.assertEqual((body["books"][4]["number"], body["collections"][0]["name"]), (4, "Set"))
        self.assertNotIn("Secret", self.out.read_text(encoding="utf8"))

    def test_changed_list(self):
        def grown(n, page):
            return page | {"totalElements": page["totalElements"] + (n > 2)}

        def repeated(n, page):
            return page | ({"content": self.server.lists["books"][:2]} if n == 2 else {})

        def short(n, page):
            return page | {"last": True}

        def grown_later(n, page):
            return page | {"totalElements": page["totalElements"] + (n > 4)}

        for change in (grown, repeated, short, grown_later):
            with self.subTest(change=change.__name__):
                self.server.seen.clear()
                self.server.change = change
                self.assertIn("changed while it was read", self.main("--read-to", self.out))
                self.assertFalse(self.out.exists())

    def test_errors_say_nothing(self):
        for status in (302, 401, 500):
            self.server.status = status
            self.assertIn("(HTTPError). Nothing written.", self.main("--read-to", self.out))
        self.assertEqual({p for _, p, _, _ in self.server.seen}, {"/api/v1/books"})
        self.assertIn("Nothing written", self.main("--read-to", self.out, key="kéy\u3042"))
        self.assertFalse(self.out.exists())

    def test_option_combinations(self):
        for line in ("", "--db d", "--db d --from r", "--db d --from r --map a=b --apply", "--db d --undo all --apply", "--db d --undo names",
                     "--db d --undo all --choice c", "--read-to r --db d", "--db d --from r --map a=b --choice c --apply --names-to n",
                     "--db d --names-to n --map a=b", "--db d --from r --map a", "--db d --from r --map a=b --limit 0", "--db d --runs --undo all"):
            with self.subTest(line=line):
                self.assertTrue(re.search("error: ", self.main(*line.split())))


if __name__ == "__main__":
    unittest.main()
