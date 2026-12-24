package library

import "strings"

// MissingFields lists the information a book can lack, under the names the
// metadata proposals use.
func MissingFields() []string {
	return []string{"author", "circle", "series", "publisher", "genre", "character", "fanza", "content"}
}

// filledBooks selects the works that have a field, by the rules of
// proposalState: an author list emptied by hand and removed automatic tags
// were decisions, not gaps. People set on the series count, as in the search.
func filledBooks(field string) string {
	switch field {
	case "author", "circle":
		return `SELECT work_id FROM effective_people WHERE role='` + field + `'
 UNION ALL SELECT work_id FROM work_meta WHERE manual_` + field + `s
 UNION ALL SELECT x.id FROM effective_people e JOIN visible_books x ON x.series_id=e.work_id WHERE e.source='manual' AND e.role='` + field + `'`
	case "fanza":
		return `SELECT work_id FROM work_fanza`
	case "content":
		return `SELECT m.book_id FROM group_members m JOIN library_groups g ON g.id=m.group_id
 LEFT JOIN tag_field_review r ON r.group_id=m.group_id AND r.book_id=m.book_id AND r.segment_id=m.segment_id
 WHERE m.segment_id='' AND g.kind='tag' AND g.tag_kind='content' AND (m.origin='manual' OR r.group_id IS NULL)
 UNION ALL SELECT s.work_id FROM tag_suppressions s JOIN library_groups g ON g.id=s.group_id WHERE g.tag_kind='content'
 UNION ALL SELECT work_id FROM auto_tag_suppressions`
	default:
		return `SELECT work_id FROM (` + facetSource(field) + `) WHERE name<>''`
	}
}

// missingCondition keeps the books without a field. A mount whose last scan
// failed is left out, as for the other information filters. The subqueries
// are uncorrelated, so SQLite evaluates each once per query.
func missingCondition(self, field string) string {
	fields := []string{field}
	if field == "any" {
		fields = MissingFields()
	}
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = self + ` NOT IN (` + filledBooks(f) + `)`
	}
	return `(b.root NOT IN (SELECT root FROM unavailable_roots) AND (` + strings.Join(parts, " OR ") + `))`
}
