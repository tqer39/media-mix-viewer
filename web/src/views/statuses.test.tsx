import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clearSelection, selectionKey, toggleSelection } from "../selection";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { BulkGroups } from "./BulkGroups";
import * as statuses from "./statuses";

// The bar of chosen works shows its buttons once the server said that this device may
// change things. All names are invented.
const root = document.createElement("div");
const { patience } = statuses;
const usual = { ...patience };
let answers: (() => Response | Promise<Response>)[];
let asked: number;
/** Questions without an answer: each holds one of the few connections of a browser. */
let open: number;
const admin = () => Response.json({ admin: true });
const never = () => new Promise<Response>(() => {});

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  Object.assign(patience, { again: [20, 40], answer: [60] });
  asked = 0;
  answers = [];
  open = 0;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    if (!url.endsWith("/scan")) return Response.json([]);
    asked++;
    open++;
    try {
      return await Promise.race([
        (answers.shift() ?? admin)(),
        new Promise<Response>((_, reject) =>
          init.signal?.addEventListener("abort", () => reject(init.signal?.reason)),
        ),
      ]);
    } finally {
      open--;
    }
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  clearSelection();
  Object.assign(patience, usual);
  vi.unstubAllGlobals();
  localStorage.clear();
});
const choose = (id: string, server = DEFAULT_SERVER) =>
  toggleSelection(selectionKey(server, "book", id));
const tag = () => root.querySelector('[aria-label="選んだ作品のタグ"]');
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const lost = () => Promise.reject(new TypeError("network"));
const failed = (status: number) => () => new Response(null, { status });

it.each([
  ["the connection fails", [lost, lost, lost]],
  ["the server is away", [failed(502), failed(503)]],
  ["the server has an error", [failed(500)]],
  ["the answer never comes", [never, never]],
])("shows the buttons for the first choice though %s at first", async (_, first) => {
  answers = [...first];
  render(<BulkGroups />, root);
  choose("a");
  await vi.waitFor(() => expect(tag()).toBeTruthy());
  expect(asked).toBe(first.length + 1);
  await wait(100);
  expect(asked).toBe(first.length + 1);
});

it("waits longer for a slow server, with one question at a time", async () => {
  patience.answer = [30, 30, 500];
  const slow = () => wait(150).then(admin);
  answers = Array.from({ length: 9 }, () => slow);
  render(<BulkGroups />, root);
  choose("a");
  await vi.waitFor(() => expect(asked).toBe(3), { interval: 5 });
  expect(open).toBe(1);
  await vi.waitFor(() => expect(tag()).toBeTruthy());
  expect(asked).toBe(3);
});

it("asks once however many works are chosen meanwhile", async () => {
  let answer = (_: Response) => {};
  answers = [() => new Promise((resolve) => (answer = resolve))];
  patience.answer = [10_000];
  render(<BulkGroups />, root);
  for (const id of ["a", "b", "c"]) {
    choose(id);
    await wait(5);
  }
  answer(admin());
  await vi.waitFor(() => expect(tag()).toBeTruthy());
  expect(asked).toBe(1);
});

it.each([401, 403])("takes %i for an answer until the next choice", async (status) => {
  answers = [failed(status)];
  render(<BulkGroups />, root);
  choose("a");
  await wait(100);
  expect(asked).toBe(1);
  expect(tag()).toBeNull();
  choose("b");
  await vi.waitFor(() => expect(tag()).toBeTruthy());
});

it("does not ask a viewer's server again", async () => {
  answers = [() => Response.json({ admin: false })];
  render(<BulkGroups />, root);
  choose("a");
  await wait(100);
  choose("b");
  await wait(50);
  expect(asked).toBe(1);
  expect(tag()).toBeNull();
});

it("asks at once with the next choice, and when the device is online again", async () => {
  patience.again = [10_000];
  answers = [lost, lost];
  render(<BulkGroups />, root);
  choose("a");
  await vi.waitFor(() => expect(asked).toBe(1));
  await wait(20);
  choose("b");
  await vi.waitFor(() => expect(asked).toBe(2));
  await wait(20);
  dispatchEvent(new Event("online"));
  await vi.waitFor(() => expect(tag()).toBeTruthy());
});

it("stops asking when nothing is chosen any more", async () => {
  answers = Array.from({ length: 50 }, () => lost);
  render(<BulkGroups />, root);
  choose("a");
  await vi.waitFor(() => expect(asked).toBeGreaterThan(1));
  clearSelection();
  await wait(80); // effects run after the page was drawn
  const before = asked;
  await wait(100);
  expect(asked).toBe(before);
});

it("asks again when the same address is written in another way", async () => {
  const server = { ...DEFAULT_SERVER, baseUrl: "http://localhost:3000" };
  saveServers([server]);
  render(<BulkGroups />, root);
  choose("a", server);
  await vi.waitFor(() => expect(tag()).toBeTruthy());
  // The choice stays, but the connection is a new one.
  saveServers([{ ...server, baseUrl: "http://localhost:3000/" }]);
  await vi.waitFor(() => expect(asked).toBe(2));
  await vi.waitFor(() => expect(tag()).toBeTruthy());
});
