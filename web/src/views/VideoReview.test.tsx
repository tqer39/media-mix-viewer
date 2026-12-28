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
let admin = true;
/** Refuses requests: with a status, or like a lost connection (0). */
let deny: (url: string, method: string) => number | undefined = () => undefined;
/** Keeps answers that were already made. */
let late: Promise<void> | undefined;

const answer = async (url: string, init: RequestInit = {}) => {
  const method = init.method ?? "GET";
  calls.push({ url, method, body: init.body ? JSON.parse(String(init.body)) : undefined });
  const { pathname, searchParams } = new URL(url, "http://x");
  const status = deny(pathname, method);
  if (status === 0) throw new TypeError("no connection");
  if (status) return Response.json({ error: "x" }, { status });
  if (pathname.endsWith("/scan")) return Response.json({ running: false, admin });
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
    const slow = late;
    const views = Object.fromEntries(Object.entries(lists).map(([k, v]) => [k, v.length]));
    const response = Response.json({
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
    await slow;
    return response;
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
  admin = true;
  deny = () => undefined;
  late = undefined;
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

it.each([
  ["accepting", 403, "/accept", () => click("選んだ 2 件を採用する")],
  ["accepting", 401, "/accept", () => click("選んだ 2 件を採用する")],
  ["the list", 403, "/video-info", () => click("この1件を採用する")],
  ["the reading", 403, "/read", () => click("情報ファイルを読む")],
  ["a playback", 403, "/ticket", () => click("「ABC-2」を再生して確かめる")],
] as const)("closes everything when %s is refused with %i", async (_, status, path, act) => {
  writePreference("videoCovers", true);
  lists.same = [item(1), item(2), item(3)];
  await open();
  // Something of every kind is on the screen: a decision, a choice, covers, a playback.
  await click("「ABC-1」を開いて確かめる");
  await click("この1件を採用する");
  await says("採用しました。");
  await vi.waitFor(() => expect(boxes().map((b) => b.disabled)).toEqual([false, false]));
  await click("「ABC-3」を再生して確かめる");
  await vi.waitFor(() => expect(root.querySelector("video")?.getAttribute("src")).toBe("/stream"));
  await vi.waitFor(() => expect(root.querySelectorAll(".video-cover img")).toHaveLength(3));
  await click("「ABC-2」を開いて確かめる");
  await click("この画面の作品を全部選ぶ");
  await vi.waitFor(() => expect(all("選んだ 2 件を採用する")).toHaveLength(1));

  admin = false;
  deny = (url) => (url.endsWith(path) ? status : undefined);
  const scans = calls.filter((c) => c.url.endsWith("/scan")).length;
  await act();
  await says("サーバーが管理の操作を断った");
  // The right is asked for again.
  await vi.waitFor(() =>
    expect(calls.filter((c) => c.url.endsWith("/scan")).length).toBeGreaterThan(scans),
  );
  const gone = () => {
    expect(root.querySelector(".video-info, video, img")).toBeNull();
    expect(root.textContent).not.toMatch(/架空の題名|ABC-|件|もう一度押して/);
  };
  await vi.waitFor(gone);
  await new Promise((r) => setTimeout(r, 20));
  gone();
});

it("brings nothing back with answers that come after the refusal", async () => {
  await open();
  let release = () => {};
  late = hold = new Promise((resolve) => {
    release = resolve;
  });
  // Under way: another list and a playback.
  await click("「ABC-1」を再生して確かめる");
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/ticket"))).toBe(true));
  location.hash = "#/admin?server=self&focus=video-info&view=check";
  await vi.waitFor(() => expect(calls.some((c) => c.url.includes("view=check"))).toBe(true));
  // The rights are not known yet when the answers come.
  deny = (url) => (url.endsWith("/read") ? 403 : undefined);
  await click("情報ファイルを読む");
  await says("サーバーが管理の操作を断った");
  release();
  await new Promise((r) => setTimeout(r, 30));
  expect(root.querySelector(".video-info, video")).toBeNull();
  expect(root.textContent).not.toMatch(/架空の題名|ABC-/);
  expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
  // Still an administrator: it opens again when a person asks for it, not by itself.
  deny = () => undefined;
  late = hold = undefined;
  await click("動画の情報を開き直す");
  await says("架空の題名 3");
  expect(boxes().map((b) => b.checked)).toEqual([false]);
});

it("closes for a device that was cut off, and stays closed when late answers come", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: `mmvd_${"a".repeat(43)}` }]);
  writePreference("videoCovers", true);
  await open();
  await click("この画面の作品を全部選ぶ");
  await vi.waitFor(() => expect(all("選んだ 2 件を採用する")).toHaveLength(1));
  let release = () => {};
  late = hold = new Promise((resolve) => {
    release = resolve;
  });
  await click("「ABC-1」を再生して確かめる");
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/ticket"))).toBe(true));
  location.hash = "#/admin?server=self&focus=video-info&view=check";
  await vi.waitFor(() => expect(calls.some((c) => c.url.includes("view=check"))).toBe(true));
  // Cut off from another device: from now on the server knows this token no more.
  deny = () => 401;
  await click("情報ファイルを読む");
  const gone = () => {
    expect(root.querySelector(".video-info, video, img")).toBeNull();
    expect(root.textContent).not.toMatch(/架空の題名|ABC-/);
  };
  await vi.waitFor(gone);
  release();
  await new Promise((r) => setTimeout(r, 30));
  gone();
  expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
});

