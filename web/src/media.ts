// The list of audio and video lies over any screen, so its state is the `media` key of
// every address and not a part of Route: screens neither see it nor are rebuilt for it.
import { useEffect, useState } from "preact/hooks";
import { href, parseRoute, type Route } from "./router";

/**
 * The list (of the connection the screen is about, or of the chosen one), or one work of
 * it. Naming a work only shows it; nothing plays.
 */
export type Media = "list" | { list: string } | { server: string; work: string };

export function mediaOf(hash: string): Media | undefined {
  // These two keep nothing of an address: it may hold a pairing code.
  const { name } = parseRoute(hash);
  if (name === "pair" || name === "unknown") return undefined;
  const query = new URLSearchParams(hash.split("?", 2)[1] ?? "");
  const value = query.get("media") ?? "";
  if (value === "list") {
    const list = query.get("media-server");
    return list ? { list } : value;
  }
  const [, server, work] = /^(.+)~([^~]+)$/s.exec(value) ?? [];
  return server && work ? { server, work } : undefined;
}

/** `to` (an address without `media`) with the list open as given. */
export function withMedia(to: string, media: Media | undefined): string {
  if (!media) return to;
  const value =
    media === "list"
      ? media
      : "list" in media
        ? `list&media-server=${encodeURIComponent(media.list)}`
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
  // How many entries settings is away from the screen it was opened over (shortcuts.ts).
  if (state.mmvReturn) state.mmvReturn = Number(state.mmvReturn) + 1;
  location.hash = target;
  history.replaceState({ ...state, ...extra }, "");
}

/**
 * Corrects the address of the screen in place, keeping history.state and the list.
 * False when the browser refuses (Safari limits how often an address may change).
 */
export function replaceHere(to: Route, extra: State = {}): boolean {
  return replace(withMedia(href(to), mediaOf(location.hash)), extra);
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
  // replaceState tells nobody.
  dispatchEvent(new HashChangeEvent("hashchange"));
  return true;
}

const mediaChanged = "mmv:media-changed";
// The list on a screen whose address takes nothing. It lasts until the next move.
let unaddressed: Media | undefined;
// The address history.go is leaving, so that a second Esc does not go back twice.
let closing: string | undefined;
addEventListener("hashchange", () => {
  unaddressed = undefined;
  // Late news of the move that opened what is being closed.
  if (closing === undefined || closing === location.hash) return;
  closing = undefined;
  // The list was open already in the address this began with.
  if (mediaOf(location.hash)) replace(screenHash(location.hash));
});
export const currentMedia = () => mediaOf(location.hash) ?? unaddressed;

export function openMedia(media: Media) {
  const to = withMedia(screenHash(location.hash), media);
  if (mediaOf(to)) pushHere(to, { mmvMedia: (Number(currentState().mmvMedia) || 0) + 1 });
  else unaddressed = media;
  dispatchEvent(new Event(mediaChanged));
}

/** Goes back over the entries the open list added; without any, corrects the address. */
export function closeMedia() {
  if (unaddressed) {
    unaddressed = undefined;
    dispatchEvent(new Event(mediaChanged));
    return;
  }
  if (closing === location.hash || !mediaOf(location.hash)) return;
  const added = Number(currentState().mmvMedia) || 0;
  if (added > 0) {
    closing = location.hash;
    history.go(-added);
  } else replace(screenHash(location.hash));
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
