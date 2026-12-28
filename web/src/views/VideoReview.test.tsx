import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { VideoInfoItem, VideoInfoPage } from "../api/types";
import { useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { Admin } from "./Admin";
import { writePreference } from "./playback";

// All names and numbers are invented.
const root = document.createElement("div");
const item = (n: number, more: Partial<VideoInfoItem> = {}): VideoInfoItem => ({
  id: `i${n}`,
  workId: `w${n}`,
  state: "pending",
  version: `v${n}`,
  folder: `ABC-${n}`,
  title: `架空の題名 ${n}`,
  code: `ABC-${n}`,
  tag: `Other:ABC-${n}`,
  source: "other",
  cover: "c",
  verdict: { color: "green", result: "same" },
  undo: false,
  trial: false,
  tracks: [{ id: "t", name: `ABC-${n}.mp4`, mime: "video/mp4" }],
  ...more,
});
const yellow = { color: "yellow", result: "zero" } as const;
const red = { color: "red", result: "other", reasons: ["shared"] } as const;
type Lists = Record<"same" | "check" | "different" | "none" | "accepted", VideoInfoItem[]>;
let lists: Lists;
let page: Partial<VideoInfoPage>;
let calls: { url: string; method: string; body?: Record<string, unknown> }[];
let refuse: string | undefined;
let hold: Promise<void> | undefined;
let old = false;

const answer = async (url: string, init: RequestInit = {}) => {
  const method = init.method ?? "GET";
  calls.push({ url, method, body: init.body ? JSON.parse(String(init.body)) : undefined });
  const { pathname, searchParams } = new URL(url, "http://x");
  if (pathname.endsWith("/scan")) return Response.json({ running: false, admin: true });
  if (pathname.endsWith("/library-owner")) return Response.json({ state: "ok", places: [] });
  if (pathname.endsWith("/ticket")) {
    await hold;
    init.signal?.throwIfAborted();
    return Response.json({ url: "/stream" });
  }
  if (!pathname.includes("/video-info")) return Response.json([]);
  if (old) return Response.json({ error: "not found" }, { status: 404 });
  if (pathname.endsWith("/read"))
    return Response.json({
      running: false,
      finished: false,
      total: 0,
      read: 0,
      missing: 0,
      unreadable: 0,
    });
  if (pathname.endsWith("/cover")) return new Response(new Blob(["x"]));
  if (method === "GET" && pathname.endsWith("/trial"))
    return Response.json([{ view: "same", result: "same", source: "other", items: lists.same }]);
  if (method === "GET") {
    const view = searchParams.get("view") as keyof Lists;
    const from = Number(searchParams.get("offset"));
    const views = Object.fromEntries(Object.entries(lists).map(([k, v]) => [k, v.length]));
    return Response.json({
      items: lists[view].slice(from, from + 20),
      total: lists[view].length,
      views,
      counts: [{ view: "check", result: "zero", source: "other", count: 1 }],
      bulk: { number: 0, stopped: false },
      all: true,
      trial: 0,
      scanned: true,
      ...page,
    });
  }
  if (refuse) return Response.json({ error: "x", code: refuse }, { status: 409 });
  if (method === "PUT") return new Response(null, { status: 204 });
  if (pathname.endsWith("/resume")) return Response.json({ number: 2, stopped: false });
  const all = Object.values(lists).flat();
  const ids = pathname.endsWith("video-info/accept")
    ? ((calls.at(-1)?.body?.items ?? []) as { id: string }[]).map((i) => i.id)
    : [pathname.split("/").at(-2)];
  const state = pathname.endsWith("/accept") ? "accepted" : "rejected";
  const items = all.filter((i) => ids.includes(i.id)).map((i) => ({ ...i, state, undo: true }));
  for (const k of Object.keys(lists) as (keyof Lists)[])
    lists[k] = lists[k].filter((i) => !ids.includes(i.id));
  return Response.json({ items, bulk: { number: 0, stopped: false } });
};

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  lists = {
    same: [item(1), item(2)],
    check: [item(3, { verdict: yellow })],
    different: [item(4, { verdict: { ...red, reasons: [...red.reasons] }, others: ["300ABC-4"] })],
    none: [item(5, { id: "", none: "missing", verdict: undefined })],
    accepted: [item(6, { state: "accepted", verdict: { result: "same" }, marks: ["oddhead"] })],
  };
  page = {};
  calls = [];
  refuse = hold = undefined;
  old = false;
  vi.stubGlobal("fetch", answer);
  vi.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
  URL.createObjectURL = () => "blob:x";
  URL.revokeObjectURL = () => {};
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});
function Screen() {
  const route = useRoute();
  return route.name === "admin" ? <Admin {...route} /> : null;
}
const open = async (rest = "") => {
  history.replaceState(null, "", `#/admin?server=self&focus=video-info${rest}`);
  render(<Screen />, root);
  await vi.waitFor(() => expect(root.querySelector(".video-info nav")).toBeTruthy());
  await vi.waitFor(() => expect(root.textContent).not.toContain("読み込み中"));
};
const all = (label: string) =>
  [...root.querySelectorAll<HTMLElement>("button, input, summary")].filter(
    (e) => e.getAttribute("aria-label") === label || e.textContent?.trim() === label,
  );
