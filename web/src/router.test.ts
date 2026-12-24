import { describe, expect, it } from "vitest";
import { href, parseRoute, type Route } from "./router";

describe("routes", () => {
  const routes: Route[] = [
    { name: "home" },
    { name: "home", params: { size: "96", "page.self": "3", "group.srv-1": "a b" } },
    { name: "settings" },
    { name: "manga" },
    { name: "manga", params: { size: "24", "page.self": "2" } },
    { name: "tags" },
    { name: "tags", params: { server: "a/b", group: "g", kind: "collection", page: "2" } },
    { name: "admin", server: "a/b", focus: "scan" },
    { name: "admin" },
    { name: "admin", server: "a/b", focus: "upload" },
    { name: "admin", server: "self" },
    { name: "more" },
    { name: "series", serverId: "srv-1", seriesId: "abc" },
    { name: "book", serverId: "self", bookId: "b1" },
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
  it("ignores a bad page parameter", () => {
    expect(parseRoute("#/s/self/read/b1?page=x")).toEqual({
      name: "reader",
      serverId: "self",
      bookId: "b1",
    });
  });
  it("falls back to home", () => {
    expect(parseRoute("#/nope")).toEqual({ name: "home" });
    expect(parseRoute("")).toEqual({ name: "home" });
    expect(parseRoute("#/manga/extra")).toEqual({ name: "home" });
  });
});
