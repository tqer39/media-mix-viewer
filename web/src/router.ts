// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useEffect, useState } from "preact/hooks";

export type AdminFocus = "mounts" | "upload";

export type Route =
  /** `params` holds the list state (page, page size, filter) so that going back restores it. */
  | { name: "home"; params?: Record<string, string> }
  /** The manga list without the continue shelf; same list state as home. */
  | { name: "manga"; params?: Record<string, string> }
  | { name: "tags" }
  /** Scan, storage and import, apart from reading. `server` and `focus` pick a section. */
  | { name: "admin"; server?: string; focus?: AdminFocus }
  /** Administration, settings and help on narrow screens. */
  | { name: "more" }
  | { name: "settings" }
  | { name: "series"; serverId: string; seriesId: string }
  | { name: "book"; serverId: string; bookId: string }
  | { name: "spreads"; serverId: string; bookId: string }
  /** `page` (zero-based) opens the reader at that page instead of the saved position. */
  | { name: "reader"; serverId: string; bookId: string; page?: number };

export function parseRoute(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2);
  const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
  const params = Object.fromEntries(new URLSearchParams(query));
  const listed = Object.keys(params).length > 0 ? { params } : {};
  if (parts.length === 0) return { name: "home", ...listed };
  if (parts.length === 1) {
    const name = parts[0];
    if (name === "manga") return { name, ...listed };
    if (name === "admin") {
      const server = params.server;
      const focus = params.focus;
      return {
        name,
        ...(server ? { server } : {}),
        ...(server && (focus === "mounts" || focus === "upload") ? { focus } : {}),
      };
    }
    if (name === "settings" || name === "tags" || name === "more") return { name };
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
    case "manga": {
      const query = new URLSearchParams(route.params).toString();
      const path = route.name === "home" ? "#/" : "#/manga";
      return query ? `${path}?${query}` : path;
    }
    case "admin": {
      const q = new URLSearchParams();
      if (route.server) q.set("server", route.server);
      if (route.server && route.focus) q.set("focus", route.focus);
      const query = q.toString();
      return query ? `#/admin?${query}` : "#/admin";
    }
    case "tags":
    case "more":
    case "settings":
      return `#/${route.name}`;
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

// A screen doing work that leaving would interrupt can veto a route change, from
// any link, the menu or the browser's back and forward buttons alike.
type LeaveGuard = (next: Route) => boolean;
const guards = new Set<LeaveGuard>();
export function guardLeaving(guard: LeaveGuard): () => void {
  guards.add(guard);
  return () => guards.delete(guard);
}
// Each history entry of this app is numbered, so a refused change can step back
// to where it came from instead of rewriting another entry: undo a back with
// forward, and a new entry or a forward with back.
const INDEX = "mmvIndex";
let position = 0;
function indexOf(state: unknown): number | undefined {
  const value =
    state && typeof state === "object" ? (state as Record<string, unknown>)[INDEX] : undefined;
  return typeof value === "number" ? value : undefined;
}
function stamp() {
  const index = indexOf(history.state);
  if (index !== undefined) {
    position = index;
    return;
  }
  position += 1;
  const state = history.state && typeof history.state === "object" ? history.state : {};
  history.replaceState({ ...state, [INDEX]: position }, "");
}
if (typeof history !== "undefined") stamp();

// Every useRoute sees the same hashchange; ask once and remember the answer.
const decisions = new WeakMap<Event, boolean>();
function allowed(event: Event): boolean {
  let ok = decisions.get(event);
  if (ok === undefined) {
    const next = parseRoute(location.hash);
    ok = [...guards].every((guard) => guard(next));
    decisions.set(event, ok);
    if (ok) {
      // Number the entry this change landed on (not a later one, if events lag).
      if (!(event instanceof HashChangeEvent && event.newURL !== location.href)) stamp();
    } else {
      // Stay where we were; the screen below is never left, so nothing is lost.
      const index = indexOf(history.state);
      if (index !== undefined && index < position) history.forward();
      else history.back();
    }
  }
  return ok;
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  useEffect(() => {
    const on = (event: Event) => {
      if (allowed(event)) setRoute(parseRoute(location.hash));
    };
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return route;
}
