// The page in the reader's address: it follows the reader, opens there again, and never
// moves the saved position by itself.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { settleAddress } from "./address";
import { MockClient } from "./api/mock";
import { RoutedViews } from "./main";
import { closeMedia, currentMedia, openMedia } from "./media";
import { clientFor, DEFAULT_SERVER, endpointTag, pageTag, saveServers } from "./servers";
import { screenRetry } from "./views/common";

vi.mock("./views/Dock", () => ({ Dock: () => null }));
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

const AT = `at=${pageTag(DEFAULT_SERVER)}`;
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
let root: HTMLElement;
let mock: MockClient;
let wide = false;
let resized = () => {};
/** The page is being torn down for a reload: a browser runs none of that. */
let dead = false;
const put = vi.fn();

beforeEach(() => {
  wide = false;
  dead = false;
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(changed: () => void) {
        resized = changed;
      }
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("scrollTo", vi.fn());
  vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(() => (wide ? 1200 : 400));
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(800);
  saveServers([DEFAULT_SERVER]);
  mock = new MockClient();
  put.mockReset().mockImplementation((id, p) => mock.putProgress(id, p));
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getBook", "getSeries", "putSettings", "listSeries", "listContinue"] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  vi.spyOn(proto, "putProgress").mockImplementation(async (id, p) => {
    if (!dead) await put(id, p);
  });
  vi.spyOn(proto, "listGroups").mockResolvedValue([]);
  vi.spyOn(proto, "workMemberships").mockResolvedValue([]);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) =>
    Response.json(
      /\/links\b/.test(input instanceof Request ? input.url : String(input))
        ? { works: [], admin: false }
        : [],
    ),
  );
  root = document.createElement("div");
  document.body.append(root);
});
async function teardown() {
  render(null, root);
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
}
afterEach(async () => {
  await teardown();
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});

const shown = () =>
  [...root.querySelectorAll(".page-img")].map((i) => i.getAttribute("alt")?.replace("ページ ", ""));
const see = (...pages: string[]) => vi.waitFor(() => expect(shown()).toEqual(pages));
const press = (key: string, init: KeyboardEventInit = {}) =>
  dispatchEvent(new KeyboardEvent("keydown", { key, cancelable: true, ...init }));
const address = (hash: string) =>
  vi.waitFor(() => expect(location.hash).toBe(hash), { timeout: 3000 });
const further = () => root.querySelector<HTMLButtonElement>(".reader-further");
const record = async (id: string) => {
  const p = (await mock.getBook(id)).progress;
  return p && [p.page, p.completed];
};
const recorded = (id: string, page: number, completed = false) =>
  vi.waitFor(async () => expect(await record(id)).toEqual([page, completed]));

async function load(hash: string, state: unknown = null) {
  history.replaceState(state, "", hash);
  settleAddress();
  const listen = vi.spyOn(window, "addEventListener");
  render(<RoutedViews />, root);
  await vi.waitFor(() => expect(listen.mock.calls.map(([type]) => type)).toContain("hashchange"));
  listen.mockRestore();
}
async function reload() {
  dispatchEvent(new Event("pagehide"));
  await wait(20);
  const device = Object.entries(localStorage);
  dead = true;
  await teardown();
  dead = false;
  for (const [key, value] of device) localStorage.setItem(key, value);
  await load(location.hash, history.state);
}

// Mock series s1: b1 (24 pages, 10 and 18 wide), b2 (21), b6 (5), b5 (6).
it("follows the reader without adding to the history, and opens there after a reload", async () => {
  await mock.putProgress("b1", { page: 5, completed: false });
  await load("#/s/self/read/b1?in=c1", { kept: 1 });
  await see("6");
  const length = history.length;
  await address(`#/s/self/read/b1?p=6&in=c1&${AT}`);
  await recorded("b1", 5);
  press("ArrowLeft");
  press("ArrowLeft");
  await vi.waitFor(() => expect(shown()).not.toEqual(["6"]));
  press("ArrowLeft");
  await vi.waitFor(() => expect(location.hash).toContain("p=8&"), { timeout: 3000 });
  expect(history.length).toBe(length);
  expect(history.state).toMatchObject({ kept: 1 });
  await recorded("b1", 7);
  await reload();
  await see("8");
  expect(further()).toBeNull();
  press("ArrowLeft");
  await see("9");
  await recorded("b1", 8); // reading on is saved as usual
});

