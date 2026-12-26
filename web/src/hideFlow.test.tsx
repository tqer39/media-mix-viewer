// Hiding works from the real screens: what shows works loads again, and the address of the
// hidden works opens them and answers to a reload, back and forward.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { settleAddress } from "./address";
import { RoutedViews } from "./main";
import { clearSelection } from "./selection";

// All names are invented.
const root = document.createElement("div");
const volume = (n: number) => ({
  id: `v${n}`,
  seriesId: "s1",
  seriesTitle: "架空のシリーズ",
  title: `架空の巻 ${n}`,
  pageCount: 9,
  progress: n === 1 ? { page: 3, completed: false, updatedAt: "2026-01-02T03:04:05Z" } : null,
});
let hidden: string[];
const seen = () => [1, 2].map(volume).filter((b) => !hidden.includes(b.id));

beforeEach(() => {
  document.body.append(root);
  hidden = [];
  for (const name of ["ResizeObserver", "IntersectionObserver"])
    vi.stubGlobal(
      name,
      class {
        observe() {}
        disconnect() {}
      },
    );
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const body = init.body ? JSON.parse(String(init.body)) : {};
    const books = seen();
    if (url.endsWith("/scan")) return Response.json({ running: false, admin: true });
    if (url.endsWith("/hidden/preview"))
      return Response.json({
        revision: "r",
        books: body.items[0].kind === "series" ? 2 : body.items.length,
        series: 1,
        missing: [],
        folderless: false,
        editing: 0,
      });
    if (url.endsWith("/hidden/restore")) {
      const restored = hidden.length;
      hidden = [];
      return Response.json({ restored });
    }
    if (url.endsWith("/admin/hidden")) {
      hidden =
        body.items[0].kind === "series"
          ? ["v1", "v2"]
          : body.items.map((i: { id: string }) => i.id);
      return Response.json({ batch: "b", books: hidden.length });
    }
    if (url.includes("/admin/hidden?")) {
      const page = Number(new URL(url, "http://x").searchParams.get("offset")) / 50 + 1;
      const item = {
        id: "v9",
        title: `隠した巻 ${page}`,
        seriesTitle: "架空のシリーズ",
        mountName: "棚",
        hiddenAt: "2026-01-02T03:04:05Z",
        batch: "b",
        batchBooks: 1,
      };
      return Response.json([item], { headers: { "X-Total-Count": "120" } });
    }
    if (url.endsWith("/continue"))
      return Response.json(
        books.filter((b) => b.progress).map((b) => ({ book: b, progress: b.progress })),
      );
    if (url.includes("/series?"))
      return Response.json(
        books.length
          ? [{ id: "s1", title: "架空のシリーズ", bookCount: books.length, coverBookId: "v1" }]
          : [],
        { headers: { "X-Total-Count": books.length ? "1" : "0" } },
      );
    if (url.endsWith("/series/s1"))
      return books.length
        ? Response.json({ id: "s1", title: "架空のシリーズ", bookCount: books.length, books })
        : new Response(null, { status: 404 });
    if (url.endsWith("/library-owner")) return Response.json({ state: "ok", places: [] });
    return Response.json([]);
  });
});
afterEach(async () => {
  render(null, root);
  await new Promise((resolve) => setTimeout(resolve, 20));
  root.remove();
  clearSelection();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});

async function open(hash = location.hash) {
  render(null, root);
  history.replaceState(null, "", hash);
  settleAddress();
  const listen = vi.spyOn(window, "addEventListener");
  render(<RoutedViews />, root);
  await vi.waitFor(() =>
    expect(listen.mock.calls.filter(([type]) => type === "hashchange").length).toBeGreaterThan(0),
  );
  listen.mockRestore();
}
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const click = async (label: string) => {
  const find = () =>
    [...root.querySelectorAll<HTMLElement>("button")].find(
      (b) => (b.getAttribute("aria-label") ?? b.textContent)?.trim() === label,
    );
  await vi.waitFor(() => expect(find(), label).toBeTruthy());
  find()?.click();
};
const boxes = (within: string) =>
  root.querySelectorAll<HTMLInputElement>(`${within} li:not([aria-hidden]) .cover-select`);
const choose = async (within: string) => {
  await vi.waitFor(() => expect(boxes(within).length).toBeGreaterThan(0));
  boxes(within)[0]?.click();
};

it("takes hidden works off the home screen, and brings them back with undo", async () => {
  await open("#/");
  await choose(".resume-shelf");
  await click("選んだ作品を隠す");
  await says("1 冊を隠しました。");
  await vi.waitFor(() => expect(root.querySelector(".resume-shelf")).toBeNull());
  await says("1 冊"); // what is left of the series
  await click("元に戻す");
  await vi.waitFor(() => expect(boxes(".resume-shelf")).toHaveLength(1));
  await says("2 冊");
});

it("takes them off the screen of a series", async () => {
  await open("#/s/self/series/s1");
  await choose(".grid");
  await click("選んだ作品を隠す");
  await vi.waitFor(() => expect(boxes(".grid")).toHaveLength(1));
  await says("全 1 冊");
});

it("does not go on showing a series whose last volume was hidden", async () => {
  hidden = ["v2"];
  await open("#/s/self/series/s1");
  await choose(".grid");
  hidden = [];
  const real = globalThis.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    const answer = await real(url, init);
    if (url.endsWith("/admin/hidden")) hidden = ["v1", "v2"];
    return answer;
  });
  await click("選んだ作品を隠す");
  await says("見つかりません。隠されたか、削除された可能性があります。");
  expect(boxes(".grid")).toHaveLength(0);
  await click("元に戻す");
  await vi.waitFor(() => expect(boxes(".grid")).toHaveLength(2));
});

it("opens the hidden works by address, after a reload and with back and forward", async () => {
  const at = "#/admin?server=self&focus=hidden&find=a&page=2";
  await open(at);
  await says("隠した巻 2");
  expect(location.hash).toBe(at);
  await click("次のページ");
  await says("隠した巻 3");
  await open();
  await says("隠した巻 3");
  expect(root.querySelector<HTMLInputElement>(".hidden-works input[type=search]")?.value).toBe("a");
  location.hash = "#/more";
  await vi.waitFor(() => expect(root.querySelector(".hidden-works")).toBeNull());
  history.back();
  await says("隠した巻 3");
  history.forward();
  await vi.waitFor(() => expect(root.querySelector(".hidden-works")).toBeNull());
});

it("deletes nothing and says nothing for Delete and D on a list", async () => {
  await open("#/");
  await choose(".grid");
  await says("コレクション隠す"); // the bar is complete
  const before = root.innerHTML;
  for (const key of ["Delete", "d", "D"]) {
    const e = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true });
    document.body.dispatchEvent(e);
    expect(e.defaultPrevented).toBe(false);
  }
  await new Promise((resolve) => setTimeout(resolve, 40));
  expect(root.innerHTML).toBe(before);
  expect(hidden).toEqual([]);
});
