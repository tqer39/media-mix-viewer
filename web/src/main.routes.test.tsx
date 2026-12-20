// Runs the real routed screens, which are rebuilt whenever connections change.
import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { RoutedViews } from "./main";
import { DEFAULT_SERVER, loadServers, saveServers } from "./servers";

vi.mock("./views/Dock", () => ({ Dock: () => null }));
const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
});
const auth = (init?: RequestInit) => new Headers(init?.headers).get("Authorization");
async function enterToken(value: string) {
  await vi.waitFor(() => expect(root.querySelector(".connect-screen input")).toBeTruthy());
  const input = root.querySelector(".connect-screen input") as HTMLInputElement;
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() =>
    expect(root.querySelector(".connect button[type=submit]")).toHaveProperty("disabled", false),
  );
  root.querySelector(".connect")?.dispatchEvent(new Event("submit", { cancelable: true }));
}

it("keeps a failed save visible with a retry after the screens are rebuilt", async () => {
  history.replaceState(null, "", "#/");
  vi.stubGlobal("fetch", async (_url: string, init?: RequestInit) =>
    auth(init) === "Bearer example" ? Response.json([]) : new Response(null, { status: 401 }),
  );
  const write = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  render(<RoutedViews />, root);
  await enterToken("example");
  await vi.waitFor(() => expect(root.textContent).toContain("保存できませんでした"));
  // The library opens in this tab, and the warning stays while it does.
  await vi.waitFor(() => expect(root.querySelector(".connect-screen")).toBeNull());
  expect(root.querySelector(".storage-notice")?.textContent).toContain("保存を再試行");
  write.mockRestore();
  root.querySelector<HTMLButtonElement>(".storage-notice button")?.click();
  await vi.waitFor(() => expect(root.querySelector(".storage-notice")).toBeNull());
  expect(loadServers()[0]?.token).toBe("example");
});

it("says why a token was not saved when another tab changed the list", async () => {
  history.replaceState(null, "", "#/");
  saveServers([DEFAULT_SERVER]);
  vi.stubGlobal("fetch", async (_url: string, init?: RequestInit) =>
    auth(init) === "Bearer example" ? Response.json([]) : new Response(null, { status: 401 }),
  );
  render(<RoutedViews />, root);
  await vi.waitFor(() => expect(root.querySelector(".connect-screen input")).toBeTruthy());
  localStorage.setItem("mmv.servers", JSON.stringify([{ ...DEFAULT_SERVER, name: "Other" }]));
  await enterToken("example");
  await vi.waitFor(() => expect(root.textContent).toContain("ほかのタブで変更された"));
  expect(loadServers()[0]?.token).toBe("");
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(root.querySelector(".storage-notice")).toBeTruthy();
});
