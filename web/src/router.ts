// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useEffect, useState } from "preact/hooks";

export type Route =
  | { name: "home" }
  | { name: "settings" }
  | { name: "series"; serverId: string; seriesId: string }
  | { name: "reader"; serverId: string; bookId: string };

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
  if (parts[0] === "settings") return { name: "settings" };
  if (parts[0] === "s" && parts[1] && parts[3]) {
    if (parts[2] === "series") return { name: "series", serverId: parts[1], seriesId: parts[3] };
    if (parts[2] === "read") return { name: "reader", serverId: parts[1], bookId: parts[3] };
  }
  return { name: "home" };
}

export function href(route: Route): string {
  const e = encodeURIComponent;
  switch (route.name) {
    case "home":
      return "#/";
    case "settings":
      return "#/settings";
    case "series":
      return `#/s/${e(route.serverId)}/series/${e(route.seriesId)}`;
    case "reader":
      return `#/s/${e(route.serverId)}/read/${e(route.bookId)}`;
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
