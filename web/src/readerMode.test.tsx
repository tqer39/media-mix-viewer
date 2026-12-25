import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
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
const press = (key: string, shiftKey = false) =>
  dispatchEvent(new KeyboardEvent("keydown", { key, shiftKey, cancelable: true }));
const notice = () => root.querySelector(".reader-notice")?.textContent ?? "";
const button = () => root.querySelector<HTMLButtonElement>(".page-mode");
const turn = (landscape: boolean) => {
  wide = landscape;
  resized();
};

function open(bookId: string, startAt?: number) {
  render(null, root); // leaves the book on screen first, which saves its position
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
  await mock.putSettings("b1", { landscapeMode: "single" });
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
  await mock.putSettings("b1", { landscapeMode: "single" });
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

it("remembers the choice for the book, separately for each shape of window", async () => {
  const sent = vi.spyOn(mock, "putSettings");
  await opened("b1", 5, "6", "7");
  press("v");
  await see("6");
  turn(false);
  await wait(50); // looks the same: one page, now for the other shape
  press("v");
  await see("6", "7");
  turn(true);
  await see("6");
  turn(false);
  await see("6", "7");
  // Only the shape on screen is sent, so the other one is never overwritten.
  await vi.waitFor(() =>
    expect(sent.mock.calls).toEqual([
      ["b1", { landscapeMode: "single" }],
      ["b1", { portraitMode: "double" }],
    ]),
  );
  open("b5", 3); // another book follows the window
  await see("4");
  turn(true);
  await see("4", "5");
});

it("shows on a second device what the first one chose, and keeps what both chose", async () => {
  open("b1", 5); // both devices open the book before either chooses
  await see("6", "7");
  await mock.putSettings("b1", { portraitMode: "double" }); // chosen on the other device
  press("v");
  await see("6");
  await vi.waitFor(async () =>
    expect((await mock.getBook("b1")).settings).toMatchObject({
      landscapeMode: "single",
      portraitMode: "double",
    }),
  );
  localStorage.clear(); // the second device has nothing stored
  open("b1", 5);
  await see("6");
  turn(false);
  await see("6", "7");
});

it("shows one page on an upright phone where only landscape was set to two", async () => {
  await mock.putSettings("b1", { landscapeMode: "double" });
  wide = false;
  open("b1", 5);
  await see("6");
  turn(true);
  await see("6", "7");
});

it("does not use a mode left on the device by an earlier trial", async () => {
  localStorage.setItem("mmv.pageMode", '{"landscape":"single","portrait":"double"}');
  open("b1", 5);
  await see("6", "7");
  turn(false);
  await see("6");
});

it("goes back to auto for both shapes, without changing the position", async () => {
  await mock.putSettings("b1", { landscapeMode: "single", portraitMode: "double", shift: true });
  const put = await opened("b1", 6, "7");
  const saves = put.mock.calls.length;
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：1ページ・選択中（V）"));
  root.querySelector<HTMLButtonElement>(".page-mode-auto")?.click();
  await see("7", "8");
  expect(notice()).toBe("自動に戻し、見開き表示にしました。7から8ページ");
  expect(button()?.textContent).toBe("表示：見開き・自動（V）");
  expect(root.querySelector(".page-mode-auto")).toBeNull();
  await vi.waitFor(async () =>
    expect((await mock.getBook("b1")).settings).toMatchObject({
      landscapeMode: "auto",
      portraitMode: "auto",
      shift: true,
    }),
  );
  turn(false);
  await see("7");
  turn(true);
  await see("7", "8");
  await wait(400);
  expect(put.mock.calls.length).toBe(saves);
});

it("offers to go back to auto while only the other shape has a choice", async () => {
  await mock.putSettings("b1", { portraitMode: "double" });
  open("b1", 5);
  await see("6", "7");
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き・自動（V）"));
  expect(root.querySelector(".page-mode-auto")).not.toBeNull();
});

it("says so when the choice could not be saved, and keeps it on screen", async () => {
  open("b1", 5);
  await see("6", "7");
  vi.spyOn(mock, "putSettings").mockRejectedValueOnce(new Error("offline"));
  press("v");
  await see("6");
  await vi.waitFor(() => expect(notice()).toContain("表示の選び方を保存できませんでした"));
  expect(shown()).toEqual(["6"]);
  open("b1", 5);
  await see("6", "7");
});

it("reports a failure for one shape although the other one was saved after it", async () => {
  open("b1", 5);
  await see("6", "7");
  let fail = () => {};
  vi.spyOn(mock, "putSettings").mockImplementationOnce(
    () => new Promise((_, reject) => (fail = () => reject(new Error("offline")))),
  );
  press("v");
  await see("6");
  turn(false);
  await wait(50); // looks the same: one page, now for the other shape
  press("v");
  await see("6", "7");
  await wait(20);
  fail();
  await vi.waitFor(() => expect(notice()).toContain("表示の選び方を保存できませんでした"));
});

// Opening is not reading: a book read to 7 on one page opens on 6-7, still at 7.
it("keeps the position when a book is opened again in the other mode", async () => {
  await mock.putSettings("b1", { landscapeMode: "single" });
  const put = await opened("b1", 6, "7");
  press("v");
  await see("6", "7");
  await vi.waitFor(async () =>
    expect((await mock.getBook("b1")).settings.landscapeMode).toBe("double"),
  );
  open("b1");
  await see("6", "7");
  await wait(400);
  render(null, root);
  await wait(50); // the position is saved once more on leaving
  expect(put.mock.calls.every(([, p]) => p.page === 6 && !p.completed)).toBe(true);
  open("b1");
  await see("6", "7");
  press("ArrowRight");
  await see("4", "5");
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(3));
});

