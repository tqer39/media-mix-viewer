import { render } from "preact";
import { expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import type { ApiClient } from "./api/types";
import { href } from "./router";
import {
  clientFor,
  contentKey,
  DEFAULT_SERVER,
  endpointTag,
  endpointTagOf,
  pageTag,
  saveServers,
} from "./servers";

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

it("tags an endpoint by server and API URL, not by token", () => {
  const a = endpointTag(DEFAULT_SERVER);
  expect(endpointTag({ ...DEFAULT_SERVER, baseUrl: "/moved" })).not.toBe(a);
  expect(endpointTag({ ...DEFAULT_SERVER, id: "other" })).not.toBe(a);
  expect(endpointTag(DEFAULT_SERVER)).toBe(a);
  // With the edition of the pages: never the tag without one, and not longer.
  const tags = [undefined, "e1", "e2"].map((edition) => pageTag(DEFAULT_SERVER, edition));
  expect(new Set([a, ...tags]).size).toBe(4);
  expect(pageTag(DEFAULT_SERVER, "")).toBe(tags[0]);
  expect(pageTag({ ...DEFAULT_SERVER, baseUrl: "/moved" })).not.toBe(tags[0]);
  for (const tag of tags) expect(tag.length).toBeLessThanOrEqual(7);
});

it("applies a page from the URL only on the endpoint it was chosen on", async () => {
  const root = document.createElement("div");
  root.id = "app";
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const mock = new MockClient();
  const proto = Object.getPrototypeOf(clientFor(DEFAULT_SERVER));
  for (const name of ["getBook", "putProgress", "listSeries", "listContinue"] as const)
    vi.spyOn(proto, name).mockImplementation((...args: unknown[]) =>
      (mock[name] as (...a: unknown[]) => unknown)(...args),
    );
  const put = vi.mocked(proto.putProgress as ApiClient["putProgress"]);
  const img = () => root.querySelector(".page-img")?.getAttribute("alt");

  // A segment link made on this endpoint.
  const link = href({
    name: "reader",
    serverId: "self",
    bookId: "b1",
    page: 5,
    at: endpointTagOf("self"),
  });
  history.replaceState(null, "", link);
  try {
    await import("./main");
    await vi.waitFor(() => expect(img()).toBe("ページ 6"));
    // The endpoint changes; the old link comes back from the history.
    location.hash = "#/";
    await vi.waitFor(() => expect(root.querySelector("main.list-page")).not.toBeNull());
    const moved = { ...DEFAULT_SERVER, baseUrl: "/moved" };
    saveServers([moved]);
    localStorage.setItem(
      `mmv.progress.v2.${contentKey(moved, "b1")}`,
      JSON.stringify({ page: 1, completed: false, updatedAt: "2999-01-01T00:00:00Z" }),
    );
    // The previous reader can flush page 5 after unmount. Both clients share
    // the prototype spy, so count only calls made on the new endpoint.
    const movedClient = clientFor(moved);
    const savedPages = () =>
      put.mock.calls
        .filter(([id], i) => put.mock.contexts[i] === movedClient && id === "b1")
        .map(([, progress]) => progress.page);
    location.hash = link;
    await vi.waitFor(() => expect(img()).toBe("ページ 2"));
    // The address then names the page on screen, on this endpoint.
    const here = href({
      name: "reader",
      serverId: "self",
      bookId: "b1",
      page: 1,
      at: pageTag(moved),
    });
    await vi.waitFor(() => expect(location.hash).toBe(here), { timeout: 3000 });
    await vi.waitFor(() => expect(savedPages()).toContain(1));
    expect(savedPages()).not.toContain(5);
    // A link made on the new endpoint, or one without a tag (typed by hand), still opens
    // at its page.
    location.hash = href({
      name: "reader",
      serverId: "self",
      bookId: "b1",
      page: 7,
      at: endpointTagOf("self"),
    });
    await vi.waitFor(() => expect(img()).toBe("ページ 8"));
    location.hash = "#/s/self/read/b1?page=9";
    await vi.waitFor(() => expect(img()).toBe("ページ 10"));
    expect(savedPages()).not.toContain(5);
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
