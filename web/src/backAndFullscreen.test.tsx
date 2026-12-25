import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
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

it("Backspace goes up like the screen's back link, never while typing; F toggles fullscreen", async () => {
  const root = document.createElement("div");
  root.id = "app";
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  history.replaceState(null, "", "#/s/self/read/b6?page=2");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const mock = new MockClient();
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of [
    "getBook",
    "getSeries",
    "putProgress",
    "putSettings",
    "thumbnail",
    "listSeries",
    "listContinue",
  ] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  const put = vi.spyOn(mock, "putProgress");
  const request = vi.fn(async () => {});
  const exit = vi.fn(async () => {});
  Object.defineProperty(document, "fullscreenEnabled", { configurable: true, value: true });
  Object.defineProperty(document.documentElement, "requestFullscreen", {
    configurable: true,
    value: request,
  });
  Object.defineProperty(document, "exitFullscreen", { configurable: true, value: exit });
  const press = (init: KeyboardEventInit, target: EventTarget = window) => {
    const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
    target.dispatchEvent(e);
    return e;
  };
  // Settings is shown after the screen it covers, so its heading is the last one.
  const title = () => [...root.querySelectorAll("h1")].at(-1)?.textContent;
  const img = () => root.querySelector(".page-img")?.getAttribute("alt");
  const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  try {
    await import("./main");
    await vi.waitFor(() => expect(img()).toBe("ページ 3"));
    // F: the whole page in the reader, and F again leaves it.
    press({ key: "f" });
    expect(request).toHaveBeenCalledTimes(1);
    Object.defineProperty(document, "fullscreenElement", {
      configurable: true,
      get: () => document.documentElement,
    });
    // Fullscreen: Esc stays with the browser; page turns and F still work.
    expect(press({ key: "Escape" }).defaultPrevented).toBe(false);
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(img()).toBe("ページ 4"));
    press({ key: "f" });
    expect(exit).toHaveBeenCalledTimes(1);
    Reflect.deleteProperty(document, "fullscreenElement");
    press({ key: "Escape", repeat: true });
    await wait(50);
    expect(location.hash).toMatch(/^#\/s\/self\/read\/b6\?p=[34]\b/);
    // A direct link has no trusted previous screen.
    await wait(400);
    put.mockClear();
    press({ key: "Escape" });
    await vi.waitFor(() => expect(title()).toBe("Volume 3"));
    await vi.waitFor(() =>
      expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 3, completed: false }),
    );
    location.hash = "#/s/self/series/s1";
    await vi.waitFor(() => expect(title()).toBe("Sample Series A"));
    location.hash = "#/s/self/read/b6?page=3";
    await vi.waitFor(() => expect(img()).toBe("ページ 4"));
    press({ key: "Escape" });
    await vi.waitFor(() => expect(title()).toBe("Sample Series A"));
    history.forward();
    await vi.waitFor(() => expect(img()).toBe("ページ 4"));
    // Backspace from the reader: to the book page, saving the live page on the way out
    // as the "← 戻る" link does. (Only after reading: coming back alone saves nothing.)
    await wait(400);
    put.mockClear();
    press({ key: "ArrowRight" });
    await vi.waitFor(() => expect(img()).toBe("ページ 3"));
    press({ key: "Backspace" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/book/b6"));
    await vi.waitFor(() =>
      expect(put.mock.calls.at(-1)?.[1]).toEqual({ page: 2, completed: false }),
    );
    // Book → series → list.
    await vi.waitFor(() => expect(title()).toBe("Volume 3"));
    press({ key: "Backspace" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/series/s1"));
    await vi.waitFor(() => expect(title()).toBe("Sample Series A"));
    press({ key: "Backspace" });
    await vi.waitFor(() => expect(location.hash).toBe("#/"));
    // F does nothing outside the reader without a video.
    request.mockClear();
    expect(press({ key: "f" }).defaultPrevented).toBe(false);
    expect(request).not.toHaveBeenCalled();
    // Settings: Backspace in the token field, even when empty, edits the field.
    location.hash = "#/settings";
    await vi.waitFor(() => expect(title()).toBe("設定"));
    for (const field of root.querySelectorAll("main input:not([type=checkbox]), main textarea")) {
      (field as HTMLInputElement).value = "";
      expect(press({ key: "Backspace" }, field).defaultPrevented).toBe(false);
      expect(press({ key: "f" }, field).defaultPrevented).toBe(false);
    }
    await wait(50);
    expect(location.hash).toBe("#/settings");
    // Outside a field Backspace follows "← 戻る".
    press({ key: "Backspace" });
    await vi.waitFor(() => expect(location.hash).toBe("#/"));
  } finally {
    render(null, root);
    // Let Preact finish its pending after-paint callback while jsdom still owns rAF.
    await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
    root.remove();
    Reflect.deleteProperty(document, "fullscreenEnabled");
    Reflect.deleteProperty(document, "exitFullscreen");
    Reflect.deleteProperty(document.documentElement, "requestFullscreen");
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    localStorage.clear();
  }
}, 20000);
