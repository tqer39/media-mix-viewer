// Helpers for segments (named page ranges such as chapters). Ranges are zero-based
// and inclusive and never overlap; lists from the API are ordered by start page.
import type { Segment } from "./api/types";

/** The segment containing `page`, if any. */
export function segmentAt(segments: Segment[], page: number): Segment | undefined {
  return segments.find((g) => g.startPage <= page && page <= g.endPage);
}

/**
 * The segment to show for a spread (pages in reading order). A segment that starts
 * on a page of the spread wins, so a story starting on the second page of a spread is
 * shown as soon as it is on screen; otherwise it is the segment of the first page.
 */
export function segmentForSpread(segments: Segment[], pages: number[]): Segment | undefined {
  const starting = segments.filter((g) => pages.includes(g.startPage));
  return starting[starting.length - 1] ?? segmentAt(segments, pages[0] ?? 0);
}

/** The first segment that starts after `page`. */
export function nextSegment(segments: Segment[], page: number): Segment | undefined {
  return segments.find((g) => g.startPage > page);
}

/**
 * Where "previous segment" should go from `page`: the start of the current segment
 * when the reader is inside it past its first page, otherwise the segment before.
 */
export function previousSegment(segments: Segment[], page: number): Segment | undefined {
  const here = segmentAt(segments, page);
  if (here && here.startPage < page) return here;
  const before = segments.filter((g) => g.startPage < page && g !== here);
  return before[before.length - 1];
}

/** "p1-24" style label (1-based for people). */
export function pageRangeLabel(g: Pick<Segment, "startPage" | "endPage">): string {
  return g.startPage === g.endPage ? `p${g.startPage + 1}` : `p${g.startPage + 1}-${g.endPage + 1}`;
}
