// The states that lie inside a screen: each survives a reload and answers to back and
// forward, opening one starts nothing, and what is unsaved stays as it was.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { settleAddress, settled } from "./address";
import { RoutedViews } from "./main";
import { closeMedia, openMedia } from "./media";
import { guardLeaving } from "./router";
import { DEFAULT_SERVER, saveServers } from "./servers";
import { openSettings } from "./shortcuts";
import { Dock } from "./views/Dock";

const root = document.createElement("div");
const BOOK = {
  id: "b1",
  seriesId: "s1",
  seriesTitle: "Series",
  title: "Volume 1",
  pageCount: 60,
  progress: null,
  pages: Array.from({ length: 60 }, () => ({ width: 10, height: 15 })),
  segments: [],
  settings: { shift: false, singlePages: [] },
};
const GROUPS = [
  { id: "g1", name: "Alpha", kind: "tag", tagKind: "content", count: 1 },
  { id: "g2", name: "Beta", kind: "tag", tagKind: "original", count: 1 },
  { id: "g3", name: "Alphabet", kind: "tag", tagKind: "original", count: 1 },
];
const KINDS = [
  { id: "content", label: "内容" },
  { id: "original", label: "原作" },
];
const WORKS = ["w1", "w2"].map((id) => ({
  id,
  title: `Clip ${id}`,
  tracks: [{ id: `${id}-t`, name: `${id}.mp4`, mime: "video/mp4" }],
}));
let calls: { url: string; method: string }[];
let missing: string[];
let token: string | undefined;
let admin: boolean;
let unguard = () => {};

