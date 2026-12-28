import { describe, expect, it } from "vitest";
import { href, parseRoute, type Route, screenOf } from "./router";

const home = (params: Record<string, string>): Route => ({ name: "home", params });

describe("routes", () => {
  const routes: Route[] = [
    { name: "home" },
    { name: "home", params: { size: "96", "page.self": "3", "group.srv-1": "a b" } },
    { name: "settings" },
    { name: "settings", section: "phone" },
    { name: "settings", section: "keys" },
    { name: "manga" },
    { name: "manga", params: { size: "24", "page.self": "2" } },
    { name: "tags" },
    { name: "tags", params: { server: "a/b", group: "g", kind: "collection", page: "2" } },
    { name: "admin", server: "a/b", focus: "scan" },
    { name: "admin" },
    { name: "admin", server: "a/b", focus: "upload" },
    { name: "admin", server: "self" },
    { name: "admin", server: "self", focus: "hidden" },
    { name: "admin", server: "a/b", focus: "hidden", find: "a&b c", page: 3 },
    { name: "admin", server: "self", focus: "trash" },
    { name: "admin", server: "self", focus: "video-info" },
    { name: "admin", server: "a/b", focus: "video-info", view: "accepted", page: 3 },
    { name: "admin", server: "a/b", focus: "trash", find: "a&b c", page: 3 },
    { name: "more" },
    { name: "unknown" },
    { name: "series", serverId: "srv-1", seriesId: "abc" },
    { name: "book", serverId: "self", bookId: "b1" },
    { name: "book", serverId: "self", bookId: "b1", atPage: 25 },
    { name: "book", serverId: "self", bookId: "b1", editPages: true, atPage: 2 },
    { name: "spreads", serverId: "self", bookId: "b1" },
    { name: "spreads", serverId: "self", bookId: "b1", page: 6 },
    { name: "reader", serverId: "self", bookId: "a/b c" },
    { name: "reader", serverId: "self", bookId: "b1", page: 23 },
    { name: "reader", serverId: "self", bookId: "b1", list: "c/1 2" },
    { name: "reader", serverId: "self", bookId: "b1", page: 0, list: "c1" },
    { name: "reader", serverId: "self", bookId: "b1", page: 4, at: "x1y2" },
  ];
  it("round-trips", () => {
    for (const r of routes) expect(parseRoute(href(r))).toEqual(r);
  });
  it("counts the page in the reader's address from 1", () => {
    expect(href({ name: "reader", serverId: "self", bookId: "b1", page: 0 })).toBe(
      "#/s/self/read/b1?p=1",
    );
  });
  it("takes two pages of the same book for the same screen", () => {
    const screen = (hash: string) => screenOf(parseRoute(hash));
    expect(screen("#/s/self/read/b1?p=4&in=c&at=x")).toBe(screen("#/s/self/read/b1?in=c"));
    expect(screen("#/s/self/read/b1?p=4")).not.toBe(screen("#/s/self/read/b2?p=4"));
    expect(screen("#/s/self/book/b1?at-page=2")).not.toBe(screen("#/s/self/book/b1"));
  });
  it("keeps the search and page of the hidden works only where they mean something", () => {
    const videos = { name: "admin", server: "self", focus: "video-info" };
    for (const rest of ["", "&view=same", "&view=x&page=0", "&view=&find=a", "&page=1&id=5"])
      expect(parseRoute(`#/admin?server=self&focus=video-info${rest}`)).toEqual(videos);
    expect(parseRoute("#/admin?focus=video-info&view=none")).toEqual({ name: "admin" });
    const hidden = { name: "admin", server: "self", focus: "hidden" };
    for (const page of ["0", "1", "-1", "x", "1.5"])
      expect(parseRoute(`#/admin?server=self&focus=hidden&find=&page=${page}`)).toEqual(hidden);
    expect(parseRoute("#/admin?server=self&focus=scan&find=a&page=2")).toEqual({
      name: "admin",
      server: "self",
      focus: "scan",
    });
    expect(parseRoute("#/admin?focus=hidden&find=a&page=2")).toEqual({ name: "admin" });
  });
  it("ignores a bad page parameter", () => {
    expect(parseRoute("#/s/self/read/b1?page=x")).toEqual({
      name: "reader",
      serverId: "self",
      bookId: "b1",
    });
  });
  it.each(["", "#", "#/", "#/?q=100%"])("opens home for %j", (hash) => {
    expect(parseRoute(hash).name).toBe("home");
  });
  // Addresses from bookmarks and history. Changing a form adds the old one here.
  it.each<[string, Route]>([
    ["#/?size=48&q=%E3%82%B4&page.self=2", home({ size: "48", q: "ゴ", "page.self": "2" })],
    ["#/manga?group.srv-1=a+b", { name: "manga", params: { "group.srv-1": "a b" } }],
    ["#/s/self/read/b1?page=10", { name: "reader", serverId: "self", bookId: "b1", page: 10 }],
    [
      "#/s/self/read/b1?page=10&in=c1&at=x1",
      { name: "reader", serverId: "self", bookId: "b1", page: 10, list: "c1", at: "x1" },
    ],
    ["#/s/self/read/b1?p=11", { name: "reader", serverId: "self", bookId: "b1", page: 10 }],
    ["#/settings", { name: "settings" }],
    [
      "#/tags?server=self&kind=tag&group=g&page=2",
      {
        name: "tags",
        params: { server: "self", kind: "tag", group: "g", page: "2" },
      },
    ],
    ["#/s/self/book/b1", { name: "book", serverId: "self", bookId: "b1" }],
    ["#/s/self/spreads/b1?page=6", { name: "spreads", serverId: "self", bookId: "b1", page: 6 }],
    [
      "#/s/self/book/b1?edit=pages",
      { name: "book", serverId: "self", bookId: "b1", editPages: true },
    ],
  ])("keeps reading %s", (hash, route) => {
    expect(parseRoute(hash)).toEqual(route);
  });
  it.each([
    "#/nope",
    "#/manga/extra",
    "#/%",
    "#/%E3%81",
    "#/s/%zz/book/b1",
    "#/s/self/book/b%",
    "#/s/self/read/b1%E0%A4?page=3",
    "#/settings/nope",
    "#/settings/keys/more",
    "#/s/self",
    "#/s/self/book",
    "#/s/self/nope/b1",
    "#/s/self/book/b1/extra",
    "#/pairing",
    "#/Pair/X",
    "#/pair%2FX",
    "##/pair/X",
    "#/unknown",
  ])("knows no screen for %s and keeps nothing of it", (hash) => {
    expect(parseRoute(hash)).toEqual({ name: "unknown" });
  });
  it.each(["#/pair", "#/pair/X", "#/pair/%zz", "#/pair/X/Y?z=1", "#pair/X", "#//pair/X"])(
    "keeps %s for connecting, without what follows",
    (hash) => {
      expect(parseRoute(hash)).toEqual({ name: "pair" });
      expect(href(parseRoute(hash))).toBe("#/pair");
    },
  );
});
