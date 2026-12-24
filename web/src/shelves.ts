// A shelf is a saved search on one server. Its URL carries only the shelf, so
// opening it always runs the conditions the server has now. Changing a condition
// while it is open writes the whole search into the URL as a draft of that shelf,
// with the revision it started from.
import type { ListFilter, Shelf, ShelfFilter } from "./api/types";
import { listState } from "./listing";
import { href, parseRoute } from "./router";
import { filterFromParams, homeRoute, withoutFilter, writeFilter } from "./views/Search";

type Params = Record<string, string>;
const PREFIX = "shelf.";

/** The shelf a list URL is about. */
export function shelfAt(params: Params | undefined) {
  for (const [key, id] of Object.entries(params ?? {}))
    if (key.startsWith(PREFIX) && id) return { serverId: key.slice(PREFIX.length), id };
  return undefined;
}

/** The list showing a shelf, or everything without one. Keeps only the page size. */
export function shelfHref(serverId?: string, id?: string): string {
  const { name, params } = homeRoute(parseRoute(location.hash));
  return href({
    name,
    params: {
      ...(params.size ? { size: params.size } : {}),
      ...(serverId !== undefined && id ? { [PREFIX + serverId]: id } : {}),
    },
  });
}

/**
 * The URL state an open shelf stands for: its conditions, ready to be changed.
 * A tag or collection is written as the choice in the list, so that the shelf
 * shows what choosing it there shows (audio, chapters, the collection's order).
 * An unusable one stays among the conditions, where it can be removed.
 */
export function shelfParams(
  params: Params,
  shelf: Shelf | undefined,
  serverId: string,
  tagUnusable = false,
): Params {
  if (!shelf?.filter) return params;
  const chosen = `group.${serverId}`;
  const { [chosen]: group, ...rest } = params;
  const { tag, ...next }: Params = params.draft
    ? { ...rest, tag: group ?? rest.tag ?? "" }
    : { ...withoutFilter(rest), ...writeFilter(shelf.filter), draft: shelf.revision ?? "1" };
  return tag ? { ...next, [tagUnusable ? "tag" : chosen]: tag } : next;
}

/** The search shown for one server, with a tag or collection chosen in its list. */
export function shownFilter(params: Params, serverId: string): ListFilter {
  const filter = filterFromParams(params);
  const { group } = listState(params, serverId);
  return group ? { ...filter, tag: group } : filter;
}

/** What the API stores: lists stay lists and settings without effect are left out. */
export function toShelfFilter(filter: ListFilter): ShelfFilter {
  const out: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(filter)) {
    if (!value?.length) continue;
    if (key === "target" && (!filter.q || value === "all")) continue;
    if ((key === "sort" && value === "title") || (key === "order" && value === "asc")) continue;
    out[key] = ["q", "target", "tag", "read", "sort", "order"].includes(key)
      ? value
      : [value].flat();
  }
  return out as ShelfFilter;
}

/** True when two searches list the same works in the same order. */
export function sameFilter(a: ListFilter, b: ListFilter): boolean {
  const key = (f: ListFilter) =>
    JSON.stringify(
      Object.entries(toShelfFilter(f))
        .map(([k, v]) => [k, Array.isArray(v) ? [...v].sort() : v])
        .sort(([x], [y]) => String(x).localeCompare(String(y))),
    );
  return key(a) === key(b);
}

/** The problems of a shelf that still apply to the conditions on screen. */
export function openProblems(shelf: Shelf, params: Params, serverId: string) {
  if (!params.draft || !shelf.filter) return shelf.problems;
  const now = toShelfFilter(shownFilter(params, serverId));
  return shelf.problems.filter(({ field, value }) => {
    if (field === "tag") return now.tag === shelf.filter?.tag;
    const values = now[field as keyof ShelfFilter];
    return Array.isArray(values) && (values as string[]).includes(value ?? "");
  });
}