beforeEach(() => {
  document.body.append(root);
  calls = [];
  missing = [];
  token = undefined;
  admin = false;
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("scrollTo", vi.fn());
  for (const method of ["load", "pause"] as const)
    vi.spyOn(HTMLMediaElement.prototype, method).mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    calls.push({ url, method: init.method ?? "GET" });
    if (token && new Headers(init.headers).get("Authorization") !== `Bearer ${token}`)
      return new Response(null, { status: 401 });
    if (missing.some((part) => url.endsWith(part))) return new Response(null, { status: 404 });
    if (url.includes("/series?"))
      return Response.json([{ id: "s1", title: "Series", bookCount: 1, books: [BOOK] }], {
        headers: { "X-Total-Count": "200" },
      });
    if (url.endsWith("/series/s1"))
      return Response.json({ id: "s1", title: "Series", bookCount: 1, books: [BOOK] });
    if (url.includes("/facets?"))
      return Response.json(
        Array.from({ length: 200 }, (_, i) => ({ name: `Name ${i}`, books: 1, frequency: 0 })),
      );
    const work = WORKS.find((w) => url.endsWith(`/playback/${w.id}`));
    if (work) return Response.json(work);
    if (url.endsWith("/playback")) return Response.json(WORKS);
    if (url.endsWith("/position")) return Response.json({ trackId: "", seconds: 0, revision: "" });
    if (url.endsWith("/ticket")) return Response.json({ url: "/stream" });
    if (url.endsWith("/books/b1")) return Response.json(BOOK);
    if (url.endsWith("/links")) return Response.json({ works: [], admin: false });
    if (url.endsWith("/scan")) return Response.json({ running: false, admin });
    if (url.endsWith("/library-owner")) return Response.json({ state: "ok", places: [] });
    if (url.includes("/admin/hidden?"))
      return Response.json([], { headers: { "X-Total-Count": "200" } });
    if (url.endsWith("/groups")) return Response.json(GROUPS);
    if (url.includes("kinds")) return Response.json(KINDS);
    if (url.includes("/metadata"))
      return Response.json({ version: "v", missing: [], items: [], held: [] });
    if (url.includes("/suggestions")) return Response.json({ open: [], accepted: [], hidden: [] });
    return Response.json([]);
  });
});
afterEach(async () => {
  render(null, root);
  unguard();
  unguard = () => {};
  await new Promise((resolve) => setTimeout(resolve, 20));
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

/** Draws the page as loading this address does; the entry keeps its state, as on a reload. */
async function reload(hash = location.hash, state: unknown = history.state) {
  render(null, root);
  history.replaceState(state, "", hash);
  settleAddress();
  const listen = vi.spyOn(window, "addEventListener");
  render(
    <>
      <RoutedViews />
      <Dock />
    </>,
    root,
  );
  await vi.waitFor(() =>
    expect(listen.mock.calls.filter(([type]) => type === "hashchange").length).toBeGreaterThan(2),
  );
  listen.mockRestore();
}
const open = (hash: string) => reload(hash, null);
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const at = (hash: string) => vi.waitFor(() => expect(location.hash).toBe(hash));
const find = <T extends Element = HTMLElement>(selector: string) => {
  const el = root.querySelector<T>(selector);
  if (!el) throw new Error(selector);
  return el;
};
const button = (name: string, within = "") => {
  const el = Array.from(root.querySelectorAll<HTMLElement>(`${within} button`)).find(
    (b) => (b.getAttribute("aria-label") ?? b.textContent)?.trim() === name,
  );
  if (!el) throw new Error(name);
  return el;
};
const type = (selector: string, value: string) => {
  const input = find<HTMLInputElement>(selector);
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
};
const pressEscape = () =>
  window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
const writes = () => calls.filter((c) => c.method !== "GET");

const TAGS = "#/tags?server=self&kind=tag";
const names = () =>
  Array.from(root.querySelectorAll(".group-options button strong"), (b) =>
    b.previousSibling?.previousSibling?.textContent?.trim(),
  );
const shows = (...expected: string[]) => vi.waitFor(() => expect(names()).toEqual(expected));

it("keeps the search for a tag in the URL without filling the history", async () => {
  await open(TAGS);
  await vi.waitFor(() => expect(names()).toHaveLength(3));
  const before = history.length;
  for (const text of ["a", "al", "alp", "alpha"]) type(".groups input[type=search]", text);
  await shows("Alpha", "Alphabet");
  expect(location.hash).toBe(`${TAGS}&find=alpha`);
  expect(history.length).toBe(before);
  const search = find(".groups input[type=search]");
  // A category is a condition: back undoes it, and the search stays.
  const select = find<HTMLSelectElement>('[aria-label="種類で絞り込み"]');
  select.value = "original";
  select.dispatchEvent(new Event("change"));
  await shows("Alphabet");
  expect(location.hash).toBe(`${TAGS}&category=original&find=alpha`);
  expect(history.length).toBe(before + 1);
  expect(find(".groups input[type=search]")).toBe(search); // not rebuilt while typing
  await reload();
  await shows("Alphabet");
  expect(find<HTMLInputElement>(".groups input[type=search]").value).toBe("alpha");
  history.back();
  await shows("Alpha", "Alphabet");
  history.forward();
  await shows("Alphabet");
  // Choosing one keeps both; its page starts over.
  button("原作 Alphabet 1", ".group-options").click();
  await at("#/tags?server=self&kind=tag&group=g3&category=original&find=alpha");
  expect(writes()).toEqual([]);
});

it("drops an unknown category and keeps typing when the browser refuses the change", async () => {
  await open(`${TAGS}&category=nope&find=beta`);
  await shows("Beta");
  await at(`${TAGS}&find=beta`);
  vi.spyOn(history, "replaceState").mockImplementation(() => {
    throw new DOMException("too many", "SecurityError");
  });
  type(".groups input[type=search]", "alphabet");
  await shows("Alphabet");
  expect(find<HTMLInputElement>(".groups input[type=search]").value).toBe("alphabet");
});

const pages = () => find(".page-list > p[aria-live]").textContent;
const listsPages = (text: string) =>
  vi.waitFor(() =>
    expect(root.querySelector(".page-list > p[aria-live]")?.textContent).toContain(text),
  );

it("keeps the place in the list of pages in the URL, and unsaved input with it", async () => {
  admin = true;
  await open("#/s/self/book/b1");
  await listsPages("1〜24");
  await vi.waitFor(() => button("コレクションを編集").click());
  await vi.waitFor(() => expect(root.querySelector('.groups [aria-label="名前"]')).toBeTruthy());
  type('.groups [aria-label="名前"]', "Unsaved");
  const field = find<HTMLInputElement>('.groups [aria-label="名前"]');
  button("次へ", ".page-list").click();
  await at("#/s/self/book/b1?at-page=25");
  await listsPages("25〜48");
  button("次へ", ".page-list").click();
  await listsPages("49〜60");
  history.back();
  await listsPages("25〜48");
  history.back();
  await listsPages("1〜24");
  history.forward();
  await listsPages("25〜48");
  // The screen was never rebuilt.
  expect(find('.groups [aria-label="名前"]')).toBe(field);
  expect(field.value).toBe("Unsaved");
  await reload();
  await listsPages("25〜48");
  // The page picked for reading is where the list stands on the way back.
  find('a[aria-label="30 ページから読む"]').click();
  await vi.waitFor(() => expect(location.hash).toContain("/read/b1?p=30"));
  history.back();
  await at("#/s/self/book/b1?at-page=30");
  await vi.waitFor(() =>
    expect(find('.page-grid [aria-current="page"]').getAttribute("aria-label")).toBe(
      "30 ページから読む",
    ),
  );
});

it("moves a place past the last page into range", async () => {
  const before = history.length;
  await open("#/s/self/book/b1?edit=pages&at-page=999");
  await listsPages("49〜60");
  await at("#/s/self/book/b1?edit=pages&at-page=60");
  expect(history.length).toBe(before);
  expect(pages()).toContain("60");
});

it("opens a part of settings, and Esc still leads back to where settings came from", async () => {
  await open("#/more");
  openSettings();
  await vi.waitFor(() => expect(root.querySelector(".server-form input")).toBeTruthy());
  type(".server-form input", "Unsaved name");
  const before = history.length;
  const link = (part: string) =>
    find<HTMLAnchorElement>(`.section-links a[href="#/settings/${part}"]`);
  link("keys").click();
  await at("#/settings/keys");
  await vi.waitFor(() =>
    expect(document.activeElement?.textContent).toBe("キーボードショートカット"),
  );
  expect(link("keys").getAttribute("aria-current")).toBe("page");
  link("servers").click();
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("接続先"));
  await at("#/settings/servers");
  expect(history.length).toBe(before);
  // The list of audio and video over settings closes; the part stays.
  openMedia("list");
  await says("Clip w1");
  link("keys").click();
  await vi.waitFor(() => expect(listed()).toBeNull());
  await at("#/settings/keys");
  // What was typed is neither lost nor saved.
  expect(find<HTMLInputElement>(".server-form input").value).toBe("Unsaved name");
  expect(find(".server-form").dataset.dirty).toBe("yes");
  pressEscape();
  await at("#/more");
});

it("leaves settings with one step back, however many parts were seen", async () => {
  await open("#/more");
  openSettings();
  await vi.waitFor(() => expect(root.querySelector(".section-links")).toBeTruthy());
  for (const part of ["keys", "servers", "playback", "phone", "keys"]) {
    find<HTMLAnchorElement>(`.section-links a[href="#/settings/${part}"]`).click();
    await at(`#/settings/${part}`);
  }
  history.back();
  await at("#/more");
  history.forward();
  await at("#/settings/keys"); // the address kept the last one
  await vi.waitFor(() => expect(find(".section-links [aria-current]").textContent).toBe("キー"));
});

it("opens a part of settings directly", async () => {
  await open("#/settings/playback");
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("再生"));
  pressEscape();
  await at("#/");
});

