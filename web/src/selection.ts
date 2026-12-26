// Works chosen on the list screens. Kept in memory only, so a choice survives paging and
// a look at a work's details but not a reload.
import { useLayoutEffect, useState } from "preact/hooks";
import type { SelectedWork } from "./api/types";
import {
  type Endpoint,
  endpointTag,
  loadServers,
  type ServerConfig,
  serversChanged,
} from "./servers";

let selected: ReadonlySet<string> = new Set();
const listeners = new Set<() => void>();
/** Token of each server when the choice was last valid, by endpoint tag. */
let access = new Map<string, string>();
const currentAccess = () => new Map(loadServers().map((s) => [endpointTag(s), s.token]));

/** What the last change did, when it was a range: the bar tells it. */
let news: { add: boolean; count: number } | undefined;
export const rangeNews = () => news;
/** It is told once: not again when the bar's text comes back after something else. */
export function dropRangeNews() {
  news = undefined;
}

function replace(next: ReadonlySet<string>, range?: typeof news) {
  selected = next;
  news = range;
  for (const listener of [...listeners]) listener();
}

/** A folder of volumes and a single volume are different choices, even with one volume in it. */
export function selectionKey(server: Endpoint, kind: "series" | "book", id: string) {
  return JSON.stringify([endpointTag(server), kind, id]);
}

/** Where the last choice was made: the start of a range. `place` tells copies of a work apart. */
let start: { key: string; place?: unknown } | undefined;

export function toggleSelection(key: string, place?: unknown) {
  if (!selected.size) access = currentAccess();
  const next = new Set(selected);
  if (!next.delete(key)) next.add(key);
  start = { key, place };
  replace(next);
}

type Row = readonly { key: string; place: unknown }[];
export interface RangePlan {
  /** Choose the works, or unchoose them. */
  add: boolean;
  keys: ReadonlySet<string>;
  /** How many of them that changes. */
  count: number;
  /** The place the range starts at, if the row has it. */
  start?: unknown;
}

/**
 * What a range from the last choice to `place` does, in the order of `row`, which is one list
 * as shown. It chooses all of it, or unchooses all of it if it is chosen throughout or the
 * last choice was to uncheck. A last choice outside the row, such as on another page or in
 * another list, starts over here: works that are not shown are never chosen. So does a range
 * that would change nothing because none of it is chosen.
 */
export function planRange(row: Row, place: unknown): RangePlan | undefined {
  const to = row.findIndex((item) => item.place === place);
  const key = row[to]?.key;
  if (key === undefined) return undefined;
  let from = row.findIndex((item) => item.place === start?.place);
  // The list was drawn again since, for example after a look at a work's details.
  if (from < 0) from = row.findIndex((item) => item.key === start?.key);
  const first = row[from]?.key;
  if (first === undefined) return { add: !selected.has(key), keys: new Set([key]), count: 1 };
  const range = row.slice(Math.min(from, to), Math.max(from, to) + 1).map((item) => item.key);
  let keys = new Set(range);
  let chosen = 0;
  for (const k of keys) if (selected.has(k)) chosen++;
  // After unchecking the only choice there is nothing to uncheck up to here.
  if (!chosen) keys = new Set([key]);
  const add = !chosen || (selected.has(first) && chosen < keys.size);
  return { add, keys, count: add ? keys.size - chosen : chosen, start: row[from]?.place };
}

/** Does what planRange says. The next range starts at `place`. */
export function selectRange(row: Row, place: unknown) {
  const plan = planRange(row, place);
  const key = row.find((item) => item.place === place)?.key;
  if (!plan || key === undefined) return;
  if (!selected.size) access = currentAccess();
  const next = new Set(selected);
  for (const k of plan.keys) {
    if (plan.add) next.add(k);
    else next.delete(k);
  }
  start = { key, place };
  replace(next, { add: plan.add, count: plan.count });
}

/** The work last chosen or unchosen, and whether `some` work is chosen at all. */
export function lastChoice() {
  return start && { ...start, some: selected.size > 0 };
}
/** The `place` of the last choice. */
export function lastPlace(): unknown {
  return start?.place;
}

export interface ChosenWorks {
  server: ServerConfig;
  /** In the order chosen. */
  items: SelectedWork[];
}

/** The chosen works of each server: a request can only be about one. */
export function chosenByServer(keys: Iterable<string>): ChosenWorks[] {
  const servers = new Map(loadServers().map((s) => [endpointTag(s), s]));
  const out = new Map<string, ChosenWorks>();
  for (const key of keys) {
    const [tag, kind, id] = JSON.parse(key);
    const server = servers.get(tag);
    if (!server) continue;
    const entry = out.get(tag) ?? { server, items: [] };
    entry.items.push({ kind, id });
    out.set(tag, entry);
  }
  return [...out.values()];
}

export function dropFromSelection({ server, items }: ChosenWorks) {
  const next = new Set(selected);
  for (const { kind, id } of items) next.delete(selectionKey(server, kind, id));
  if (next.size !== selected.size) replace(next);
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
  if (next.length === selected.size) return;
  start = undefined;
  replace(new Set(next));
});

export function onSelection(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** The choice as it is now, for work that began with an earlier one. It is never changed in place. */
export const currentSelection = () => selected;

export function useSelection(): ReadonlySet<string> {
  const [value, setValue] = useState(selected);
  useLayoutEffect(() => {
    const update = () => setValue(selected);
    const off = onSelection(update);
    update();
    return off;
  }, []);
  return value;
}
