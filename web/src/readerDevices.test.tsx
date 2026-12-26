// One book on several devices: opening, leaving, rebuilding and reconnecting never replace
// what was read elsewhere; only turning a page does.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { settleAddress } from "./address";
import { MockClient } from "./api/mock";
import { RoutedViews } from "./main";
import type { LocalProgress } from "./progress";
import { clientFor, contentKey, DEFAULT_SERVER, pageTag, saveServers } from "./servers";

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
const put = vi.fn();

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("scrollTo", vi.fn());
  vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(400);
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(800);
  saveServers([DEFAULT_SERVER]);
  mock = new MockClient();
  put.mockReset().mockImplementation((id, p) => mock.putProgress(id, p));
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getBook", "getSeries", "putSettings", "listSeries", "listContinue"] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  vi.spyOn(proto, "putProgress").mockImplementation((id, p) => put(id, p));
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

// Mock series s1: b1 (24 pages, 10 and 18 wide), b2 (21), b6 (5), b5 (6).
const KEY = `mmv.progress.v2.${contentKey(DEFAULT_SERVER, "b1")}`;
const HERE = "この位置はこの端末だけにあります。保存する";
/** What this device has kept. */
const kept = (copy: Partial<LocalProgress>) =>
  localStorage.setItem(
    KEY,
    JSON.stringify({ completed: false, updatedAt: "2999-01-01T00:00:00Z", ...copy }),
  );
const elsewhere = (page: number, completed = false, id = "b1") =>
  mock.putProgress(id, { page, completed });

it("a finished book opened again stays finished until a page is turned", async () => {
  await elsewhere(23, true);
  await load("#/s/self/read/b1");
  await see("1");
  await address(`#/s/self/read/b1?p=1&${AT}`);
  await wait(400);
  dispatchEvent(new Event("pagehide"));
  await wait(20);
  expect(await record("b1")).toEqual([23, true]);
  expect(further()).toBeNull();
  press("ArrowLeft");
  await recorded("b1", 1);
});

it("the next volume opened at its first page keeps where it was read to", async () => {
  await elsewhere(3, false, "b6");
  await load("#/s/self/read/b2?p=9");
  await see("9");
  press("ArrowLeft", { shiftKey: true });
  await see("1");
  await address(`#/s/self/read/b6?p=1&${AT}`);
  await wait(400);
  expect(await record("b6")).toEqual([3, false]);
  expect(further()?.textContent).toBe("続きは4ページ");
  press("ArrowLeft");
  await recorded("b6", 1);
});

it.each(["", "?p=16"])(
  "read here offline and elsewhere since: nothing is lost %s",
  async (query) => {
    await elsewhere(8);
    kept({ page: 15, id: "x", sent: false, base: { page: 5, completed: false, updatedAt: "" } });
    await load(`#/s/self/read/b1${query}`);
    await see(query ? "16" : "9");
    await wait(400);
    dispatchEvent(new Event("pagehide"));
    dispatchEvent(new Event("online"));
    await wait(50);
    expect(await record("b1")).toEqual([8, false]);
    if (query) {
      press("ArrowLeft");
      await recorded("b1", 16);
      return;
    }
    expect(further()?.textContent).toBe("続きは16ページ");
    further()?.click();
    await see("16");
    await recorded("b1", 15);
  },
);

it("read here offline only: sent on opening, at any page", async () => {
  await elsewhere(5);
  const base = (await mock.getBook("b1")).progress;
  kept({ page: 15, id: "x", sent: false, base });
  await load("#/s/self/read/b1?p=3");
  await see("3");
  await recorded("b1", 15);
  expect(further()?.textContent).toBe("続きは16ページ");
});

it.each([
  ["2999-01-01T00:00:00Z", "16", 15],
  ["1990-01-01T00:00:00Z", "9", 8],
])(
  "a copy of an older version from %s opens as before, and replaces nothing",
  async (updatedAt, page, at) => {
    await elsewhere(8);
    kept({ page: 15, updatedAt });
    await load("#/s/self/read/b1");
    await see(page);
    await wait(400);
    dispatchEvent(new Event("online"));
    await wait(50);
    expect(await record("b1")).toEqual([8, false]);
    // A slow clock hides that this device read further: the button leads there.
    // Otherwise only this device is known to have the page on screen.
    expect(further()?.textContent).toBe(page === "9" ? "続きは16ページ" : HERE);
    press("ArrowLeft");
    await recorded("b1", at + 1);
  },
);

