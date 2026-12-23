// Works chosen on the list screens. Kept in memory only, so a choice survives paging and
// a look at a work's details but not a reload. Nothing acts on the choice yet.
import { useLayoutEffect, useState } from "preact/hooks";
import { type Endpoint, endpointTag, loadServers, serversChanged } from "./servers";

let selected: ReadonlySet<string> = new Set();
const listeners = new Set<() => void>();
/** Token of each server when the choice was last valid, by endpoint tag. */
let access = new Map<string, string>();
const currentAccess = () => new Map(loadServers().map((s) => [endpointTag(s), s.token]));

function replace(next: ReadonlySet<string>) {
  selected = next;
  for (const listener of [...listeners]) listener();
}

/** A folder of volumes and a single volume are different choices, even with one volume in it. */
export function selectionKey(server: Endpoint, kind: "series" | "book", id: string) {
  return JSON.stringify([endpointTag(server), kind, id]);
}

export function toggleSelection(key: string) {
  if (!selected.size) access = currentAccess();
  const next = new Set(selected);
  if (!next.delete(key)) next.add(key);
  replace(next);
}

export function clearSelection() {
  if (selected.size) replace(new Set());
}

// Another address or token may show other works, so its choices are dropped.
globalThis.addEventListener?.(serversChanged, () => {
  const before = access;
  access = currentAccess();
  const next = [...selected].filter((key) => {
    const tag = JSON.parse(key)[0];
    return access.has(tag) && access.get(tag) === before.get(tag);
  });
  if (next.length !== selected.size) replace(new Set(next));
});

export function useSelection(): ReadonlySet<string> {
  const [value, setValue] = useState(selected);
  useLayoutEffect(() => {
    const update = () => setValue(selected);
    listeners.add(update);
    update();
    return () => {
      listeners.delete(update);
    };
  }, []);
  return value;
}
