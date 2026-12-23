// Works chosen on the list screens. Kept in memory only, so a choice survives paging and
// a look at a work's details but not a reload. Nothing acts on the choice yet.
import { useLayoutEffect, useState } from "preact/hooks";
import { type Endpoint, endpointTag, loadServers, serversChanged } from "./servers";

let selected: ReadonlySet<string> = new Set();
const listeners = new Set<() => void>();

function replace(next: ReadonlySet<string>) {
  selected = next;
  for (const listener of [...listeners]) listener();
}

/** A folder of volumes and a single volume are different choices, even with one volume in it. */
export function selectionKey(server: Endpoint, kind: "series" | "book", id: string) {
  return JSON.stringify([endpointTag(server), kind, id]);
}

export function toggleSelection(key: string) {
  const next = new Set(selected);
  if (!next.delete(key)) next.add(key);
  replace(next);
}

export function clearSelection() {
  if (selected.size) replace(new Set());
}

// Works of a removed or changed server can no longer be shown or deselected one by one.
globalThis.addEventListener?.(serversChanged, () => {
  const tags = new Set(loadServers().map(endpointTag));
  const next = [...selected].filter((key) => tags.has(JSON.parse(key)[0]));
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
