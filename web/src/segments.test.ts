import { describe, expect, it } from "vitest";
import type { Segment } from "./api/types";
import {
  nextSegment,
  pageRangeLabel,
  previousSegment,
  segmentAt,
  segmentForSpread,
} from "./segments";

const segs: Segment[] = [
  { id: "a", title: "Chapter 1", startPage: 1, endPage: 23 },
  { id: "b", title: "Short A", startPage: 24, endPage: 39 },
  { id: "c", title: "Afterword", startPage: 45, endPage: 45 },
];

describe("segments", () => {
  it("finds the segment containing a page", () => {
    expect(segmentAt(segs, 0)).toBeUndefined(); // cover, before any segment
    expect(segmentAt(segs, 1)?.id).toBe("a");
    expect(segmentAt(segs, 30)?.id).toBe("b");
    expect(segmentAt(segs, 42)).toBeUndefined(); // gap
    expect(segmentAt(segs, 45)?.id).toBe("c");
  });

  it("shows a segment starting on the second page of a spread", () => {
    expect(segmentForSpread(segs, [23, 24])?.id).toBe("b");
    expect(segmentForSpread(segs, [21, 22])?.id).toBe("a");
    expect(segmentForSpread(segs, [0])).toBeUndefined();
  });

  it("jumps to the next segment", () => {
    expect(nextSegment(segs, 0)?.id).toBe("a");
    expect(nextSegment(segs, 10)?.id).toBe("b");
    expect(nextSegment(segs, 42)?.id).toBe("c");
    expect(nextSegment(segs, 45)).toBeUndefined();
  });

  it("jumps back to the start of the current segment, then to the one before", () => {
    expect(previousSegment(segs, 30)?.id).toBe("b");
    expect(previousSegment(segs, 24)?.id).toBe("a");
    expect(previousSegment(segs, 42)?.id).toBe("b");
    expect(previousSegment(segs, 1)).toBeUndefined();
  });

  it("labels page ranges for people", () => {
    expect(pageRangeLabel({ startPage: 0, endPage: 23 })).toBe("p1-24");
    expect(pageRangeLabel({ startPage: 44, endPage: 44 })).toBe("p45");
  });
});