/** The pages of b1 were edited: the server moves the record along with its page. */
async function edited(revision: string, page: number) {
  const get = MockClient.prototype.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementation(async (id) => ({
    ...(await get(id)),
    ...(id === "b1" ? { pageRevision: revision } : {}),
  }));
  await mock.putProgress("b1", { page, completed: false });
}
const leave = async () => {
  location.hash = "#/more";
  await vi.waitFor(() => expect(root.querySelector(".reader")).toBeNull());
};
it.each([
  ["deleted", "Back", "", 7, 5],
  ["deleted", "a reload", "", 7, 5],
  ["deleted again", "Back", "e1", 7, 5],
  ["restored", "Back", "e1", 5, 7],
  ["restored", "a reload", "e1", 5, 7],
])("pages were %s: %s goes on from the record, not from the old page", async (...given) => {
  const [, how, revision, before, after] = given;
  if (revision) await edited(revision, before);
  else await mock.putProgress("b1", { page: before, completed: false });
  await load("#/s/self/read/b1");
  await see(`${before + 1}`);
  await vi.waitFor(() => expect(location.hash).toContain(`p=${before + 1}&`), { timeout: 3000 });
  await wait(400);
  if (how === "Back") await leave();
  await edited("e2", after);
  if (how === "Back") history.back();
  else await reload();
  await see(`${after + 1}`);
  await vi.waitFor(() => expect(location.hash).toContain(`p=${after + 1}&`), { timeout: 3000 });
  expect(further()).toBeNull();
  press("ArrowLeft");
  await recorded("b1", after + 1);
});

it("the pages were edited while the reader was open: built again, it goes on from the record", async () => {
  await mock.putProgress("b1", { page: 7, completed: false });
  await load("#/s/self/read/b1");
  await see("8");
  await wait(400);
  await edited("e1", 5);
  dispatchEvent(new Event(screenRetry));
  await see("6");
  await recorded("b1", 5);
});

it("an edited book opens at the page of its address while it is the same edition", async () => {
  await edited("e1", 20);
  await load("#/s/self/read/b1?p=8");
  await see("8");
  await vi.waitFor(() => expect(location.hash).toContain("p=8&at="), { timeout: 3000 });
  const address = location.hash;
  await reload();
  await see("8");
  await leave();
  history.back();
  await see("8");
  expect(location.hash).toBe(address);
  expect(further()?.textContent).toBe("続きは21ページ");
  expect(await record("b1")).toEqual([20, false]);
  await leave();
  // From a list, or from before the address named the edition: as chosen.
  location.hash = `#/s/self/read/b1?p=4&at=${endpointTag(DEFAULT_SERVER)}`;
  await see("4");
});

it("names the first page of two, like the record", async () => {
  wide = true;
  await load("#/s/self/read/b1?p=7");
  await see("6", "7");
  await address(`#/s/self/read/b1?p=7&${AT}`); // as given until the reader moves
  press("ArrowLeft");
  await see("8", "9");
  await address(`#/s/self/read/b1?p=8&${AT}`);
  await recorded("b1", 7);
});

it("does not move the position by opening an address, and offers to go on", async () => {
  await mock.putProgress("b1", { page: 20, completed: false });
  await load("#/s/self/read/b1?page=4"); // the older form, counted from 0
  await see("5");
  await address(`#/s/self/read/b1?p=5&${AT}`);
  await wait(400);
  dispatchEvent(new Event("pagehide"));
  await wait(20);
  expect(put).not.toHaveBeenCalled();
  expect(further()?.textContent).toBe("続きは21ページ");
  // Reading on from here is saved; the way to page 21 is then in the menu.
  press("ArrowLeft");
  await see("6");
  await recorded("b1", 5);
  expect(further()).toBeNull();
  press(" ");
  await vi.waitFor(() => expect(further()?.closest(".menu")).toBeTruthy());
  further()?.click();
  await see("21");
  expect(further()).toBeNull();
  await recorded("b1", 20);
  await address(`#/s/self/read/b1?p=21&${AT}`);
});

