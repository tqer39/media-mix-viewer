import { useLayoutEffect, useMemo, useState } from "preact/hooks";
import type { ApiClient } from "../api/types";
import { readDevice, writeDevice } from "../deviceStorage";
import { contentKey, type Endpoint, type ServerConfig } from "../servers";
import { useAsync } from "./common";

export function remember(s: Endpoint, a: string, b: string) {
  for (const [source, target] of [
    [a, b],
    [b, a],
  ] as const) {
    const key = contentKey(s, source);
    if (key) writeDevice(`mmv.pair.${key}`, target);
  }
}
export function preferred(s: Endpoint, id: string, ids: string[]) {
  const key = contentKey(s, id);
  const last = key && readDevice(`mmv.pair.${key}`);
  return last && ids.includes(last) ? last : ids[0];
}

export const dockRequests = new EventTarget();
export function useLinkRevision(...clients: (ApiClient | undefined)[]) {
  const [revision, refresh] = useState(0);
  useLayoutEffect(() => {
    const changed = (event: Event) => {
      if (event instanceof CustomEvent && event.detail && clients.includes(event.detail))
        refresh((n) => n + 1);
    };
    dockRequests.addEventListener("linksChanged", changed);
    return () => dockRequests.removeEventListener("linksChanged", changed);
  }, clients);
  return revision;
}
// Retain the mounted rows across edits, but never show data from another target.
export function useLinkData<T>(load: () => Promise<T>, target: unknown[], ...revisions: number[]) {
  const identity = useMemo(() => ({}), target);
  const state = useAsync(
    async () => ({ identity, value: await load() }),
    [identity, ...revisions],
    true,
  );
  return { ...state, data: state.data?.identity === identity ? state.data.value : undefined };
}
export class OpenPair extends Event {
  constructor(
    readonly server: ServerConfig,
    readonly media: string,
    readonly book?: string,
  ) {
    super("openPair");
  }
}
