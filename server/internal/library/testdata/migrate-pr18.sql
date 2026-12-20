-- Database written by the PR 18 (authors, circles and automatic tags) build. Invented data. Regenerate with an earlier build if the old schema must change.
BEGIN TRANSACTION;
CREATE TABLE auto_tag_suppressions (
 work_id TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(work_id, name)
);
INSERT INTO "auto_tag_suppressions" VALUES('7a892fb6ea9bae2a','DL版');
INSERT INTO "auto_tag_suppressions" VALUES('f79b932dad42d764','OldName');
INSERT INTO "auto_tag_suppressions" VALUES('f79b932dad42d764','Gone');
CREATE TABLE book_settings (
  book_id TEXT PRIMARY KEY,
  shift   INTEGER NOT NULL DEFAULT 0
, single_pages TEXT NOT NULL DEFAULT '[]');
CREATE TABLE books (
  id         TEXT PRIMARY KEY,
  series_id  TEXT NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  root       TEXT NOT NULL,
  rel_path   TEXT NOT NULL,
  title      TEXT NOT NULL,
  size       INTEGER NOT NULL,
  mtime_ns   INTEGER NOT NULL,
  page_count INTEGER NOT NULL,
  UNIQUE (root, rel_path)
);
INSERT INTO "books" VALUES('7a892fb6ea9bae2a','9ed4ba1959caab01','library','同人/[架空サークル (山田花子)] 夜の庭 (架空原作) [DL版].cbz','[架空サークル (山田花子)] 夜の庭 (架空原作) [DL版]',1,1,1);
INSERT INTO "books" VALUES('837d05a33791b8a3','9ed4ba1959caab01','library','同人/[架空サークル (山田花子)] 星の庭 (架空原作).cbz','[架空サークル (山田花子)] 星の庭 (架空原作)',1,1,1);
INSERT INTO "books" VALUES('f79b932dad42d764','82e2d2ec713ec59a','library','雑多/本 [Gone] [OldName].cbz','本 [Gone] [OldName]',1,1,1);
CREATE TABLE group_members (
 group_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 book_id TEXT NOT NULL, segment_id TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT 'manual',
 PRIMARY KEY(group_id,book_id,segment_id)
);
INSERT INTO "group_members" VALUES('t-orig','7a892fb6ea9bae2a','',1,'auto');
INSERT INTO "group_members" VALUES('t-orig','837d05a33791b8a3','',2,'auto');
INSERT INTO "group_members" VALUES('t-manual','837d05a33791b8a3','',1,'manual');
INSERT INTO "group_members" VALUES('c-shelf','837d05a33791b8a3','',1,'manual');
INSERT INTO "group_members" VALUES('c-shelf','7a892fb6ea9bae2a','',2,'manual');
INSERT INTO "group_members" VALUES('t-new','f79b932dad42d764','',1,'manual');
CREATE TABLE library_groups (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('tag','collection')),
 name TEXT NOT NULL, UNIQUE(kind,name)
);
INSERT INTO "library_groups" VALUES('t-orig','tag','架空原作');
INSERT INTO "library_groups" VALUES('t-manual','tag','手動');
INSERT INTO "library_groups" VALUES('c-shelf','collection','棚');
INSERT INTO "library_groups" VALUES('t-dl','tag','DL版');
INSERT INTO "library_groups" VALUES('t-new','tag','NewName');
CREATE TABLE media_kinds(root TEXT PRIMARY KEY,kind TEXT NOT NULL);
CREATE TABLE meta_state (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE mount_identity (id TEXT PRIMARY KEY, identity TEXT NOT NULL);
CREATE TABLE mounts (
  id TEXT PRIMARY KEY,
  configured INTEGER NOT NULL,
  enabled INTEGER NOT NULL
);
INSERT INTO "mounts" VALUES('library',1,1);
CREATE TABLE pages (
  book_id TEXT NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  idx     INTEGER NOT NULL,
  name    TEXT NOT NULL,
  width   INTEGER NOT NULL,
  height  INTEGER NOT NULL,
  PRIMARY KEY (book_id, idx)
);
INSERT INTO "pages" VALUES('7a892fb6ea9bae2a',0,'1.png',10,10);
INSERT INTO "pages" VALUES('837d05a33791b8a3',0,'1.png',10,10);
INSERT INTO "pages" VALUES('f79b932dad42d764',0,'1.png',10,10);
CREATE TABLE pending_publications (
 root TEXT PRIMARY KEY, directory_id TEXT NOT NULL, file_id TEXT NOT NULL,
 part TEXT NOT NULL, target TEXT NOT NULL
);
CREATE TABLE playback(id TEXT PRIMARY KEY,root TEXT NOT NULL,folder TEXT NOT NULL,title TEXT NOT NULL,tracks TEXT NOT NULL);
CREATE TABLE playback_position(work TEXT PRIMARY KEY,track TEXT NOT NULL,seconds REAL NOT NULL, revision TEXT NOT NULL DEFAULT '');
CREATE TABLE playback_probe(root TEXT PRIMARY KEY,rel_path TEXT NOT NULL,size INTEGER NOT NULL,mtime_ns INTEGER NOT NULL);
CREATE TABLE progress (
  book_id    TEXT PRIMARY KEY,
  page       INTEGER NOT NULL,
  completed  INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
INSERT INTO "progress" VALUES('7a892fb6ea9bae2a',0,0,'2026-01-01T00:00:00Z');
CREATE TABLE segments (
  id         TEXT PRIMARY KEY,
  book_id    TEXT NOT NULL,
  title      TEXT NOT NULL,
  start_page INTEGER NOT NULL,
  end_page   INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE series (
  id       TEXT PRIMARY KEY,
  root     TEXT NOT NULL,
  rel_path TEXT NOT NULL,
  title    TEXT NOT NULL,
  UNIQUE (root, rel_path)
);
INSERT INTO "series" VALUES('9ed4ba1959caab01','library','同人','同人');
INSERT INTO "series" VALUES('82e2d2ec713ec59a','library','雑多','雑多');
CREATE TABLE unavailable_roots(root TEXT PRIMARY KEY);
CREATE TABLE work_links (
 a TEXT NOT NULL,b TEXT NOT NULL,CHECK(a<b),PRIMARY KEY(a,b)
);
CREATE TABLE work_meta (
 work_id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('book','series','playback')),
 version TEXT NOT NULL DEFAULT '',
 comicinfo TEXT,
 comic_stamp TEXT NOT NULL DEFAULT '',
 auto_title TEXT NOT NULL DEFAULT '',
 auto_title_source TEXT NOT NULL DEFAULT '',
 manual_title TEXT,
 manual_authors INTEGER NOT NULL DEFAULT 0,
 manual_circles INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE work_people (
 work_id TEXT NOT NULL,
 role TEXT NOT NULL CHECK(role IN ('author','circle')),
 manual INTEGER NOT NULL,
 name TEXT NOT NULL,
 source TEXT NOT NULL,
 position INTEGER NOT NULL,
 PRIMARY KEY(work_id, role, manual, name)
);
CREATE VIEW visible_books AS
 SELECT * FROM books WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled);
CREATE VIEW visible_series AS
 SELECT * FROM series WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled);
CREATE INDEX books_series ON books(series_id);
CREATE INDEX segments_book ON segments(book_id, start_page);
CREATE INDEX members_book ON group_members(book_id);
CREATE TRIGGER clear_segment_tags AFTER DELETE ON segments
BEGIN DELETE FROM group_members WHERE segment_id=OLD.id AND book_id=OLD.book_id; END;
CREATE INDEX playback_root ON playback(root);
CREATE INDEX links_reverse ON work_links(b,a);
CREATE VIEW visible_works AS
 SELECT id,title AS name_source,'manga' AS kind,NULL AS tracks FROM visible_books WHERE root NOT IN (SELECT root FROM unavailable_roots)
 UNION ALL SELECT p.id,p.folder,k.kind,p.tracks FROM playback p JOIN media_kinds k ON k.root=p.root
 JOIN mounts m ON m.id=p.root JOIN mount_identity i ON i.id=p.root WHERE m.enabled AND m.configured AND p.root NOT IN (SELECT root FROM unavailable_roots);
CREATE VIEW visible_links AS
 SELECT source,target FROM (
   SELECT a AS source,b AS target FROM work_links
   UNION ALL SELECT b,a FROM work_links
 ) WHERE EXISTS(SELECT 1 FROM visible_works WHERE id=source)
     AND EXISTS(SELECT 1 FROM visible_works WHERE id=target);
CREATE INDEX work_people_name ON work_people(role, name);
CREATE VIEW effective_people AS
 SELECT p.work_id, p.role, p.name, p.source, p.position FROM work_people p
 LEFT JOIN work_meta m ON m.work_id = p.work_id
 WHERE p.manual = CASE p.role WHEN 'author' THEN COALESCE(m.manual_authors, 0) ELSE COALESCE(m.manual_circles, 0) END;
CREATE INDEX series_title ON series(title, id);
CREATE INDEX books_series_path ON books(series_id, rel_path);
COMMIT;