it("does not lead back to a reader whose connection changed in settings", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "a" }]);
  await open("#/s/self/read/b1");
  await vi.waitFor(() => expect(root.querySelector(".reader")).toBeTruthy());
  openSettings();
  await vi.waitFor(() => expect(root.querySelector(".section-links")).toBeTruthy());
  openMedia("list");
  await at("#/settings?media=list");
  saveServers([{ ...DEFAULT_SERVER, token: "b" }]);
  await vi.waitFor(() => expect(root.querySelector(".reader")).toBeNull());
  history.back();
  await at("#/settings");
  await new Promise((resolve) => setTimeout(resolve, 30));
  pressEscape();
  await at("#/");
});

const listed = () => root.querySelector(".catalog");

it("opens the list and a work of it by URL, and plays nothing", async () => {
  await open("#/more?media=list");
  await says("Clip w2");
  await vi.waitFor(() =>
    expect(find(".app-nav button").getAttribute("aria-expanded")).toBe("true"),
  );
  await open("#/more?media=self~w2");
  await says("続きから再生");
  expect(find(".catalog h2").textContent).toContain("Clip w2");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(writes()).toEqual([]);
  expect(calls.some((c) => c.url.endsWith("/position"))).toBe(false);
  expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
  expect(find<HTMLVideoElement>("video").hasAttribute("src")).toBe(false);
  // Closing an address opened from outside stays on the screen.
  const before = history.length;
  button("閉じる", ".catalog").click();
  await at("#/more");
  await vi.waitFor(() => expect(listed()).toBeNull());
  expect(history.length).toBe(before);
});

