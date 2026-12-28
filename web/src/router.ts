// Hash-based routes. They work from any static host, inside a desktop wrapper and
// without server-side rewrites.
import { useEffect, useState } from "preact/hooks";

export type AdminFocus = "mounts" | "upload" | "scan" | "hidden" | "trash" | "video-info";
/** The lists of the information next to the videos; the first is the usual one. */
export const VIDEO_VIEWS = ["same", "check", "different", "none", "accepted"] as const;
export type VideoView = (typeof VIDEO_VIEWS)[number];
/** Parts of the administration that fill the screen with a list of their own. */
export const hasList = (focus: AdminFocus | undefined) =>
  focus === "hidden" || focus === "trash" || focus === "video-info";
export const SETTINGS_SECTIONS = ["phone", "devices", "playback", "servers", "keys"] as const;
export type SettingsSection = (typeof SETTINGS_SECTIONS)[number];

export type Route =
  /** `params` holds the list state (page, page size, filter) so that going back restores it. */
  | { name: "home"; params?: Record<string, string> }
  /** The manga list without the continue shelf; same list state as home. */
  | { name: "manga"; params?: Record<string, string> }
  | { name: "tags"; params?: Record<string, string> }
  /** Scan, storage and import, apart from reading. `server` and `focus` pick a section. */
  | {
      name: "admin";
      server?: string;
      focus?: AdminFocus;
      /** The search in the list of hidden or deleted works and its page, counted from 1; left out on page 1. */
      find?: string;
      page?: number;
      /** Which list of "video-info"; left out for the usual one. */
      view?: VideoView;
    }
  /** Administration, settings and help on narrow screens. */
  | { name: "more" }
  /** `section` brings one part of the page into view; without it, the top. */
  | { name: "settings"; section?: SettingsSection }
  /** Connecting this device with a one-time code; pairing.ts takes the code out of the URL. */
  | { name: "pair" }
  /** An address no screen answers to. It holds nothing of that address (see NotFound). */
  | { name: "unknown" }
  | { name: "series"; serverId: string; seriesId: string }
  /** `atPage` (counted from 1) is where the list of pages stands; left out on page 1. */
  | { name: "book"; editPages?: boolean; serverId: string; bookId: string; atPage?: number }
  /** `page` (zero-based) scrolls to the spread holding that page. */
  | { name: "spreads"; serverId: string; bookId: string; page?: number }
  /**
   * `page` (zero-based here, counted from 1 as `p` in the address) opens the reader at that
   * page instead of the saved position. The reader keeps it at the page on screen.
   * `list` is the ordered collection the reader was opened from; otherwise the series.
   */
  | {
      name: "reader";
      serverId: string;
      bookId: string;
      page?: number;
      list?: string;
      /**
       * endpointTag() of the server the page was chosen on, or pageTag() once the reader
       * wrote it; the page applies only there, and to that edition of the pages.
       */
      at?: string;
    };

/**
 * Lists what the screens answer to. Anything else is "unknown" and may be a damaged
 * link with a pairing code in it, so address.ts drops it as a whole.
 */
