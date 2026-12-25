// Puts the address into the form the screens write themselves: values no screen
// knows are dropped, so a bookmark or a reload shows what is on screen. See
// docs/url-state.md for the rules.
import { withKnownParams } from "./listing";
import { capturePairing } from "./pairing";
import { href, parseRoute, type Route } from "./router";
import { knownListParams } from "./views/Search";

function known(route: Route): Route {
  if (route.name !== "home" && route.name !== "manga") return route;
  const given = route.params ?? {};
  const params = withKnownParams(given, knownListParams(given));
  return Object.keys(params).length > 0 ? { name: route.name, params } : { name: route.name };
}

/**
 * The address to show for `hash`. An address no screen answers to stays as it is:
 * there is no right form for it, and the notice (NotFound) never repeats it.
 */
export function settled(hash: string): string {
  const route = parseRoute(hash);
  return hash === "" || route.name === "unknown" ? hash : href(known(route));
}

/**
 * Corrects the address in place. A pairing code is always taken out first, so
 * nothing here (or after it) ever sees one.
 */
export function settleAddress() {
  capturePairing();
  const to = settled(location.hash);
  if (to !== location.hash)
    history.replaceState(history.state, "", `${location.pathname}${location.search}${to}`);
}
settleAddress();
// Registered when the module loads, like pairing.ts and before any screen listens.
addEventListener("hashchange", settleAddress);
