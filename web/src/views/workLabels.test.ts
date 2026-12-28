import { expect, it } from "vitest";
import { findWorks, sameTags, sortWorks } from "./catalogWorks";
import type { Work } from "./playback";
import { workLabels } from "./workLabels";

// Every name and number is invented.
const video = (id: string, more: Partial<Work> = {}): Work => ({
  id,
  title: id,
  tracks: [{ id: `${id}-t`, name: `${id}.mp4`, mime: "video/mp4" }],
  ...more,
});
const audio = (id: string): Work => ({
  id,
  title: id,
  tracks: [{ id: `${id}-t`, name: `${id}.mp3`, mime: "audio/mpeg" }],
});
const labels = (...works: Parameters<typeof workLabels>[0]) => [...workLabels(works).values()];
const ids = (works: Work[]) => works.map((w) => w.id);

it("names the kind only where sound and video are mixed", () => {
  expect(labels(video("A"), video("B"))).toEqual(["A", "B"]);
  expect(labels(audio("A"), audio("B"))).toEqual(["A", "B"]);
  expect(labels(video("A"), audio("B"))).toEqual(["動画 · A", "音声 · B"]);
});

it("gives a video the same name on the linking screen", () => {
  const shown = { title: "ABC123", displayTitle: "架空の海", code: "ABC-123" };
  expect(labels(video("a", shown))).toEqual(["架空の海 · ABC-123"]);
  expect(
    labels(
      { id: "a", kind: "video", ...shown },
      { id: "m", kind: "manga", title: "01", seriesTitle: "架空の漫画" },
    ),
  ).toEqual(["架空の海 · ABC-123", "漫画 · 架空の漫画 · 01"]);
});

it("tells copies of one number apart by folder, and equal folders by ID", () => {
  const same = { displayTitle: "ABC-123", code: "ABC-123" };
  expect(
    labels(
      video("a", { ...same, title: "ABC123" }),
      video("b", { ...same, title: "abc-123 古い" }),
    ),
  ).toEqual(["ABC-123 · ABC123", "ABC-123 · abc-123 古い"]);
  const [one, two] = labels(
    video("aaaaaaa1", { ...same, title: "x" }),
    video("aaaaaaa2", { ...same, title: "x" }),
  );
  expect(one).toContain("#");
  expect(one).not.toBe(two);
});

it("sorts by number or title, and puts works without a number behind", () => {
  const works = [
    video("n", { displayTitle: "あ" }),
    video("10", { code: "ABC-10", displayTitle: "い" }),
    video("2", { code: "ABC-2", displayTitle: "う" }),
  ];
  expect(ids(sortWorks(works, "code"))).toEqual(["2", "10", "n"]);
  expect(ids(sortWorks(works, "title"))).toEqual(["n", "10", "2"]);
  expect(ids(works)).toEqual(["n", "10", "2"]);
});

it("finds by title, number in any spelling, file name and tag", () => {
  const works = [
    video("a", { displayTitle: "架空のウミ", code: "ABC-123", tags: [{ id: "t", name: "夏" }] }),
    video("b", { displayTitle: "山", title: "別の名前" }),
  ];
  for (const q of [
    "abc123",
    "ABC-123",
    "abc 123",
    "ＡＢＣ＿１２３",
    "うみ",
    "夏",
    "a.mp4",
    "海 夏",
  ])
    expect([q, ids(findWorks(works, q))]).toEqual([q, q === "海 夏" ? [] : ["a"]]);
  expect(ids(findWorks(works, "別の"))).toEqual(["b"]);
  expect(ids(findWorks(works, "うみ 夏"))).toEqual(["a"]);
  for (const q of ["", " ", "-"]) expect(ids(findWorks(works, q))).toEqual(["a", "b"]);
});

it("offers at most five videos, those with most tags in common first", () => {
  const tags = (...names: string[]) => names.map((id) => ({ id, name: id }));
  const works = [
    ...Array.from({ length: 6 }, (_, i) => video(`v${i}`, { tags: tags("x") })),
    video("best", { tags: tags("x", "y") }),
    video("other", { tags: tags("z") }),
  ];
  expect(ids(sameTags(works, new Set(["x", "y"]), new Set(["v0"])))).toEqual([
    "best",
    "v1",
    "v2",
    "v3",
    "v4",
  ]);
});
