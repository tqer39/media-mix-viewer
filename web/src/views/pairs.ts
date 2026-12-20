import { readDevice, writeDevice } from "../deviceStorage";
import { contentKey, type Endpoint, type ServerConfig } from "../servers";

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
export class OpenPair extends Event {
  constructor(
    readonly server: ServerConfig,
    readonly media: string,
    readonly book?: string,
  ) {
    super("openPair");
  }
}
