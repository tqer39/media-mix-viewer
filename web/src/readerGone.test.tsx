import { render } from "preact";
import { act } from "preact/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { DEFAULT_SERVER, saveServers } from "./servers";
import { Reader } from "./views/Reader";

// The real cache and HTTP client. Mock book b2 has 21 pages. All names are invented.
const root = document.createElement("div");
let onPage: (index: number) => Response | Promise<Response>;
let onBook: () => Response | Promise<Response>;
let opened: boolean;
let looks: number;
let saves: string[];
let landscape: boolean;
let resized: () => void;

beforeEach(async () => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(measure: () => void) {
        resized = measure;
      }
      observe() {}
      disconnect() {}
    },
  );
  landscape = false;
  vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(() =>
    landscape ? 800 : 400,
  );
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(600);
  URL.createObjectURL = () => "blob:test";
  URL.revokeObjectURL = () => {};
  const book = { ...(await new MockClient().getBook("b2")), pageRevision: "r1" };
  opened = false;
  looks = 0;
  saves = [];
  onPage = () => new Response("image");
  onBook = () => Response.json({ ...book, pageRevision: "r2" });
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const page = /\/books\/b2\/pages\/(\d+)$/.exec(url);
    if (page) return onPage(Number(page[1]));
    if (url.includes("/progress") && init.method) {
      saves.push(url);
      return Response.json({ page: 0, completed: false, updatedAt: "2026-01-01T00:00:00Z" });
    }
    if (url.endsWith("/books/b2")) {
      if (!opened) {
        opened = true;
        return Response.json(book);
      }
      looks++;
      return onBook();
    }
    return new Response(null, { status: 503 });
  });
  // A new address makes a new client, which knows no image of the test before.
  saveServers([{ ...DEFAULT_SERVER, baseUrl: `http://${crypto.randomUUID()}.example` }]);
  document.body.append(root);
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const missing = () => new Response(null, { status: 404 });
const GONE = "この本は今は見られません。元に戻されると、また読めます。";
const failures = () => [...root.querySelectorAll(".page-missing")].map((e) => e.textContent);
const image = () => root.querySelector(".page-img")?.getAttribute("alt");
const wait = () => act(() => new Promise<void>((resolve) => setTimeout(resolve, 50)));
const press = (key: string) =>
  act(() => void dispatchEvent(new KeyboardEvent("keydown", { key, cancelable: true })));
const turn = (wide: boolean) =>
  act(() => {
    landscape = wide;
    resized();
  });
const open = (startAt: number) =>
  act(() =>
    render(
      <Reader
        serverId={DEFAULT_SERVER.id}
        bookId="b2"
        startAt={startAt}
        currentPage={{ current: undefined }}
      />,
      root,
    ),
  );

it("says that the book cannot be seen now when it is gone, and reads on once it is back", async () => {
  await open(3);
  await vi.waitFor(() => expect(image()).toBe("ページ 4"));
  onPage = onBook = missing;
  for (let i = 0; i < 4; i++) await press("ArrowLeft"); // past what was loaded ahead
  await vi.waitFor(() => expect(failures()).toEqual([GONE]));
  await wait();
  const before = looks;
  await wait();
  expect(looks).toBe(before);
  onPage = () => new Response("image");
  await press("ArrowLeft");
  await vi.waitFor(() => expect(image()).toBe("ページ 9"));
  await press("ArrowRight");
  await vi.waitFor(() => expect(image()).toBe("ページ 8"));
  expect(failures()).toEqual([]);
});

it("asks once for the two pages of a spread, and says it once", async () => {
  landscape = true;
  onPage = missing;
  let answer = () => {};
  onBook = () =>
    new Promise((resolve) => {
      answer = () => resolve(missing());
    });
  await open(1);
  const both = ["ページ 2 を表示できません", "ページ 3 を表示できません"];
  await vi.waitFor(() => expect(failures()).toEqual(both));
  await wait();
  expect(looks).toBe(1);
  answer();
  await vi.waitFor(() => expect(failures()).toEqual([GONE]));
});

it("keeps to the page when only that one is broken", async () => {
  onPage = (i) => (i === 5 ? missing() : new Response("image"));
  await open(5);
  await vi.waitFor(() => expect(failures()).toEqual(["ページ 6 を表示できません"]));
  await vi.waitFor(() => expect(looks).toBe(1));
  await wait();
  expect(failures()).toEqual(["ページ 6 を表示できません"]);
  // The answer names newer pages: what is saved must still say which ones were on screen.
  saves = [];
  await press("ArrowLeft");
  await vi.waitFor(() => expect(saves.length).toBeGreaterThan(0), 2000);
  expect(saves.every((url) => url.includes("pageRevision=r1"))).toBe(true);
});

it.each<[string, () => Response | Promise<Response>]>([
  ["the connection", () => Promise.reject(new TypeError("offline"))],
  ["the server", () => new Response(null, { status: 503 })],
])("keeps to the page and does not ask when %s fails", async (_, fails) => {
  onPage = fails;
  onBook = missing;
  await open(5);
  await vi.waitFor(() => expect(failures()).toEqual(["ページ 6 を表示できません"]));
  await wait();
  expect(looks).toBe(0);
  expect(failures()).toEqual(["ページ 6 を表示できません"]);
});

it("does not say that the book is gone when that cannot be found out", async () => {
  onPage = missing;
  onBook = () => Promise.reject(new TypeError("offline"));
  await open(5);
  await vi.waitFor(() => expect(looks).toBe(1));
  await wait();
  expect(failures()).toEqual(["ページ 6 を表示できません"]);
});

// Page 2 alone and pages 2 and 3 are both the second spread.
it("tries again when the same spread gets another page", async () => {
  onPage = onBook = missing;
  await open(1);
  await vi.waitFor(() => expect(failures()).toEqual([GONE]));
  onPage = () => new Response("image");
  await turn(true);
  await vi.waitFor(() => expect(root.querySelectorAll(".spread.two .page-img").length).toBe(2));
  expect(failures()).toEqual([]);
});

it("takes no late answer about the pages shown before for the ones on screen", async () => {
  onPage = missing;
  let answer = () => {};
  onBook = () =>
    new Promise((resolve) => {
      answer = () => resolve(missing());
    });
  await open(1);
  await vi.waitFor(() => expect(looks).toBe(1));
  onPage = () => new Response("image");
  await turn(true);
  await vi.waitFor(() => expect(image()).toBe("ページ 3"));
  answer();
  await wait();
  expect(failures()).toEqual(["ページ 2 を表示できません"]);
  expect(image()).toBe("ページ 3");
});
