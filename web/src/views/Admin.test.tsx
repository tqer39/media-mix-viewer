import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { Admin } from "./Admin";

vi.mock("./ScanPanel", () => ({ ScanPanel: () => <span class="panel-test" /> }));
const root = document.createElement("div");
const tick = () => new Promise((resolve) => setTimeout(resolve, 10));
const other = { ...DEFAULT_SERVER, id: "extra", name: "Example", token: crypto.randomUUID() };
afterEach(() => {
  render(null, root);
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
});

it("preserves other upload panels when a connection changes or is removed", async () => {
  saveServers([DEFAULT_SERVER, other]);
  render(<Admin />, root);
  const [first, second] = root.querySelectorAll(".panel-test");
  expect(first).toBeDefined();
  expect(root.querySelector("h2")?.textContent).toBe(DEFAULT_SERVER.name);
  saveServers([DEFAULT_SERVER, { ...other, token: "changed" }]);
  await tick();
  expect(root.querySelectorAll(".panel-test")[0]).toBe(first);
  expect(root.querySelectorAll(".panel-test")[1]).not.toBe(second);
  saveServers([DEFAULT_SERVER]);
  await tick();
  expect(root.querySelector(".panel-test")).toBe(first);
  expect(root.querySelectorAll(".panel-test")).toHaveLength(1);
});

it("points to settings when the stored connections cannot be read", () => {
  localStorage.setItem("mmv.servers", "{broken");
  render(<Admin />, root);
  expect(root.querySelector('[role="alert"] a')?.getAttribute("href")).toBe("#/settings");
});