it("does not finish a book by opening it on the last spread, but reading on does", async () => {
  await mock.putProgress("b1", { page: 22, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  open("b1");
  await see("23", "24");
  await wait(400);
  expect(put.mock.calls.length).toBeGreaterThan(0);
  expect(put.mock.calls.every(([, p]) => p.page === 22 && !p.completed)).toBe(true);
  press("ArrowLeft");
  await vi.waitFor(() =>
    expect(put.mock.calls.some(([id, p]) => id === "b1" && p.page === 22 && p.completed)).toBe(
      true,
    ),
  );
});

it("finishes the book when Shift + ← leaves its last spread for the next volume", async () => {
  await mock.putProgress("b1", { page: 22, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  history.replaceState(null, "", "#/s/self/read/b1");
  open("b1");
  await see("23", "24");
  await wait(400);
  expect(put.mock.calls.every(([, p]) => p.page === 22 && !p.completed)).toBe(true);
  press("ArrowLeft", true);
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b2"));
  render(null, root); // the next volume takes its place
  await wait(50);
  expect(put.mock.calls.at(-1)).toEqual(["b1", { page: 22, completed: true }, { keepalive: true }]);
});

it("does not move the position when Shift + ← is pressed before the last spread", async () => {
  await mock.putProgress("b1", { page: 6, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  open("b1");
  await see("6", "7");
  press("ArrowLeft", true);
  await wait(400);
  render(null, root);
  await wait(50); // the position is saved once more on leaving
  expect(put.mock.calls.every(([, p]) => p.page === 6 && !p.completed)).toBe(true);
});

it("does not finish the book when Shift + → leaves its last spread for the previous volume", async () => {
  await mock.putProgress("b2", { page: 19, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  history.replaceState(null, "", "#/s/self/read/b2");
  open("b2");
  await see("20", "21");
  press("ArrowRight", true);
  // The volumes are looked up at the end of this one, so the first press may come too early.
  await vi.waitFor(() => {
    if (location.hash === "#/s/self/read/b2") press("ArrowRight", true);
    expect(location.hash).toBe("#/s/self/read/b1");
  });
  const before = put.mock.calls.length;
  render(null, root);
  await vi.waitFor(() => expect(put.mock.calls.length).toBeGreaterThan(before));
  expect(put.mock.calls.every(([, p]) => p.page === 19 && !p.completed)).toBe(true);
});

// The window turned, or a video shown or closed beside the pages: neither is reading.
describe.each(["the window", "a video"])("when %s changes the layout after a page turn", (what) => {
  const dock = document.createElement("aside");
  const upright = (on: boolean) => {
    if (what === "a video") dock.className = on ? "dock split" : "dock";
    turn(!on);
  };
  beforeEach(() => document.body.append(dock));
  afterEach(() => {
    dock.className = "";
    dock.remove();
  });
  /** What is saved from now on, also when the reader is left. */
  const leave = async (put: Awaited<ReturnType<typeof opened>>, before: number) => {
    await wait(400);
    const calls = put.mock.calls.length;
    render(null, root);
    await vi.waitFor(() => expect(put.mock.calls.length).toBeGreaterThan(calls));
    return put.mock.calls.slice(before).map(([, p]) => [p.page, p.completed]);
  };

  it("keeps a finished book finished", async () => {
    const put = await opened("b1", 20, "21", "22");
    press("ArrowLeft");
    await see("23", "24");
    await vi.waitFor(() =>
      expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 22, completed: true }),
    );
    const before = put.mock.calls.length;
    upright(true);
    await see("23");
    upright(false);
    await see("23", "24");
    upright(true);
    await see("23");
    expect(await leave(put, before)).toEqual([[22, true]]);
  });

  it.each([
    ["the next volume is opened", "ArrowLeft"],
    ["the guide is closed", "ArrowRight"],
  ])("keeps a finished book finished when it happens under the guide and %s", async (_, key) => {
    history.replaceState(null, "", "#/s/self/read/b1");
    const put = await opened("b1", 22, "23", "24");
    press("ArrowLeft");
    await vi.waitFor(() => expect(root.querySelector(".volume-guide h2")).not.toBeNull());
    await vi.waitFor(() =>
      expect(put.mock.calls.filter(([id]) => id === "b1").at(-1)?.[1]).toEqual({
        page: 22,
        completed: true,
      }),
    );
    upright(true);
    await wait(50); // the guide looks the same
    press(key);
    if (key === "ArrowLeft") await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b2"));
    else await see("23");
    await wait(400);
    const calls = put.mock.calls.length;
    render(null, root);
    await vi.waitFor(() => expect(put.mock.calls.length).toBeGreaterThan(calls));
    const saved = put.mock.calls.filter(([id]) => id === "b1").map(([, p]) => p);
    expect(saved.every((p) => p.page === 22 && p.completed)).toBe(true);
  });

  it("does not go back to the first page of the spread", async () => {
    const put = await opened("b1", 4, "4", "5");
    upright(true);
    await see("5");
    press("ArrowLeft");
    await see("6");
    press("ArrowLeft");
    await see("7");
    await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(6));
    const before = put.mock.calls.length;
    upright(false);
    await see("6", "7");
    expect(await leave(put, before)).toEqual([[6, false]]);
  });

  it("does not finish the book by showing its last page, but reading on does", async () => {
    const put = await opened("b1", 21, "21", "22");
    upright(true);
    await see("22");
    press("ArrowLeft");
    await see("23");
    await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(22));
    const before = put.mock.calls.length;
    upright(false);
    await see("23", "24");
    await wait(400);
    expect(put.mock.calls.length).toBe(before);
    press("ArrowLeft");
    await vi.waitFor(() =>
      expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 22, completed: true }),
    );
  });
});

// Mock book b5 is the last volume. Shifted: 1 | 2 | 3-4 | 5-6.
it("finishes the last volume by reading on, but not by opening and closing it", async () => {
  await mock.putSettings("b5", { shift: true });
  await mock.putProgress("b5", { page: 4, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  open("b5");
  await see("5", "6");
  await wait(400);
  render(null, root);
  await wait(50); // the position is saved once more on leaving
  expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 4, completed: false });
  open("b5");
  await see("5", "6");
  press("ArrowLeft");
  await vi.waitFor(() => expect(root.textContent).toContain("最後の巻です"));
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 4, completed: true }));
});

