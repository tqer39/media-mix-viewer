// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useLayoutEffect, useState } from "preact/hooks";

export type AdminFocus = "mounts" | "upload" | "scan";

export type Route =
  /** `params` holds the list state (page, page size, filter) so that going back restores it. */
  | { name: "home"; params?: Record<string, string> }
  /** The manga list without the continue shelf; same list state as home. */
  | { name: "manga"; params?: Record<string, string> }
  | { name: "tags"; params?: Record<string, string> }
  /** Scan, storage and import, apart from reading. `server` and `focus` pick a section. */
  | { name: "admin"; server?: string; focus?: AdminFocus }
  /** Administration, settings and help on narrow screens. */
  | { name: "more" }
  | { name: "settings" }
  /** Connecting this device with a one-time code; pairing.ts takes the code out of the URL. */
  | { name: "pair" }
  /** An address no screen answers to. It holds nothing of that address (see NotFound). */
  | { name: "unknown" }
  | { name: "series"; serverId: string; seriesId: string }
  | { name: "book"; editPages?: boolean; serverId: string; bookId: string }
  /** `page` (zero-based) scrolls to the spread holding that page. */
  | { name: "spreads"; serverId: string; bookId: string; page?: number }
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

// Everything under #/pair belongs to connecting a device, also when the link was
// damaged on the way: whatever follows may be a code, so it is never looked at.
const PAIR = /^#?\/*pair(?![\w-])/i;

export function parseRoute(hash: string): Route {
  if (PAIR.test(hash)) return { name: "pair" };
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2);
  let parts: string[];
  try {
    parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  } catch {
    return { name: "unknown" }; // a broken % sequence
  }
  const params = Object.fromEntries(new URLSearchParams(query));
  const listed = Object.keys(params).length > 0 ? { params } : {};
  if (parts.length === 0) return { name: "home", ...listed };
  if (parts.length === 1) {
    const name = parts[0];
    if (name === "manga" || name === "tags") return { name, ...listed };
    if (name === "admin") {
      const server = params.server;
      const focus = params.focus;
      return {
        name,
        ...(server ? { server } : {}),
        ...(server && (focus === "mounts" || focus === "upload" || focus === "scan")
          ? { focus }
          : {}),
      };
    }
    if (name === "settings" || name === "more") return { name };
  }
  if (parts.length === 4 && parts[0] === "s" && parts[1] && parts[3]) {
    if (parts[2] === "series") return { name: "series", serverId: parts[1], seriesId: parts[3] };
    if (parts[2] === "book")
      return {
        name: "book",
        serverId: parts[1],
        bookId: parts[3],
        ...(params.edit === "pages" ? { editPages: true } : {}),
      };
    const page = /^\d+$/.test(params.page ?? "") ? { page: Number(params.page) } : {};
    if (parts[2] === "spreads")
      return { name: "spreads", serverId: parts[1], bookId: parts[3], ...page };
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
  return { name: "unknown" };
}

export function href(route: Route): string {
  const e = encodeURIComponent;
  switch (route.name) {
    case "home":
    case "tags":
    case "manga": {
      const query = new URLSearchParams(route.params).toString();
      const path = route.name === "home" ? "#/" : `#/${route.name}`;
      return query ? `${path}?${query}` : path;
    }
    case "admin": {
      const q = new URLSearchParams();
      if (route.server) q.set("server", route.server);
      if (route.server && route.focus) q.set("focus", route.focus);
      const query = q.toString();
      return query ? `#/admin?${query}` : "#/admin";
    }
    case "more":
    case "pair":
    case "settings":
    case "unknown":
      return `#/${route.name}`;
    case "series":
      return `#/s/${e(route.serverId)}/series/${e(route.seriesId)}`;
    case "book":
      return `#/s/${e(route.serverId)}/book/${e(route.bookId)}${route.editPages ? "?edit=pages" : ""}`;
    case "spreads":
      return `#/s/${e(route.serverId)}/spreads/${e(route.bookId)}${
        route.page === undefined ? "" : `?page=${route.page}`
      }`;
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

// A screen doing work that leaving would interrupt can ask before the app moves
// away. Only moves the app starts itself are checked (link and menu clicks, and
// key commands through navigate); the browser's back and forward are never
// stopped or rewound, and a page close is handled with beforeunload.
type LeaveGuard = (next: Route) => boolean;
const guards = new Set<LeaveGuard>();
export function guardLeaving(guard: LeaveGuard): () => void {
  guards.add(guard);
  return () => guards.delete(guard);
}

/** True when every screen agrees to move to `next` (each may ask the user). */
export function mayLeave(next: Route): boolean {
  return [...guards].every((guard) => guard(next));
}

/** The entry point for moves the app starts without a link, such as key commands. */
export function navigate(to: Route | string): boolean {
  const target = typeof to === "string" ? to : href(to);
  if (!mayLeave(parseRoute(target))) return false;
  location.hash = target;
  return true;
}

/**
 * Asks before following an in-app link while a guard is active. Installed once,
 * in the capture phase, so it runs before any link's own handler.
 */
export function guardLinks(root: Document = document): () => void {
  const click = (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
    const target = link?.getAttribute("href");
    if (!target?.startsWith("#") || link?.getAttribute("target")) return;
    if (!mayLeave(parseRoute(target))) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  };
  root.addEventListener("click", click, true);
  return () => root.removeEventListener("click", click, true);
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  // A layout effect: an address opened right after the first drawing is not missed.
  useLayoutEffect(() => {
    const on = () => setRoute(parseRoute(location.hash));
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return route;
}
