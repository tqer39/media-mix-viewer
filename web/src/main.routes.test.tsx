// Runs the real routed screens, which are rebuilt whenever connections change.
import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { RoutedViews } from "./main";
import { clearSelection, selectionKey, toggleSelection } from "./selection";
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

it("shows the number of chosen works on every screen but the reader", async () => {
  history.replaceState(null, "", "#/more");
  vi.stubGlobal("fetch", async (url: string) =>
    url.includes("/books/") ? new Response(null, { status: 404 }) : Response.json([]),
  );
  render(<RoutedViews />, root);
  toggleSelection(selectionKey(DEFAULT_SERVER, "book", "b"));
  const shown = () => root.querySelector(".selection-bar [role=status]")?.textContent;
  try {
    for (const hash of [
      "#/more",
      "#/admin",
      "#/settings",
      "#/tags",
      "#/s/self/book/b",
      "#/manga",
    ]) {
      location.hash = hash;
      await new Promise((resolve) => setTimeout(resolve, 20));
      await vi.waitFor(() => expect(shown()).toBe("1 件を選択中"));
    }
    location.hash = "#/s/self/read/b";
    await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
    location.hash = "#/more";
    await vi.waitFor(() => expect(shown()).toBe("1 件を選択中"));
  } finally {
    clearSelection();
  }
});