it("goes through list and work with back and forward, over the same screen", async () => {
  await open("#/s/self/book/b1");
  await listsPages("1〜24");
  const screen = find("main");
  button("音声・動画", ".app-nav").click();
  await at("#/s/self/book/b1?media=list");
  await says("Clip w1");
  button("Clip w1", ".catalog").click();
  await at("#/s/self/book/b1?media=self~w1");
  await says("続きから再生");
  history.back();
  await at("#/s/self/book/b1?media=list");
  await vi.waitFor(() => expect(root.querySelector(".catalog select")).toBeTruthy());
  history.forward();
  await says("続きから再生");
  await reload();
  await says("続きから再生");
  // Esc closes the whole list at once, also when pressed twice in a row.
  pressEscape();
  pressEscape();
  await at("#/s/self/book/b1");
  await vi.waitFor(() => expect(listed()).toBeNull());
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(location.hash).toBe("#/s/self/book/b1");
  expect(screen.isConnected).toBe(false); // by the reload above
  const now = find("main");
  openMedia("list");
  await vi.waitFor(() => expect(listed()).toBeTruthy());
  closeMedia();
  await vi.waitFor(() => expect(listed()).toBeNull());
  expect(find("main")).toBe(now);
});

it("keeps the search, the order and the closed formats of the list in the URL", async () => {
  const [first] = WORKS;
  if (!first) throw new Error("works");
  const list = [
    { ...first, id: "w1", displayTitle: "架空の山", code: "ABC-2" },
    { ...first, id: "w2", displayTitle: "架空の海", code: "ABC-10" },
    { ...first, id: "w3", title: "PQR321", tracks: [{ id: "t", name: "pqr321.mkv", mime: "" }] },
  ];
  const before = globalThis.fetch;
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) =>
    url.endsWith("/playback") ? Promise.resolve(Response.json(list)) : before(url, init),
  );
  const rows = () =>
    Array.from(root.querySelectorAll(".catalog .entryName b"), (b) => b.textContent);
  const lists = (...names: string[]) => vi.waitFor(() => expect(rows()).toEqual(names));
  await open("#/s/self/book/b1");
  await listsPages("1〜24");
  button("音声・動画", ".app-nav").click();
  await lists("架空の山", "架空の海");
  const start = history.length;

  // Typing changes the entry it began on.
  type(".catalog input[type=search]", "abc1");
  type(".catalog input[type=search]", "abc10");
  await at("#/s/self/book/b1?media=list&media-q=abc10");
  await lists("架空の海");
  expect(history.length).toBe(start);
  await reload();
  await lists("架空の海");
  expect(find<HTMLInputElement>(".catalog input[type=search]").value).toBe("abc10");
  type(".catalog input[type=search]", "");
  await at("#/s/self/book/b1?media=list");

  // A choice is a step of its own.
  const select = find<HTMLSelectElement>(".catalog select[aria-label=並び順]");
  select.value = "title";
  select.dispatchEvent(new Event("change", { bubbles: true }));
  await at("#/s/self/book/b1?media=list&media-sort=title");
  await lists("架空の海", "架空の山");
  button("再生できない形式（1本）", ".catalog").click();
  await at("#/s/self/book/b1?media=list&media-sort=title&media-closed=0");
  await lists("架空の海", "架空の山", "PQR321");
  await reload();
  await lists("架空の海", "架空の山", "PQR321");
  history.back();
  await lists("架空の海", "架空の山");
  history.back();
  await lists("架空の山", "架空の海");
  history.forward();
  await lists("架空の海", "架空の山");

  // The way back from a work leads to the list as it was, and closing passes over it all.
  type(".catalog input[type=search]", "山");
  await lists("架空の山");
  button("架空の山ABC-2", ".catalog").click();
  await says("続きから再生");
  await at("#/s/self/book/b1?media=self~w1");
  button("← 音声・動画の一覧", ".catalog").click();
  await at("#/s/self/book/b1?media=list&media-q=%E5%B1%B1&media-sort=title");
  await lists("架空の山");
  pressEscape();
  await at("#/s/self/book/b1");
  await vi.waitFor(() => expect(listed()).toBeNull());
  // Opening it anew starts without the old search.
  button("音声・動画", ".app-nav").click();
  await at("#/s/self/book/b1?media=list");
  await lists("架空の山", "架空の海");
  expect(writes()).toEqual([]);
  expect(document.title).not.toContain("架空");
});

