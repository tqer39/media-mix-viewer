package library

// Values another program knew about a book, written by scripts/import_komga.py
// and never by this server. They are kept apart from tags and from work_facets
// so that an import can be taken back by deleting its rows alone.
//
// role is the viewer's field, or unknown. held names the reason a value waits
// for a person; held rows are never shown. field is where the value came from:
// genre, tag or both. run identifies the import that added the row. admitted
// marks a genre a person let in although the book or its series has that name.
//
// import_exclusions keeps the names a person took out (compared in the
// script's folded form), so that a later import does not bring them back. added
// tells a list of names made before that from one that showed the name as out.
const importedSchema = `
CREATE TABLE IF NOT EXISTS imported_fields (
 source TEXT NOT NULL, work_id TEXT NOT NULL, role TEXT NOT NULL, name TEXT NOT NULL,
 field TEXT NOT NULL CHECK(field IN ('genre','tag','both')), held TEXT NOT NULL DEFAULT '',
 run TEXT NOT NULL, position INTEGER NOT NULL, admitted INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS imported_fields_once ON imported_fields(work_id,role,source,name COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS imported_fields_by_name ON imported_fields(role,name,work_id) WHERE held='';
CREATE TABLE IF NOT EXISTS import_exclusions (
 source TEXT NOT NULL, role TEXT NOT NULL, name TEXT NOT NULL, added TEXT NOT NULL,
 PRIMARY KEY(source,role,name)
);
`

// facetViews define which facet values count. An imported value only fills a
// field of a book that has no value of its own: archives are read per book,
// while Komga gives every book the genres of its whole series.
//
// The views are created anew on every start, because an earlier version left
// its own visible_facets behind.
const facetViews = `
DROP VIEW IF EXISTS visible_facets;
DROP VIEW IF EXISTS effective_facets;
CREATE VIEW effective_facets AS
 SELECT work_id,role,name,position,'comicinfo' AS source FROM work_facets
 UNION ALL SELECT i.work_id,i.role,i.name,i.position,i.source FROM imported_fields i
 WHERE i.held='' AND i.role IN ('genre','character','original')
 AND NOT EXISTS (SELECT 1 FROM work_facets f WHERE f.work_id=i.work_id AND f.role=i.role);
CREATE VIEW visible_facets AS
 SELECT f.* FROM effective_facets f JOIN visible_books b ON b.id=f.work_id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots);
`

// sourceKomga is the source of imported_fields rows from Komga.
const sourceKomga = "komga"
