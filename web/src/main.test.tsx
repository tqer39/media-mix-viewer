import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { pageCache } from "./images";
import { clientFor, contentKey, DEFAULT_SERVER, saveServers } from "./servers";

vi.mock("./views/Dock", () => ({ Dock: () => null }));
vi.mock("./images", () => ({
  pageCache: {
    acquire: () => ({ url: Promise.resolve("blob:test"), release: () => {} }),
    prefetch: () => {},
  },
}));
it("preserves the current reader page across unrelated and necessary updates", async () => {
  const root = document.createElement("div");
  root.id = "app";
  document.body.append(root);
  const other = { ...DEFAULT_SERVER, id: "other" };
  saveServers([DEFAULT_SERVER, other]);
  history.replaceState(null, "", "#/s/self/read/b1?page=1");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const mock = new MockClient();
  const get = vi.spyOn(mock, "getBook");
  const put = vi.spyOn(mock, "putProgress");
  const client = clientFor(DEFAULT_SERVER);
  vi.spyOn(Object.getPrototypeOf(client), "getBook").mockImplementation((id) =>
    mock.getBook(String(id)),
  );
  vi.spyOn(Object.getPrototypeOf(client), "putProgress").mockImplementation((id, input) =>
    mock.putProgress(String(id), input as { page: number; completed: boolean }),
  );
  const update = (token: string) => {
    localStorage.setItem(
      "mmv.servers",
      JSON.stringify([
        { ...DEFAULT_SERVER, token },
        { ...other, baseUrl: "/changed" },
      ]),
    );
    dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
  };
  try {
    await import("./main");
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 2"));
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 3"));
    update("");
    await new Promise((resolve) => setTimeout(resolve, 80));
    expect(clientFor(DEFAULT_SERVER)).toBe(client);
    expect(get).toHaveBeenCalledTimes(1);
    expect(root.querySelector("img")?.alt).toBe("ページ 3");
    update(crypto.randomUUID());
    await vi.waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 3"));
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.at(-1)?.[1].page).toBe(2);
    await mock.putProgress("b2", { page: 6, completed: false });
    const acquired = vi.spyOn(pageCache, "acquire");
    location.hash = "#/s/self/read/b2";
    await vi.waitFor(() => expect(get).toHaveBeenCalledWith("b2"));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 7"));
    expect(acquired.mock.calls.map((args) => args[2])).not.toContain("b1");
    const press = (init: KeyboardEventInit) => {
      const e = new KeyboardEvent("keydown", { cancelable: true, ...init });
      window.dispatchEvent(e);
      return e;
    };
    // Space shows the menu instead of turning the page, and Esc returns to the page.
    expect(press({ key: " " }).defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(root.querySelector(".menu")).not.toBeNull());
    expect(root.querySelector("img")?.alt).toBe("ページ 7");
    press({ key: " " });
    await vi.waitFor(() => expect(root.querySelector(".menu")).toBeNull());
    press({ key: " " });
    await vi.waitFor(() => expect(root.querySelector(".menu")).not.toBeNull());
    expect(press({ key: "Escape" }).defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(root.querySelector(".menu")).toBeNull());
    expect(press({ key: "Escape" }).defaultPrevented).toBe(false);
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 8"));
    // Ctrl + , opens settings, and Esc returns to the live page.
    press({ key: ",", ctrlKey: true });
    await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("接続先"));
    press({ key: "Escape" });
    // The page is not written into the URL, so a reload or Back never rewinds to it.
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b2"));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 8"));
    press({ key: "ArrowLeft" });
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 9"));
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.at(-1)?.[1].page).toBe(8);
    // Changing the endpoint while in settings drops the page left from: the other
    // endpoint's book opens at its own position and never receives the old one.
    press({ key: ",", ctrlKey: true });
    await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("接続先"));
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "/moved" }, other]);
    await mock.putProgress("b2", { page: 2, completed: false });
    put.mockClear();
    press({ key: "Escape" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b2"));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 3"));
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.map((c) => c[1].page)).not.toContain(8);
    // Another tab reads further while this one is in settings: coming back opens at the
    // newer position and never saves the older one over it.
    const moved = { ...DEFAULT_SERVER, baseUrl: "/moved" };
    press({ key: ",", ctrlKey: true });
    await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("接続先"));
    await new Promise((resolve) => setTimeout(resolve, 20));
    await mock.putProgress("b2", { page: 9, completed: false });
    localStorage.setItem(
      `mmv.progress.v2.${contentKey(moved, "b2")}`,
      JSON.stringify({ page: 9, completed: false, updatedAt: new Date().toISOString() }),
    );
    put.mockClear();
    press({ key: "Escape" });
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 10"));
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.map((c) => c[1].page)).not.toContain(2);
    // A page written in the URL (a direct link) is not reused after settings either: the
    // URL loses it, and a changed endpoint opens at its own position.
    location.hash = "#/s/self/read/b2?page=3";
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 4"));
    press({ key: ",", ctrlKey: true });
    await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("接続先"));
    saveServers([DEFAULT_SERVER, other]);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await mock.putProgress("b2", { page: 1, completed: false });
    put.mockClear();
    press({ key: "Escape" });
    await vi.waitFor(() => expect(location.hash).toBe("#/s/self/read/b2"));
    await vi.waitFor(() => expect(root.querySelector("img")?.alt).toBe("ページ 2"));
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(put.mock.calls.map((c) => c[1].page)).not.toContain(3);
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
