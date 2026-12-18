// Reading position, saved to the server and mirrored on the device under
// (serverId, bookId). When both exist the newer one wins, so a position saved while
// the server was unreachable is not lost.
import type { ApiClient, Progress } from "./api/types";
import { contentKey } from "./servers";

const PREFIX = "mmv.progress.";

function storage(): Storage | null {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

export function localProgress(serverId: string, bookId: string): Progress | null {
  const raw = storage()?.getItem(PREFIX + contentKey(serverId, bookId));
  if (!raw) return null;
  try {
    return JSON.parse(raw) as Progress;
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

export function saveProgress(
  client: ApiClient,
  serverId: string,
  bookId: string,
  page: number,
  completed: boolean,
  opts: { keepalive?: boolean } = {},
): Promise<void> {
  const p: Progress = { page, completed, updatedAt: new Date().toISOString() };
  storage()?.setItem(PREFIX + contentKey(serverId, bookId), JSON.stringify(p));
  return client.putProgress(bookId, { page, completed }, opts).catch((err: unknown) => {
    console.warn("progress not saved to server; kept on this device", err);
  });
}