it("sends a choice once, and waits until the list was read again", async () => {
  await open();
  refuse = "changed";
  await click("この画面の作品を全部選ぶ");
  await vi.waitFor(() => expect(all("選んだ 2 件を採用する")).toHaveLength(1));
  deny = (url, method) => (method === "GET" && url.endsWith("/video-info") ? 0 : undefined);
  const button = all("選んだ 2 件を採用する")[0];
  for (let i = 0; i < 5; i++) button?.click(); // a held Enter
  await says("一覧を読み直せていないので、操作を止めています。");
  button?.click();
  expect(root.textContent).not.toContain("一覧を読み直しました。");
  expect(all("選んだ 2 件を採用する")).toHaveLength(0);
  expect(boxes().map((b) => [b.checked, b.disabled])).toEqual([
    [false, true],
    [false, true],
  ]);
  await click("この画面の作品を全部選ぶ");
  await click("「ABC-1」を開いて確かめる");
  await click("この1件を採用する");
  await new Promise((r) => setTimeout(r, 20));
  expect(sent()).toHaveLength(1);
  deny = () => undefined;
  refuse = undefined;
  await click("再試行");
  await says("一覧を読み直しました。");
  await vi.waitFor(() => expect(boxes()[0]?.disabled).toBe(false));
  await click("この画面の作品を全部選ぶ");
  await click("選んだ 2 件を採用する");
  await says("2 件を採用しました。");
  expect(sent()).toHaveLength(2);
});

it("goes to the top of the next works after accepting a page, not after a single one", async () => {
  lists.same = Array.from({ length: 24 }, (_, n) => item(n + 100));
  const seen: string[] = [];
  Element.prototype.scrollIntoView = function () {
    seen.push(this.className);
  };
  await open();
  seen.length = 0;
  await click("「ABC-100」を開いて確かめる");
  await click("この1件を採用する");
  await says("採用しました。");
  await vi.waitFor(() => expect(root.textContent).not.toContain("架空の題名 100架空"));
  await vi.waitFor(() => expect(boxes()[0]?.disabled).toBe(false));
  expect(seen).toEqual([]);
  await click("この画面の作品を全部選ぶ");
  await click("選んだ 20 件を採用する");
  await vi.waitFor(() => expect(seen).toEqual(["video-info-top"]));
  expect(boxes()).toHaveLength(3);
  await click("いま決めた 21 件を見る");
  expect(document.activeElement?.getAttribute("aria-label")).toBe("いま決めた作品");
  expect(document.activeElement?.querySelector("details")?.open).toBe(true);
});

/** Presses with a pointer what is at a place now. */
const press = (label: string, x = 100, y = 100, at = 0) => {
  const on = all(label)[at];
  expect(on, label).toBeTruthy();
  on?.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1, clientX: x, clientY: y }));
};
const settled = () =>
  vi.waitFor(() => expect(root.querySelector(".video-info-row [aria-disabled]")).toBeNull());

