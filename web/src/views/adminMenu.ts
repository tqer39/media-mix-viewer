// Whether the ways to 「管理」 are of any use on this device. The menu, which every screen
// has, asks; the other places only read the answer. This is tidiness, not protection: the
// server checks every request, and the address of the screen keeps working.
import { useLayoutEffect, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ApiClient } from "../api/types";
import type { Route } from "../router";
import { clientFor, findServer, loadServers, serversChanged } from "../servers";

/** By client, so that another token or address is a new question. */
const viewers = new WeakMap<ApiClient, boolean>();
const asking = new WeakSet<ApiClient>();
const answered = new EventTarget();

/** Only when every server said so: an unknown answer must not take the way in from anyone. */
function hidden() {
  const servers = loadServers();
  return servers.length > 0 && servers.every((s) => viewers.get(clientFor(s)) === true);
}

async function ask(client: ApiClient) {
  if (!(client instanceof HttpClient) || viewers.has(client) || asking.has(client)) return;
  asking.add(client);
  try {
    const status = await client.askStatus(AbortSignal.timeout(10_000));
    // An older server does not say canScan, and may let a viewer scan.
    viewers.set(client, status.admin === false && status.canScan === false);
    answered.dispatchEvent(new Event("change"));
  } catch {
    // Not known. The next screen asks again.
  } finally {
    asking.delete(client);
  }
}

/** These addresses send nothing by themselves: they may come from anywhere and lead nowhere. */
const silent = (route: Route) =>
  route.name === "pair" ||
  route.name === "unknown" ||
  ("serverId" in route && !findServer(route.serverId));

/** For the menu: asks the servers that have not answered yet, again on each screen. */
export function useAskAdmin(route: Route) {
  const screen = silent(route) ? undefined : route.name;
  // Not useEffect, which listens on for a moment after the screen has changed.
  useLayoutEffect(() => {
    if (!screen) return;
    const all = () => {
      for (const server of loadServers()) void ask(clientFor(server));
    };
    all();
    addEventListener(serversChanged, all);
    addEventListener("online", all);
    return () => {
      removeEventListener(serversChanged, all);
      removeEventListener("online", all);
    };
  }, [screen]);
}

/** True once every server said that this device can neither administrate nor scan. */
export function useAdminHidden() {
  const [value, set] = useState(hidden);
  useLayoutEffect(() => {
    const look = () => set(hidden());
    look();
    answered.addEventListener("change", look);
    addEventListener(serversChanged, look);
    return () => {
      answered.removeEventListener("change", look);
      removeEventListener(serversChanged, look);
    };
  }, []);
  return value;
}