const click = async (label: string) => {
  await vi.waitFor(() => expect(all(label).length, label).toBeGreaterThan(0));
  all(label)[0]?.click();
};
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const sent = () => calls.filter((c) => c.method !== "GET");
const boxes = () => [
  ...root.querySelectorAll<HTMLInputElement>('.video-info-row input[type="checkbox"]'),
];

it("starts with nothing chosen, and accepts a page together only where that is offered", async () => {
  await open();
  expect(boxes().map((b) => b.checked)).toEqual([false, false]);
  expect(all("選んだ 2 件を採用する")).toHaveLength(0);
  await click("この画面の作品を全部選ぶ");
  await click("選んだ 2 件を採用する");
  await says("2 件を採用しました。");
  expect(sent()).toEqual([
    {
      url: "http://localhost:3000/api/v1/admin/video-info/accept",
      method: "POST",
      body: {
        items: [
          { id: "i1", version: "v1", each: false },
          { id: "i2", version: "v2", each: false },
        ],
        number: 0,
      },
    },
  ]);
  expect(document.activeElement?.textContent).toBe("2 件を採用しました。");
  expect(document.title).not.toContain("架空の題名");
  await click("「ABC-1」を元に戻す");
  await vi.waitFor(() => expect(sent().at(-1)?.url).toContain("/i1/undo"));
});

it("asks for each work of the second list, and to open those of the third", async () => {
  await open("&view=check");
  expect(all("この画面の作品を全部選ぶ")).toHaveLength(0);
  await click("「ABC-3」を選ぶ");
  await click("選んだ 1 件を採用する");
  await vi.waitFor(() =>
    expect(sent()[0]?.body?.items).toEqual([{ id: "i3", version: "v3", each: true }]),
  );
  render(null, root);
  await open("&view=different");
  expect(boxes()).toHaveLength(0);
  expect(all("この1件を採用する")).toHaveLength(0);
  await click("「ABC-4」を開いて確かめる");
  await says("番号の違う作品に、同じ ID が付いている");
  await says("300ABC-4");
  await click("この1件を採用する");
  await vi.waitFor(() =>
    expect(sent().at(-1)).toMatchObject({
      url: "http://localhost:3000/api/v1/admin/video-info/i4/accept",
      body: { version: "v4", number: 0 },
    }),
  );
});

it("says why nothing changed, and reads the list again without the choice", async () => {
  await open();
  refuse = "changed";
  await click("「ABC-1」を選ぶ");
  const before = calls.filter((c) => c.url.includes("view=same")).length;
  await click("選んだ 1 件を採用する");
  await says("画面を開いた後に変わった");
  await vi.waitFor(() =>
    expect(calls.filter((c) => c.url.includes("view=same")).length).toBeGreaterThan(before),
  );
  await vi.waitFor(() => expect(boxes().map((b) => b.checked)).toEqual([false, false]));
});

it("asks for the reason to take one off, and tells what a wrong one stops", async () => {
  await open("&view=accepted");
  await says("先頭の数字が、同じ英字の作品の多くと違う");
  await click("「ABC-6」を外す");
  expect(sent()).toHaveLength(0);
  await click("違う作品だった（まとめて採用も止める）");
  await says("まとめて採用を止めました");
  expect(sent()[0]).toMatchObject({ body: { version: "v6", wrong: true } });
  page = { bulk: { number: 1, stopped: true } };
  render(null, root);
  await open();
  await says("違う作品が見つかったので、まとめて採用を止めています");
  expect(boxes()).toHaveLength(0);
  expect(all("この画面の作品を全部選ぶ")).toHaveLength(0);
  await click("「ABC-1」を開いて確かめる");
  await vi.waitFor(() => expect(all("この1件を採用する")).toHaveLength(1));
  await click("まとめて採用を再開する");
  await vi.waitFor(() => expect(sent().at(-1)?.body).toEqual({ number: 1 }));
});

