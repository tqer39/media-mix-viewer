import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { HiddenBook } from "../api/types";
import { useBookChanges } from "../groupChanges";
import { parseRoute, useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { Admin } from "./Admin";

// All names are invented.
const root = document.createElement("div");
const book = (id: string, batch: string, batchBooks: number): HiddenBook => ({
  id,
  title: `架空の巻 ${id}`,
  seriesTitle: "架空のシリーズ",
  mountName: "棚",
  hiddenAt: "2026-01-02T03:04:05Z",
  batch,
  batchBooks,
});
let hidden: HiddenBook[];
let total: number | undefined;
let admin: boolean;
let calls: { url: string; method: string; body?: { batch?: string; books?: string[] } }[];
let onList: (() => Response) | undefined;
let onRestore: (() => Response) | undefined;
let reloads = 0;

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  hidden = [book("1", "a", 2), book("2", "a", 2), book("3", "b", 1)];
  total = undefined;
  admin = true;
  calls = [];
  onList = onRestore = undefined;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url, method: init.method ?? "GET", body });
    if (url.endsWith("/scan")) return Response.json({ running: false, admin });
    if (url.endsWith("/library-owner")) return Response.json({ state: "ok", places: [] });
    if (url.endsWith("/hidden/restore")) {
      if (onRestore) return onRestore();
      const before = hidden.length;
      hidden = hidden.filter((b) => b.batch !== body.batch && !body.books?.includes(b.id));
      return Response.json({ restored: before - hidden.length });
    }
    if (url.includes("/admin/hidden?")) {
      if (onList) return onList();
      const q = new URL(url, "http://x").searchParams.get("q") ?? "";
      const found = hidden.filter((b) => b.title.includes(q));
      return Response.json(found, { headers: { "X-Total-Count": String(total ?? found.length) } });
    }
    return Response.json([]);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});
function Screen() {
  const route = useRoute();
  reloads = useBookChanges();
  return route.name === "admin" ? <Admin {...route} /> : null;
}
const HIDDEN = "#/admin?server=self&focus=hidden";
const open = (hash = HIDDEN) => {
  history.replaceState(null, "", hash);
  render(<Screen />, root);
};
const named = (label: string) =>
  [...root.querySelectorAll<HTMLElement>("button, input")].find(
    (e) => e.getAttribute("aria-label") === label || e.textContent?.trim() === label,
  );
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label), label).toBeTruthy());
  named(label)?.click();
};
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const titles = () => [...root.querySelectorAll(".hidden-works li")].map((e) => e.textContent);
const lists = () => calls.filter((c) => c.url.includes("/admin/hidden?")).map((c) => c.url);
const restores = () => calls.filter((c) => c.method === "POST").map((c) => c.body);

it("lists what is hidden, by the operation that hid it, and restores one", async () => {
  open();
  await says("架空の巻 1");
  expect(titles()).toHaveLength(3);
  expect(root.textContent).toContain("架空のシリーズ");
  expect(root.querySelector('.section-links [aria-current="page"]')?.textContent).toBe(
    "隠した作品",
  );
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("隠した作品"));
  // Only an operation with more than one book is offered as a whole.
  const whole = [...root.querySelectorAll("button")].filter((b) =>
    b.textContent?.includes("まとめて"),
  );
  expect(whole).toHaveLength(1);
  await click("「架空の巻 3」を戻す");
  await says("1 冊を戻しました。");
  await vi.waitFor(() => expect(titles()).toHaveLength(2));
  expect(restores()).toEqual([{ books: ["3"] }]);
  expect(reloads).toBe(1);
  // The button is gone; the keyboard goes on from the news.
  expect(document.activeElement?.textContent).toBe("1 冊を戻しました。");
});

it("restores the chosen ones, also from before a search", async () => {
  open();
  await click("「架空の巻 1」を選ぶ");
  await says("選んだ 1 冊を戻す");
  const field = root.querySelector<HTMLInputElement>(".hidden-works input[type=search]");
  if (!field) throw new Error("no search");
  field.value = "3";
  field.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(titles()).toHaveLength(1));
  await click("「架空の巻 3」を選ぶ");
  await click("選んだ 2 冊を戻す");
  await says("2 冊を戻しました。");
  expect(restores()).toEqual([{ books: ["1", "3"] }]);
  await says("合う作品はありません");
  expect(root.textContent).not.toContain("選んだ 2 冊を戻す");
});

