import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";
import { Reader } from "./views/Reader";
import { ShortcutHelp } from "./views/ShortcutHelp";
import { keepPage, takeKeptPage } from "./volumes";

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
let resized = () => {};
const groups = vi.fn();
const members = vi.fn();

const tag = (id: string, name: string, kind = "tag") => ({ id, name, kind, tagKind: "genre" });
const member = (groupId: string, segmentId = "") => ({ groupId, segmentId });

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
  groups.mockReset().mockResolvedValue([tag("t1", "Tag one"), tag("c1", "Shelf", "collection")]);
  members.mockReset().mockResolvedValue([member("t1"), member("c1"), member("gone")]);
  vi.spyOn(proto, "listGroups").mockImplementation(() => groups());
  vi.spyOn(proto, "workMemberships").mockImplementation((id) => members(id));
  history.replaceState(null, "", "#/s/self/read/b1");
  root = document.createElement("div");
  document.body.append(root);
});
afterEach(async () => {
  render(null, root);
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const shown = () =>
  [...root.querySelectorAll(".page-img")].map((i) => i.getAttribute("alt")?.replace("ページ ", ""));
const see = (...pages: string[]) => vi.waitFor(() => expect(shown()).toEqual(pages));
const press = (key: string, target: EventTarget = window) =>
  target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
const info = () => root.querySelector(".reader-info");
const menu = () => root.querySelector(".menu");
/** The rows as "label: value". */
const rows = () =>
  [...(info()?.querySelectorAll("dt") ?? [])].map(
    (dt) =>
      `${dt.textContent}: ${[...(dt.nextElementSibling?.childNodes ?? [])].map((n) => n.textContent).join(", ")}`,
  );
const link = (text: string) =>
  [...root.querySelectorAll<HTMLAnchorElement>(".reader-info a")].find(
    (a) => a.textContent === text,
  ) as HTMLAnchorElement;
/** As the browser sends it: a click by the mouse says how many times it was pressed. */
const mouse = (el: Element, init: MouseEventInit = {}) => {
  el.dispatchEvent(new Event("pointerdown", { bubbles: true }));
  if (el instanceof HTMLElement) el.focus();
  el.dispatchEvent(
    new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, ...init }),
  );
};

let opening = 0;
function open(bookId: string, startAt?: number) {
  render(
    <Reader
      key={++opening}
      serverId="self"
      bookId={bookId}
      startAt={startAt}
      currentPage={{ current: undefined }}
    />,
    root,
  );
}
/** Opens the book with the information shown. */
async function informed(startAt: number, ...pages: string[]) {
  open("b1", startAt);
  await see(...pages);
  press(" ");
  await vi.waitFor(() => expect(info()).not.toBeNull());
}
/** Gives book b1 other data than the mock has. */
async function change(more: object) {
  const book = await mock.getBook("b1");
  vi.spyOn(mock, "getBook").mockResolvedValue({ ...book, ...more });
}
const meta = (authors: string[], circles: string[]) => ({
  title: "Corrected title",
  titleSource: "manual",
  authors: authors.map((name) => ({ name, source: "manual" })),
  circles: circles.map((name) => ({ name, source: "manual" })),
  overrides: [],
});

// Mock book b1: 24 pages, 10 and 18 wide.
describe("what is shown", () => {
  it("shows the work above and the menu below, and closes both", async () => {
    await change({
      meta: meta(["Author A", "Author B"], ["Circle C"]),
      segments: [{ id: "g1", title: "Chapter 2", startPage: 5, endPage: 8 }],
    });
    await informed(5, "6", "7");
    expect(menu()).not.toBeNull();
    expect(info()?.querySelector("h2")?.textContent).toBe("Corrected title");
    await vi.waitFor(() => expect(rows()).toContain("タグ: Tag one"));
    expect(rows().slice(1)).toEqual([
      "作者: Author A, Author B",
      "サークル: Circle C",
      "チャプター: Chapter 2",
      "ページ: 6-7 / 24",
      "タグ: Tag one",
    ]);
    expect(rows()[0]).toMatch(/^シリーズ: ./);
    expect(link("Author A").hash).toBe("#/?author=Author+A");
    expect(link("Tag one").hash).toContain("group=t1");
    press("Escape");
    await vi.waitFor(() => expect(info()).toBeNull());
    expect(menu()).toBeNull();
  });

  it("leaves out what has no name", async () => {
    await change({ meta: meta([], []), segments: [] });
    members.mockResolvedValue([]);
    await informed(5, "6", "7");
    await vi.waitFor(() => expect(members).toHaveBeenCalled());
    await wait(20);
    expect(rows().map((r) => r.split(":")[0])).toEqual(["シリーズ", "ページ"]);
  });

  it("shows the tags of the chapter on screen, each once", async () => {
    await change({ segments: [{ id: "g1", title: "Chapter 1", startPage: 5, endPage: 6 }] });
    groups.mockResolvedValue([tag("t1", "One"), tag("t2", "Two"), tag("t3", "Three")]);
    members.mockResolvedValue([
      member("t1"),
      member("t1", "g1"),
      member("t2", "g1"),
      member("t3", "x"),
    ]);
    await informed(5, "6", "7");
    await vi.waitFor(() => expect(rows()).toContain("タグ: One, Two"));
    press("ArrowLeft");
    await vi.waitFor(() => expect(rows()).toContain("タグ: One"));
  });

  it("names the pages for the slider", async () => {
    await informed(5, "6", "7");
    const slider = () => root.querySelector(".menu .seek")?.getAttribute("aria-valuetext");
    expect(slider()).toBe("24ページ中 6から7ページ");
    press("v");
    await vi.waitFor(() => expect(slider()).toBe("24ページ中 6ページ"));
  });
});

