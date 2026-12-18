import { describe, expect, it } from "vitest";
import { href, parseRoute, type Route } from "./router";

describe("routes", () => {
  const routes: Route[] = [
    { name: "home" },
    { name: "settings" },
    { name: "series", serverId: "srv-1", seriesId: "abc" },
    { name: "reader", serverId: "self", bookId: "a/b c" },
  ];
  it("round-trips", () => {
    for (const r of routes) expect(parseRoute(href(r))).toEqual(r);
  });
  it("falls back to home", () => {
    expect(parseRoute("#/nope")).toEqual({ name: "home" });
    expect(parseRoute("")).toEqual({ name: "home" });
  });
});
