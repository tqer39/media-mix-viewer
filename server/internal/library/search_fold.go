package library

import (
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"
)

// name_match(name, key) is the text search of Filter.Q: it ignores the same
// differences in spelling as the suggestions, so that what is offered is found.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("name_match", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		name, _ := args[0].(string)
		key, _ := args[1].(string)
		return nameMatch(name, key), nil
	})
}

func nameMatches(column string) string { return "name_match(" + column + ", ?)" }

// nameMatchKey is q folded and q as typed, in one value.
func nameMatchKey(q string) string { return foldName(q) + "\x00" + strings.ToLower(q) }

func nameMatch(name, key string) bool {
	folded, typed, _ := strings.Cut(key, "\x00")
	if strings.Contains(foldName(name), folded) {
		return true
	}
	// Folding joins a letter and a mark after it. The letter alone always found
	// such a name, so it still does.
	return !plainName(name) && strings.Contains(strings.ToLower(name), typed)
}