const CHAPTERS = [
  { id: "c1", title: "One", startPage: 0, endPage: 5 },
  { id: "c2", title: "Two", startPage: 6, endPage: 12 },
];
async function chaptered() {
  const get = mock.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementation(async (id) => {
    const segments = CHAPTERS.map((c) => ({ ...c, bookId: id, tags: [] }));
    return { ...(await get(id)), segments } as unknown as Awaited<ReturnType<typeof get>>;
  });
}
const stage = () => root.querySelector(".stage") as HTMLElement;
const touch = (type: string, x: number) => {
  const e = new Event(type, { bubbles: true });
  const at = [{ clientX: x, clientY: 100 }];
  Object.assign(e, { touches: at, changedTouches: at });
  stage().dispatchEvent(e);
};
const inMenu = async (selector: string, act: (el: HTMLInputElement) => void) => {
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(selector)).toBeTruthy());
  act(root.querySelector(selector) as HTMLInputElement);
};
/** Each leaves the page on screen as it is: at the first page, or anywhere. */
const back = () => press("ArrowRight");
const slider = () =>
  inMenu(".seek", (el) => el.dispatchEvent(new Event("input", { bubbles: true })));
const chapter = (id: string) =>
  inMenu(".segment-nav select", (el) => {
    el.value = id;
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
const STILL: [string, string, number, () => unknown][] = [
  ["the key back", "b1", 1, back],
  ["PageUp", "b1", 1, () => press("PageUp")],
  [
    "a tap on the right",
    "b1",
    1,
    () => {
      vi.spyOn(stage(), "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 400, 800));
      stage().dispatchEvent(new MouseEvent("click", { bubbles: true, clientX: 390 }));
    },
  ],
  [
    "a swipe back",
    "b1",
    1,
    () => {
      touch("touchstart", 300);
      touch("touchend", 100);
    },
  ],
  [
    "the wheel upwards",
    "b1",
    1,
    () =>
      root
        .querySelector(".page-img")
        ?.dispatchEvent(new WheelEvent("wheel", { bubbles: true, deltaY: -100 })),
  ],
  ["the slider", "b1", 1, slider],
  ["the slider elsewhere", "b1", 5, slider],
  ["the chapter on screen", "b1", 1, () => chapter("c1")],
  ["the chapter on screen elsewhere", "b1", 7, () => chapter("c2")],
  // b6 has a volume before it: its guide covers the page and is closed again.
  [
    "the guide to the volume before",
    "b6",
    1,
    async () => {
      back();
      await vi.waitFor(() => expect(root.querySelector(".volume-guide")).toBeTruthy());
      press("Escape");
    },
  ],
  [
    "the guide to the volume before, left by going on",
    "b6",
    1,
    async () => {
      back();
      await vi.waitFor(() => expect(root.querySelector(".volume-guide")).toBeTruthy());
      press("ArrowLeft");
    },
  ],
];
it.each(STILL)("%s moves nothing, so the position stays", async (_, id, page, act) => {
  await chaptered();
  await mock.putProgress(id, { page: 3 + page, completed: false });
  await load(`#/s/self/read/${id}?p=${page}`);
  await see(String(page));
  const go = `続きは${4 + page}ページ`;
  expect(further()?.textContent).toBe(go);
  await act();
  await wait(400);
  await see(String(page));
  expect(further()?.textContent).toBe(go);
  dispatchEvent(new Event("pagehide"));
  await wait(20);
  expect(put).not.toHaveBeenCalled();
  // The next turn is reading on.
  press("ArrowLeft");
  await see(String(page + 1));
  await recorded(id, page);
});

it("choosing the second page of the two on screen moves nothing either", async () => {
  wide = true;
  await chaptered();
  await mock.putProgress("b1", { page: 20, completed: false });
  await load("#/s/self/read/b1?p=6");
  await see("6", "7");
  await chapter("c2"); // starts at page 7
  await wait(400);
  await see("6", "7");
  expect(await record("b1")).toEqual([20, false]);
  expect(put).not.toHaveBeenCalled();
});

it("opening the volume before from its guide leaves the position of this one", async () => {
  await mock.putProgress("b6", { page: 3, completed: false });
  await mock.putProgress("b2", { page: 4, completed: false });
  await load("#/s/self/read/b6?p=1");
  await see("1");
  back();
  await vi.waitFor(() => expect(root.querySelector(".volume-guide")).toBeTruthy());
  await wait(50);
  back();
  await see("21");
  await wait(400);
  expect(await record("b6")).toEqual([3, false]);
  expect(await record("b2")).toEqual([4, false]);
  press("ArrowRight"); // a turn is reading
  await see("20");
  await recorded("b2", 19);
});

it("a reload right after a turn and the volume before opens its last page again", async () => {
  await mock.putProgress("b2", { page: 3, completed: false });
  await load("#/s/self/read/b6?p=2");
  await see("2");
  press("ArrowLeft");
  await see("3");
  press("ArrowRight", { shiftKey: true });
  await see("21");
  expect(location.hash).toBe(`#/s/self/read/b2?p=21&${AT}`);
  await reload();
  await see("21");
  await wait(400);
  expect(await record("b2")).toEqual([3, false]);
});

it("going on from the last page finishes the book, also when opened there", async () => {
  await mock.putProgress("b1", { page: 5, completed: false });
  await load("#/s/self/read/b1?p=24");
  await see("24");
  await wait(400);
  expect(await record("b1")).toEqual([5, false]);
  press("ArrowLeft");
  await recorded("b1", 23, true);
});

it("a reload right after one turn opens the page turned to", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  await address(`#/s/self/read/b1?p=3&${AT}`);
  await wait(1000);
  press("ArrowLeft");
  await see("4");
  await wait(20);
  expect(location.hash).toBe(`#/s/self/read/b1?p=4&${AT}`); // without pagehide
});

it("closing right after quick turns saves the last page and leaves the history alone", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  for (const page of ["4", "5", "6"]) {
    press("ArrowLeft");
    await see(page);
  }
  const replace = vi.spyOn(history, "replaceState");
  const push = vi.spyOn(history, "pushState");
  try {
    dispatchEvent(new Event("pagehide"));
    await recorded("b1", 5);
    // WebKit: changing the address here broke Back and Forward after a reload.
    expect(replace).not.toHaveBeenCalled();
    expect(push).not.toHaveBeenCalled();
  } finally {
    replace.mockRestore();
    push.mockRestore();
  }
});

it("does not send a failed position when the tab closes, but once there is a connection", async () => {
  vi.spyOn(console, "warn").mockImplementation(() => {});
  await load("#/s/self/read/b1?p=3");
  await see("3");
  put.mockRejectedValue(new Error("offline"));
  press("ArrowLeft");
  await see("4");
  await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(1));
  await wait(10);
  put.mockImplementation((id, p) => mock.putProgress(id, p));
  dispatchEvent(new Event("pagehide"));
  await wait(20);
  expect(put).toHaveBeenCalledTimes(1);
  dispatchEvent(new Event("online"));
  await recorded("b1", 3);
});