it("goes on searching when the browser refuses the change of the address", async () => {
  await open("#/more?media=list");
  await says("Clip w2");
  const refuse = vi.spyOn(history, "replaceState").mockImplementation(() => {
    throw new DOMException("too often", "SecurityError");
  });
  try {
    type(".catalog input[type=search]", "w2");
    await vi.waitFor(() => expect(root.querySelectorAll(".catalog .entryName")).toHaveLength(1));
    expect(find<HTMLInputElement>(".catalog input[type=search]").value).toBe("w2");
    expect(location.hash).toBe("#/more?media=list");
  } finally {
    refuse.mockRestore();
  }
});

it("closes the whole list also when the address began with it", async () => {
  await open("#/more?media=list");
  await says("Clip w1");
  button("Clip w1", ".catalog").click();
  await at("#/more?media=self~w1");
  button("閉じる", ".catalog").click();
  await at("#/more");
  await vi.waitFor(() => expect(listed()).toBeNull());
  await new Promise((resolve) => setTimeout(resolve, 30));
  expect(location.hash).toBe("#/more");
});

it("follows a move made before the screens listen", async () => {
  history.replaceState(null, "", "#/more");
  render(<RoutedViews />, root);
  history.replaceState(null, "", "#/admin");
  await says("ライブラリ管理");
});

const OTHER = { ...DEFAULT_SERVER, id: "srv-1", name: "Second", baseUrl: "https://b.example.test" };
const listOf = () => find<HTMLSelectElement>(".catalog select").value;
const asked = (base: string) => calls.filter((c) => c.url === `${base}/api/v1/playback`).length;

it("keeps the connection chosen in the list in the URL", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more");
  button("音声・動画", ".app-nav").click();
  await at("#/more?media=list&media-server=self");
  await says("Clip w1");
  expect(asked(OTHER.baseUrl)).toBe(0);
  const select = find<HTMLSelectElement>(".catalog select");
  select.value = OTHER.id;
  select.dispatchEvent(new Event("change"));
  await at("#/more?media=list&media-server=srv-1");
  await vi.waitFor(() => expect(asked(OTHER.baseUrl)).toBe(1));
  expect(location.hash).not.toMatch(/example|Second/);
  history.back();
  await vi.waitFor(() => expect(listOf()).toBe("self"));
  history.forward();
  await vi.waitFor(() => expect(listOf()).toBe("srv-1"));
  await says("Clip w1");
  button("Clip w1", ".catalog").click();
  await at("#/more?media=srv-1~w1");
  await says("← 音声・動画の一覧");
  button("← 音声・動画の一覧", ".catalog").click();
  await at("#/more?media=list&media-server=srv-1");
  calls = [];
  await reload();
  await says("Clip w1");
  expect(listOf()).toBe("srv-1");
  expect(asked("")).toBe(0);
  expect(writes()).toEqual([]);
  // Closing passes over all of it, and opening again starts where the list was.
  button("閉じる", ".catalog").click();
  await at("#/more");
  await vi.waitFor(() => expect(listed()).toBeNull());
});

it("opens the list again for the connection chosen last", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more?media=list");
  await says("Clip w1");
  const select = find<HTMLSelectElement>(".catalog select");
  select.value = OTHER.id;
  select.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(listOf()).toBe("srv-1"));
  pressEscape();
  await vi.waitFor(() => expect(listed()).toBeNull());
  await at("#/more");
  button("音声・動画", ".app-nav").click();
  await at("#/more?media=list&media-server=srv-1");
});

it("does not list the next connection for an address of the removed first one", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more");
  button("音声・動画", ".app-nav").click();
  await says("Clip w1");
  const kept = location.hash;
  pressEscape();
  await at("#/more");
  saveServers([OTHER]);
  calls = [];
  await open(kept);
  await says("接続先が見つかりません");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(location.hash).toBe(kept);
  expect(calls.filter((c) => c.url.includes("/playback"))).toEqual([]);
  expect(listed()?.textContent).not.toContain("Clip");
});

it("lists the only connection left when it is chosen over a removed one's screen", async () => {
  saveServers([OTHER]);
  await open("#/s/self/book/b1");
  button("音声・動画", ".app-nav").click();
  await vi.waitFor(() => expect(listed()?.textContent).toContain("接続先が見つかりません"));
  choose("srv-1");
  await at("#/s/self/book/b1?media=list&media-server=srv-1");
  await says("Clip w1");
  expect(listOf()).toBe("srv-1");
  expect(asked("")).toBe(0);
});

