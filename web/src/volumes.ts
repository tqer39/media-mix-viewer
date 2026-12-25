// The book before and after the one being read: the series in the order the series page
// shows (the server sorts it naturally, so "2" precedes "10"), or an ordered collection
// when the reader was opened from one.
import { HttpClient } from "./api/http";
import { type ApiClient, ApiError, type BookDetail, type BookSummary } from "./api/types";

interface Start {
  key: string;
  page: number;
  /** Opened at its end from the volume after it, which is not reading it. */
  back?: boolean;
}
let pendingStart: Start | undefined;

/**
 * Sets the page the next reader screen opens at, for that endpoint and book (contentKey)
 * only. It stays in this tab's memory and is used once: opened this way, and not from its
 * address, a book without a record gets one.
 */
export function rememberStart(start?: Start): void {
  pendingStart = start;
}

/** Takes the start set by rememberStart: cleared either way, returned only for the same key. */
export function takeStart(key: string | null): Start | undefined {
  const s = pendingStart;
  pendingStart = undefined;
  return s && key !== null && s.key === key ? s : undefined;
}

/** Read the next volume right away instead of showing the guide first. */
export const DIRECT_KEY = "nextVolumeDirect";

export async function loadSequence(
  client: ApiClient,
  book: Pick<BookDetail, "seriesId">,
  list?: string,
): Promise<BookSummary[]> {
  // Without a window the server returns the whole collection, in reading order.
  if (list && client instanceof HttpClient) return (await client.groupBooks(list)).items;
  return (await client.getSeries(book.seriesId)).books;
}

/** Candidates in the direction of travel, nearest first. */
export function candidates(
  books: readonly BookSummary[],
  id: string,
  direction: "next" | "prev",
): BookSummary[] {
  const at = books.findIndex((b) => b.id === id);
  if (at < 0) return [];
  return direction === "next" ? books.slice(at + 1) : books.slice(0, at).reverse();
}

export interface Neighbour {
  /** The first book that opens, or undefined at the end of the sequence. */
  target?: BookDetail;
  /** Books on the way that cannot be opened: gone, or without pages. */
  skipped: BookSummary[];
}

/**
 * Looks a few books ahead and skips the ones known not to open. Rejects when a book could
 * not be asked for (offline, server error): it may be fine, so it is not passed over.
 */
export async function firstOpenable(
  client: ApiClient,
  books: readonly BookSummary[],
  limit = 5,
): Promise<Neighbour> {
  const skipped: BookSummary[] = [];
  for (const b of books.slice(0, limit)) {
    try {
      const d = await client.getBook(b.id);
      if (d.pageCount > 0) return { target: d, skipped };
    } catch (e) {
      if (!(e instanceof ApiError && (e.status === 404 || e.status === 410))) throw e;
    }
    skipped.push(b);
  }
  return { skipped };
}