it("an older answer does not stand for the last position sent", async () => {
  vi.spyOn(console, "warn").mockImplementation(() => {});
  await load("#/s/self/read/b1?p=3");
  await see("3");
  let answer = () => {};
  put.mockImplementationOnce(() => new Promise<void>((resolve) => (answer = resolve)));
  press("ArrowLeft"); // page 4: the answer is slow
  await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(1));
  press("ArrowLeft"); // page 5 is taken
  await recorded("b1", 4);
  put.mockRejectedValueOnce(new Error("offline"));
  press("ArrowRight"); // page 4 again is not
  await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(3));
  answer();
  await wait(10);
  dispatchEvent(new Event("online"));
  await recorded("b1", 3);
});

it("Backspace right after quick turns leaves the last page to come back to", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  press("ArrowLeft");
  await see("4");
  press("ArrowLeft");
  await see("5");
  press("Backspace");
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/book/b1"));
  await vi.waitFor(() => expect(root.querySelector(".reader")).toBeNull());
  history.back();
  await see("5");
});

it("has nothing to go on with in a finished book, and leaves it finished", async () => {
  await mock.putProgress("b1", { page: 23, completed: true });
  await load("#/s/self/read/b1?p=5");
  await see("5");
  await wait(400);
  expect(further()).toBeNull();
  await reload();
  await see("5");
  expect(await record("b1")).toEqual([23, true]);
});

it.each([
  ["p=99", "24", 24],
  ["p=0", "6", 6],
  ["p=-1", "6", 6],
  ["p=x", "6", 6],
])("opens %s at page %s", async (query, page, p) => {
  await mock.putProgress("b1", { page: 5, completed: false });
  await load(`#/s/self/read/b1?${query}`);
  await see(page);
  await address(`#/s/self/read/b1?p=${p}&${AT}`);
  await wait(400);
  expect(await record("b1")).toEqual([5, false]);
});