it("keeps accepting at a place of its own, before anything is chosen", async () => {
  await open();
  const accept = all("選んだ 0 件を採用する")[0];
  expect(accept?.getAttribute("aria-disabled")).toBe("true");
  accept?.click();
  const buttons = () => [...root.querySelectorAll(".video-info-buttons button")];
  const before = buttons();
  press("この画面の作品を全部選ぶ");
  press("この画面の作品を全部選ぶ");
  await vi.waitFor(() => expect(accept?.textContent).toBe("選んだ 2 件を採用する"));
  expect(buttons()).toEqual(before);
  expect(accept?.hasAttribute("aria-disabled")).toBe(false);
  expect(sent()).toEqual([]);
  accept?.click();
  await says("2 件を採用しました。");
  expect(sent()).toHaveLength(1);
});

it("sends nothing about the work that takes the place of the one pressed", async () => {
  lists.accepted = [6, 7, 8].map((n) =>
    item(n, { state: "accepted", undo: true, verdict: { result: "same" } }),
  );
  await open("&view=accepted");
  press("「ABC-6」を元に戻す");
  await says("元に戻しました。");
  await vi.waitFor(() => expect(all("「ABC-7」を元に戻す")).toHaveLength(1));
  await settled();
  // However long it takes, and with a finger that is not still.
  for (const by of [0, 5, 24]) press("「ABC-7」を元に戻す", 100 + by);
  // Neither of these is a person going on to something else.
  dispatchEvent(new WheelEvent("wheel", { deltaY: 1 }));
  press("「ABC-7」を元に戻す", 100, 110);
  for (const key of ["Shift", "Control", "Alt", "Meta"]) {
    dispatchEvent(new KeyboardEvent("keydown", { key }));
    press("「ABC-7」を元に戻す", 100, 110);
  }
  await says("元に戻しました。同じ場所で続けて押した分は、送っていません。");
  expect(sent()).toHaveLength(1);
  dispatchEvent(new MouseEvent("pointermove", { clientX: 124, clientY: 100 }));
  press("「ABC-7」を元に戻す");
  expect(sent()).toHaveLength(1);
  dispatchEvent(new MouseEvent("pointermove", { clientX: 160, clientY: 100 }));
  press("「ABC-7」を元に戻す");
  await vi.waitFor(() => expect(sent()).toHaveLength(2));
  await vi.waitFor(() => expect(root.textContent).not.toContain("同じ場所で続けて"));
});

it("takes the same point for another place once what was pressed was scrolled away", async () => {
  let page = 0;
  vi.spyOn(window, "scrollY", "get").mockImplementation(() => page);
  await open("&view=check");
  const pressed = all("「ABC-3」を開いて確かめる")[0] as HTMLElement;
  const fixed = vi.spyOn(pressed, "getBoundingClientRect");
  fixed.mockImplementation(() => new DOMRect(0, 100));
  press("「ABC-3」を開いて確かめる");
  await vi.waitFor(() => expect(all("この1件を採用する")).toHaveLength(1));
  const scroll = (to: number) => {
    dispatchEvent(new WheelEvent("wheel"));
    page = to;
    dispatchEvent(new Event("scroll"));
  };
  scroll(300); // the page goes by, and what was pressed stays
  press("この1件を採用する");
  await says("同じ場所で続けて押した分は、送っていません。");
  fixed.mockImplementation(() => new DOMRect(0, 100 - page));
  scroll(24);
  press("この1件を採用する");
  expect(sent()).toEqual([]);
  scroll(25);
  press("この1件を採用する");
  await says("採用しました。");
  expect(sent()).toHaveLength(1);
});

it("does not take a work off with the press that asked for the reason", async () => {
  await open("&view=accepted");
  press("「ABC-6」を外す");
  await vi.waitFor(() => expect(all("ほかの理由")).toHaveLength(1));
  press("違う作品だった（まとめて採用も止める）");
  press("ほかの理由");
  await says("同じ場所で続けて押した分は、送っていません。");
  expect(sent()).toEqual([]);
  press("ほかの理由", 300);
  await says("外しました。");
  expect(sent()).toHaveLength(1);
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
