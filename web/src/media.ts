// The list of audio and video lies over any screen, so its state is the `media` key of
// every address and not a part of Route: screens neither see it nor are rebuilt for it.
import { useEffect, useState } from "preact/hooks";
import { href, parseRoute, type Route } from "./router";

/**
 * The list (of the named connection, or else of the one the screen is about or the first),
 * or one work of it. Naming a work only shows it; nothing plays.
 */
export type Media = "list" | MediaList | { server: string; work: string };

/** How the list is looked at. Anything left out is as usual. */
export type ListView = {
  /** What is typed in its search, as typed. */
  q?: string;
  /** Without it, by product number. */
  sort?: "title";
  /** The formats no browser opens are shown, too. */
  unplayable?: true;
};
/** `list` is the connection, or "" for the usual one. */
export type MediaList = { list: string } & ListView;

export function mediaOf(hash: string): Media | undefined {
  // These two keep nothing of an address: it may hold a pairing code.
  const { name } = parseRoute(hash);
  if (name === "pair" || name === "unknown") return undefined;
  const query = new URLSearchParams(hash.split("?", 2)[1] ?? "");
  const value = query.get("media") ?? "";
  if (value === "list") {
    const list = query.get("media-server") ?? "";
    const q = query.get("media-q");
    const view: ListView = {
      ...(q ? { q } : {}),
      ...(query.get("media-sort") === "title" ? { sort: "title" } : {}),
      ...(query.get("media-closed") === "0" ? { unplayable: true } : {}),
    };
    return list || Object.keys(view).length > 0 ? { list, ...view } : value;
  }
  const [, server, work] = /^(.+)~([^~]+)$/s.exec(value) ?? [];
  return server && work ? { server, work } : undefined;
}

/** What the open list shows; undefined when it is closed or shows one work. */
export function listOf(media: Media | undefined): MediaList | undefined {
  if (media === "list") return { list: "" };
  return media && "list" in media ? media : undefined;
}

/** `to` (an address without `media`) with the list open as given. */
export function withMedia(to: string, media: Media | undefined): string {
  if (!media) return to;
  const value =
    media === "list"
      ? media
      : "list" in media
        ? [
            "list",
            media.list && `media-server=${encodeURIComponent(media.list)}`,
            media.q && `media-q=${encodeURIComponent(media.q)}`,
            media.sort && `media-sort=${media.sort}`,
            media.unplayable && "media-closed=0",
          ]
            .filter(Boolean)
            .join("&")
        : [media.server, media.work].map(encodeURIComponent).join("~");
  return `${to}${to.includes("?") ? "&" : "?"}media=${value}`;
}

/** The address of the screen alone. */
export const screenHash = (hash: string) => href(parseRoute(hash));

type State = Record<string, unknown>;
const currentState = (): State => {
  const state: unknown = history.state;
  return state && typeof state === "object" ? { ...state } : {};
};

/** The number of entries the open list added up to here; 0 on the entry it was opened from. */
const added = () => Number(currentState().mmvMedia) || 0;

/**
 * Adds a history entry for another state of the same screen. It keeps what
 * history.state says about the way back, which is one entry longer now. Nobody is
 * asked about unsaved work, because the screen stays. The list closes unless `to`
 * has it.
 */
export function pushHere(to: Route | string, extra: State = {}) {
  const target = typeof to === "string" ? to : href(to);
  if (target === location.hash) return;
  const state = currentState();
  delete state.mmvMedia;
  delete state.mmvList;
  // How many entries settings is away from the screen it was opened over (shortcuts.ts).
  if (state.mmvReturn) state.mmvReturn = Number(state.mmvReturn) + 1;
  location.hash = target;
  history.replaceState({ ...state, ...extra }, "");
  note();
}

/**
 * Corrects the address of the screen in place, keeping history.state and the list.
 * False when the browser refuses (Safari limits how often an address may change).
 */
