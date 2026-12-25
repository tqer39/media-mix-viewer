import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { pageCache } from "./images";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";
import { Reader } from "./views/Reader";
import { flick, type Sample, seeded } from "./wheelInputs";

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

let root: HTMLElement;
let mock: MockClient;
let wide = false;
let resized = () => {};
/** The clock of the page and of the wheel events; it only moves when a test moves it. */
let now = 0;

beforeEach(() => {
  wide = false;
  vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(() => (wide ? 1200 : 400));
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(800);
  now += 10_000;
  vi.spyOn(performance, "now").mockImplementation(() => now);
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
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const page = () => root.querySelector(".page-img")?.getAttribute("alt")?.replace("ページ ", "");
const see = (n: string) => vi.waitFor(() => expect(page()).toBe(n));
const guide = () => root.querySelector(".volume-guide")?.textContent ?? "";

function send(time: number, init: WheelEventInit, target?: Element | null) {
  const e = new WheelEvent("wheel", { bubbles: true, ...init });
  Object.defineProperty(e, "timeStamp", { value: time });
  (target ?? root.querySelector(".page-img, .volume-guide") ?? document.body).dispatchEvent(e);
}
/** Watches for the end of the look-up: the first pages of the volume are fetched then. */
function lookedUp(bookId: string) {
  const prefetch = vi.spyOn(pageCache, "prefetch");
  return () =>
    vi.waitFor(() => expect(prefetch.mock.calls.some((c) => c[2] === bookId)).toBe(true));
}
/** One notch, 100 ms after the last. */
function notch(deltaY = 100, init: WheelEventInit = {}, target?: Element | null) {
  now += 100;
  send(now, { deltaY, ...init }, target);
}
function open(bookId: string, startAt: number) {
  history.replaceState(null, "", `#/s/self/read/${bookId}`);
  render(
    <Reader
      key={bookId}
      serverId="self"
      bookId={bookId}
      startAt={startAt}
      currentPage={{ current: undefined }}
    />,
    root,
  );
  return see(String(startAt + 1));
}

// Mock series s1: b1 (24 pages), b2 (21), b6 (5), b5 (6). The reader shows single pages here.
it("turns to the next page downwards and to the previous one upwards", async () => {
  await open("b2", 9);
  notch();
  await see("11");
  notch();
  await see("12");
  notch(-100);
  await see("11");
});

it("leaves zooming and sideways movement to the browser", async () => {
  await open("b2", 9);
  notch(100, { ctrlKey: true });
  notch(100, { metaKey: true });
  notch(100, { altKey: true });
  notch(60, { deltaX: 100 });
  vi.stubGlobal("visualViewport", { scale: 1.5 });
  notch();
  vi.stubGlobal("visualViewport", { scale: 1 });
  await wait(30);
  expect(page()).toBe("10");
  notch();
  await see("11");
});

it("works over the pages only, not over the menu or a video", async () => {
  const dock = document.createElement("aside");
  dock.className = "dock split";
  document.body.append(dock);
  await open("b2", 9);
  dispatchEvent(new KeyboardEvent("keydown", { key: " ", cancelable: true }));
  await vi.waitFor(() => expect(root.querySelector(".menu")).not.toBeNull());
  notch(100, {}, root.querySelector(".menu"));
  notch(100, {}, dock);
  // The pointer moves onto the page while the flick is still fading.
  const input = flick(seeded(3), 6100);
  now += 300;
  input.forEach((s: Sample, i) => {
    send(now + s.time, { deltaY: s.delta }, i < 10 ? dock : null);
  });
  now += 5000;
  await wait(30);
  expect(page()).toBe("10");
  notch();
  await see("11");
  dock.remove();
});

it("does nothing under settings or after the reader is closed", async () => {
  await open("b2", 9);
  render(null, root);
  notch();
  await open("b2", 9);
  await wait(30);
  expect(page()).toBe("10");
});

it("stops at the guide, and opens the next volume only with a later movement", async () => {
  const put = vi.spyOn(mock, "putProgress");
  await open("b2", 20);
  notch();
  await vi.waitFor(() => expect(guide()).toContain("Volume 3"));
  notch();
  notch();
  notch();
  await wait(50);
  expect(location.hash).toBe("#/s/self/read/b2");
  now += 300;
  notch();
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
  await vi.waitFor(() =>
    expect(put.mock.calls.some(([id, p]) => id === "b2" && p.page === 20 && p.completed)).toBe(
      true,
    ),
  );
});

it("waits on the last page as well when the guide is turned off", async () => {
  localStorage.setItem("mmv.nextVolumeDirect", "true");
  const found = lookedUp("b6");
  await open("b2", 19);
  notch();
  await see("21");
  await found();
  notch();
  notch();
  await wait(50);
  expect(guide()).toBe("");
  expect(location.hash).toBe("#/s/self/read/b2");
  now += 300;
  notch();
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
});

it("does not turn pages of the next volume with the rest of the flick that opened it", async () => {
  await open("b2", 20);
  notch();
  await vi.waitFor(() => expect(guide()).toContain("Volume 3"));
  const input = flick(seeded(5), 6100);
  const start = now + 700;
  const play = (part: Sample[]) => {
    for (const s of part) send(start + s.time, { deltaY: s.delta });
  };
  play(input.slice(0, 12));
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
  render(<div class="reader" />, root); // the next volume is loading
  play(input.slice(12, 20));
  await open("b6", 0);
  play(input.slice(20));
  await wait(50);
  expect(page()).toBe("1");
  now = start + 6000;
  notch();
  await see("2");
});

it("finishes a volume opened on its last page when the wheel reads on", async () => {
  await mock.putProgress("b5", { page: 5, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  await open("b5", 5);
  now += 700;
  notch();
  await vi.waitFor(() => expect(guide()).toContain("最後の巻です"));
  await vi.waitFor(() => expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 5, completed: true }));
});

it("finishes the volume as well when the wheel opens the next one without the guide", async () => {
  localStorage.setItem("mmv.nextVolumeDirect", "true");
  await mock.putProgress("b2", { page: 20, completed: false });
  const put = vi.spyOn(mock, "putProgress");
  const found = lookedUp("b6");
  await open("b2", 20); // opened where it was left: not finished by that
  await found();
  await vi.waitFor(() => expect(put.mock.calls.some(([id]) => id === "b2")).toBe(true));
  expect(put.mock.calls.every(([, p]) => !p.completed)).toBe(true);
  now += 700;
  notch();
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
  await vi.waitFor(() =>
    expect(put.mock.calls.some(([id, p]) => id === "b2" && p.page === 20 && p.completed)).toBe(
      true,
    ),
  );
});

it("says so when the look-up fails, and asks again with the next movement", async () => {
  const list = vi.spyOn(mock, "getSeries").mockRejectedValue(new Error("offline"));
  await open("b2", 20);
  now += 700;
  notch();
  await vi.waitFor(() => expect(guide()).toContain("次の巻を確認できませんでした"));
  expect(guide()).not.toContain("最後の巻です");
  list.mockRestore();
  now += 700;
  notch();
  await vi.waitFor(() => expect(guide()).toContain("Volume 3"));
  expect(location.hash).toBe("#/s/self/read/b2");
  now += 700;
  notch();
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
});

// Mock book b2 ends with the spread 20-21.
describe("when the window turns under the guide", () => {
  const underGuide = async (from: boolean) => {
    const put = vi.spyOn(mock, "putProgress");
    wide = from;
    await open("b2", from ? 19 : 20);
    now += 700;
    notch();
    await vi.waitFor(() => expect(guide()).toContain("Volume 3"));
    const last = { page: from ? 19 : 20, completed: true };
    const own = () => put.mock.calls.filter(([id]) => id === "b2").map(([, p]) => p);
    await vi.waitFor(() => expect(own().at(-1)).toEqual(last));
    const before = own().length;
    wide = !from;
    resized();
    await wait(50);
    now += 700;
    return async () => {
      await wait(400);
      const calls = put.mock.calls.length;
      render(null, root);
      await vi.waitFor(() => expect(put.mock.calls.length).toBeGreaterThan(calls));
      for (const p of own().slice(before)) expect(p).toEqual(last);
    };
  };

  it.each([true, false])(
    "keeps the volume finished when the wheel opens the next one",
    async (w) => {
      const check = await underGuide(w);
      notch();
      await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
      await check();
    },
  );
  it.each([true, false])("keeps the volume finished when the wheel closes the guide", async (w) => {
    const check = await underGuide(w);
    notch(-100);
    await vi.waitFor(() => expect(guide()).toBe(""));
    await check();
  });
  it.each([true, false])("keeps the volume finished when Shift + ← leaves it", async (w) => {
    const check = await underGuide(w);
    dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", shiftKey: true }));
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
    await check();
  });
});
