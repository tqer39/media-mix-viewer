import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ListFilter, Shelf } from "../api/types";
import { useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { sameFilter, shelfAt, toShelfFilter } from "../shelves";
import { Home } from "./Home";
import { filterFromParams, homeHref, withFilter } from "./Search";

// All names are invented.
const root = document.createElement("div");
function RoutedHome() {
  const route = useRoute();
  return <Home shelf={false} params={route.name === "manga" ? route.params : undefined} />;
}
let shelves: Shelf[];
let admin: boolean;
let calls: { method: string; url: string; body?: unknown }[];
const reading: Shelf = { id: "r", name: "途中の本", filter: { read: "reading" }, problems: [] };
const tagged: Shelf = {
  id: "t",
  name: "旅の本",
  tagName: "旅",
  filter: { tag: "g", author: ["作者A"] },
  problems: [],
};
beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  shelves = [reading, tagged];
  admin = true;
  calls = [];
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const id = url.split("/api/v1/shelves/")[1];
    if (url.endsWith("/api/v1/shelves") && method === "GET") return Response.json(shelves);
    if (url.endsWith("/api/v1/shelves")) {
      if (shelves.some((s) => s.name === body.name)) return new Response(null, { status: 409 });
      const made = { id: "new", problems: [], ...body };
      shelves = [...shelves, made];
      return Response.json(made);
    }
    if (id && method === "PUT") {
      shelves = shelves.map((s) => (s.id === id ? { ...s, ...body, problems: [] } : s));
      return Response.json(shelves.find((s) => s.id === id));
    }
    if (id && method === "DELETE") {
      shelves = shelves.filter((s) => s.id !== id);
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/shelf-order")) {
      shelves = body.ids.map((x: string) => shelves.find((s) => s.id === x));
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/scan")) return Response.json({ admin });
    if (url.endsWith("/groups")) return Response.json([{ id: "g", kind: "tag", name: "旅" }]);
    if (url.includes("/api/v1/books?"))
      return Response.json([
        { id: "b", title: "Vol 1", seriesId: "s", seriesTitle: "S", pageCount: 9, progress: null },
      ]);
    return Response.json([]);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});
const open = async (hash: string) => {
  location.hash = hash;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelector(".shelf-strip")).toBeTruthy());
};
const named = (label: string) =>
  [...root.querySelectorAll<HTMLElement>("button, a, input, select")].find(
    (e) => e.textContent?.trim() === label || e.getAttribute("aria-label") === label,
  );
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label), label).toBeTruthy());
  named(label)?.click();
};
const searches = () => calls.filter((c) => c.url.includes("/api/v1/books?")).map((c) => c.url);
const last = (method: string) => calls.filter((c) => c.method === method).at(-1);
const listsEverything = () => calls.some((c) => c.url.includes("/api/v1/series?"));

it("opens a shelf by its current conditions, not by ones kept in the URL", async () => {
  await open("#/manga?size=24");
  expect(named("すべて")?.getAttribute("aria-current")).toBe("true");
  calls = [];
  named("途中の本")?.click();
  await vi.waitFor(() => expect(root.querySelector("h2")?.textContent).toBe("棚「途中の本」1 件"));
  expect(location.hash).toBe("#/manga?size=24&shelf.self=r");
  expect(searches()[0]).toBe("/api/v1/books?read=reading&offset=0&limit=24");
  expect(listsEverything()).toBe(false);
  expect(root.querySelector(".chips")?.textContent).toContain("読みかけ ×");
  render(null, root);
  // Changed on another device: the same URL follows.
  shelves = [{ ...reading, filter: { read: "finished" } }];
  calls = [];
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(searches()[0]).toContain("read=finished");
});

it("saves the conditions on screen under a name and opens the shelf", async () => {
  await open("#/manga?size=24&read=unread&missing=author&sort=author");
  await click("棚に保存");
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚の名前")));
  expect(root.textContent).toContain("条件: 未読、作者なし、並び順 作者 ↑");
  const name = named("棚の名前") as HTMLInputElement;
  expect(name.value).toBe("未読・作者なし");
  name.value = "途中の本";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(root.querySelector(".error")?.textContent).toContain("同じ名前"));
  name.value = "調べる本";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=new"));
  expect(last("POST")?.body).toEqual({
    name: "調べる本",
    filter: { read: "unread", missing: ["author"], sort: "author" },
  });
  await vi.waitFor(() => expect(named("調べる本")?.getAttribute("aria-current")).toBe("true"));
  expect(root.querySelector(".shelf-panel")).toBeNull();
});

it("changes the conditions of an open shelf only when told to", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(named("棚の条件を更新")).toBeUndefined();
  const missing = named("足りない作品情報") as HTMLSelectElement;
  missing.value = "genre";
  missing.dispatchEvent(new Event("change"));
  await click("棚の条件を更新");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=r"));
  expect(last("PUT")).toMatchObject({
    url: "/api/v1/shelves/r",
    body: { filter: { read: "reading", missing: ["genre"] } },
  });
  await vi.waitFor(() => expect(searches().at(-1)).toContain("missing=genre"));

  // Dropping every condition offers the way back, never an empty shelf.
  await click("読みかけ の条件を外す");
  await vi.waitFor(() => expect(named("読みかけ の条件を外す")).toBeUndefined());
  await click("ジャンルなし の条件を外す");
  await vi.waitFor(() => expect(named("ジャンルなし の条件を外す")).toBeUndefined());
  expect(named("棚の条件を更新")).toBeUndefined();
  await click("棚の条件に戻す");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=r"));
});

