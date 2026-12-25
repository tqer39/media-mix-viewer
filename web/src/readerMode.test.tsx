import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { writePageMode } from "./pageMode";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";
import { Reader } from "./views/Reader";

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
const button = () => root.querySelector<HTMLButtonElement>(".page-mode");
const turn = (landscape: boolean) => {
  wide = landscape;
  resized();
};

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

/** Opens the book and waits until the position on opening has been saved. */
async function opened(bookId: string, startAt: number, ...pages: string[]) {
  const put = vi.spyOn(mock, "putProgress");
  open(bookId, startAt);
  await see(...pages);
  await vi.waitFor(() => expect(put).toHaveBeenCalled());
  await wait(400);
  return put;
}

// Mock book b1: 24 pages, 10 and 18 wide.
// 1 2+3 4+5 6+7 8+9 10 11+12 13+14 15+16 17 18 19+20 21+22 23+24
it("goes from 6-7 to 6 and back without saving anything", async () => {
  const put = await opened("b1", 5, "6", "7");
  const saves = put.mock.calls.length;
  press("v");
  await see("6");
  expect(notice()).toBe("1ページ表示にしました。6ページ");
  await wait(400);
  press("v");
  await see("6", "7");
  expect(notice()).toBe("見開き表示にしました。6から7ページ");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
});

it("goes from 7 to 6-7 and back to 7, and leaving writes the page read before", async () => {
  writePageMode(true, "single");
  const put = await opened("b1", 6, "7");
  const saves = put.mock.calls.length;
  press("v");
  await see("6", "7");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
  dispatchEvent(new Event("pagehide"));
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 6, completed: false });
  press("v");
  await see("7");
  press("v");
  await see("6", "7");
  press("ArrowLeft"); // nothing is skipped or repeated when reading on
  await see("8", "9");
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 7, completed: false }));
});

it("does not finish a book by showing the last page beside the one being read", async () => {
  writePageMode(true, "single");
  const put = await opened("b1", 22, "23");
  const saves = put.mock.calls.length;
  press("v");
  await see("23", "24");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
  press("ArrowLeft"); // past the end: the volume was read
  await vi.waitFor(() =>
    expect(put.mock.calls.some(([id, p]) => id === "b1" && p.page === 22 && p.completed)).toBe(
      true,
    ),
  );
});

it("does not unfinish a book by leaving the last spread for one page", async () => {
  const put = await opened("b1", 22, "23", "24");
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 22, completed: true });
  const saves = put.mock.calls.length;
  press("v");
  await see("23");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
  dispatchEvent(new Event("pagehide"));
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 22, completed: true });
  press("ArrowLeft");
  await see("24");
});

it("keeps a wide page alone in both modes", async () => {
  await opened("b1", 9, "10");
  press("v");
  await vi.waitFor(() => expect(notice()).toBe("1ページ表示にしました。10ページ"));
  expect(shown()).toEqual(["10"]);
  press("v");
  await vi.waitFor(() => expect(notice()).toBe("見開き表示にしました。10ページ"));
  expect(shown()).toEqual(["10"]);
  press("ArrowLeft");
  await see("11", "12");
});

it("closes the guide to the next volume, so that the switch is seen", async () => {
  await opened("b1", 22, "23", "24");
  press("ArrowLeft");
  await vi.waitFor(() => expect(root.querySelector(".volume-guide")).not.toBeNull());
  press("v");
  await see("23");
  expect(root.querySelector(".volume-guide")).toBeNull();
});

it("remembers the choice for the next book, separately for each shape of window", async () => {
  await opened("b1", 5, "6", "7");
  press("v");
  await see("6");
  turn(false);
  await see("6");
  press("v");
  await see("6", "7");
  turn(true);
  await see("6");
  open("b5", 3);
  await see("4");
  turn(false);
  await see("4", "5");
});

it("switches with the button in the menu, which names the current mode", async () => {
  await opened("b1", 5, "6", "7");
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き（V）"));
  button()?.click();
  await see("6");
  expect(button()?.textContent).toBe("表示：1ページ（V）");
});

it("ignores V when single-character shortcuts are off, but not the button", async () => {
  localStorage.setItem("mmv.characterKeys", "false");
  await opened("b1", 5, "6", "7");
  press("v");
  await wait(50);
  expect(shown()).toEqual(["6", "7"]);
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き"));
  button()?.click();
  await see("6");
});

it("turns the shift off in one-page view, also in a landscape window", async () => {
  const put = vi.spyOn(mock, "putSettings");
  await opened("b1", 5, "6", "7");
  press("v");
  await see("6");
  press(" ");
  const shift = () => root.querySelector<HTMLButtonElement>(".shift-spread");
  await vi.waitFor(() => expect(shift()?.disabled).toBe(true));
  expect(shift()?.textContent).toContain("1ページ表示のため");
  press("s");
  await vi.waitFor(() => expect(notice()).toContain("1ページ表示のため"));
  expect(put).not.toHaveBeenCalled();
});
