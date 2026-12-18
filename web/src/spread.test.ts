import { describe, expect, it } from "vitest";
import { buildSpreads, neighbourPages, type PageSize, spreadIndexOf } from "./spread";

const T: PageSize = { width: 100, height: 140 };
const W: PageSize = { width: 200, height: 140 };
const U: PageSize = { width: 0, height: 0 }; // unreadable page

describe("buildSpreads", () => {
  it("shows one page at a time in single mode", () => {
    expect(buildSpreads([T, W, T], { double: false, shift: true })).toEqual([[0], [1], [2]]);
  });

  it("keeps the cover alone and pairs the rest", () => {
    expect(buildSpreads([T, T, T, T, T], { double: true, shift: false })).toEqual([
      [0],
      [1, 2],
      [3, 4],
    ]);
  });

  it("leaves a trailing odd page alone", () => {
    expect(buildSpreads([T, T, T, T], { double: true, shift: false })).toEqual([[0], [1, 2], [3]]);
  });

  it("shows wide pages alone and restarts pairing after them", () => {
    expect(buildSpreads([T, T, W, T, T, T], { double: true, shift: false })).toEqual([
      [0],
      [1],
      [2],
      [3, 4],
      [5],
    ]);
  });

  it("shifts pairing by one page", () => {
    expect(buildSpreads([T, T, T, T, T], { double: true, shift: true })).toEqual([
      [0],
      [1],
      [2, 3],
      [4],
    ]);
  });

  it("treats a wide cover as alone and unknown sizes as tall", () => {
    expect(buildSpreads([W, U, T], { double: true, shift: false })).toEqual([[0], [1, 2]]);
  });

  it("handles empty and one-page books", () => {
    expect(buildSpreads([], { double: true, shift: true })).toEqual([]);
    expect(buildSpreads([T], { double: true, shift: true })).toEqual([[0]]);
  });

  it("shows chosen pages alone and restarts pairing after them", () => {
    const pages = [T, T, T, T, T, T];
    expect(buildSpreads(pages, { double: true, shift: false, singlePages: [2] })).toEqual([
      [0],
      [1],
      [2],
      [3, 4],
      [5],
    ]);
    expect(buildSpreads(pages, { double: true, shift: true, singlePages: [3] })).toEqual([
      [0],
      [1],
      [2],
      [3],
      [4, 5],
    ]);
    // Single pages do not matter in one-page mode.
    expect(buildSpreads(pages, { double: false, shift: false, singlePages: [2] })).toHaveLength(6);
  });

  it("covers every page exactly once", () => {
    const pages = [T, W, T, T, W, W, T, U, T, T, T];
    for (const shift of [false, true]) {
      const flat = buildSpreads(pages, { double: true, shift, singlePages: [3, 9] }).flat();
      expect(flat).toEqual(pages.map((_, i) => i));
    }
  });
});

describe("spreadIndexOf / neighbourPages", () => {
  const spreads = [[0], [1, 2], [3, 4], [5]];
  it("finds the spread holding a page", () => {
    expect(spreadIndexOf(spreads, 4)).toBe(2);
    expect(spreadIndexOf(spreads, 99)).toBe(0);
  });
  it("lists pages around the current spread", () => {
    expect(neighbourPages(spreads, 1)).toEqual([3, 4, 5, 0]);
    expect(neighbourPages(spreads, 3)).toEqual([3, 4]);
  });
});
