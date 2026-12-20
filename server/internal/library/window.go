package library

// MaxPageSize is the largest page a list endpoint returns at once.
const MaxPageSize = 500

// Window selects part of an ordered list. Limit 0 means the whole list, which
// is what clients from before paging expect. Search terms and sort keys are
// meant to join these fields so every list endpoint keeps one option type.
type Window struct {
	Offset int
	Limit  int
}

// sql returns LIMIT and OFFSET values; SQLite treats a negative LIMIT as none.
func (w Window) sql() (limit, offset int) {
	if w.Limit <= 0 {
		return -1, w.Offset
	}
	return w.Limit, w.Offset
}

// Slice applies w to a list that is already in its final order.
func Slice[T any](list []T, w Window) []T {
	if w.Offset >= len(list) {
		return list[:0]
	}
	list = list[w.Offset:]
	if w.Limit > 0 && w.Limit < len(list) {
		list = list[:w.Limit]
	}
	return list
}
