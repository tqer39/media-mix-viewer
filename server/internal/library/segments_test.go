package library

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSegmentsCRUD(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book := ID("book", RootLibrary, "series-a/vol 10.cbz") // 5 pages
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	b, err := s.CreateSegment(ctx, book, SegmentInput{Title: "  Story B ", StartPage: 3, EndPage: 4}, now)
	if err != nil || b.Title != "Story B" || b.ID == "" {
		t.Fatalf("create: %+v %v", b, err)
	}
	a, err := s.CreateSegment(ctx, book, SegmentInput{Title: "Chapter 1", StartPage: 0, EndPage: 2}, now)
	if err != nil || a.ID == b.ID {
		t.Fatalf("create: %+v %v", a, err)
	}

	list, err := s.ListSegments(ctx, book)
	if err != nil || len(list) != 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("list should be ordered by start page: %+v %v", list, err)
	}
	detail, err := s.GetBook(ctx, book)
	if err != nil || len(detail.Segments) != 2 {
		t.Fatalf("book detail should carry segments: %+v %v", detail.Segments, err)
	}

	// Shrinking A to make room is fine; growing B into A is not.
	if _, err := s.UpdateSegment(ctx, book, a.ID, SegmentInput{Title: "Chapter 1", StartPage: 0, EndPage: 1}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSegment(ctx, book, b.ID, SegmentInput{Title: "Story B", StartPage: 1, EndPage: 4}, now); !errors.Is(err, ErrSegmentOverlap) {
		t.Fatalf("want overlap, got %v", err)
	}
	// Updating a segment in place does not clash with itself.
	if _, err := s.UpdateSegment(ctx, book, b.ID, SegmentInput{Title: "Story B2", StartPage: 2, EndPage: 4}, now); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteSegment(ctx, book, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSegment(ctx, book, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if list, _ := s.ListSegments(ctx, book); len(list) != 1 || list[0].Title != "Story B2" {
		t.Fatalf("after delete: %+v", list)
	}
}

func TestSegmentValidation(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book := ID("book", RootLibrary, "series-a/vol 10.cbz") // pages 0..4
	now := time.Now()
	cases := []SegmentInput{
		{Title: "", StartPage: 0, EndPage: 1},
		{Title: "   ", StartPage: 0, EndPage: 1},
		{Title: strings.Repeat("あ", MaxSegmentTitle+1), StartPage: 0, EndPage: 1},
		{Title: "x", StartPage: -1, EndPage: 1},
		{Title: "x", StartPage: 3, EndPage: 2},
		{Title: "x", StartPage: 0, EndPage: 5},
	}
	for _, in := range cases {
		if _, err := s.CreateSegment(ctx, book, in, now); !errors.Is(err, ErrInvalidSegment) {
			t.Errorf("%+v: want invalid, got %v", in, err)
		}
	}
	if _, err := s.CreateSegment(ctx, "nope", SegmentInput{Title: "x"}, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
	if _, err := s.UpdateSegment(ctx, book, "nope", SegmentInput{Title: "x"}, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown segment: %v", err)
	}
	if _, err := s.ListSegments(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("list on unknown book: %v", err)
	}
	if _, err := s.CreateSegment(ctx, book, SegmentInput{Title: "one page", StartPage: 4, EndPage: 4}, now); err != nil {
		t.Errorf("single-page segment: %v", err)
	}
}

func TestSplitRollback(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book := ID("book", RootLibrary, "series-a/vol 10.cbz")
	in := SegmentInput{Title: "A", StartPage: 0, EndPage: 4}
	original, err := s.CreateSegment(ctx, book, in, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{-1, 0, 5} {
		if _, err = s.SplitSegment(ctx, book, original.ID, in, at, "B", time.Now()); !errors.Is(err, ErrInvalidSegment) {
			t.Fatalf("boundary %d: %v", at, err)
		}
	}
	if _, err = s.DB.ExecContext(ctx, `CREATE TRIGGER fail_insert BEFORE INSERT ON segments BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SplitSegment(ctx, book, original.ID, in, 2, "B", time.Now()); err == nil {
		t.Fatal("expected insert failure")
	}
	list, err := s.ListSegments(ctx, book)
	if err != nil || len(list) != 1 || list[0] != original {
		t.Fatalf("original lost: %+v %v", list, err)
	}
}