it("offers only chosen works during the trial", async () => {
  page = { all: false, trial: 4 };
  lists.same = [item(1, { trial: true }), item(2), item(7)];
  await open();
  expect(boxes()).toHaveLength(1);
  await click("「ABC-2」を開いて確かめる");
  await says("試しの間は、選んだ作品だけを採用できます。");
  expect(all("この1件を採用する")).toHaveLength(0);
  const offered = () => [
    ...root.querySelectorAll<HTMLInputElement>('.video-info details input[type="checkbox"]'),
  ];
  await vi.waitFor(() => expect(offered()).toHaveLength(2));
  offered()[0]?.click();
  await vi.waitFor(() => expect(offered()[1]?.disabled).toBe(true)); // one place is left
  await click("選んだ 1 件を試す");
  await vi.waitFor(() => expect(sent()[0]?.body).toEqual({ items: [{ id: "i2", version: "v2" }] }));
  await says("1 件を試しに選びました。");
  await click("試しを終える…");
  expect(sent()).toHaveLength(1);
  await click("試しを終える");
  await vi.waitFor(() => expect(sent()[1]?.body).toEqual({ all: true }));
});

it("plays without touching the position or the address", async () => {
  localStorage.setItem("mmv.position.waiting", "kept");
  const stored = JSON.stringify(localStorage);
  await open();
  const address = location.href;
  await click("「ABC-1」を再生して確かめる");
  await vi.waitFor(() => expect(root.querySelector("video")?.getAttribute("src")).toBe("/stream"));
  const video = root.querySelector("video") as HTMLVideoElement;
  expect(video.muted).toBe(true);
  for (const event of ["play", "timeupdate", "seeked", "pause", "ended"])
    video.dispatchEvent(new Event(event));
  dispatchEvent(new Event("pagehide"));
  await click("再生を閉じる");
  await vi.waitFor(() => expect(root.querySelector("video")).toBeNull());
  expect(video.hasAttribute("src")).toBe(false);
  expect(calls.filter((c) => c.url.includes("position"))).toEqual([]);
  expect(JSON.stringify(localStorage)).toBe(stored);
  expect(location.href).toBe(address);
});

it("starts nothing from an answer that comes after closing or after the right is gone", async () => {
  let release = () => {};
  hold = new Promise((resolve) => {
    release = resolve;
  });
  await open();
  await click("「ABC-1」を再生して確かめる");
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/ticket"))).toBe(true));
  saveServers([{ ...DEFAULT_SERVER, token: "viewer" }]);
  release();
  await new Promise((r) => setTimeout(r, 20));
  expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
  expect(root.querySelector("video")).toBeNull();
});

it("shows nothing of an administrator once the connection is a viewer's", async () => {
  await open();
  await says("架空の題名 1");
  vi.stubGlobal("fetch", async () => Response.json({ running: false, admin: false }));
  saveServers([{ ...DEFAULT_SERVER, token: "viewer" }]);
  await vi.waitFor(() => expect(root.textContent).not.toContain("架空の題名"));
  expect(root.querySelector(".video-info")).toBeNull();
});

it("asks for covers only on a device where they are on", async () => {
  const covers = () => calls.filter((c) => c.url.endsWith("/cover"));
  await open();
  await new Promise((r) => setTimeout(r, 20));
  expect(covers()).toEqual([]);
  root.querySelector<HTMLInputElement>(".video-cover-setting input")?.click();
  await vi.waitFor(() => expect(covers()).toHaveLength(2));
  await vi.waitFor(() => expect(root.querySelectorAll(".video-cover img")).toHaveLength(2));
});

it("shows names as text, and turns pages in place", async () => {
  lists.same = Array.from({ length: 21 }, (_, n) => item(n + 100, { title: "<img src=x>" }));
  writePreference("videoCovers", false);
  await open("&page=9"); // past the end
  await vi.waitFor(() => expect(location.hash).toContain("page=2"));
  await says("ABC-120");
  expect(root.querySelector(".video-info img")).toBeNull();
  const length = history.length;
  root.querySelector<HTMLButtonElement>('[aria-label="前のページ"]')?.click();
  await vi.waitFor(() => expect(boxes()).toHaveLength(20));
  expect(location.hash).toBe("#/admin?server=self&focus=video-info");
  expect(history.length).toBe(length);
});

it("says so when the server is older", async () => {
  old = true;
  history.replaceState(null, "", "#/admin?server=self&focus=video-info");
  render(<Screen />, root);
  await says("このサーバーは、動画の情報の確認に対応していません。");
});
