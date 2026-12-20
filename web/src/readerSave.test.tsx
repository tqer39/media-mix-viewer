import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { localProgress } from "./progress";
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

// The reader saves its position as on main: every page turn (debounced) writes the
// device first and then the server. A failed or slow server save never hides a later
// page turn from either.
it("keeps display, device and server in step when a save fails or is slow and the reader goes back", async () => {
  const root = document.createElement("div");
  root.id = "app";
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  history.replaceState(null, "", "#/s/self/read/b2?page=0");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const mock = new MockClient();
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  vi.spyOn(proto, "getBook").mockImplementation((id) => mock.getBook(String(id)));
  const server: number[] = [];
  let release: (() => void) | undefined;
  let mode: "ok" | "fail" | "hold" = "ok";
  const sent: number[] = [];
  vi.spyOn(proto, "putProgress").mockImplementation(async (...args: unknown[]) => {
    const { page } = args[1] as { page: number };
    sent.push(page);
    if (mode === "fail") throw new Error("offline");
    if (mode === "hold") await new Promise<void>((resolve) => (release = resolve));
    server.push(page);
  });
  const img = () => root.querySelector(".page-img")?.getAttribute("alt");
  const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  const press = (key: string) =>
    dispatchEvent(new KeyboardEvent("keydown", { key, cancelable: true }));
  const device = () => localProgress(DEFAULT_SERVER, "b2")?.page;
  try {
    await import("./main");
    await vi.waitFor(() => expect(img()).toBe("ページ 1"));
    await wait(400);
    expect(server.at(-1)).toBe(0);
    // Page 2 fails on the server, then back to page 1.
    mode = "fail";
    press("ArrowLeft");
    await vi.waitFor(() => expect(img()).toBe("ページ 2"));
    await wait(400);
    expect(device()).toBe(1);
    mode = "ok";
    press("ArrowRight");
    await vi.waitFor(() => expect(img()).toBe("ページ 1"));
    await wait(400);
    expect(device()).toBe(0);
    expect(server.at(-1)).toBe(0);
    // Page 2 is still on its way when the reader goes back to page 1.
    mode = "hold";
    press("ArrowLeft");
    await vi.waitFor(() => expect(img()).toBe("ページ 2"));
    await wait(400);
    const held = release;
    mode = "ok";
    press("ArrowRight");
    await vi.waitFor(() => expect(img()).toBe("ページ 1"));
    await wait(400);
    expect(device()).toBe(0);
    expect(server.at(-1)).toBe(0);
    // The held save lands last. As on main the server then has page 2 while the screen
    // and the device show page 1 (save order on the server is a separate issue).
    held?.();
    await wait(20);
    expect(device()).toBe(0);
    expect(sent).toEqual([0, 1, 0, 1, 0]);
    expect(server.at(-1)).toBe(1);
  } finally {
    render(null, root);
    // Let Preact finish its pending after-paint callback while jsdom still owns rAF.
    await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
    root.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    localStorage.clear();
  }
}, 20000);
