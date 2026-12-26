import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import type { ApiClient } from "./api/types";
import { pageCache } from "./images";
import { href } from "./router";
import { clientFor, DEFAULT_SERVER, endpointTag, pageTag, saveServers } from "./servers";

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

// The app's clock is virtual and moves only here, so a busy machine cannot change what
// happens before what. Real turns in between let jsdom and modules do their own work.
const turn = setImmediate;
async function wait(ms: number) {
  for (let at = 0; at < ms; at += 10) {
    await vi.advanceTimersByTimeAsync(10);
    await new Promise((resolve) => turn(resolve));
  }
}
/** Lets the app go on until `check` passes: at most a number of steps, never of seconds. */
async function until(check: () => void) {
  for (let step = 0; step < 200; step++) {
    try {
      return check();
    } catch {
      await wait(10);
    }
  }
  check();
}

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
  vi.useFakeTimers();
  const mock = new MockClient();
  const look = mock.getBook.bind(mock);
  const get = vi.spyOn(mock, "getBook");
  const put = vi.spyOn(mock, "putProgress");
  const client = clientFor(DEFAULT_SERVER);
  // Counts what the screens ask for, not the look at the record after a save.
  vi.spyOn(Object.getPrototypeOf(client), "getBook").mockImplementation(function (
    this: unknown,
    id,
  ) {
    return this === clientFor(DEFAULT_SERVER) ? mock.getBook(String(id)) : look(String(id));
  });
  vi.spyOn(Object.getPrototypeOf(client), "putProgress").mockImplementation((id, input) =>
    mock.putProgress(String(id), input as { page: number; completed: boolean }),
  );
  for (const name of ["listSeries", "listContinue"] as const)
    vi.spyOn(Object.getPrototypeOf(client), name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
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
    await until(() => expect(root.querySelector("img")?.alt).toBe("ページ 2"));
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
    await until(() => expect(root.querySelector("img")?.alt).toBe("ページ 3"));
    update("");
    await wait(80);
    expect(clientFor(DEFAULT_SERVER)).toBe(client);
    expect(get).toHaveBeenCalledTimes(1);
    expect(root.querySelector("img")?.alt).toBe("ページ 3");
    update(crypto.randomUUID());
    await until(() => expect(get).toHaveBeenCalledTimes(2));
    await until(() => expect(root.querySelector("img")?.alt).toBe("ページ 3"));
    await wait(400);
    expect(put.mock.calls.at(-1)?.[1].page).toBe(2);
    await mock.putProgress("b2", { page: 6, completed: false });
    const acquired = vi.spyOn(pageCache, "acquire");
    location.hash = "#/s/self/read/b2";
    await until(() => expect(get).toHaveBeenCalledWith("b2"));
    await until(() => expect(root.querySelector("img")?.alt).toBe("ページ 7"));
    expect(acquired.mock.calls.map((args) => args[2])).not.toContain("b1");
    const press = (init: KeyboardEventInit) => {
      const e = new KeyboardEvent("keydown", { cancelable: true, ...init });
      window.dispatchEvent(e);
      return e;
    };
    // Space shows the menu instead of turning the page, and Esc returns to the page.
    expect(press({ key: " " }).defaultPrevented).toBe(true);
    await until(() => expect(root.querySelector(".menu")).not.toBeNull());
    expect(root.querySelector("img")?.alt).toBe("ページ 7");
    press({ key: " " });
    await until(() => expect(root.querySelector(".menu")).toBeNull());
    press({ key: " " });
    await until(() => expect(root.querySelector(".menu")).not.toBeNull());
    expect(press({ key: "Escape" }).defaultPrevented).toBe(true);
    await until(() => expect(root.querySelector(".menu")).toBeNull());
    expect(press({ key: "Escape", repeat: true }).defaultPrevented).toBe(false);
    press({ key: "ArrowLeft" });
    await until(() => expect(root.querySelector("img")?.alt).toBe("ページ 8"));
    // Settings is shown over the reader, which stays mounted but hidden. Opening settings
    // counts as leaving the reader (nothing is left to save); coming back shows the same
    // reader: no reload of the book, no restored page, no save.
    const title = () => root.querySelector("h1")?.textContent;
    // Only the reader on screen counts, not the one hidden under settings.
    const img = () => (title() ? undefined : root.querySelector("img")?.alt);
    const settings = async () => {
      press({ key: ",", ctrlKey: true });
      await until(() => expect(title()).toBe("設定"));
      // A save for leaving the reader would come after settings is drawn.
      await wait(50);
      // The hidden reader takes no keys.
      press({ key: "ArrowLeft" });
    };
    const pages = () => put.mock.calls.map((c) => [c[1].page, c[1].completed]);
    await wait(400);
    get.mockClear();
    put.mockClear();
    await settings();
    press({ key: "Escape" });
    await until(() => expect(title()).toBeUndefined());
    await until(() =>
      expect(location.hash).toBe(`#/s/self/read/b2?p=8&at=${pageTag(DEFAULT_SERVER)}`),
    );
    expect(img()).toBe("ページ 8");
    await wait(400);
    expect(get).not.toHaveBeenCalled();
    expect(pages()).toEqual([]);
    press({ key: "ArrowLeft" });
    await until(() => expect(img()).toBe("ページ 9"));
    await wait(400);
    expect(pages().at(-1)).toEqual([8, false]);
    // Another tab reads further meanwhile: coming back saves nothing until this tab
    // turns a page, so the newer position is not overwritten.
    await settings();
    await mock.putProgress("b2", { page: 12, completed: false });
    put.mockClear();
    history.back();
    await until(() => expect(img()).toBe("ページ 9"));
    await wait(400);
    expect(put).not.toHaveBeenCalled();
    // Browser Forward shows settings over the same reader again, and Back returns to it.
    history.forward();
    await until(() => expect(title()).toBe("設定"));
    history.back();
    await until(() => expect(img()).toBe("ページ 9"));
    expect(get).not.toHaveBeenCalled();
    // A finished book stays finished: last page, settings, back.
    location.hash = "#/s/self/read/b2?page=19";
    await until(() => expect(img()).toBe("ページ 20"));
    press({ key: "ArrowLeft" });
    await until(() => expect(img()).toBe("ページ 21"));
    await wait(400);
    expect(pages().at(-1)).toEqual([20, true]);
    put.mockClear();
    await settings();
    press({ key: "Escape" });
    await until(() => expect(img()).toBe("ページ 21"));
    await wait(400);
    expect(pages()).toEqual([]);
    // A page given in the URL (a segment link) is kept as it was, with the live page.
    location.hash = "#/s/self/read/b2?page=3";
    await until(() => expect(img()).toBe("ページ 4"));
    press({ key: "ArrowLeft" });
    await until(() => expect(img()).toBe("ページ 5"));
    await settings();
    press({ key: "Escape" });
    await until(() => expect(img()).toBe("ページ 5"));
    await until(() => expect(location.hash).toContain("#/s/self/read/b2?p=5&"));
    // From settings to another book through a link: its own URL page is used.
    await settings();
    location.hash = "#/s/self/read/b1?page=7";
    await until(() => expect(img()).toBe("ページ 8"));
    await wait(400);
    // Opening an address is not reading.
    expect(put.mock.calls.at(-1)?.[0]).toBe("b2");
    // A page turned right before settings opens is saved once, then nothing more.
    put.mockClear();
    press({ key: "ArrowLeft" });
    await until(() => expect(img()).toBe("ページ 9"));
    await settings();
    await wait(400);
    expect(pages()).toEqual([[8, false]]);
    press({ key: "Escape" });
    await until(() => expect(img()).toBe("ページ 9"));
    await wait(400);
    expect(pages()).toEqual([[8, false]]);
    // A save the server did not take is sent again once there is a connection, even without
    // a new page; once it is accepted it is not sent again.
    put.mockClear();
    put.mockRejectedValueOnce(new Error("offline"));
    press({ key: "ArrowLeft" });
    await until(() => expect(img()).toBe("ページ 10"));
    await wait(400);
    expect(pages()).toEqual([[9, false]]);
    await settings();
    expect(pages()).toEqual([[9, false]]);
    dispatchEvent(new Event("online"));
    await until(() =>
      expect(pages()).toEqual([
        [9, false],
        [9, false],
      ]),
    );
    dispatchEvent(new Event("pagehide"));
    press({ key: "Escape" });
    await until(() => expect(img()).toBe("ページ 10"));
    await wait(400);
    expect(pages()).toEqual([
      [9, false],
      [9, false],
    ]);
    // Hidden under settings the reader is inert: leaving the page (pagehide) sends
    // nothing, so a position another tab saved meanwhile is not overwritten.
    await settings();
    get.mockClear();
    put.mockClear();
    dispatchEvent(new Event("pagehide"));
    await wait(400);
    expect(put).not.toHaveBeenCalled();
    // Changing endpoints in settings drops the hidden reader without fetching or saving
    // anything, and Esc goes home instead of to the old book on the new endpoint.
    const protoPut = vi.mocked(
      Object.getPrototypeOf(client).putProgress as ApiClient["putProgress"],
    );
    protoPut.mockClear();
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "/moved" }, other]);
    await wait(400);
    expect(get).not.toHaveBeenCalled();
    expect(protoPut).not.toHaveBeenCalled();
    expect(root.querySelector(".reader")).toBeNull();
    press({ key: "Escape" });
    await until(() => expect(location.hash.startsWith("#/?")).toBe(true));
    expect(get).not.toHaveBeenCalled();
    expect(protoPut).not.toHaveBeenCalled();
    // A list is not kept under settings, so its late answers cannot change the URL.
    location.hash = "#/?page.self=99";
    press({ key: ",", ctrlKey: true });
    await until(() => expect(title()).toBe("設定"));
    await wait(500);
    expect(location.hash).toBe("#/settings");
    // A reader hidden under settings before it was ever shown loads no pages and saves
    // nothing (so an unseen book is not marked as read) until it is shown.
    const slow = new MockClient();
    get.mockImplementation(async (id) => {
      await wait(150);
      return slow.getBook(id);
    });
    acquired.mockClear();
    await slow.putProgress("b1", { page: 23, completed: false });
    location.hash = "#/s/self/read/b1";
    await until(() => expect(root.querySelector(".reader")).not.toBeNull());
    put.mockClear();
    press({ key: ",", ctrlKey: true });
    await until(() => expect(title()).toBe("設定"));
    await wait(500);
    expect(get).toHaveBeenCalledWith("b1");
    expect(acquired.mock.calls.filter((c) => c[2] === "b1")).toEqual([]);
    expect(put).not.toHaveBeenCalled();
    press({ key: "Escape" });
    await until(() => expect(img()).toBe("ページ 24"));
    await wait(400);
    expect(pages()).toEqual([[23, false]]);
    // Reopen the same restart link after switching endpoints without changing IDs.
    const a = { ...DEFAULT_SERVER, baseUrl: "/moved" };
    const restart = href({
      name: "reader",
      serverId: a.id,
      bookId: "b2",
      page: 0,
      at: endpointTag(a),
    });
    await slow.putProgress("b2", { page: 3, completed: false });
    location.hash = restart;
    await until(() => expect(img()).toBe("ページ 1"));
    location.hash = "#/settings";
    await until(() => expect(title()).toBe("設定"));
    saveServers([{ ...a, baseUrl: "/second" }, other]);
    await until(() => expect(root.querySelector(".reader")).toBeNull());
    await slow.putProgress("b2", { page: 3, completed: false });
    location.hash = restart;
    await until(() => expect(img()).toBe("ページ 4"));
  } finally {
    render(null, root);
    // Let Preact finish its pending after-paint callback.
    await wait(100);
    vi.useRealTimers();
    root.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    localStorage.clear();
  }
}, 20000);