it.each([
  ["a new token", () => saveServers([{ ...DEFAULT_SERVER, token: "example" }])],
  ["leaving the reader", () => location.assign("#/s/self/series/s1")],
  ["settings", () => press(",", { ctrlKey: true })],
  ["closing the tab", () => dispatchEvent(new Event("pagehide"))],
])("%s does not send a page again that arrived", async (_, act) => {
  await load("#/s/self/read/b1");
  await see("1");
  press("ArrowLeft");
  await see("2");
  await recorded("b1", 1);
  await wait(20);
  await elsewhere(16);
  put.mockClear();
  act();
  await wait(500);
  expect(put).not.toHaveBeenCalled();
  expect(await record("b1")).toEqual([16, false]);
});

it("closing the tab before the answer sends the page once more, but not one long ago", async () => {
  await load("#/s/self/read/b1?p=3");
  await see("3");
  put.mockImplementation(() => new Promise(() => {}));
  press("ArrowLeft");
  await vi.waitFor(() => expect(put).toHaveBeenCalledTimes(1));
  dispatchEvent(new Event("pagehide"));
  expect(put).toHaveBeenCalledTimes(2);
  const now = performance.now();
  vi.spyOn(performance, "now").mockReturnValue(now + 60_000);
  dispatchEvent(new Event("pagehide"));
  expect(put).toHaveBeenCalledTimes(2);
});

it("read here offline, and elsewhere just as the book opens: looks again before sending", async () => {
  await elsewhere(5);
  const base = (await mock.getBook("b1")).progress;
  kept({ page: 15, id: "x", sent: false, base });
  const get = mock.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementationOnce(async (id) => {
    const book = await get(id);
    await elsewhere(19);
    return book;
  });
  await load("#/s/self/read/b1");
  await see("16");
  await vi.waitFor(() => expect(further()?.textContent).toBe("続きは20ページ"));
  await wait(400);
  expect(await record("b1")).toEqual([19, false]);
});

it.each([
  ["", { id: "x", sent: false, base: null }],
  [" by an older version", {}],
])(
  "finished here%s, and read a little elsewhere: offered, and finished by the button",
  async (_, more) => {
    await elsewhere(12);
    kept({ page: 23, completed: true, ...more });
    await load("#/s/self/read/b1");
    await see("13");
    await wait(400);
    dispatchEvent(new Event("online"));
    await wait(50);
    expect(await record("b1")).toEqual([12, false]);
    expect(further()?.textContent).toBe("この端末では最後まで読んでいます。読了にする");
    further()?.click();
    await see("24");
    await recorded("b1", 23, true);
    expect(further()).toBeNull();
  },
);

it("read on elsewhere while this reader was cut off: the open reader offers it", async () => {
  await elsewhere(3);
  await load("#/s/self/read/b1");
  await see("4");
  await wait(400);
  put.mockRejectedValue(new TypeError("Failed to fetch"));
  vi.spyOn(console, "warn").mockImplementation(() => {});
  press("ArrowLeft");
  await see("5");
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(4));
  await wait(20);
  await elsewhere(19);
  put.mockImplementation((id, p) => mock.putProgress(id, p));
  dispatchEvent(new Event("online"));
  await vi.waitFor(() => expect(further()?.textContent).toBe("続きは20ページ"));
  expect(root.querySelector(".menu")).toBeNull(); // over the pages
  expect(await record("b1")).toEqual([19, false]);
  press("ArrowLeft"); // read on here all the same: it moves to the menu
  await see("6");
  expect(further()).toBeNull();
  await recorded("b1", 5);
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(".menu .reader-further")).toBeTruthy());
  further()?.click();
  await see("20");
  await recorded("b1", 19);
});