it("restores a whole operation", async () => {
  open();
  await click("一緒に隠した 2 冊をまとめて戻す");
  await says("2 冊を戻しました。");
  expect(restores()).toEqual([{ batch: "a" }]);
  await vi.waitFor(() => expect(titles()).toHaveLength(1));
});

it("keeps the search and the page in the address, without filling the history", async () => {
  total = 120;
  open(`${HIDDEN}&page=2`);
  await says("2 / 3 ページ");
  expect(lists()[0]).toContain("offset=50&limit=50");
  const before = history.length;
  await click("次のページ");
  await says("3 / 3 ページ");
  expect(location.hash).toBe(`${HIDDEN}&page=3`);
  const field = root.querySelector<HTMLInputElement>(".hidden-works input[type=search]");
  if (!field) throw new Error("no search");
  field.value = "巻";
  field.dispatchEvent(new Event("input", { bubbles: true }));
  await says("1 / 3 ページ");
  expect(parseRoute(location.hash)).toMatchObject({ focus: "hidden", find: "巻" });
  expect(location.hash).not.toContain("page");
  expect(history.length).toBe(before);
  await vi.waitFor(() => expect(lists().at(-1)).toContain(`q=${encodeURIComponent("巻")}`));
});

it("moves a page past the last one into range", async () => {
  onList = () => Response.json([], { headers: { "X-Total-Count": "60" } });
  open(`${HIDDEN}&page=9`);
  await vi.waitFor(() => expect(location.hash).toBe(`${HIDDEN}&page=2`));
});

it("tells an empty list from one that did not load", async () => {
  hidden = [];
  open();
  await says("隠した作品はありません。");
  render(null, root);
  onList = () => new Response(null, { status: 404 });
  open();
  await says("このサーバーの版は、作品を隠す操作に対応していません。");
  expect(root.textContent).not.toContain("隠した作品はありません");
  render(null, root);
  onList = () => new Response(null, { status: 500 });
  open();
  await says("HTTP 500");
  onList = undefined;
  await click("再試行");
  await says("隠した作品はありません。");
});

it("keeps the choice when restoring failed", async () => {
  open();
  await click("「架空の巻 1」を選ぶ");
  onRestore = () => new Response(null, { status: 503 });
  await click("選んだ 1 冊を戻す");
  await says("戻せたか分かりません");
  expect(named("選んだ 1 冊を戻す")).toBeTruthy();
});

it("shows a viewer nothing of it", async () => {
  admin = false;
  open();
  await vi.waitFor(() => expect(root.querySelector(".scan")).toBeTruthy());
  await new Promise((resolve) => setTimeout(resolve, 40));
  expect(lists()).toEqual([]);
  expect(root.querySelector(".hidden-works")).toBeNull();
});

it("goes back to a page that the search before it does not have", async () => {
  onList = undefined;
  const real = globalThis.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.includes("/admin/hidden?")) total = url.includes("q=") ? 36 : 83;
    return real(url, init);
  });
  open(`${HIDDEN}&page=2`);
  await says("2 / 2 ページ");
  location.hash = HIDDEN;
  await says("1 / 2 ページ");
  const field = root.querySelector<HTMLInputElement>(".hidden-works input[type=search]");
  if (!field) throw new Error("no search");
  field.value = "巻";
  field.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(root.querySelector(".pager")).toBeNull());
  history.back();
  await says("2 / 2 ページ");
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(location.hash).toBe(`${HIDDEN}&page=2`);
  expect(lists().at(-1)).toContain("offset=50");
  // Forward to the search, then to an address with another page.
  history.forward();
  await vi.waitFor(() => expect(root.querySelector(".pager")).toBeNull());
  location.hash = `${HIDDEN}&page=2`;
  await says("2 / 2 ページ");
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(location.hash).toBe(`${HIDDEN}&page=2`);
});
