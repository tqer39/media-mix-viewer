// Reading position, saved to the server and mirrored on the device under
// (server ID, API URL, book ID). When both exist the newer one wins, so a position saved while
// the server was unreachable is not lost.

import type { ApiClient, Progress } from "./api/types";
import { readDevice, writeDevice } from "./deviceStorage";
import { contentKey, type Endpoint } from "./servers";

const PREFIX = "mmv.progress.";

export function localProgress(
  server: Endpoint,
  bookId: string,
  revision?: string,
): Progress | null {
  // Leave unscoped records intact for a future user-confirmed migration.
  const key = contentKey(server, bookId);
  const raw = key && readDevice(`${PREFIX}v2.${key}`);
  if (!raw) return null;
  try {
    const item = JSON.parse(raw) as Progress & { revision?: string };
    if (revision && item.revision !== revision) return null;
    return item;
  } catch {
    return null;
  }
}

export function newestProgress(a: Progress | null, b: Progress | null): Progress | null {
  if (!a) return b;
  if (!b) return a;
  return Date.parse(a.updatedAt) >= Date.parse(b.updatedAt) ? a : b;
}

export function startPage(p: Progress | null, pageCount: number): number {
  if (!p || p.completed) return 0;
  return Math.min(Math.max(0, p.page), Math.max(0, pageCount - 1));
}

/** Resolves to true once the server has the position. */
export function saveProgress(
  client: ApiClient,
  server: Endpoint,
  bookId: string,
  page: number,
  completed: boolean,
  opts: { keepalive?: boolean; guide?: boolean } = {},
): Promise<boolean> {
  // A queued volume may already have progress on another device. A local
  // timestamp here could mask the real position even if the server kept it.
  if (opts.guide) {
    return client.putProgress(bookId, { page, completed, guide: true }).then(
      () => true,
      (err: unknown) => {
        console.warn("next volume could not be queued", err);
        return false;
      },
    );
  }
  const p = {
    page,
    completed,
    updatedAt: new Date().toISOString(),
    revision: client.imageRevision?.(bookId) || undefined,
  };
  const key = contentKey(server, bookId);
  if (key) writeDevice(`${PREFIX}v2.${key}`, JSON.stringify(p));
  return client.putProgress(bookId, { page, completed }, opts).then(
    () => true,
    (err: unknown) => {
      console.warn("progress not saved to server; kept on this device", err);
      return false;
    },
  );
}
