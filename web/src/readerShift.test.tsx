import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import type { BookSettingsInput } from "./api/types";
import { parseRoute } from "./router";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";
import { buildSpreads } from "./spread";
import { Reader } from "./views/Reader";
import { SpreadCheck } from "./views/SpreadCheck";

vi.mock("./images", () => ({
  pageCache: {
    acquire: () => ({ url: Promise.resolve("blob:test"), release: () => {} }),
    prefetch: () => {},
  },
  thumbCache: {
    acquire: () => ({ url: Promise.resolve("blob:thumb"), release: () => {} }),
    prefetch: () => {},
  },
}));

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
let root: HTMLElement;
let mock: MockClient;
let wide = true;
let resized: () => void;

beforeEach(() => {
  wide = true;
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        resized = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(() => (wide ? 1200 : 400));
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(800);
  saveServers([DEFAULT_SERVER]);
  mock = new MockClient();
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getBook", "getSeries", "putProgress", "putSettings"] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(async () => {
  render(null, root);
  // Let Preact finish its pending after-paint callback while jsdom still owns rAF.
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const shown = () =>
  [...root.querySelectorAll(".page-img")].map((i) => i.getAttribute("alt")?.replace("ページ ", ""));
const see = (...pages: string[]) => vi.waitFor(() => expect(shown()).toEqual(pages));
const press = (key: string) =>
  dispatchEvent(new KeyboardEvent("keydown", { key, cancelable: true }));
const notice = () => root.querySelector(".reader-notice")?.textContent ?? "";
const button = () => root.querySelector<HTMLButtonElement>(".shift-spread");

function open(bookId: string, startAt?: number) {
  render(
    <Reader
      key={`${bookId}-${Math.random()}`}
      serverId="self"
      bookId={bookId}
      startAt={startAt}
      currentPage={{ current: undefined }}
    />,
    root,
  );
}

// Mock book b5: 6 tall pages. 1 | 2-3 | 4-5 | 6, shifted 1 | 2 | 3-4 | 5-6.
it("keeps the page on screen and the saved position when shifting there and back", async () => {
  const put = vi.spyOn(mock, "putProgress");
  open("b5", 3);
  await see("4", "5");
  await vi.waitFor(() => expect(put).toHaveBeenCalled());
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 3, completed: false });
  const saves = put.mock.calls.length;

  press("s");
  await see("3", "4");
  expect(notice()).toContain("オンにしました");
  await wait(400);
  press("s");
  await see("4", "5");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);

  // Leaving while shifted still writes the page read before the shift.
  press("s");
  await see("3", "4");
  dispatchEvent(new Event("pagehide"));
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 3, completed: false });

  // The book opens shifted next time, as on any other device.
  expect((await mock.getBook("b5")).settings.shift).toBe(true);
  open("b5", 3);
  await see("3", "4");
});

it("does not finish or unfinish a book by shifting, but reading on does", async () => {
  const put = vi.spyOn(mock, "putProgress");
  open("b5", 4);
  await see("4", "5");
  await vi.waitFor(() => expect(put).toHaveBeenCalled());
  const saves = put.mock.calls.length;
  press("s");
  await see("5", "6"); // now the last spread
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
  press("ArrowLeft"); // past the end: the volume was read
  await vi.waitFor(() =>
    expect(put.mock.calls.some(([id, p]) => id === "b5" && p.page === 4 && p.completed)).toBe(true),
  );
});

it("reads every page once after shifting in the middle", async () => {
  open("b5", 0);
  await see("1");
  press("ArrowLeft");
  await see("2", "3");
  press("s");
  await see("2");
  press("ArrowLeft");
  await see("3", "4");
  press("ArrowLeft");
  await see("5", "6");
  press("ArrowRight");
  await see("3", "4");
});

const layoutOf = async (id: string) => {
  const { pages, settings } = await mock.getBook(id);
  return buildSpreads(pages, { double: true, ...settings })
    .map((s) => s.map((i) => i + 1).join("+"))
    .join(" ");
};