it("explains unusable conditions and never lists without them", async () => {
  shelves = [{ ...tagged, problems: [{ field: "tag", value: "旅", reason: "deleted" }] }];
  await open("#/manga?size=24&shelf.self=t");
  await vi.waitFor(() =>
    expect(root.querySelector(".notice")?.textContent).toContain("「旅」は削除されました"),
  );
  expect(searches()).toEqual([]);
  expect(listsEverything()).toBe(false);
  expect(root.querySelector(".shelf-strip [aria-label=使えない条件あり]")).toBeTruthy();
  await click("タグ・コレクション 旅 の条件を外す");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(searches()[0]).not.toContain("tag=");
  expect(searches()[0]).toContain("author=");
  expect(root.querySelector(".notice")).toBeNull();
  await click("棚の条件を更新");
  await vi.waitFor(() =>
    expect(last("PUT")?.body).toEqual({
      filter: { author: ["作者A"] },
    }),
  );
});

it("lets viewers open shelves but not change them", async () => {
  admin = false;
  shelves = [
    reading,
    { id: "x", name: "見られない棚", problems: [{ field: "tag", reason: "unavailable" }] },
  ];
  await open("#/manga?size=24&shelf.self=x");
  await vi.waitFor(() => expect(root.querySelector(".notice")).toBeTruthy());
  expect(root.querySelector(".notice")?.textContent).toContain("管理者が直せます");
  expect(searches()).toEqual([]);
  expect(listsEverything()).toBe(false);
  for (const label of ["棚を編集", "棚に保存", "棚の条件を更新"])
    expect(named(label)).toBeUndefined();
  await click("途中の本");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
});

it("says so when the shelf is gone", async () => {
  await open("#/manga?size=24&shelf.self=old");
  await vi.waitFor(() =>
    expect(root.querySelector(".notice")?.textContent).toContain("見つかりません"),
  );
  expect(listsEverything()).toBe(false);
});

it("renames, reorders and deletes shelves without losing the keyboard position", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await click("棚を編集");
  await click("棚「途中の本」を後ろへ");
  await vi.waitFor(() => expect(shelves.map((s) => s.id)).toEqual(["t", "r"]));
  // The button is disabled at the end, so the focus moves to its counterpart.
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚「途中の本」を前へ")));
  const name = named("棚「旅の本」の名前") as HTMLInputElement;
  name.value = "旅行";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(named("旅行")).toBeTruthy());
  expect(last("PUT")?.body).toEqual({ name: "旅行" });

  await click("棚「途中の本」を削除");
  await vi.waitFor(() =>
    expect(root.textContent).toContain("作品、読書記録、タグ、コレクションはそのまま"),
  );
  expect(document.activeElement).toBe(named("キャンセル"));
  expect(calls.some((c) => c.method === "DELETE")).toBe(false);
  await click("棚だけを削除");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24"));
  expect(shelves.map((s) => s.id)).toEqual(["t"]);
});

it("shows nothing extra without shelves or on servers from before them", async () => {
  shelves = [];
  location.hash = "#/manga?size=24";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(listsEverything()).toBe(true));
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/shelves"))).toBe(true));
  expect(root.querySelector(".shelf-strip")).toBeNull();
  expect(named("棚に保存")).toBeUndefined();
});

it("keeps the shelf while its conditions change and leaves it for other searches", () => {
  location.hash = "#/manga?size=24&page.self=3&shelf.self=r";
  expect(homeHref({ read: "unread" }, true)).toBe(
    "#/manga?size=24&shelf.self=r&read=unread&draft=1",
  );
  expect(homeHref({ author: "作者A" })).toBe(
    `#/manga?size=24&author=${encodeURIComponent("作者A")}`,
  );
  expect(shelfAt({ "shelf.srv-1": "a", draft: "1" })).toEqual({
    serverId: "srv-1",
    id: "a",
    draft: true,
  });
});

it("compares and stores conditions by meaning", () => {
  const filter: ListFilter = { read: "reading", missing: ["author", "genre"], tag: "g", q: "a" };
  expect(filterFromParams(withFilter({}, filter))).toEqual(filter);
  expect(filterFromParams({ read: "constructor" })).toEqual({});
  expect(toShelfFilter({ target: "author", sort: "title", order: "asc", genre: "A" })).toEqual({
    genre: ["A"],
  });
  expect(sameFilter({ genre: ["A", "B"] }, { genre: ["B", "A"], order: "asc" })).toBe(true);
  expect(sameFilter({ genre: "A" }, { genre: "A", order: "desc" })).toBe(false);
});
