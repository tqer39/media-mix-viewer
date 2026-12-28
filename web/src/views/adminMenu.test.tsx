import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Route } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { More } from "./More";
import { Nav } from "./Nav";
import { Settings } from "./Settings";

// All names are invented.
const root = document.createElement("div");
const other = { id: "other", name: "別の接続先", baseUrl: "https://other.example.test", token: "" };
const viewer = { admin: false, canScan: false };
let asked: string[];
/** What each server answers, by the start of its address. */
let here: () => Response | Promise<Response>;
let there: () => Response | Promise<Response>;
const says = (status: object) => () => Response.json(status);

beforeEach(() => {
  document.body.append(root);
  asked = [];
  here = there = says(viewer);
  vi.stubGlobal("fetch", async (url: string) => {
    if (!url.endsWith("/api/v1/scan")) return Response.json([]);
    asked.push(url);
    return url.startsWith(other.baseUrl) ? there() : here();
  });
  // Another token makes another client: nothing is known from the test before.
  localStorage.clear();
  saveServers([{ ...DEFAULT_SERVER, token: crypto.randomUUID() }]);
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
});
const show = (screen: "home" | "manga" | "more" | "settings" = "home") =>
  render(
    <>
      <Nav route={{ name: screen }} />
      {screen === "more" && <More />}
      {screen === "settings" && <Settings />}
    </>,
    root,
  );
/** The ways to 「管理」 that the user can see. */
const ways = () =>
  Array.from(root.querySelectorAll('a[href="#/admin"]')).filter((a) => !a.closest("[hidden]"))
    .length;
/** Longer than the 35 ms after which Preact runs effects. */
const settled = () => new Promise((resolve) => setTimeout(resolve, 60));

it("hides every way to 管理 once the only server said that this is a viewer", async () => {
  show();
  // Before the answer.
  expect(ways()).toBe(1);
  await vi.waitFor(() => expect(ways()).toBe(0));
  show("more");
  expect(ways()).toBe(0);
  expect(root.textContent).toContain("接続先とトークン・再生");
  show("settings");
  expect(ways()).toBe(0);
  await settled();
  expect(asked).toHaveLength(1);
});

it.each<[string, () => Response | Promise<Response>]>([
  ["an administrator", says({ admin: true, canScan: true })],
  ["a viewer who may scan", says({ admin: false, canScan: true })],
  ["an older server without canScan", says({ admin: false })],
  ["a refused token", () => new Response(null, { status: 401 })],
  ["a server that is away", () => new Response(null, { status: 503 })],
  ["a lost connection", () => Promise.reject(new TypeError("network"))],
])("keeps 管理 for %s", async (_, answer) => {
  here = answer;
  show("more");
  await vi.waitFor(() => expect(asked).toHaveLength(1));
  await settled();
  expect(ways()).toBe(2);
  show("settings");
  await settled();
  expect(ways()).toBe(2);
});

it.each<Route>([
  { name: "pair" },
  { name: "unknown" },
  { name: "book", serverId: "srv-gone", bookId: "b" },
])("asks nothing at an address that must send nothing (%o)", async (route) => {
  render(<Nav route={route} />, root);
  await settled();
  expect(asked).toEqual([]);
  show();
  await vi.waitFor(() => expect(ways()).toBe(0));
});

it("needs the answer of every server", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: crypto.randomUUID() }, other]);
  there = () => Promise.reject(new TypeError("network"));
  show();
  await vi.waitFor(() => expect(asked).toHaveLength(2));
  await settled();
  expect(ways()).toBe(1);
  // The next screen asks only the one that did not answer.
  there = says(viewer);
  show("manga");
  await vi.waitFor(() => expect(ways()).toBe(0));
  expect(asked).toHaveLength(3);
});

it("shows 管理 again when the token changes, until the server answers", async () => {
  show();
  await vi.waitFor(() => expect(ways()).toBe(0));
  here = says({ admin: true, canScan: true });
  saveServers([{ ...DEFAULT_SERVER, token: crypto.randomUUID() }]);
  await vi.waitFor(() => expect(ways()).toBe(1));
  await vi.waitFor(() => expect(asked).toHaveLength(2));
  await settled();
  expect(ways()).toBe(1);
});
