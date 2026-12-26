package mover

import "strings"

// seen is what was found at one of the two places of a book.
type seen int

const (
	seenAbsent  seen = iota
	seenSame         // size, time and inode are those of the record
	seenOther        // something else
	seenUnclear      // no permission or a read error: says nothing
)

// decide compares a record with the files. It returns the state the record should
// have, or why a person has to look; then nothing is changed. That a book is gone
// never means that it was purged, unless the record says it was about to be.
func decide(s state, inTrash, original seen) (state, reason) {
	switch {
	case s.final():
		return s, ""
	case inTrash == seenUnclear || original == seenUnclear:
		return s, checkUnclear
	case inTrash == seenOther:
		return s, checkDifferent
	case inTrash == seenSame && original == seenSame:
		return s, checkBoth
	case inTrash == seenSame:
		return stateTrashed, ""
	case original == seenSame:
		return stateRestored, ""
	case s == statePurging:
		return statePurged, ""
	default:
		return s, checkMissing
	}
}

// mountKind finds the kind of a mounted disk in the text of /proc/self/mountinfo. dev is
// "major:minor". Blanks in names are written as \040 there, so fields can be split.
func mountKind(mounts, dev string) string {
	for _, line := range strings.Split(mounts, "\n") {
		before, after, ok := strings.Cut(line, " - ")
		if f := strings.Fields(before); ok && len(f) > 2 && f[2] == dev {
			kind, _, _ := strings.Cut(after, " ")
			return kind
		}
	}
	return ""
}
