// How far each book has been read, for badges and the "read next" button. The
// order of books is the one the server returns; this module never re-sorts it.
import type { Progress } from "./api/types";

export type ReadingState = "unread" | "reading" | "done";

export function readingState(p: Progress | null): ReadingState {
  if (!p) return "unread";
  return p.completed ? "done" : "reading";
}

export const stateLabel: Record<ReadingState, string> = {
  unread: "未読",
  reading: "読書中",
  done: "読了",
};

/**
 * The book to open from a series: the one being read most recently, else the
 * first unread book after the last finished one, else the first unread book.
 * Null when every book is finished.
 */
export function nextToRead<T>(books: T[], progress: (book: T) => Progress | null): T | null {
  let latest: { book: T; at: number } | undefined;
  let lastDone = -1;
  books.forEach((book, i) => {
    const p = progress(book);
    if (p?.completed) lastDone = i;
    else if (p) {
      const at = Date.parse(p.updatedAt);
      if (!latest || at > latest.at) latest = { book, at };
    }
  });
  if (latest) return latest.book;
  const unread = (b: T) => !progress(b);
  return books.slice(lastDone + 1).find(unread) ?? books.find(unread) ?? null;
}
