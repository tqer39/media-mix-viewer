import { describe, expect, it } from "vitest";
import type { Progress } from "./api/types";
import { nextToRead, readingState } from "./reading";

const at = (t: string, completed = false): Progress => ({
  page: 3,
  completed,
  updatedAt: `2026-01-0${t}T00:00:00Z`,
});

describe("reading", () => {
  it("labels each book", () => {
    expect([null, at("1"), at("1", true)].map(readingState)).toEqual(["unread", "reading", "done"]);
  });

  it.each<[string, (Progress | null)[], number | null]>([
    ["nothing read: the first book", [null, null, null], 0],
    ["the book being read", [at("1", true), at("2"), null], 1],
    ["the most recent of several in progress", [at("3"), null, at("2")], 0],
    ["the next unread after the last finished", [at("1", true), at("2", true), null], 2],
    ["an earlier unread when the last one is finished", [null, at("1", true)], 0],
    ["nothing when all are finished", [at("1", true), at("2", true)], null],
  ])("picks %s", (_, progress, expected) => {
    const books = progress.map((_, i) => i);
    expect(nextToRead(books, (i) => progress[i] ?? null)).toBe(expected);
  });
});