it.each(["a turn", "the button"])(
  "what is not sent by itself is told in the open reader, until %s saves it",
  async (by) => {
    await elsewhere(3);
    await load("#/s/self/read/b1");
    await see("4");
    await wait(400);
    put.mockRejectedValue(new TypeError("Failed to fetch"));
    vi.spyOn(console, "warn").mockImplementation(() => {});
    press("ArrowLeft");
    await see("5");
    await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(4));
    await wait(20);
    await elsewhere(1); // behind this one
    dispatchEvent(new Event("online"));
    const text = HERE;
    await vi.waitFor(() => expect(further()?.textContent).toBe(text));
    expect(root.querySelector(".menu")).toBeNull();
    further()?.click(); // still cut off: it stays
    await wait(50);
    expect(further()?.textContent).toBe(text);
    expect(await record("b1")).toEqual([1, false]);
    put.mockImplementation((id, p) => mock.putProgress(id, p));
    if (by === "a turn") press("ArrowLeft");
    else further()?.click();
    await recorded("b1", by === "a turn" ? 5 : 4);
    await vi.waitFor(() => expect(further()).toBeNull());
    press(" ");
    await vi.waitFor(() => expect(root.querySelector(".menu")).toBeTruthy());
    expect(further()).toBeNull();
  },
);

it("finished elsewhere while this reader was cut off: no button undoes it, reopening offers it", async () => {
  await elsewhere(3);
  await load("#/s/self/read/b1");
  await see("4");
  await wait(400);
  put.mockRejectedValue(new TypeError("Failed to fetch"));
  vi.spyOn(console, "warn").mockImplementation(() => {});
  press("ArrowLeft");
  await see("5");
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1].page).toBe(4));
  await wait(20);
  await elsewhere(23, true);
  put.mockImplementation((id, p) => mock.putProgress(id, p));
  const told = vi.fn();
  addEventListener("mmv:read-elsewhere", told, { once: true });
  dispatchEvent(new Event("online"));
  await vi.waitFor(() => expect(told).toHaveBeenCalled());
  await wait(50);
  expect(further()).toBeNull();
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(".menu")).toBeTruthy());
  expect(further()).toBeNull();
  expect(await record("b1")).toEqual([23, true]);
  await teardown();
  await load("#/s/self/read/b1");
  await see("1");
  await vi.waitFor(() => expect(further()?.textContent).toBe("続きは5ページ"));
  await wait(400);
  expect(await record("b1")).toEqual([23, true]);
});

it("a copy of an older version, read on without connection: told, and saved by the button", async () => {
  await elsewhere(2);
  kept({ page: 10 });
  await load("#/s/self/read/b1");
  await see("11");
  await wait(400);
  expect(further()?.textContent).toBe(HERE);
  expect(await record("b1")).toEqual([2, false]);
  further()?.click();
  await recorded("b1", 10);
  await vi.waitFor(() => expect(further()).toBeNull());
  await teardown();
  await load("#/s/self/read/b1");
  await see("11");
  await wait(400);
  expect(further()).toBeNull();
});

it.each([
  ["finished elsewhere", 23, true, 10],
  ["at the same page", 10, false, 10],
])("a copy of an older version, and the server has it %s: no button", async (_, page, done, at) => {
  await elsewhere(page, done);
  kept({ page: at });
  await load("#/s/self/read/b1");
  await see("11");
  await wait(400);
  expect(further()).toBeNull();
  expect(await record("b1")).toEqual([page, done]);
});

it("finished elsewhere after the button came up: pressing it looks first, and keeps that", async () => {
  await elsewhere(2);
  kept({ page: 10 });
  await load("#/s/self/read/b1");
  await see("11");
  await vi.waitFor(() => expect(further()?.textContent).toBe(HERE));
  await elsewhere(23, true);
  put.mockClear();
  // No answer: nothing is saved, and it can be pressed again.
  vi.spyOn(mock, "getBook").mockRejectedValueOnce(new TypeError("Failed to fetch"));
  further()?.click();
  await wait(50);
  expect(further()?.textContent).toBe(HERE);
  further()?.click();
  await vi.waitFor(() => expect(further()).toBeNull());
  expect(root.querySelector(".reader-notice")?.textContent).toBe(
    "別の端末で読了になっているため、保存しませんでした",
  );
  await wait(50);
  expect(put).not.toHaveBeenCalled();
  expect(await record("b1")).toEqual([23, true]);
  press("ArrowLeft"); // reading on is still saved
  await see("12");
  await recorded("b1", 11);
  expect(root.querySelector(".reader-notice")?.textContent).toBe("");
});

