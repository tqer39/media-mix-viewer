// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useEffect, useState } from "preact/hooks";
import { filterQuery, type ListFilter } from "./api/types";

export type Route =
  /** `filter` narrows or sorts the library list; it is shared through the URL. */
  | { name: "home"; filter?: ListFilter }
  | { name: "settings" }
  | { name: "series"; serverId: string; seriesId: string }
  | { name: "book"; serverId: string; bookId: string }
  | { name: "spreads"; serverId: string; bookId: string }
  /** `page` (zero-based) opens the reader at that page instead of the saved position. */
  | { name: "reader"; serverId: string; bookId: string; page?: number };

export function parseRoute(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2);
  const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  if (parts[0] === "settings") return { name: "settings" };
  if (parts.length === 0 && query) {
    const params = new URLSearchParams(query);
    const filter: ListFilter = {};
    for (const key of ["q", "author", "circle"] as const) {
      const v = params.get(key);
      if (v) filter[key] = v;
    }
    const sort = params.get("sort");
    if (sort === "title" || sort === "author" || sort === "circle" || sort === "path")
      filter.sort = sort;
    if (params.get("order") === "desc") filter.order = "desc";
    const target = params.get("target");
    if (target && target !== "all" && /^[a-z]{1,32}$/.test(target)) filter.target = target;
    const tag = params.get("tag");
    if (tag) filter.tag = tag;
    return Object.keys(filter).length ? { name: "home", filter } : { name: "home" };
  }
  if (parts[0] === "s" && parts[1] && parts[3]) {
    if (parts[2] === "series") return { name: "series", serverId: parts[1], seriesId: parts[3] };
    if (parts[2] === "book") return { name: "book", serverId: parts[1], bookId: parts[3] };
    if (parts[2] === "spreads") return { name: "spreads", serverId: parts[1], bookId: parts[3] };
    if (parts[2] === "read") {
      const page = Number(new URLSearchParams(query).get("page"));
      const route: Route = { name: "reader", serverId: parts[1], bookId: parts[3] };
      return Number.isInteger(page) && page >= 0 && query.includes("page=")
        ? { ...route, page }
        : route;
    }
  }
  return { name: "home" };
}

export function href(route: Route): string {
  const e = encodeURIComponent;
  switch (route.name) {
    case "home":
      return `#/${filterQuery(route.filter)}`;
    case "settings":
      return "#/settings";
    case "series":
      return `#/s/${e(route.serverId)}/series/${e(route.seriesId)}`;
    case "book":
      return `#/s/${e(route.serverId)}/book/${e(route.bookId)}`;
    case "spreads":
      return `#/s/${e(route.serverId)}/spreads/${e(route.bookId)}`;
    case "reader":
      return `#/s/${e(route.serverId)}/read/${e(route.bookId)}${
        route.page === undefined ? "" : `?page=${route.page}`
      }`;
  }
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  useEffect(() => {
    const on = () => setRoute(parseRoute(location.hash));
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return route;
}