// Mock book b1: 24 pages, 10 and 18 wide.
it("changes and saves nothing where the pairs ahead stay, and the link leads to the whole fix", async () => {
  const put = vi.spyOn(mock, "putSettings");
  const before = await layoutOf("b1");
  expect(before).toBe("1 2+3 4+5 6+7 8+9 10 11+12 13+14 15+16 17 18 19+20 21+22 23+24");
  open("b1", 12);
  await see("13", "14");
  press("s");
  await vi.waitFor(() => expect(notice()).toContain("オフのまま"));
  expect(notice()).toContain("ずらしの切り替えも");
  await wait(50);
  expect(shown()).toEqual(["13", "14"]);
  expect(put).not.toHaveBeenCalled();
  expect(await layoutOf("b1")).toBe(before);

  // Follow the link, set the page alone where the pairs go wrong, and save.
  const target = parseRoute(root.querySelector(".reader-notice a")?.getAttribute("href") ?? "");
  if (target.name !== "spreads") throw new Error(`link to ${target.name}`);
  expect(target).toEqual({ name: "spreads", serverId: "self", bookId: "b1", page: 12 });
  const scrolled: (string | null)[] = [];
  Element.prototype.scrollIntoView = function (this: Element) {
    scrolled.push(this.textContent);
  };
  render(<SpreadCheck {...target} />, root);
  await vi.waitFor(() => expect(scrolled.length).toBe(1));
  expect(scrolled[0]).toContain("読んでいたページ1314");
  const labelled = (n: string) =>
    [...root.querySelectorAll<HTMLButtonElement>(".check-page")].find(
      (b) => b.querySelector(".check-label")?.textContent === n,
    );
  labelled("11")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("未保存の変更があります"));
  root.querySelector<HTMLButtonElement>(".check-bar button")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("保存しました"));
  expect(scrolled.length).toBe(1);
  expect((await mock.getBook("b1")).settings).toEqual({ shift: false, singlePages: [10] });
  expect(await layoutOf("b1")).toBe(
    "1 2+3 4+5 6+7 8+9 10 11 12+13 14+15 16+17 18 19+20 21+22 23+24",
  );
  open("b1", 12);
  await see("12", "13");
});

it("leaves a shifted book shifted there, and the spread check can switch it off", async () => {
  await mock.putSettings("b1", { shift: true });
  const put = vi.spyOn(mock, "putSettings");
  open("b1", 12);
  await see("13", "14");
  press("s");
  await vi.waitFor(() => expect(notice()).toContain("オンのまま"));
  await wait(50);
  expect(put).not.toHaveBeenCalled();
  press("ArrowLeft");
  await see("15", "16");
  expect(notice()).toBe("");
  render(<SpreadCheck serverId="self" bookId="b1" page={12} />, root);
  await vi.waitFor(() => expect(root.querySelector(".check-bar input")).not.toBeNull());
  root.querySelector<HTMLInputElement>(".check-bar input")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("未保存の変更があります"));
  root.querySelector<HTMLButtonElement>(".check-bar button")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("保存しました"));
  expect((await mock.getBook("b1")).settings.shift).toBe(false);
});

it("keeps single pages saved on another device while the reader is open", async () => {
  open("b5", 0);
  await see("1");
  await mock.putSettings("b5", { shift: false, singlePages: [3] });
  press("s");
  await vi.waitFor(async () =>
    expect((await mock.getBook("b5")).settings).toEqual({ shift: true, singlePages: [3] }),
  );
});

it("does not report an earlier failure once the last press is saved", async () => {
  let fail = () => {};
  const real = mock.putSettings.bind(mock);
  vi.spyOn(mock, "putSettings").mockImplementationOnce(
    () => new Promise((_, reject) => (fail = () => reject(new Error("offline")))),
  );
  const put = vi.mocked(mock.putSettings).mockImplementation(real);
  open("b5", 0);
  await see("1");
  for (let i = 0; i < 3; i++) {
    press("s");
    await vi.waitFor(() => expect(notice()).toContain(i % 2 ? "オフにしました" : "オンにしました"));
  }
  fail();
  await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(3));
  await wait(50);
  expect((await mock.getBook("b5")).settings.shift).toBe(true);
  expect(notice()).not.toContain("保存できませんでした");
});

it("is off in one-page view, by button and by key, and works again in landscape", async () => {
  wide = false;
  const put = vi.spyOn(mock, "putSettings");
  open("b5", 1);
  await see("2");
  press(" ");
  await vi.waitFor(() => expect(button()?.disabled).toBe(true));
  expect(button()?.textContent).toContain("1ページ表示では効きません");
  press("s");
  await vi.waitFor(() => expect(notice()).toContain("1ページ表示のため"));
  expect(put).not.toHaveBeenCalled();
  wide = true;
  resized();
  await see("2", "3");
  expect(button()?.disabled).toBe(false);
  button()?.click();
  await see("2");
  expect(button()?.getAttribute("aria-pressed")).toBe("true");
});

it("saves quick presses in order, and reports a failure", async () => {
  await mock.putSettings("b5", { shift: false, singlePages: [3] });
  const sent: BookSettingsInput[] = [];
  let release = () => {};
  vi.spyOn(mock, "putSettings").mockImplementation(async (_, settings) => {
    sent.push(settings);
    if (sent.length === 1) await new Promise<void>((resolve) => (release = resolve));
    if (sent.length === 3) throw new Error("offline");
  });
  open("b5", 0);
  await see("1");
  press("s");
  await vi.waitFor(() => expect(sent.length).toBe(1));
  press("s");
  await wait(50);
  expect(sent.length).toBe(1);
  release();
  await vi.waitFor(() => expect(sent.length).toBe(2));
  expect(sent).toEqual([
    { shift: true }, // single pages are left to the server
    { shift: false },
  ]);
  press("s");
  await vi.waitFor(() => expect(notice()).toContain("保存できませんでした"));
});