it("names the connection of the screen below, too", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/s/srv-1/book/b1");
  button("音声・動画", ".app-nav").click();
  await at("#/s/srv-1/book/b1?media=list&media-server=srv-1");
  await vi.waitFor(() => expect(listOf()).toBe("srv-1"));
});

it("still opens the usual list for an address without a connection", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more?media=list");
  await says("Clip w1");
  expect(listOf()).toBe("self");
  expect(asked(OTHER.baseUrl)).toBe(0);
  expect(location.hash).toBe("#/more?media=list");
  await open("#/s/srv-1/book/b1?media=list");
  await vi.waitFor(() => expect(listOf()).toBe("srv-1"));
});

it("never lists another connection in place of a missing one", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more?media=list&media-server=srv-gone");
  await says("接続先が見つかりません");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(calls.filter((c) => c.url.includes("/playback"))).toEqual([]);
  expect(listed()?.textContent).not.toMatch(/Clip|srv-gone/);
  expect(location.hash).toBe("#/more?media=list&media-server=srv-gone");
  const select = find<HTMLSelectElement>(".catalog select");
  expect(select.value).toBe("");
  // Any other can be chosen, the first included.
  select.value = "self";
  select.dispatchEvent(new Event("change"));
  await says("Clip w1");
  expect(location.hash).toBe("#/more?media=list&media-server=self");
  // The same goes for the connection of the screen below.
  calls = [];
  await open("#/s/srv-gone/book/b1?media=list");
  await vi.waitFor(() => expect(listed()?.textContent).toContain("接続先が見つかりません"));
  expect(calls.filter((c) => c.url.includes("/playback"))).toEqual([]);
  // Removing the connection on screen does not switch to another either.
  await open("#/more?media=list&media-server=srv-1");
  await says("Clip w1");
  saveServers([DEFAULT_SERVER]);
  await says("接続先が見つかりません");
  expect(listed()?.textContent).not.toContain("Clip");
});

const choose = (id: string) => {
  const select = find<HTMLSelectElement>(".catalog select");
  select.value = id;
  select.dispatchEvent(new Event("change"));
};
const clip = () => vi.waitFor(() => button("Clip w1", ".catalog").click());
const toList = () => vi.waitFor(() => button("← 音声・動画の一覧", ".catalog").click());
const settle = () => new Promise((resolve) => setTimeout(resolve, 60));

// Each of these comes back to the very address it began with.
it.each<[string, string, () => Promise<void>]>([
  [
    "a work and back to the list",
    "#/more?media=list&media-server=self",
    async () => {
      await clip();
      await toList();
    },
  ],
  [
    "the list and back to the work",
    "#/more?media=self~w1",
    async () => {
      await toList();
      await clip();
    },
  ],
  [
    "another connection and back",
    "#/more?media=list&media-server=self",
    async () => {
      choose("srv-1");
      await vi.waitFor(() => expect(listOf()).toBe("srv-1"));
      choose("self");
    },
  ],
])("closes the list opened by URL after %s", async (_, hash, visit) => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open(hash);
  await vi.waitFor(() => expect(listed()).toBeTruthy());
  await visit();
  await at(hash);
  button("閉じる", ".catalog").click();
  await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
  expect(location.hash).toBe("#/more");
  // And again: nothing is left over from the first time.
  openMedia("list");
  await vi.waitFor(() => expect(listed()).toBeTruthy());
  pressEscape();
  await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
  expect(location.hash).toBe("#/more");
});

it("closes the list opened by an address without a connection after a work", async () => {
  saveServers([DEFAULT_SERVER, OTHER]);
  await open("#/more?media=list");
  await clip();
  await toList();
  await at("#/more?media=list&media-server=self");
  button("閉じる", ".catalog").click();
  await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
  expect(location.hash).toBe("#/more");
});

it("closes the list opened by URL when playing starts from it", async () => {
  await open("#/more?media=list");
  await clip();
  await toList();
  await vi.waitFor(() => button("再生", ".catalog").click());
  await vi.waitFor(() => expect(find("video").getAttribute("src")).toBe("/stream"));
  await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
});

