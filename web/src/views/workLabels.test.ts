import { expect, it } from "vitest";
import { findWorks, sameTags, sortWorks } from "./catalogWorks";
import type { Work } from "./playback";
import { nextPart, titleOf, workLabels } from "./workLabels";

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

it("keeps a title corrected by hand on servers that do not send the shown one", () => {
  const meta = { title: "手で直した題名", titleSource: "manual", authors: [], circles: [] };
  const old = video("folder", { meta: { ...meta, overrides: [] } as unknown as Work["meta"] });
  expect(titleOf(old)).toBe("手で直した題名");
  expect(labels(old)).toEqual(["手で直した題名"]);
  expect(titleOf({ ...old, displayTitle: "架空の海" })).toBe("架空の海");
  expect(titleOf(video("folder"))).toBe("folder");
});

it("goes on only to the next part of a complete recording", () => {
  const file = (id: string, mime = "video/mp4", code?: string) => ({ id, name: id, mime, code });
  const next = (tracks: Work["tracks"], state?: "split" | "gap" | "editions", at = 0, count = 0) =>
    nextPart(
      video("w", { tracks, ...(state && { parts: { state, count: count || tracks.length } }) }),
      tracks[at] as Work["tracks"][number],
    )?.id;
  const three = [file("1"), file("2"), file("3")];
  expect(next(three, "split")).toBe("2");
  expect(next(three, "split", 1)).toBe("3");
  expect(next(three, "split", 2)).toBeUndefined();
  expect(next(three, "gap")).toBeUndefined();
  expect(next(three, "editions")).toBeUndefined();
  // A file that is not in the work does not start it from the beginning.
  const parts = { state: "split" as const, count: 3 };
  expect(nextPart(video("w", { tracks: three, parts }), file("gone"))).toBeUndefined();
  // An older server, or several numbers in one folder.
  expect(next(three)).toBeUndefined();
  expect(
    next([file("1", "video/mp4", "ABC-123"), file("2", "video/mp4", "XYZ-456")]),
  ).toBeUndefined();
  // The middle part does not play: it is not skipped.
  expect(next([file("1"), file("2", ""), file("3")], "split")).toBeUndefined();
  // With sound in the folder the files are not in playing order.
  expect(next([file("0", "audio/mpeg"), file("2"), file("1")], "split", 1, 2)).toBeUndefined();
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
  // Zeros make another number: the same one stays together.
  const zeros = ["ABC-123", "ABC-0123", "ABC-123", "ABC-0123"].map((code, i) =>
    video(`${i}`, { code, displayTitle: `${i}` }),
  );
  expect(ids(sortWorks(zeros, "code"))).toEqual(["1", "3", "0", "2"]);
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
