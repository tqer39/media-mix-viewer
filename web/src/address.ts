// Puts the address into the form the screens write themselves: values no screen
// knows are dropped, so a bookmark or a reload shows what is on screen. See
// docs/url-state.md for the rules.
import { withKnownParams } from "./listing";
import { capturePairing, dropPairing } from "./pairing";
import { href, parseRoute, type Route } from "./router";
import { knownListParams } from "./views/Search";

const TAGS = ["server", "kind", "group", "page"];

function known(route: Route): Route {
  if (route.name === "tags") {
    const params = Object.entries(route.params ?? {}).filter(([key]) => TAGS.includes(key));
    return { name: "tags", ...(params.length > 0 ? { params: Object.fromEntries(params) } : {}) };
  }
  if (route.name !== "home" && route.name !== "manga") return route;
  const given = route.params ?? {};
  const params = withKnownParams(given, knownListParams(given));
  return Object.keys(params).length > 0 ? { name: route.name, params } : { name: route.name };
}

/**
 * The address to show for `hash`: only what a screen answers to is kept. Everything
 * else becomes #/unknown, because a pairing link can be damaged in more ways than
 * could be listed, and its code must not stay in the address or the history.
 */
export function settled(hash: string): string {
  return hash === "" ? hash : href(known(parseRoute(hash)));
}

/**
 * Corrects the address in place. A pairing code is always taken out first, so
 * nothing here (or after it) ever sees one.
 */
export function settleAddress() {
  capturePairing();
  const to = settled(location.hash);
  if (to === location.hash) return;
  history.replaceState(history.state, "", `${location.pathname}${location.search}${to}`);
  // A damaged link opened after a good one: do not go on offering the earlier code.
  if (to === href({ name: "pair" }) || to === href({ name: "unknown" })) dropPairing();
}
settleAddress();
// Registered when the module loads, like pairing.ts and before any screen listens.
addEventListener("hashchange", settleAddress);
