import sqlite3
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import import_komga as importer


class ImportTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.path = Path(folder.name) / "sample.db"
        self.db = sqlite3.connect(self.path)
        self.addCleanup(self.db.close)
        self.db.executescript('''
            CREATE TABLE visible_books(id TEXT PRIMARY KEY, root TEXT, rel_path TEXT, page_count INTEGER);
            INSERT INTO visible_books VALUES ('a','library','One A.cbz',5), ('b','library','B.cbz',5),
                                             ('c','extra','B.cbz',5);
            CREATE TABLE progress(book_id TEXT PRIMARY KEY,page INTEGER,completed INTEGER,updated_at TEXT);
            INSERT INTO progress VALUES ('b',3,0,'2026-04-01T00:00:00Z');
            CREATE TABLE segments(id TEXT PRIMARY KEY,book_id TEXT);
        ''')
        schema = Path(__file__).resolve().parents[1] / "server/internal/library/groups.go"
        self.db.executescript(schema.read_text(encoding="utf8").split("const groupSchema = `")[1].split("`")[0])
        self.data = {
            "books": [
                dict(id=str(i), url=url, seriesId="s", metadata={"tags": ["T", "キャラ:架空の主人公"], "numberSort": i},
                     readProgress=dict(page=2, completed=False, lastModified="2026-03-01T01:00:00+01:00"))
                for i, url in enumerate(["file:///demo/One%20A.cbz", "/demo/B.cbz", "/other/B.cbz"])
            ],
            "series": [dict(id="s", metadata={"genres": ["G"], "tags": ["S"]})],
            "collections": [dict(id="g", name="Set", seriesIds=["s"])],
            "readlists": [dict(id="l", name="Set", bookIds=["1", "0"])],
        }

    def transfer(self, apply=False):
        return importer.transfer(self.path, "library", "/demo", self.data, apply, timeout=0.02)

    def test_import(self):
        totals = self.transfer()
        self.assertEqual([totals[k] for k in ("matched", "unmatched", "komga", "viewer")], [2,1,1,1])
        self.assertEqual(self.db.execute("SELECT count(*) FROM library_groups").fetchone()[0], 0)
        self.transfer(True)
        before = list(self.db.iterdump())
        self.transfer(True)
        self.assertEqual(before, list(self.db.iterdump()))
        self.assertEqual(self.db.execute("SELECT book_id,page FROM progress ORDER BY book_id").fetchall(),
                         [("a",1),("b",3)])
        self.assertEqual(self.db.execute("SELECT count(*) FROM library_groups").fetchone()[0], 6)
        self.assertEqual(self.db.execute("SELECT tag_kind FROM library_groups WHERE name='架空の主人公'").fetchall(),
                         [("character",)])
        self.assertEqual(importer.tag_kind("原作：架空原作"), ("original", "架空原作"))
        self.assertEqual(importer.tag_kind("時刻:12:00"), ("content", "時刻:12:00"))
        rows = self.db.execute("SELECT book_id FROM group_members WHERE position>0 ORDER BY group_id,position")
        self.assertIn("".join(row[0] for row in rows), ["baab", "abba"])

    def test_rollback(self):
        self.db.execute("CREATE TRIGGER reject_group BEFORE INSERT ON library_groups "
                        "BEGIN SELECT RAISE(ABORT, 'fixture'); END")
        with self.assertRaises(sqlite3.IntegrityError):
            self.transfer(True)
        self.assertEqual(self.db.execute("SELECT book_id FROM progress").fetchall(), [("b",)])

    def test_locked(self):
        self.db.execute("BEGIN IMMEDIATE")
        with self.assertRaisesRegex(sqlite3.OperationalError, "locked"):
            self.transfer(True)
        self.db.rollback()
        self.assertEqual(self.db.execute("SELECT count(*) FROM library_groups").fetchone()[0], 0)

    def test_pages(self):
        with patch.object(importer, "get_page", side_effect=[
            {"content":[1], "last":False}, {"content":[2], "last":True}
        ]):
            self.assertEqual(list(importer.pages("books")), [1,2])
