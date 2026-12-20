import { render } from "preact";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Route } from "../router";
import { Nav, reportMediaList } from "./Nav";
import { dockRequests } from "./pairs";

const root = document.createElement("div");
afterEach(() => render(null, root));
const current = () =>
  Array.from(root.querySelectorAll("[aria-current=page]")).map((el) => el.textContent);

describe("Nav", () => {
  it.each<[Route, string[]]>([
    [{ name: "home" }, ["ホーム"]],
    [{ name: "manga" }, ["漫画"]],
    [{ name: "series", serverId: "self", seriesId: "s" }, ["漫画"]],
    [{ name: "book", serverId: "self", bookId: "b" }, ["漫画"]],
    [{ name: "tags" }, ["タグ・コレクションタグ"]],
    [{ name: "admin" }, ["管理", "その他"]],
    [{ name: "settings" }, ["設定", "その他"]],
    [{ name: "more" }, ["その他"]],
  ])("marks where the user is (%o)", (route, expected) => {
    render(<Nav route={route} />, root);
    expect(current()).toEqual(expected);
  });

  it("stays out of the reader", () => {
    render(<Nav route={{ name: "reader", serverId: "self", bookId: "b" }} />, root);
    expect(root.querySelector("nav")).toBeNull();
  });

  it("opens the audio and video list and shows it as the current place", async () => {
    const opened = vi.fn();
    dockRequests.addEventListener("openCatalog", opened);
    render(<Nav route={{ name: "home" }} />, root);
    const media = Array.from(root.querySelectorAll("button")).find(
      (b) => b.textContent === "音声・動画",
    );
    media?.click();
    expect(opened).toHaveBeenCalledOnce();
    reportMediaList(true);
    await vi.waitFor(() => expect(media?.getAttribute("aria-expanded")).toBe("true"));
    expect(current()).toEqual([]);
    reportMediaList(false);
    await vi.waitFor(() => expect(current()).toEqual(["ホーム"]));
    dockRequests.removeEventListener("openCatalog", opened);
    const closed = vi.fn();
    dockRequests.addEventListener("closeCatalog", closed);
    root.querySelector<HTMLAnchorElement>('a[href="#/tags"]')?.click();
    expect(closed).toHaveBeenCalledOnce();
    dockRequests.removeEventListener("closeCatalog", closed);
  });
});

it("points at the list it opens and takes focus back when it closes", async () => {
  document.body.append(root);
  try {
    render(<Nav route={{ name: "home" }} />, root);
    const media = root.querySelector("button") as HTMLButtonElement;
    expect(media.getAttribute("aria-controls")).toBe("media-list");
    expect(media.hasAttribute("aria-haspopup")).toBe(false);
    media.focus();
    media.click();
    reportMediaList(true);
    (document.activeElement as HTMLElement | null)?.blur();
    reportMediaList(false);
    await vi.waitFor(() => expect(document.activeElement).toBe(media));
  } finally {
    root.remove();
  }
});

it("closes the list when pressed again or when a link is followed", () => {
  const closed = vi.fn();
  dockRequests.addEventListener("closeCatalog", closed);
  try {
    render(<Nav route={{ name: "home" }} />, root);
    reportMediaList(true);
    return vi
      .waitFor(() =>
        expect(root.querySelector("button")?.getAttribute("aria-expanded")).toBe("true"),
      )
      .then(() => {
        root.querySelector("button")?.click();
        expect(closed).toHaveBeenCalledTimes(1);
        root.querySelector<HTMLAnchorElement>('a[href="#/manga"]')?.click();
        expect(closed).toHaveBeenCalledTimes(2);
      })
      .finally(() => dockRequests.removeEventListener("closeCatalog", closed));
  } catch (e) {
    dockRequests.removeEventListener("closeCatalog", closed);
    throw e;
  }
});

it("keeps the list page, size and filter when switching between ホーム and 漫画", async () => {
  const { openList } = await import("../listing");
  const params = { size: "24", "page.self": "2", "group.self": "a" };
  const links = () => ({
    home: root.querySelector('.nav-item[href^="#/"]')?.getAttribute("href"),
    manga: root.querySelector('.nav-item[href^="#/manga"]')?.getAttribute("href"),
  });
  render(<Nav route={{ name: "home", params }} />, root);
  expect(links().manga).toBe("#/manga?size=24&page.self=2&group.self=a");
  render(<Nav route={{ name: "manga", params }} />, root);
  expect(links().home).toBe("#/?size=24&page.self=2&group.self=a");
  // Away from the lists, both lead back to the list last seen.
  openList({ name: "manga", params });
  render(<Nav route={{ name: "tags" }} />, root);
  expect(links()).toEqual({
    home: "#/?size=24&page.self=2&group.self=a",
    manga: "#/manga?size=24&page.self=2&group.self=a",
  });
});
