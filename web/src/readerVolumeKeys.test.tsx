import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { ApiError } from "./api/types";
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

let root: HTMLElement;
let mock: MockClient;

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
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

const notice = () => root.querySelector(".reader-notice")?.textContent ?? "";
const page = () => root.querySelector(".page-img")?.getAttribute("alt");
const press = (key: string) =>
  dispatchEvent(new KeyboardEvent("keydown", { key, shiftKey: true, cancelable: true }));

async function open(bookId: string, startAt: number) {
  history.replaceState(null, "", `#/s/self/read/${bookId}`);
  render(
    <Reader
      serverId="self"
      bookId={bookId}
      startAt={startAt}
      currentPage={{ current: undefined }}
    />,
    root,
  );
  await vi.waitFor(() => expect(page()).toBe(`ページ ${startAt + 1}`));
}

// Mock series s1: b1 (24 pages), b2 (21), b6 (5), b5 (6).
it("opens the next and the previous volume from the middle", async () => {
  const list = vi.spyOn(mock, "getSeries");
  await open("b2", 9);
  expect(list).not.toHaveBeenCalled(); // looked up only when asked for
  press("ArrowLeft");
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
  history.replaceState(null, "", "#/s/self/read/b2");
  press("ArrowRight");
  await vi.waitFor(() => expect(location.hash).toContain("#/s/self/read/b1?p=24&"));
  expect(list).toHaveBeenCalledTimes(1);
});

it("says so when there is no volume to open", async () => {
  await open("b5", 2);
  press("ArrowLeft");
  await vi.waitFor(() => expect(notice()).toBe("次の巻はありません"));
  expect(location.hash).toBe("#/s/self/read/b5");
  expect(page()).toBe("ページ 3");
});

it("says so when the volumes cannot be looked up, and tries again on the next press", async () => {
  await open("b2", 9);
  vi.spyOn(mock, "getSeries").mockRejectedValueOnce(new Error("offline"));
  press("ArrowLeft");
  await vi.waitFor(() => expect(notice()).toBe("次の巻を確認できませんでした"));
  press("ArrowLeft");
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
});

it("does not keep a failure from the last page as the end of the series", async () => {
  const list = vi.spyOn(mock, "getSeries").mockRejectedValue(new Error("offline"));
  await open("b2", 20);
  await vi.waitFor(() => expect(list).toHaveBeenCalled());
  press("ArrowLeft");
  await vi.waitFor(() => expect(notice()).toBe("次の巻を確認できませんでした"));
  list.mockRestore();
  press("ArrowLeft");
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
});

it("tells a volume that could not be asked for from one that is gone", async () => {
  await open("b2", 9);
  const real = mock.getBook.bind(mock);
  let error: Error | undefined = new ApiError(503, "busy");
  vi.spyOn(mock, "getBook").mockImplementation((id) =>
    id === "b6" && error ? Promise.reject(error) : real(id),
  );
  press("ArrowLeft");
  await vi.waitFor(() => expect(notice()).toBe("次の巻を確認できませんでした"));
  expect(location.hash).toBe("#/s/self/read/b2");
  error = new ApiError(404, "not found");
  press("ArrowLeft");
  await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b5"));
});

it("does not pull the reader back when it was left during the look-up", async () => {
  await open("b2", 9);
  const series = await mock.getSeries("s1");
  let answer = () => {};
  vi.spyOn(mock, "getSeries").mockReturnValueOnce(
    new Promise((resolve) => {
      answer = () => resolve(series);
    }),
  );
  press("ArrowLeft");
  render(null, root);
  history.replaceState(null, "", "#/");
  answer();
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(location.hash).toBe("#/");
});
