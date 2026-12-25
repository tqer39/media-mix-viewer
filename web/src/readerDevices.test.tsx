// One book on several devices: opening, leaving, rebuilding and reconnecting never replace
// what was read elsewhere; only turning a page does.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { settleAddress } from "./address";
import { MockClient } from "./api/mock";
import { RoutedViews } from "./main";
import type { LocalProgress } from "./progress";
import { clientFor, contentKey, DEFAULT_SERVER, endpointTag, saveServers } from "./servers";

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

const AT = `at=${endpointTag(DEFAULT_SERVER)}`;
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
  vi.spyOn(proto, "putProgress").mockImplementation(async (id, p) => {
    await put(id, p);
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

// Mock series s1: b1 (24 pages, 10 and 18 wide), b2 (21), b6 (5), b5 (6).
const KEY = `mmv.progress.v2.${contentKey(DEFAULT_SERVER, "b1")}`;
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
    kept({ page: 15, id: "x", sent: false, base: { page: 5, completed: false } });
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
  kept({ page: 15, id: "x", sent: false, base: { page: 5, completed: false } });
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
    expect(further()?.textContent).toBe(page === "9" ? "続きは16ページ" : undefined);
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