it("sends a position the server did not get, also when the address has the page", async () => {
  await mock.putProgress("b1", { page: 5, completed: false });
  await wait(5);
  put.mockRejectedValue(new Error("offline"));
  vi.spyOn(console, "warn").mockImplementation(() => {});
  await load("#/s/self/read/b1");
  await see("6");
  press("ArrowLeft");
  await see("7");
  await address(`#/s/self/read/b1?p=7&${AT}`);
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(6));
  await wait(10);
  put.mockImplementation((id, p) => mock.putProgress(id, p));
  await reload();
  await see("7");
  await recorded("b1", 6);
});

it("does not send a position again that the server has with a time in whole seconds", async () => {
  await load("#/s/self/read/b1");
  await see("1");
  press("ArrowLeft");
  await see("2");
  await recorded("b1", 1);
  await address(`#/s/self/read/b1?p=2&${AT}`);
  const get = mock.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementation(async (id) => {
    const book = await get(id);
    const updatedAt = "2020-01-01T00:00:00Z"; // older than the copy on this device
    return { ...book, progress: book.progress && { ...book.progress, updatedAt } };
  });
  put.mockClear();
  await reload();
  await see("2");
  await wait(400);
  expect(put).not.toHaveBeenCalled();
});

it("a tab left open does not take back what another one read", async () => {
  await load("#/s/self/read/b1");
  await see("1");
  press("ArrowLeft");
  await see("2");
  await recorded("b1", 1);
  await address(`#/s/self/read/b1?p=2&${AT}`);
  await mock.putProgress("b1", { page: 16, completed: false }); // the other tab
  await reload();
  await see("2");
  await wait(400);
  expect(await record("b1")).toEqual([16, false]);
  expect(further()?.textContent).toBe("続きは17ページ");
  further()?.click();
  await see("17");
  await recorded("b1", 16);
});

it("coming back in another shape is not reading either, also in a finished book", async () => {
  wide = true;
  await load("#/s/self/read/b1?p=22");
  await see("21", "22");
  press("ArrowLeft");
  await see("23", "24");
  await recorded("b1", 22, true);
  await address(`#/s/self/read/b1?p=23&${AT}`);
  wide = false; // one page: the last one is not on screen when coming back
  resized();
  await see("23");
  await reload();
  await see("23");
  wide = true;
  resized();
  await see("23", "24");
  await wait(400);
  expect(await record("b1")).toEqual([22, true]);
  expect(location.hash).toBe(`#/s/self/read/b1?p=23&${AT}`);
});

it("what is read elsewhere while an opened page is on screen stays, until a turn", async () => {
  await load("#/s/self/read/b1?p=6");
  await see("6");
  await mock.putProgress("b1", { page: 18, completed: false });
  await wait(400);
  location.hash = "#/s/self/book/b1";
  await wait(100);
  expect(await record("b1")).toEqual([18, false]);
});

it("Back and Forward show the page of each entry, also of the same book", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  press("ArrowLeft");
  await see("4");
  await recorded("b1", 3);
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(".reader-info a")).toBeTruthy());
  // Right after a turn, before the address would follow by itself.
  press("ArrowLeft");
  await see("5");
  root.querySelector<HTMLAnchorElement>(".reader-info dd a")?.click();
  await vi.waitFor(() => expect(location.hash).toContain("/series/"));
  await recorded("b1", 4);
  location.hash = "#/s/self/read/b1?p=12"; // the same book again, read further
  await see("12");
  press("ArrowLeft");
  await see("13");
  await recorded("b1", 12);
  await address(`#/s/self/read/b1?p=13&${AT}`);
  history.go(-2);
  await see("5");
  expect(history.state).toMatchObject({ mmvReaderReturn: false });
  await wait(400);
  expect(await record("b1")).toEqual([12, false]);
  expect(further()?.textContent).toBe("続きは13ページ");
  // An address typed over the reader opens there, even the one it was opened with.
  location.hash = "#/s/self/read/b1?p=3";
  await see("3");
});