it("a page turned while the button looks is not replaced by the one before", async () => {
  await elsewhere(2);
  kept({ page: 10 });
  await load("#/s/self/read/b1");
  await see("11");
  await vi.waitFor(() => expect(further()?.textContent).toBe(HERE));
  const get = mock.getBook.bind(mock);
  let answer = () => {};
  const wanted = new Promise<void>((resolve) => {
    answer = resolve;
  });
  vi.spyOn(mock, "getBook").mockImplementationOnce(async (id) => {
    await wanted;
    return get(id);
  });
  further()?.click();
  press("ArrowLeft");
  await recorded("b1", 11);
  answer();
  await wait(50);
  expect(put.mock.calls.map(([, p]) => p.page)).toEqual([11]);
});

/** The button is up at page 11, and the answer to its look at the record waits. */
async function slowLook() {
  await elsewhere(2);
  kept({ page: 10 });
  await load("#/s/self/read/b1");
  await see("11");
  await vi.waitFor(() => expect(further()?.textContent).toBe(HERE));
  const get = mock.getBook.bind(mock);
  let answer = () => {};
  const wanted = new Promise<void>((resolve) => {
    answer = resolve;
  });
  vi.spyOn(mock, "getBook").mockImplementationOnce(async (id) => {
    const book = await get(id); // as it was when asked
    await wanted;
    return book;
  });
  further()?.click();
  await teardown();
  return answer;
}

it.each([
  ["read on", "14", 14, false],
  ["finished", "24", 23, true],
])(
  "a late look of a closed reader does not undo what was %s since",
  async (_, from, page, done) => {
    const answer = await slowLook();
    await load(`#/s/self/read/b1?p=${from}`);
    await see(from);
    press("ArrowLeft");
    await recorded("b1", page, done);
    await wait(20);
    answer();
    await wait(50);
    expect(await record("b1")).toEqual([page, done]);
  },
);

it("pressed and closed at once: still saved when the answer comes", async () => {
  const answer = await slowLook();
  expect(await record("b1")).toEqual([2, false]);
  answer();
  await recorded("b1", 10);
});

it("read further elsewhere after the button came up: pressing it offers that page", async () => {
  await elsewhere(2);
  kept({ page: 10 });
  await load("#/s/self/read/b1");
  await see("11");
  await vi.waitFor(() => expect(further()?.textContent).toBe(HERE));
  await elsewhere(15);
  put.mockClear();
  further()?.click();
  await vi.waitFor(() => expect(further()?.textContent).toBe("続きは16ページ"));
  await wait(50);
  expect(put).not.toHaveBeenCalled();
  expect(await record("b1")).toEqual([15, false]);
  press("ArrowLeft"); // here all the same
  await recorded("b1", 11);
  press(" ");
  await vi.waitFor(() => expect(root.querySelector(".menu .reader-further")).toBeTruthy());
  further()?.click();
  await see("16");
  await recorded("b1", 15);
  expect(further()).toBeNull();
});

const guide = () => vi.waitFor(() => expect(root.querySelector(".volume-guide")).toBeTruthy());
it("a look at the end of the volume before does not finish it, reading there does", async () => {
  await elsewhere(8);
  await load("#/s/self/read/b2?p=1");
  await see("1");
  for (const shiftKey of [false, true]) {
    press("ArrowRight", { shiftKey: true });
    await see("24");
    await wait(50);
    press("ArrowLeft", { shiftKey });
    if (!shiftKey) {
      await guide();
      await wait(400);
      expect(await record("b1")).toEqual([8, false]);
      press("ArrowLeft");
    }
    await see("1");
    await wait(400);
    expect(await record("b1")).toEqual([8, false]);
  }
  press("ArrowRight", { shiftKey: true });
  await see("24");
  press("ArrowRight");
  await see("23");
  await recorded("b1", 22);
  press("ArrowLeft");
  await see("24");
  await recorded("b1", 23, true);
});

it("a volume of one page is finished by going on, also from the one after it", async () => {
  const get = mock.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementation(async (id) => {
    const book = await get(id);
    return id === "b1" ? { ...book, pages: book.pages.slice(0, 1), pageCount: 1 } : book;
  });
  await load("#/s/self/read/b2?p=1");
  await see("1");
  await address(`#/s/self/read/b2?p=1&${AT}`);
  press("ArrowRight", { shiftKey: true });
  await vi.waitFor(() => expect(location.hash).toContain("/read/b1"));
  await see("1");
  await wait(400);
  expect(await record("b1")).toBeNull();
  press("ArrowLeft");
  await recorded("b1", 0, true);
});
