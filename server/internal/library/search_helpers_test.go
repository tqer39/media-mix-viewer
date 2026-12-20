package library

import "context"

// Unpaged forms for tests that only look at the results.
func (s *Store) searchBooksAll(ctx context.Context, f Filter) ([]BookSummary, error) {
	books, _, err := s.SearchBooks(ctx, f, Window{})
	return books, err
}

func (s *Store) searchSeriesAll(ctx context.Context, f Filter) ([]SeriesSummary, error) {
	series, _, err := s.SearchSeries(ctx, f, Window{})
	return series, err
}