it("the reader stays as it is under settings and beside the list of audio and video", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(".menu")).toBeTruthy());
  const menu = root.querySelector(".menu");
  press("ArrowLeft");
  await see("4");
  press(",", { ctrlKey: true });
  await vi.waitFor(() => expect(location.hash).toBe("#/settings"));
  await wait(400);
  expect(location.hash).toBe("#/settings"); // the page of the hidden reader waits
  press("Escape");
  await address(`#/s/self/read/b1?p=4&${AT}`);
  expect(root.querySelector(".menu")).toBe(menu); // never rebuilt
  openMedia({ list: "self" });
  const list = "media=list&media-server=self";
  await address(`#/s/self/read/b1?p=4&${AT}&${list}`);
  press("ArrowLeft");
  await see("5");
  await address(`#/s/self/read/b1?p=5&${AT}&${list}`);
  closeMedia();
  await address(`#/s/self/read/b1?p=5&${AT}`);
  expect(currentMedia()).toBeUndefined();
  expect(root.querySelector(".menu")).toBe(menu);
  expect(shown()).toEqual(["5"]);
});

it("the next volume starts and is saved as usual, then gets its own page", async () => {
  await load("#/s/self/read/b2?p=9");
  await see("9");
  press("ArrowLeft", { shiftKey: true });
  await see("1");
  await address(`#/s/self/read/b6?p=1&${AT}`);
  await recorded("b6", 0);
  expect(await record("b2")).toBeNull();
  press("ArrowRight", { shiftKey: true });
  await see("21"); // the last page of the volume before
  await address(`#/s/self/read/b2?p=21&${AT}`);
  await wait(400);
  expect(await record("b2")).toBeNull(); // not read by that
  press("ArrowRight");
  await see("20");
  press("ArrowLeft");
  await recorded("b2", 20, true);
});

it("does not take the page of another connection", async () => {
  await mock.putProgress("b1", { page: 5, completed: false });
  await load("#/s/self/read/b1?p=20&at=other");
  await see("6");
  await address(`#/s/self/read/b1?p=6&${AT}`);
  await recorded("b1", 5);
});

it("changes the address seldom while pages are turned quickly, and lands on the last", async () => {
  await load("#/s/self/read/b1");
  await see("1");
  await address(`#/s/self/read/b1?p=1&${AT}`);
  const replace = vi.spyOn(history, "replaceState");
  const start = performance.now();
  for (let i = 0; i < 20; i++) {
    press("ArrowLeft");
    await wait(100);
  }
  await see("21");
  await address(`#/s/self/read/b1?p=21&${AT}`);
  // Also while the turns go on, but at most once a second.
  const seconds = (performance.now() - start) / 1000;
  expect(replace.mock.calls.length).toBeGreaterThan(1);
  expect(replace.mock.calls.length).toBeLessThanOrEqual(Math.ceil(seconds) + 1);
});

it("goes on reading when the browser refuses to change the address, and tries again", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  await address(`#/s/self/read/b1?p=3&${AT}`);
  const real = history.replaceState.bind(history);
  const replace = vi.spyOn(history, "replaceState").mockImplementation(() => {
    throw new DOMException("too many", "SecurityError");
  });
  press("ArrowLeft");
  await see("4");
  await vi.waitFor(() => expect(replace).toHaveBeenCalled(), { timeout: 2000 });
  press("ArrowLeft");
  await see("5");
  await recorded("b1", 4);
  // Chrome ignores the change without a word.
  replace.mockClear();
  replace.mockImplementation(() => {});
  press("ArrowLeft");
  await see("6");
  await vi.waitFor(() => expect(replace).toHaveBeenCalled(), { timeout: 2000 });
  await wait(50);
  expect(shown()).toEqual(["6"]);
  // It is tried again by itself, after 10 seconds: here soon.
  const later = globalThis.setTimeout;
  vi.spyOn(globalThis, "setTimeout").mockImplementation(((run: () => void, ms?: number) =>
    later(run, ms === 10_000 ? 300 : ms)) as typeof setTimeout);
  press("ArrowLeft");
  await see("7");
  await vi.waitFor(() => expect(replace.mock.calls.at(-1)?.[2]).toContain("p=7&"), {
    timeout: 2000,
  });
  replace.mockClear();
  await vi.waitFor(() => expect(replace).toHaveBeenCalled(), { timeout: 2000 });
  replace.mockImplementation(real);
  await address(`#/s/self/read/b1?p=7&${AT}`);
});