describe("tags", () => {
  it("are loaded when first shown, and only once", async () => {
    open("b1", 5);
    await see("6", "7");
    await wait(50);
    expect(groups).not.toHaveBeenCalled();
    for (let i = 0; i < 4; i++) {
      press(" ");
      await wait(20);
    }
    press(" ");
    await vi.waitFor(() => expect(rows()).toContain("タグ: Tag one"));
    expect(members.mock.calls).toEqual([["b1"]]);
    expect(groups).toHaveBeenCalledTimes(1);
  });

  it("say so when they cannot be loaded, stop nothing else, and are tried again", async () => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
    groups.mockRejectedValueOnce(new Error("offline"));
    await informed(5, "6", "7");
    expect(rows()).toContain("ページ: 6-7 / 24");
    await vi.waitFor(() => expect(rows()).toContain("タグ: 読み込めませんでした"));
    press("ArrowLeft");
    await see("8", "9");
    press(" ");
    await vi.waitFor(() => expect(info()).toBeNull());
    press(" ");
    await vi.waitFor(() => expect(rows()).toContain("タグ: Tag one"));
  });
});

describe("the position", () => {
  it("is not moved or finished by looking, also where another shape kept it", async () => {
    await mock.putProgress("b1", { page: 22, completed: false });
    const put = vi.spyOn(mock, "putProgress");
    open("b1");
    await see("23", "24"); // held: the last page beside it was not read
    press(" ");
    await vi.waitFor(() => expect(info()).not.toBeNull());
    info()?.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1 }));
    info()?.dispatchEvent(new WheelEvent("wheel", { bubbles: true, deltaY: 300 }));
    wide = false;
    resized();
    await see("23");
    press("Escape");
    await vi.waitFor(() => expect(info()).toBeNull());
    press(" ");
    await wait(400);
    expect(shown()).toEqual(["23"]);
    render(null, root);
    await wait(50);
    expect(put.mock.calls.length).toBeGreaterThan(0);
    expect(put.mock.calls.every(([, p]) => p.page === 22 && !p.completed)).toBe(true);
  });

  it("is shown again after a list opened from the information, although finished", async () => {
    await change({ meta: meta(["Author A"], []) });
    await informed(20, "21", "22");
    press("ArrowLeft");
    await see("23", "24");
    const put = vi.spyOn(mock, "putProgress");
    await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].completed).toBe(true));
    wide = false; // one page: the last one is not on screen when coming back
    resized();
    await see("23");
    link("Author A").addEventListener("click", (e) => e.preventDefault());
    mouse(link("Author A"));
    render(null, root);
    await wait(50);
    open("b1");
    await see("23");
    await wait(400);
    expect(put.mock.calls.every(([, p]) => p.page === 22 && p.completed)).toBe(true);
    // Only once: a reload later on resumes as usual.
    expect(history.state).toEqual({});
  });

  /** Leaves by a link of the information at pages 6-7; answers the way back. */
  async function left() {
    await informed(5, "6", "7");
    await vi.waitFor(async () => expect((await mock.getBook("b1")).progress?.page).toBe(5));
    const series = info()?.querySelector("a") as HTMLAnchorElement;
    series.addEventListener("click", (e) => e.preventDefault());
    mouse(series);
    const entry = history.state;
    render(null, root);
    await wait(50);
    history.replaceState(null, "");
    return async () => {
      history.replaceState(entry, "");
      open("b1");
      await see("6", "7");
    };
  }
  const record = async () => {
    const p = (await mock.getBook("b1")).progress;
    return [p?.page, p?.completed];
  };

  it("read further in the same book meanwhile stays when going back", async () => {
    const back = await left();
    open("b1", 11);
    await see("11", "12");
    press("ArrowLeft");
    await see("13", "14");
    await vi.waitFor(async () => expect(await record()).toEqual([12, false]));
    render(null, root);
    await wait(50);
    await back();
    await wait(400);
    wide = false; // another shape is not reading on either
    resized();
    await see("6");
    await wait(400);
    expect(await record()).toEqual([12, false]);
    render(null, root);
    await wait(50);
    expect(await record()).toEqual([12, false]);
  });

  it("read further on another device meanwhile stays until a page is turned", async () => {
    const back = await left();
    await mock.putProgress("b1", { page: 16, completed: false });
    await back();
    await mock.putProgress("b1", { page: 18, completed: false }); // also while it is open
    await wait(400);
    expect(await record()).toEqual([18, false]);
    press("ArrowLeft");
    await see("8", "9");
    await vi.waitFor(async () => expect(await record()).toEqual([7, false]));
  });

  it("is not noted for a link opened in another tab", async () => {
    await informed(5, "6", "7");
    const series = info()?.querySelector("a") as HTMLAnchorElement;
    series.addEventListener("click", (e) => e.preventDefault());
    mouse(series, { ctrlKey: true });
    expect(history.state).toBeNull();
    mouse(series);
    expect(history.state?.mmvReaderPage?.page).toBe(5);
  });

  it("is noted for one book, beside the rest of the entry's state", () => {
    history.replaceState({ mmvReaderReturn: true }, "");
    keepPage("server/a", 7);
    expect(takeKeptPage("server/b")).toBeUndefined();
    expect(history.state).toEqual({ mmvReaderReturn: true });
    keepPage("server/a", 7);
    expect(takeKeptPage("server/a")).toBe(7);
    expect(takeKeptPage("server/a")).toBeUndefined();
  });
});