it.each([
  ["back", () => history.back()],
  ["forward", () => history.forward()],
])("can still be closed after %s was pressed while closing", async (_, press) => {
  for (const order of ["after", "before"]) {
    await open("#/admin");
    location.hash = "#/more";
    await says("その他");
    openMedia("list");
    await says("Clip w1");
    await clip();
    await toList();
    await settle();
    history.back(); // so that there is something to go forward to
    await at("#/more?media=self~w1");
    if (order === "before") press();
    closeMedia();
    if (order === "after") press();
    await settle();
    expect(location.hash).toMatch(/^#\/(more|admin)(\?|$)/);
    // Wherever that led, no screen took another one's address, and the list closes.
    expect(root.querySelector("main h1")?.textContent).toBe(
      location.hash.startsWith("#/more") ? "その他" : "ライブラリ管理",
    );
    closeMedia();
    await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
    openMedia("list");
    await vi.waitFor(() => expect(listed()).toBeTruthy());
    closeMedia();
    await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 500 });
  }
});

it("closes the list also when the browser goes nowhere", async () => {
  await open("#/more");
  openMedia("list");
  await says("Clip w1");
  vi.spyOn(history, "go").mockImplementation(() => {});
  closeMedia();
  await vi.waitFor(() => expect(listed()).toBeNull(), { timeout: 2000 });
  expect(location.hash).toBe("#/more");
});

it.each([
  ["closing it", () => pressEscape()],
  ["going back", () => history.back()],
])("keeps what was typed next to the open list after %s", async (_, leave) => {
  await open(TAGS);
  await vi.waitFor(() => expect(names()).toHaveLength(3));
  openMedia("list");
  await says("Clip w1");
  type(".groups input[type=search]", "alpha");
  await at(`${TAGS}&find=alpha&media=list`);
  leave();
  await vi.waitFor(() => expect(listed()).toBeNull());
  await at(`${TAGS}&find=alpha`);
  await shows("Alpha", "Alphabet");
  expect(find<HTMLInputElement>(".groups input[type=search]").value).toBe("alpha");
  await reload();
  await shows("Alpha", "Alphabet");
});

it("keeps a search for a name next to the open list, too", async () => {
  await open("#/?size=48&browse=author");
  await vi.waitFor(() => expect(root.querySelector(".facet-list li")).toBeTruthy());
  openMedia("list");
  await clip();
  type('[aria-label="作者名で検索"]', "x");
  await at("#/?size=48&browse=author&browseQ=x&media=self~w1");
  pressEscape();
  await at("#/?size=48&browse=author&browseQ=x");
  await vi.waitFor(() => expect(listed()).toBeNull());
});

it("closes the list when playing starts", async () => {
  await open("#/more");
  openMedia("list");
  await says("Clip w1");
  button("再生", ".catalog").click();
  await vi.waitFor(() => expect(find("video").getAttribute("src")).toBe("/stream"));
  await at("#/more");
  await vi.waitFor(() => expect(listed()).toBeNull());
});

it("does not say whether a work is hidden or gone, nor tries another connection", async () => {
  missing = ["/playback/w9"];
  await open("#/more?media=self~w9");
  await says("見つかりません。隠されたか、削除された可能性があります。");
  expect(listed()?.textContent).not.toMatch(/w9|404/);
  calls = [];
  await open("#/more?media=srv-gone~w1");
  await says("接続先が見つかりません");
  expect(calls.filter((c) => c.url.includes("/playback"))).toEqual([]);
});

it("shows the work once the connection works", async () => {
  token = "example";
  await open("#/more?media=self~w1");
  await says("トークンがないか、違います");
  saveServers([{ ...DEFAULT_SERVER, token: "example" }]);
  await says("続きから再生");
  expect(location.hash).toBe("#/more?media=self~w1");
  expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
});

it("opens on a screen that keeps nothing in its address", async () => {
  await open("#/nope");
  await says("この URL の画面はありません");
  button("音声・動画を選ぶ").click();
  await says("Clip w1");
  expect(location.hash).toBe("#/unknown");
  pressEscape();
  await vi.waitFor(() => expect(listed()).toBeNull());
});

it("asks about unfinished work when leaving, not when the screen stays", async () => {
  await open("#/admin");
  await says("ライブラリ管理");
  const ask = vi.fn((next: { name: string }) => next.name === "admin");
  unguard = guardLeaving(ask);
  button("音声・動画", ".app-nav").click();
  await says("Clip w1");
  button("Clip w1", ".catalog").click();
  await at("#/admin?media=self~w1");
  pressEscape();
  await at("#/admin");
  expect(ask).not.toHaveBeenCalled();
  openSettings();
  expect(ask).toHaveBeenCalledOnce();
  expect(location.hash).toBe("#/admin");
});