describe("beside a video", () => {
  let dock: HTMLElement;
  const split = (on: boolean) => {
    dock.classList.toggle("split", on);
    turn(!on); // half the window is upright
  };
  beforeEach(() => {
    dock = document.createElement("aside");
    dock.className = "dock";
    document.body.append(dock);
  });
  afterEach(() => dock.remove());

  it("switches only while the video is there, and saves nothing", async () => {
    await mock.putSettings("b1", { landscapeMode: "double" });
    const put = await opened("b1", 6, "6", "7");
    const sent = vi.spyOn(mock, "putSettings");
    split(true);
    await see("7");
    await wait(400);
    press(" ");
    await vi.waitFor(() => expect(button()?.textContent).toBe("表示：1ページ・自動（V）"));
    // This one would change the book everywhere.
    expect(root.querySelector(".page-mode-auto")).toBeNull();
    const saves = put.mock.calls.length;
    press("v");
    await see("6", "7");
    expect(notice()).toBe("動画を並べている間だけ、見開き表示にしました。6から7ページ");
    expect(button()?.textContent).toBe("表示：見開き・並べている間だけ（V）");
    button()?.click();
    await see("7");
    expect(notice()).toBe("1ページ表示に戻しました。7ページ");
    expect(button()?.textContent).toBe("表示：1ページ・自動（V）");
    press("v");
    await see("6", "7");
    await wait(400);
    expect(put.mock.calls.length).toBe(saves);

    split(false);
    await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き・選択中（V）"));
    split(true); // starts from the book's own choice again
    await see("7");
    expect(sent).not.toHaveBeenCalled();
  });

  it("keeps the position when the video goes and the page mode with it", async () => {
    const put = await opened("b1", 18, "19", "20");
    split(true);
    await see("19");
    press("v");
    await see("19", "20");
    press("ArrowLeft");
    await see("21", "22");
    turn(true); // the divider was moved: still beside the video
    await wait(50);
    press("v");
    await see("21");
    press("ArrowLeft");
    await see("22");
    press("ArrowLeft");
    await see("23");
    await wait(400);
    expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 22, completed: false });
    const saves = put.mock.calls.length;
    dock.classList.remove("split");
    resized();
    await see("23", "24");
    expect(notice()).toBe("");
    await wait(400);
    expect(put.mock.calls.length).toBe(saves);
  });
});

it("switches with the button in the menu, which names the current mode", async () => {
  await opened("b1", 5, "6", "7");
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き・自動（V）"));
  button()?.click();
  await see("6");
  expect(button()?.textContent).toBe("表示：1ページ・選択中（V）");
});

it("ignores V when single-character shortcuts are off, but not the button", async () => {
  localStorage.setItem("mmv.characterKeys", "false");
  await opened("b1", 5, "6", "7");
  press("v");
  await wait(50);
  expect(shown()).toEqual(["6", "7"]);
  press(" ");
  await vi.waitFor(() => expect(button()?.textContent).toBe("表示：見開き・自動"));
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
  expect(put.mock.calls).toEqual([["b1", { landscapeMode: "single" }]]);
});
