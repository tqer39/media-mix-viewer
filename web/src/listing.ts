// List state for the home screen. Page, page size and filter live in the URL so
// that going back from a work returns to the same page; the page size the user
// picked is also kept on the device as the default for new visits.
import { href, parseRoute, type Route } from "./router";
import { readPreference, writePreference } from "./views/playback";

export const PAGE_SIZES = [24, 48, 96, 192] as const;
export const DEFAULT_PAGE_SIZE = 48;
const SIZE_KEY = "listPageSize";

function validSize(value: unknown): number | undefined {
  const n = Number(value);
  return (PAGE_SIZES as readonly number[]).includes(n) ? n : undefined;
}

/** The page size stored on this device (unreadable or unknown values fall back). */
export function storedPageSize(): number {
  return validSize(readPreference<unknown>(SIZE_KEY, null)) ?? DEFAULT_PAGE_SIZE;
}

const MAX_OFFSET = 2 ** 31 - 1;

export type ListParams = Record<string, string>;

/** Each server has its own page and filter; the page size is shared. */
export function listState(params: ListParams | undefined, serverId: string) {
  const p = params ?? {};
  const size = validSize(p.size) ?? storedPageSize();
  const page = Number(p[`page.${serverId}`]);
  return {
    size,
    // Keep the offset within what the server accepts; a page past the end is
    // then answered with the total and corrected to the last page.
    page:
      Number.isInteger(page) && page >= 1 ? Math.min(page, Math.floor(MAX_OFFSET / size) + 1) : 1,
    group: p[`group.${serverId}`] ?? "",
  };
}

/** Returns params with one server's page or filter changed. A new filter starts at page 1. */
export function withList(
  params: ListParams | undefined,
  serverId: string,
  change: { page?: number; group?: string },
): ListParams {
  const next: ListParams = { ...params };
  if (change.group !== undefined) {
    if (change.group) next[`group.${serverId}`] = change.group;
    else delete next[`group.${serverId}`];
    delete next[`page.${serverId}`];
  }
  if (change.page !== undefined) {
    if (change.page > 1) next[`page.${serverId}`] = String(change.page);
    else delete next[`page.${serverId}`];
  }
  return next;
}

/**
 * Changes the page size for every list, keeping the first item that was shown
 * on each list's new page, and remembers the size on this device.
 */
export function withPageSize(params: ListParams | undefined, size: number): ListParams {
  const next: ListParams = { ...params, size: String(size) };
  for (const [key, value] of Object.entries(next)) {
    if (!key.startsWith("page.")) continue;
    const old = listState(params, key.slice(5));
    const page = Math.floor(((Number(value) - 1) * old.size) / size) + 1;
    if (page > 1) next[key] = String(page);
    else delete next[key];
  }
  writePreference(SIZE_KEY, size);
  return next;
}

/**
 * The list state without what no list uses: unknown names, page sizes that are not
 * offered, pages that are not numbers. `search` holds the known search and sort. The
 * order of what stays is kept, so an address written by the app never changes.
 */
export function withKnownParams(params: ListParams, search: ListParams): ListParams {
  const shelf = Object.keys(params).find((key) => key.startsWith("shelf.") && params[key]);
  const next: ListParams = {};
  for (const [key, value] of Object.entries(params)) {
    if (Object.hasOwn(search, key)) next[key] = search[key] ?? "";
    else if (key === "size") {
      if (validSize(value)) next.size = String(validSize(value));
    } else if (key.startsWith("page.")) {
      const page = Number(value);
      if (Number.isSafeInteger(page) && page > 1) next[key] = String(page);
    } else if (key.startsWith("group.") ? value : shelf && (key === shelf || key === "draft"))
      next[key] = value;
  }
  return next;
}

export function pageCount(total: number, size: number): number {
  return Math.max(1, Math.ceil(total / size));
}

let lastList = "#/";
/** Where "back" links lead: the list the user last saw, at the same page. */
export function listHref(): string {
  return lastList;
}

// Scroll positions per list URL, for this page session only.
const positions = new Map<string, number>();

/**
 * The list state to keep when moving between ホーム and 漫画: the current list's,
 * else the one last seen.
 */
export function listParams(route: Route): ListParams | undefined {
  if (route.name === "home" || route.name === "manga") return route.params;
  const last = parseRoute(lastList);
  return last.name === "home" || last.name === "manga" ? last.params : undefined;
}

export function openList(route: Extract<Route, { name: "home" | "manga" }>): string {
  lastList = href(route);
  return lastList;
}
export function saveListPosition(hash: string, y: number) {
  positions.set(hash, y);
}
export function listPosition(hash: string): number | undefined {
  return positions.get(hash);
}