// A key that a screen writes and the lists of known keys lack vanishes from the address
// without a word (address.ts), and tests of the screen alone do not notice. A new screen
// belongs in SCREENS, and a state that takes more than a select or a search in ACTIONS.
const SCREENS = [
  "#/",
  "#/manga?size=48&q=a&page.self=2",
  "#/?group.self=g1&size=24",
  "#/?browse=author",
  "#/tags?server=self&kind=tag",
  "#/tags?server=self&kind=tag&group=g1",
  "#/tags?server=self&kind=collection",
  "#/admin",
  "#/admin?server=self&focus=scan",
  "#/admin?server=self&focus=hidden",
  "#/more",
  "#/settings",
  "#/s/self/book/b1",
  "#/s/self/series/s1",
  "#/s/self/spreads/b1",
  "#/s/self/read/b1",
  "#/s/self/read/b1?p=2",
];
const ACTIONS: Record<string, () => void | Promise<void>> = {
  "#/s/self/book/b1": async () => {
    button("次へ", ".page-list").click();
    await listsPages("25〜48");
    find('a[aria-label="30 ページから読む"]').click();
  },
  "#/admin?server=self&focus=hidden": async () => {
    button("次のページ", ".hidden-works").click();
    await vi.waitFor(() => expect(location.hash).toContain("page=2"));
  },
  // The page is written after a pause.
  "#/s/self/read/b1?p=2": async () => {
    dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
    await vi.waitFor(() => expect(location.hash).toMatch(/\?p=3&at=/), { timeout: 3000 });
  },
  "#/?browse=author": async () => {
    await vi.waitFor(() => find(".facet-list li button").click());
  },
  "#/settings": () => find('.section-links a[href="#/settings/keys"]').click(),
  "#/more": async () => {
    button("音声・動画", ".app-nav").click();
    await says("Clip w1");
    const select = find<HTMLSelectElement>(".catalog select");
    select.value = OTHER.id;
    select.dispatchEvent(new Event("change"));
    await vi.waitFor(() => expect(location.hash).toContain("media=list&"));
    await says("Clip w1");
    button("Clip w1", ".catalog").click();
  },
};
it.each(SCREENS)("every address the screens write is known: %s", async (screen) => {
  admin = true;
  if (screen === "#/more") saveServers([DEFAULT_SERVER, OTHER]);
  const written = new Set<string>();
  const note = (url: unknown) => {
    const hash = String(url ?? "").match(/#.*/s)?.[0];
    if (hash) written.add(hash);
  };
  // newURL is what was written, also when address.ts has corrected it by now.
  const moved = (e: HashChangeEvent) => note(e.newURL);
  const links = () => {
    for (const a of root.querySelectorAll('a[href^="#"]')) note(a.getAttribute("href"));
  };
  const real = history.replaceState.bind(history);
  vi.spyOn(history, "replaceState").mockImplementation((state, title, url) => {
    note(url);
    real(state, title, url);
  });
  const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
  await open(screen);
  addEventListener("hashchange", moved);
  try {
    await new Promise((resolve) => setTimeout(resolve, 60));
    links();
    const selects = () => root.querySelectorAll<HTMLSelectElement>("main select");
    for (let i = 0; i < selects().length; i++)
      for (let j = 0; j < Math.min(selects()[i]?.options.length ?? 0, 8); j++) {
        const select = selects()[i];
        if (!select?.options[j] || select.disabled) continue;
        select.selectedIndex = j;
        select.dispatchEvent(new Event("change", { bubbles: true }));
        await tick();
        links();
      }
    for (const input of root.querySelectorAll<HTMLInputElement>("main input[type=search]")) {
      input.value = "a";
      input.dispatchEvent(new Event("input", { bubbles: true }));
      await tick();
      input.form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      await tick();
      links();
    }
    if (ACTIONS[screen]) {
      await open(screen);
      await vi.waitFor(() => expect(root.querySelector("main, .reader-over")).toBeTruthy());
      await new Promise((resolve) => setTimeout(resolve, 60));
      await ACTIONS[screen]();
      await tick();
      links();
    }
  } finally {
    removeEventListener("hashchange", moved);
  }
  expect(written.size).toBeGreaterThan(0);
  // An empty value says the same as none.
  const full = [...written].map((hash) => hash.replace(/[?&][^=&]+=(?=&|$)/g, ""));
  expect(full.filter((hash) => settled(hash) !== hash)).toEqual([]);
});