describe("Space after a control", () => {
  it("closes the menu after a press with the mouse", async () => {
    await informed(5, "6", "7");
    const mode = root.querySelector(".page-mode") as HTMLButtonElement;
    mouse(mode);
    await see("6");
    expect(document.activeElement).toBe(document.body);
    press(" ", document.activeElement as Element);
    await vi.waitFor(() => expect(menu()).toBeNull());
  });

  it("closes the menu after the guide was opened with the mouse and closed", async () => {
    const box = document.createElement("div");
    document.body.append(box);
    render(<ShortcutHelp />, box);
    await informed(5, "6", "7");
    const help = root.querySelector('.menu [aria-label="操作ガイド"]') as HTMLButtonElement;
    mouse(help);
    await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("閉じる"));
    press("Escape", document.activeElement as Element);
    await vi.waitFor(() => expect(box.querySelector("dialog")).toBeNull());
    await wait(50);
    expect(document.activeElement).not.toBe(help);
    help.focus(); // with the keyboard it does come back
    help.click();
    await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("閉じる"));
    press("Escape", document.activeElement as Element);
    await vi.waitFor(() => expect(document.activeElement).toBe(help));
    render(null, box);
    box.remove();
  });

  it("does not take back the choice made with the mouse in the guide to the next volume", async () => {
    open("b1", 22);
    await see("23", "24");
    press("ArrowLeft");
    const box = () => root.querySelector<HTMLInputElement>(".volume-guide input");
    await vi.waitFor(() => expect(box()).not.toBeNull());
    mouse(box() as HTMLInputElement);
    await vi.waitFor(() => expect(box()?.checked).toBe(true));
    expect(document.activeElement).toBe(document.body);
    const byKey = box() as HTMLInputElement;
    byKey.focus();
    press(" ", byKey);
    byKey.click(); // what the browser does for Space
    expect(document.activeElement).toBe(byKey);
    expect(byKey.checked).toBe(false);
  });

  it("leaves a control reached with the keyboard focused, to press it again", async () => {
    await informed(5, "6", "7");
    const mode = root.querySelector(".page-mode") as HTMLButtonElement;
    mode.focus();
    mode.click(); // what the browser does for Space
    await see("6");
    expect(document.activeElement).toBe(mode);
    press(" ", mode);
    await wait(20);
    expect(menu()).not.toBeNull();
    press("Escape", mode);
    await vi.waitFor(() => expect(menu()).toBeNull());
  });
});
