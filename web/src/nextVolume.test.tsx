import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { pageCache } from "./images";
import { localProgress } from "./progress";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";

vi.mock("./views/Dock", () => ({ Dock: () => null }));
vi.mock("./images", () => ({
  pageCache: {
    acquire: () => ({ url: Promise.resolve("blob:test"), release: () => {} }),
    prefetch: vi.fn(),
  },
  thumbCache: {
    acquire: () => ({ url: Promise.resolve("blob:thumb"), release: () => {} }),
    prefetch: () => {},
  },
}));

// Mock series s1 in natural order: b1 Volume 1 (24 pages), b2 Volume 2 (21),
// b6 Volume 3 (5), b5 Volume 10 (6).
it("moves between volumes through the guide, keeping Back and the saved positions right", async () => {
  const root = document.createElement("div");
  root.id = "app";
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  history.replaceState(null, "", "#/s/self/series/s1");
  history.pushState(null, "", "#/s/self/read/b6?page=4");
  const depth = history.length;
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const mock = new MockClient();
  const client = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getBook", "getSeries", "putProgress", "putSettings", "thumbnail"] as const)
    vi.spyOn(client, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  const put = vi.spyOn(mock, "putProgress");
  const img = () => root.querySelector(".page-img")?.getAttribute("alt");
  const guide = () => root.querySelector(".volume-guide")?.textContent ?? "";
  const press = (init: KeyboardEventInit) =>
    window.dispatchEvent(new KeyboardEvent("keydown", { cancelable: true, ...init }));
  try {
    await import("./main");
    await vi.waitFor(() => expect(img()).toBe("ページ 5"));
    // Past the last page: the guide names Volume 10 and preloads its first pages.
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(guide()).toContain("Volume 10"));
    expect(guide()).toContain("次の巻へ");
    await vi.waitFor(() =>
      expect(vi.mocked(pageCache.prefetch).mock.calls.filter((c) => c[2] === "b5").length).toBe(3),
    );
    // Finished volume is recorded; "continue reading" now points at the next one.
    const saved = (id: string, page: number, completed: boolean) =>
      put.mock.calls.some(([b, p]) => b === id && p.page === page && p.completed === completed);
    await vi.waitFor(() => expect(saved("b6", 4, true)).toBe(true));
    await vi.waitFor(() => expect(saved("b5", 0, false)).toBe(true));
    expect(put.mock.calls.filter(([id]) => id === "b5").map(([, input]) => input)).toEqual([
      { page: 0, completed: false, guide: true },
    ]);
    expect((await mock.listContinue()).map((c) => c.book.id)).toContain("b5");
    // Back out of the guide, then forward twice to open the next volume at its first page.
    press({ key: "ArrowRight" });
    await vi.waitFor(() => expect(img()).toBe("ページ 5"));
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(guide()).toContain("Volume 10"));
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b5"));
    await vi.waitFor(() => expect(img()).toBe("ページ 1"));
    // It has a record since the guide: opening it changes nothing.
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.filter(([id, input]) => id === "b5" && !input.guide)).toEqual([]);
    expect((await mock.listContinue()).map((c) => c.book.id)).toContain("b5");
    expect(history.length).toBe(depth);
    expect(localProgress(DEFAULT_SERVER, "b6")?.completed).toBe(true);
    // First page, going back: the previous volume opens at its last page.
    press({ key: "ArrowRight" });
    await vi.waitFor(() => expect(guide()).toContain("Volume 3"));
    expect(guide()).toContain("前の巻の最後へ");
    press({ key: "ArrowRight" });
    await vi.waitFor(() => expect(location.hash).toMatch(/\/read\/b6(\?|$)/));
    await vi.waitFor(() => expect(img()).toBe("ページ 5"));
    // Shift + ← jumps straight to the next volume.
    press({ key: "ArrowLeft", shiftKey: true });
    await vi.waitFor(() => expect(location.hash).toMatch(/\/read\/b5(\?|$)/));
    // The last volume says so and offers the way back to the series.
    location.replace("#/s/self/read/b5?page=5");
    await vi.waitFor(() => expect(img()).toBe("ページ 6"));
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(guide()).toContain("最後の巻です"));
    expect(root.querySelector<HTMLAnchorElement>(".volume-guide a")?.getAttribute("href")).toBe(
      "#/s/self/series/s1",
    );
    press({ key: "Escape" });
    await vi.waitFor(() => expect(img()).toBe("ページ 6"));
    // With the guide turned off, the next volume opens right away.
    localStorage.setItem("mmv.nextVolumeDirect", "true");
    location.replace("#/s/self/read/b2?page=20");
    await vi.waitFor(() => expect(img()).toBe("ページ 21"));
    await new Promise((resolve) => setTimeout(resolve, 100));
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b6"));
    expect(guide()).toBe("");
    // Back leaves the reader for the page it was opened from.
    history.back();
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/series/s1"));
  } finally {
    render(null, root);
    // Let Preact finish its pending after-paint callback while jsdom still owns rAF.
    await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
    root.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    localStorage.clear();
  }
});
