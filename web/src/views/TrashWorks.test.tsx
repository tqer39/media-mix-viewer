import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { LibraryOwner, TrashList } from "../api/types";
import { useBookChanges } from "../groupChanges";
import { useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { offered } from "../shortcuts";
import { pace } from "../trash";
import { Admin } from "./Admin";

// All names are invented.
const root = document.createElement("div");
type Item = TrashList["items"][number];
const item = (id: string, batch: string, batchBooks: number, more: Partial<Item> = {}): Item => ({
  number: `n${id}`,
  id,
  title: `架空の巻 ${id}`,
  seriesTitle: "架空のシリーズ",
  size: 5_000_000,
  movedAt: "2026-01-02T03:04:05Z",
  batch,
  batchBooks,
  reason: "",
  ...more,
});
const usual = { ...pace };
let deleted: Item[];
let list: Partial<TrashList>;
let owner: Partial<LibraryOwner>;
let canDelete: boolean | undefined;
let calls: { url: string; body?: { batch?: string; numbers?: string[] } }[];
let onRestore: (() => Response) | undefined;
let reloads: number;

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  Object.assign(pace, { poll: 5, again: 5 });
  offered.clear();
  deleted = [item("1", "a", 2), item("2", "a", 2), item("3", "b", 1)];
  list = {};
  owner = {};
  canDelete = true;
  calls = [];
  onRestore = undefined;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ url, body });
    if (url.endsWith("/scan"))
      return Response.json({ running: false, admin: true, canDelete, durationMs: null });
    if (url.endsWith("/library-owner"))
      return Response.json({ state: "ok", places: [], trash: { state: "own" }, ...owner });
    if (url.endsWith("/trash/restore")) {
      if (onRestore) return onRestore();
      const before = deleted.length;
      deleted = deleted.filter((b) => b.batch !== body.batch && !body.numbers?.includes(b.number));
      const done = before - deleted.length;
      return Response.json({
        batch: "r",
        restore: true,
        running: false,
        total: done,
        done,
        failed: [],
        stopped: "",
      });
    }
    if (url.includes("/admin/trash?")) {
      const q = new URL(url, "http://x").searchParams.get("q") ?? "";
      const items = deleted.filter((b) => b.title.includes(q));
      return Response.json({
        state: "own",
        blocked: "",
        canRestore: true,
        checkedAt: "2026-01-02T04:00:00Z",
        inTrash: deleted.length,
        totalLimit: 1000,
        total: items.length,
        items,
        ...list,
      });
    }
    return Response.json([]);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  Object.assign(pace, usual);
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});
function Screen() {
  const route = useRoute();
  reloads = useBookChanges();
  return route.name === "admin" ? <Admin {...route} /> : null;
}
const open = (hash = "#/admin?server=self&focus=trash") => {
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
const restored = () => calls.filter((c) => c.url.endsWith("/restore")).map((c) => c.body);

it("lists what is in the trash and puts it back one by one, as chosen and by operation", async () => {
  deleted.push(item("4", "c", 1));
  open();
  await says("架空の巻 1");
  await says("ゴミ箱に 4 冊あります（1,000 冊まで）");
  await says("まだ自動では消えません");
  await says("架空のシリーズ · 5 MB");
  expect(root.querySelector(".hidden-works")?.textContent).not.toMatch(/30\s*日/);
  await click("「架空の巻 3」を戻す");
  await says("1 冊を戻しました。");
  await click("「架空の巻 4」を選ぶ");
  await click("選んだ 1 冊を戻す");
  await vi.waitFor(() => expect(restored().length).toBe(2));
  await vi.waitFor(() => expect(root.textContent).not.toContain("架空の巻 4"));
  await click("一緒に削除した 2 冊をまとめて戻す");
  await says("2 冊を戻しました。");
  await says("削除した作品はありません。");
  expect(restored()).toEqual([{ numbers: ["n3"] }, { numbers: ["n4"] }, { batch: "a" }]);
  expect(reloads).toBe(3);
  expect(calls.some((c) => c.url.includes("purge"))).toBe(false);
});

it("keeps the search and the page in the address", async () => {
  list.total = 120;
  open("#/admin?server=self&focus=trash&find=%E5%B7%BB&page=2");
  await says("架空の巻 1");
  const asked = calls.find((c) => c.url.includes("/admin/trash?"))?.url ?? "";
  const query = new URL(asked, "http://x").searchParams;
  expect([query.get("q"), query.get("offset"), query.get("limit")]).toEqual(["巻", "50", "50"]);
  const field = named("ゴミ箱を検索") as HTMLInputElement;
  field.value = "巻 3";
  field.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() =>
    expect(decodeURIComponent(location.hash.replaceAll("+", " "))).toBe(
      "#/admin?server=self&focus=trash&find=巻 3",
    ),
  );
  expect(document.title).not.toContain("架空");
});

it("shows the last known list while the mover is away, and puts nothing back", async () => {
  list = { state: "stopped", canRestore: false, blocked: "止まっています", inTrash: 0 };
  open();
  await says(`${new Date("2026-01-02T04:00:00Z").toLocaleString()} 時点の一覧です。`);
  await says("今は戻せません");
  const button = named("「架空の巻 3」を戻す");
  expect(button?.getAttribute("aria-disabled")).toBe("true");
  button?.click();
  await new Promise((resolve) => setTimeout(resolve, 30));
  expect(restored()).toEqual([]);
  expect(root.textContent).not.toContain("0 冊あります");
});

it("tells about the trash of another database, and still puts back", async () => {
  list = { state: "other", blocked: "別の DB" };
  owner = { trash: { state: "other" }, token: "t", unknownBooks: 3 } as Partial<LibraryOwner>;
  open();
  await says("このゴミ箱は、別の DB が使っています。戻すと、本物の置き場に本が戻ります。");
  await vi.waitFor(() =>
    expect(root.querySelector(".owner-notice dl")?.textContent).toBe(
      "この DB が知らない、ゴミ箱の本3 冊",
    ),
  );
  await click("「架空の巻 3」を戻す");
  await says("1 冊を戻しました。");
});

it("shows what a person has to look at, and what could not be put back", async () => {
  deleted = [item("1", "a", 1, { reason: "要確認：両方にあります", title: "" })];
  onRestore = () =>
    Response.json({
      batch: "r",
      restore: true,
      running: false,
      total: 1,
      done: 0,
      failed: [{ title: "架空の巻 1", reason: "同じ場所に別の本があります" }],
      stopped: "",
    });
  open();
  await says("要確認：両方にあります");
  await click("「題名が分からない本」を戻す");
  await says("1 冊は戻せませんでした。「架空の巻 1」: 同じ場所に別の本があります。");
  expect(root.querySelector("p.error")).toBeTruthy();
});

it("is not there where no trash is connected", async () => {
  canDelete = undefined;
  open("#/admin?server=self&focus=hidden");
  await says("隠した作品はありません。");
  const tabs = [...root.querySelectorAll(".section-links a")].map((a) => a.textContent);
  expect(tabs).toEqual(["置き場", "走査・進捗", "取り込み", "動画の情報", "隠した作品"]);
  history.pushState(null, "", "#/admin?server=self&focus=trash");
  dispatchEvent(new HashChangeEvent("hashchange"));
  await says("ゴミ箱がつながっていません");
  expect(calls.some((c) => c.url.includes("/admin/trash"))).toBe(false);
  expect(offered.size).toBe(0);
});
