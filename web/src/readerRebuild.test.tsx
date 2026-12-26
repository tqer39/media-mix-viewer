// A page opened from its address is not reading, however often the screen is built again.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { ApiError } from "./api/types";
import { RoutedViews } from "./main";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";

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

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
let root: HTMLElement;
let mock: MockClient;
/** What the server answers for a book while it does not work. */
let failure: Error | undefined;

beforeEach(async () => {
  failure = undefined;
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
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getSeries", "putProgress", "putSettings"] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  vi.spyOn(proto, "getBook").mockImplementation(async (id) => {
    if (failure) throw failure;
    return mock.getBook(String(id));
  });
  vi.spyOn(proto, "listGroups").mockResolvedValue([]);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) =>
    Response.json(
      /\/links\b/.test(input instanceof Request ? input.url : String(input))
        ? { works: [], admin: false }
        : [],
    ),
  );
  root = document.createElement("div");
  document.body.append(root);
  // Left at page 6 by a link; read to page 17 somewhere else since.
  await mock.putProgress("b1", { page: 16, completed: false });
  history.replaceState(null, "", "#/s/self/read/b1?p=6");
});
afterEach(async () => {
  render(null, root);
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});

const see = (page: number) =>
  vi.waitFor(() =>
    expect(root.querySelector(".page-img")?.getAttribute("alt")).toBe(`ページ ${page}`),
  );
const press = (key: string, init: KeyboardEventInit = {}) =>
  dispatchEvent(new KeyboardEvent("keydown", { key, cancelable: true, ...init }));
const record = async () => (await mock.getBook("b1")).progress?.page;
const failed = () =>
  vi.waitFor(() => expect(root.querySelector("main.page button, .connect input")).toBeTruthy());
function goBack() {
  render(<RoutedViews />, root);
}
async function retry() {
  failure = undefined;
  const button = [...root.querySelectorAll("button")].find((b) => b.textContent === "再試行");
  expect(button).toBeTruthy();
  button?.click();
}
async function connect() {
  failure = undefined;
  const input = root.querySelector<HTMLInputElement>(".connect input");
  if (!input) throw new Error("no token field");
  input.value = "example";
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await wait(0);
  input.form?.requestSubmit();
}
/** Another tab saves a token, and this one hears of it. */
function otherTab(token: string, baseUrl = DEFAULT_SERVER.baseUrl) {
  localStorage.setItem("mmv.servers", JSON.stringify([{ ...DEFAULT_SERVER, baseUrl, token }]));
  dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
}

const error = () => new ApiError(500, "down");
const PATHS: Record<string, () => Promise<void>> = {
  "a retry": async () => {
    failure = error();
    goBack();
    await failed();
    await retry();
  },
  "a second retry": async () => {
    failure = error();
    goBack();
    await failed();
    const first = root.querySelector("main.page");
    [...root.querySelectorAll("button")].find((b) => b.textContent === "再試行")?.click();
    await vi.waitFor(() => expect(root.querySelector("main.page")).not.toBe(first));
    await failed();
    await retry();
  },
  "a token entered in place": async () => {
    failure = new ApiError(401, "unauthorized");
    goBack();
    await failed();
    await connect();
  },
  "a token changed in another tab": async () => {
    goBack();
    await see(6);
    const reader = root.querySelector(".reader");
    otherTab("example");
    await vi.waitFor(() => expect(root.querySelector(".reader")).not.toBe(reader));
  },
  "a token changed in another tab before the book was there": async () => {
    failure = error();
    goBack();
    await failed();
    failure = undefined;
    otherTab("example");
  },
  "settings opened and left": async () => {
    goBack();
    await see(6);
    press(",", { ctrlKey: true });
    await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("設定"));
    press("Escape");
    await vi.waitFor(() => expect(location.hash).toContain("#/s/self/read/b1?p=6"));
  },
  "another way of showing pages": async () => {
    goBack();
    await see(6);
    press("v");
    await wait(50);
    press("v");
  },
};

it.each(Object.keys(PATHS))(
  "saves nothing by itself after %s, and reading on as usual",
  async (p) => {
    await PATHS[p]?.();
    await see(6);
    await wait(400);
    expect(await record()).toBe(16);
    press("ArrowLeft");
    await see(7);
    await vi.waitFor(async () => expect(await record()).toBe(6));
    // Read here now: built again, the reader stays and saves.
    otherTab("another");
    await wait(50);
    await see(7);
    press("ArrowLeft");
    await see(8);
    await vi.waitFor(async () => expect(await record()).toBe(7));
  },
);

it("sends a page turned to while the token was refused, once there is a new one", async () => {
  goBack();
  await see(6);
  const old = clientFor(DEFAULT_SERVER);
  vi.spyOn(console, "warn").mockImplementation(() => {});
  // The old token stays refused, also while its reader closes: only the one built again
  // can save the page.
  const refused = vi.fn();
  vi.spyOn(Object.getPrototypeOf(old), "putProgress").mockImplementation(async function (
    this: unknown,
    id,
    p,
  ) {
    if (this === old) {
      refused();
      throw new ApiError(401, "no");
    }
    await mock.putProgress(String(id), p as { page: number; completed: boolean });
  });
  press("ArrowLeft");
  await see(7);
  await vi.waitFor(() => expect(refused).toHaveBeenCalled());
  expect(await record()).toBe(16);
  otherTab("example");
  await vi.waitFor(async () => expect(await record()).toBe(6));
  await see(7);
});

it("keeps what was read also when this device's clock is behind the server's", async () => {
  const get = mock.getBook.bind(mock);
  vi.spyOn(mock, "getBook").mockImplementation(async (id) => {
    const book = await get(id);
    const updatedAt = "2999-01-01T00:00:00Z"; // the copy on this device looks older
    return { ...book, progress: book.progress && { ...book.progress, updatedAt } };
  });
  goBack();
  await see(6);
  vi.spyOn(console, "warn").mockImplementation(() => {});
  const old = clientFor(DEFAULT_SERVER);
  const refused = vi.fn();
  vi.spyOn(Object.getPrototypeOf(old), "putProgress").mockImplementation(async function (
    this: unknown,
    id,
    p,
  ) {
    if (this === old) {
      refused();
      throw new ApiError(401, "no");
    }
    await mock.putProgress(String(id), p as { page: number; completed: boolean });
  });
  press("ArrowLeft");
  await see(7);
  await vi.waitFor(() => expect(refused).toHaveBeenCalled());
  otherTab("example");
  await vi.waitFor(async () => expect(await record()).toBe(6));
  await see(7);
});

it("goes on from the record when the address of the server changes", async () => {
  goBack();
  await see(6);
  otherTab("", "/changed");
  await see(17);
  press("ArrowLeft");
  await see(18);
  await vi.waitFor(async () => expect(await record()).toBe(17));
});