export function parseRoute(hash: string): Route {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?", 2);
  let parts = path.split("/").filter(Boolean);
  // Before decoding: what follows is a code, and a broken one must not matter.
  if (parts[0] === "pair") return { name: "pair" };
  try {
    parts = parts.map(decodeURIComponent);
  } catch {
    return { name: "unknown" }; // a broken % sequence
  }
  const params = Object.fromEntries(new URLSearchParams(query));
  // These belong to no screen (media.ts).
  for (const key of Object.keys(params))
    if (key === "media" || key.startsWith("media-")) delete params[key];
  const listed = Object.keys(params).length > 0 ? { params } : {};
  if (parts.length === 0) return { name: "home", ...listed };
  if (parts.length === 1) {
    const name = parts[0];
    if (name === "manga" || name === "tags") return { name, ...listed };
    if (name === "admin") {
      const server = params.server;
      const focus = params.focus;
      const page = /^\d+$/.test(params.page ?? "") ? Number(params.page) : 1;
      const paged = page > 1 && page <= 1_000_000 ? { page } : {};
      if (server && focus === "video-info") {
        const view = VIDEO_VIEWS.find((v) => v === params.view);
        return { name, server, focus, ...(view && view !== "same" ? { view } : {}), ...paged };
      }
      if (server && (focus === "hidden" || focus === "trash")) {
        return {
          name,
          server,
          focus,
          ...(params.find ? { find: params.find } : {}),
          ...paged,
        };
      }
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
  if (parts.length === 2 && parts[0] === "settings") {
    const section = SETTINGS_SECTIONS.find((s) => s === parts[1]);
    if (section) return { name: "settings", section };
  }
  if (parts.length === 4 && parts[0] === "s" && parts[1] && parts[3]) {
    if (parts[2] === "series") return { name: "series", serverId: parts[1], seriesId: parts[3] };
    if (parts[2] === "book") {
      const atPage = /^\d+$/.test(params["at-page"] ?? "") ? Number(params["at-page"]) : 1;
      return {
        name: "book",
        serverId: parts[1],
        bookId: parts[3],
        ...(params.edit === "pages" ? { editPages: true } : {}),
        ...(Number.isSafeInteger(atPage) && atPage > 1 ? { atPage } : {}),
      };
    }
    const page = /^\d+$/.test(params.page ?? "") ? { page: Number(params.page) } : {};
    if (parts[2] === "spreads")
      return { name: "spreads", serverId: parts[1], bookId: parts[3], ...page };
    if (parts[2] === "read") {
      const params = new URLSearchParams(query);
      const count = (key: string, from: number) => {
        const n = /^\d+$/.test(params.get(key) ?? "") ? Number(params.get(key)) : -1;
        return Number.isSafeInteger(n) && n >= from ? { page: n - from } : undefined;
      };
      const list = params.get("in");
      const at = params.get("at");
      return {
        name: "reader",
        serverId: parts[1],
        bookId: parts[3],
        // Older addresses have `page`, counted from 0.
        ...(count("p", 1) ?? count("page", 0)),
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
      if (route.server && hasList(route.focus)) {
        if (route.focus === "video-info") {
          if (route.view && route.view !== "same") q.set("view", route.view);
        } else if (route.find) q.set("find", route.find);
        if (route.page !== undefined && route.page > 1) q.set("page", String(route.page));
      }
      const query = q.toString();
      return query ? `#/admin?${query}` : "#/admin";
    }
    case "more":
    case "pair":
    case "unknown":
      return `#/${route.name}`;
    case "settings":
      return route.section ? `#/settings/${route.section}` : "#/settings";
    case "series":
      return `#/s/${e(route.serverId)}/series/${e(route.seriesId)}`;
    case "book": {
      const query = new URLSearchParams();
      if (route.editPages) query.set("edit", "pages");
      if (route.atPage !== undefined && route.atPage > 1)
        query.set("at-page", String(route.atPage));
      const q = query.toString();
      return `#/s/${e(route.serverId)}/book/${e(route.bookId)}${q ? `?${q}` : ""}`;
    }
    case "spreads":
      return `#/s/${e(route.serverId)}/spreads/${e(route.bookId)}${
        route.page === undefined ? "" : `?page=${route.page}`
      }`;
    case "reader": {
      const query = new URLSearchParams();
      if (route.page !== undefined) query.set("p", String(route.page + 1));
      if (route.list) query.set("in", route.list);
      if (route.at) query.set("at", route.at);
      const q = query.toString();
      return `#/s/${e(route.serverId)}/read/${e(route.bookId)}${q ? `?${q}` : ""}`;
    }
  }
}

/** What a screen is about: the same while the reader only moves to another page. */
export function screenOf(route: Route): string {
  if (route.name !== "reader") return href(route);
  const { page: _page, at: _at, ...rest } = route;
  return href(rest);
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
  useEffect(() => {
    const on = () => setRoute(parseRoute(location.hash));
    addEventListener("hashchange", on);
    // A move between the first drawing and now went unheard.
    if (href(parseRoute(location.hash)) !== href(route)) on();
    return () => removeEventListener("hashchange", on);
  }, []);
  return route;
}
