import { describe, expect, it } from "vitest";
import cases from "../../api/spread-cases.json";
import { buildSpreads, differsFrom, neighbourPages, type PageSize, spreadIndexOf } from "./spread";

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

  it.each(cases)("matches the server: $name", ({ pages, shift, singlePages, spreads }) => {
    const sizes = [...pages].map((k) => (k === "W" ? W : k === "U" ? U : T));
    expect(buildSpreads(sizes, { double: true, shift, singlePages })).toEqual(spreads);
  });

  it("covers every page exactly once, whatever the wide and single pages", () => {
    for (let count = 0; count <= 7; count++) {
      const all = Array.from({ length: count }, (_, i) => i);
      for (let wide = 0; wide < 1 << count; wide++) {
        for (let single = 0; single < 1 << count; single++) {
          const pages = all.map((i) => (wide & (1 << i) ? W : T));
          const singlePages = all.filter((i) => single & (1 << i));
          const [plain, shifted] = [false, true].map((shift) =>
            buildSpreads(pages, { double: true, shift, singlePages }),
          ) as [number[][], number[][]];
          for (const spreads of [plain, shifted]) {
            if (spreads.flat().join() !== all.join() || spreads.some((s) => s.length > 2))
              throw new Error(`${JSON.stringify({ wide, single, spreads })}`);
          }
          // Shifting always does something as long as there is a pair to move.
          if (differsFrom(plain, shifted, 0) !== plain.some((s) => s.length === 2))
            throw new Error(`no effect: ${JSON.stringify({ wide, single, plain })}`);
        }
      }
    }
  });
});

describe("differsFrom", () => {
  it("looks only from the given page onwards", () => {
    const pages = [T, T, T, T, W, T, T, T];
    const [a, b] = [false, true].map((shift) => buildSpreads(pages, { double: true, shift }));
    expect(differsFrom(a ?? [], b ?? [], 1)).toBe(true);
    expect(differsFrom(a ?? [], b ?? [], 4)).toBe(false);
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
