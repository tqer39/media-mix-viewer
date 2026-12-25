import { describe, expect, it } from "vitest";
import { WheelJudge, wheelPixels } from "./wheel";
import {
  batched,
  delayed,
  flick,
  flicks,
  notches,
  type Random,
  type Sample,
  seeded,
  touches,
} from "./wheelInputs";

function turns(input: Sample[], judge = new WheelJudge()) {
  return input.map((s) => judge.feed(s.time, s.delta)).filter((t) => t !== null);
}
const RUNS = 200;
/** How many of the runs turned fewer, exactly as many and more pages than wanted. */
function tally(wanted: number, make: (random: Random) => Sample[]) {
  const result = { fewer: 0, right: 0, more: 0 };
  for (let seed = 1; seed <= RUNS; seed++) {
    const n = turns(make(seeded(seed))).length;
    result[n < wanted ? "fewer" : n > wanted ? "more" : "right"]++;
  }
  return result;
}
const all = { fewer: 0, right: RUNS, more: 0 };
const NORMAL = 1650;
const STRONG = 6100;

describe("a mouse wheel", () => {
  it.each([100, 120, 48, -100])("turns one page for each notch of %i pixels", (size) => {
    const way = size > 0 ? "next" : "prev";
    expect(turns(notches(1, 0, size))).toEqual([way]);
    for (const every of [35, 70, 120, 300])
      expect(turns(notches(5, every, size))).toEqual([way, way, way, way, way]);
  });
  it("turns back at once when the direction changes", () => {
    const judge = new WheelJudge();
    expect(judge.feed(0, 100)).toBe("next");
    expect(judge.feed(20, -100)).toBe("prev");
  });
  it("counts every notch when it is turned unevenly", () => {
    for (const every of [45, 70, 120, 300])
      for (const size of [48, 100, 120])
        expect(
          tally(8, (r) =>
            notches(8, every, size).map((s) => ({ ...s, time: s.time + r() * every * 0.4 })),
          ),
        ).toEqual(all);
  });
  it("adds up small steps", () => {
    expect(turns(notches(4, 20, 10))).toEqual(["next"]);
  });
  it.each([70, 120, 300])("adds up small notches %i ms apart", (every) => {
    expect(turns(notches(10, every, 33))).toHaveLength(5);
    expect(turns(notches(10, every, 16))).toHaveLength(3);
    expect(turns(notches(10, every, -33))).toHaveLength(5);
  });
  it("forgets small notches after a long pause", () => {
    expect(turns(notches(9, 600, 33))).toEqual([]);
  });
});

describe("a trackpad", () => {
  it.each([400, NORMAL, STRONG])("turns one page for a flick of %i pixels", (total) => {
    expect(tally(1, (r) => flick(r, total))).toEqual(all);
  });
  it.each([
    [350, 50],
    [450, 0],
    [450, 90],
    [700, 0],
  ])("turns a page for each flick, %i ms apart with the pad still for %i ms", (apart, rest) => {
    for (const total of [NORMAL, STRONG]) {
      expect(tally(2, (r) => flicks(r, [total, total], apart, rest))).toEqual(all);
      expect(tally(3, (r) => flicks(r, [total, total, total], apart, rest))).toEqual(all);
    }
    expect(tally(2, (r) => flicks(r, [STRONG, NORMAL], apart, rest)).right).toBeGreaterThan(195);
  });
  it.each([17, 33, 50, 67, 100])("turns one page when input comes every %i ms", (every) => {
    for (const total of [400, NORMAL, STRONG]) {
      const one = tally(1, (r) => batched(r, flick(r, total), every));
      expect(one.fewer).toBe(0);
      expect(one.more).toBeLessThanOrEqual(RUNS * 0.05);
    }
    for (const [apart, rest] of [
      [450, 50],
      [700, 0],
    ] as const)
      expect(
        tally(2, (r) => batched(r, flicks(r, [NORMAL, NORMAL], apart, rest), every)).right,
      ).toBeGreaterThanOrEqual(RUNS * 0.9);
  });
  it("turns nothing for light touches", () => {
    expect(tally(0, (r) => touches(r, 12))).toEqual(all);
  });
  // Late input cannot always be told from a new flick; these are limits, not promises.
  it.each(["merged", "bunched"] as const)("rarely turns two for one flick with %s input", (how) => {
    for (const total of [NORMAL, STRONG]) {
      const short = tally(1, (r) => delayed(r, flick(r, total), how, 55));
      expect(short.fewer).toBe(0);
      expect(short.more).toBeLessThanOrEqual(RUNS * 0.05);
      const long = tally(1, (r) => delayed(r, flick(r, total), how, 120));
      expect(long.fewer).toBe(0);
      expect(long.more).toBeLessThanOrEqual(RUNS * 0.12);
    }
  });
});

describe("input that must not turn a page", () => {
  it("keeps the rest of the movement from turning one", () => {
    const judge = new WheelJudge();
    const input = flick(seeded(1), STRONG);
    for (const s of input.slice(0, 20)) judge.ignore(s.time, s.delta);
    expect(turns(input.slice(20), judge)).toEqual([]);
    const later = (input[input.length - 1]?.time ?? 0) + 100;
    expect(judge.feed(later, 100)).toBe("next");
  });
});

it("reads lines and pages as pixels", () => {
  expect(wheelPixels({ deltaMode: 0, deltaY: 100 }, 800)).toBe(100);
  expect(wheelPixels({ deltaMode: 1, deltaY: 3 }, 800)).toBe(48);
  expect(wheelPixels({ deltaMode: 2, deltaY: -1 }, 800)).toBe(-800);
});