export function replaceHere(to: Route | string, extra: State = {}): boolean {
  const target = typeof to === "string" ? to : href(to);
  return replace(withMedia(target, mediaOf(location.hash)), extra);
}
function replace(to: string, extra: State = {}): boolean {
  try {
    history.replaceState(
      { ...currentState(), ...extra },
      "",
      `${location.pathname}${location.search}${to}`,
    );
  } catch {
    return false;
  }
  note();
  // replaceState tells nobody.
  dispatchEvent(new HashChangeEvent("hashchange"));
  return true;
}

const mediaChanged = "mmv:media-changed";
// The list on a screen whose address takes nothing. It lasts until the next move.
let unaddressed: Media | undefined;

// The entry the list was opened from and those the list added show one screen. They
// share a mark (`mmvList` in history.state), so that what replaceHere changed on one of
// them, such as a search typed next to the open list, is there on the others too.
let shown: { list: unknown; screen: string };
function note() {
  shown = { list: currentState().mmvList, screen: screenHash(location.hash) };
}
note();

// Set while history.go is on its way, so that a second Esc does not go back twice.
let closing: { list: unknown; hash: string; added: number; timer: number } | undefined;
function stopClosing() {
  clearTimeout(closing?.timer);
  closing = undefined;
}

// Not hashchange: going back to an entry with the same address changes no hash.
addEventListener("popstate", () => {
  const { mmvList } = currentState();
  let media = mediaOf(location.hash);
  // A push reports itself too, and that can come late: then this is still the same entry.
  if (closing && (location.hash !== closing.hash || added() !== closing.added)) {
    // The address this began with may have had the list already.
    if (added() === 0 && mmvList === closing.list) media = undefined;
    stopClosing();
  }
  const here = screenHash(location.hash);
  const screen = mmvList && mmvList === shown.list ? shown.screen : here;
  if (screen !== here || withMedia("", media) !== withMedia("", mediaOf(location.hash)))
    replace(withMedia(screen, media));
  note();
});
addEventListener("hashchange", () => {
  unaddressed = undefined;
  note();
});
export const currentMedia = () => mediaOf(location.hash) ?? unaddressed;

export function openMedia(media: Media) {
  const to = withMedia(screenHash(location.hash), media);
  if (!mediaOf(to)) unaddressed = media;
  else if (to !== location.hash) {
    const before = added();
    if (before === 0)
      history.replaceState({ ...currentState(), mmvList: `${Date.now()}-${Math.random()}` }, "");
    const { mmvList } = currentState();
    pushHere(to, { mmvMedia: before + 1, mmvList });
  }
  dispatchEvent(new Event(mediaChanged));
}

/**
 * Changes what the open list shows without a history entry, for typing. False when
 * the browser refuses the address.
 */
export function replaceMedia(media: Media): boolean {
  if (unaddressed) {
    unaddressed = media;
    dispatchEvent(new Event(mediaChanged));
    return true;
  }
  return replace(withMedia(screenHash(location.hash), media));
}

/** Goes back over the entries the open list added; without any, corrects the address. */
export function closeMedia() {
  if (unaddressed) {
    unaddressed = undefined;
    dispatchEvent(new Event(mediaChanged));
    return;
  }
  if (closing || !mediaOf(location.hash)) return;
  const back = added();
  if (back === 0) {
    replace(screenHash(location.hash));
    return;
  }
  const { hash } = location;
  // Should the browser not go anywhere, the list still closes.
  const timer = window.setTimeout(() => {
    stopClosing();
    if (location.hash === hash) replace(screenHash(hash));
  }, 1000);
  closing = { list: currentState().mmvList, hash, added: back, timer };
  history.go(-back);
}

export function useMedia(): Media | undefined {
  const [media, set] = useState(currentMedia);
  useEffect(() => {
    // The same value stays the same object, so that other moves change nothing for effects.
    const on = () =>
      set((old) => {
        const now = currentMedia();
        return withMedia("", old) === withMedia("", now) ? old : now;
      });
    on(); // it may have changed since the first drawing
    addEventListener("hashchange", on);
    addEventListener(mediaChanged, on);
    return () => {
      removeEventListener("hashchange", on);
      removeEventListener(mediaChanged, on);
    };
  }, []);
  return media;
}
