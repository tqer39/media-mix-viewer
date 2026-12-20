// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useEffect, useState } from "preact/hooks";

export type Route =
  /** `params` holds the list state (page, page size, filter) so that going back restores it. */
  | { name: "home"; params?: Record<string, string> }
  | { name: "settings" }
  | { name: "series"; serverId: string; seriesId: string }
  | { name: "book"; serverId: string; bookId: string }
  | { name: "spreads"; serverId: string; bookId: string }
  /**
   * `page` (zero-based) opens the reader at that page instead of the saved position.
   * `list` is the ordered collection the reader was opened from; otherwise the series.
   */
  | {
      name: "reader";
      serverId: string;
      bookId: string;
      page?: number;
      list?: string;
      /** endpointTag() of the server the page was chosen on; the page applies only there. */
      at?: string;
    };

export function parseRoute(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2);
  const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  if (parts[0] === "settings") return { name: "settings" };
  if (parts.length === 0 && query) {
    const params = Object.fromEntries(new URLSearchParams(query));
    if (Object.keys(params).length > 0) return { name: "home", params };
  }
  if (parts[0] === "s" && parts[1] && parts[3]) {
    if (parts[2] === "series") return { name: "series", serverId: parts[1], seriesId: parts[3] };
    if (parts[2] === "book") return { name: "book", serverId: parts[1], bookId: parts[3] };
    if (parts[2] === "spreads") return { name: "spreads", serverId: parts[1], bookId: parts[3] };
    if (parts[2] === "read") {
      const params = new URLSearchParams(query);
      const page = Number(params.get("page"));
      const list = params.get("in");
      const at = params.get("at");
      return {
        name: "reader",
        serverId: parts[1],
        bookId: parts[3],
        ...(Number.isInteger(page) && page >= 0 && params.has("page") ? { page } : {}),
        ...(list ? { list } : {}),
        ...(at ? { at } : {}),
      };
    }
  }
  return { name: "home" };
}

export function href(route: Route): string {
  const e = encodeURIComponent;
  switch (route.name) {
    case "home": {
      const query = new URLSearchParams(route.params).toString();
      return query ? `#/?${query}` : "#/";
    }
    case "settings":
      return "#/settings";
    case "series":
      return `#/s/${e(route.serverId)}/series/${e(route.seriesId)}`;
    case "book":
      return `#/s/${e(route.serverId)}/book/${e(route.bookId)}`;
    case "spreads":
      return `#/s/${e(route.serverId)}/spreads/${e(route.bookId)}`;
    case "reader": {
      const query = new URLSearchParams();
      if (route.page !== undefined) query.set("page", String(route.page));
      if (route.list) query.set("in", route.list);
      if (route.at) query.set("at", route.at);
      const q = query.toString();
      return `#/s/${e(route.serverId)}/read/${e(route.bookId)}${q ? `?${q}` : ""}`;
    }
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
