// Reading position, saved to the server and mirrored on the device under
// (server ID, API URL, book ID), so a position saved while the server was unreachable is
// not lost.
//
// Which of the two counts is decided without clocks: the device's may be wrong. The copy
// remembers what the server had when it was made. While the server still has that, nobody
// read on elsewhere and a copy it did not get yet goes on; anything else was read on
// another device since, and the server's record stays.

import { type ApiClient, ApiError, type Progress } from "./api/types";
import { deviceKeys, readDevice, writeDevice } from "./deviceStorage";
import { contentKey, type Endpoint, freshClient, loadServers, serversChanged } from "./servers";

const PREFIX = "mmv.progress.v2.";

interface Position {
  page: number;
  completed: boolean;
}

/** The position on this device. Copies of older versions have only the first part. */
export interface LocalProgress extends Progress {
  revision?: string;
  /** One save, to tell its answer from the one of a later save. */
  id?: string;
  /** Whether the server is known to have it. */
  sent?: boolean;
  /** What the server had before; null for no record. The time is there when it is known. */
  base?: (Position & { updatedAt?: string }) | null;
  /** Saves since `base` without an answer: the server may have one of them. */
  tried?: Position[];
  /** The server surely did not get it. */
  refused?: boolean;
}

const same = (a: Position, b: Position) => a.page === b.page && a.completed === b.completed;
const position = ({ page, completed }: Position): Position => ({ page, completed });

export function localProgress(
  server: Endpoint,
  bookId: string,
  revision?: string,
): LocalProgress | null {
  // Leave unscoped records intact for a future user-confirmed migration.
  const key = contentKey(server, bookId);
  const item = key === null ? null : read(key);
  return revision && item?.revision !== revision ? null : item;
}

function read(key: string): LocalProgress | null {
  const raw = readDevice(PREFIX + key);
  if (!raw) return null;
  try {
    return JSON.parse(raw);
  } catch {
    return null;
  }
}
const write = (key: string, copy: LocalProgress) => writeDevice(PREFIX + key, JSON.stringify(copy));

/** The server did not get this copy yet, and nobody read on elsewhere since. */
export function isUnsent(server: Progress | null, copy: LocalProgress | null): boolean {
  if (copy?.sent !== false) return false;
  if (!server) return true;
  if (same(server, copy)) return false;
  const { base = null, tried = [] } = copy;
  // A record at the start is made for a volume that is only queued or opened.
  if (base ? same(server, base) : server.page === 0 && !server.completed) return true;
  return tried.some((p) => same(server, p));
}

/** The record that counts, of the server's and the copy on this device. */
export function newestProgress(
  server: Progress | null,
  copy: LocalProgress | null,
): Progress | null {
  if (!copy) return server;
  if (!server) return copy;
  if (copy.sent === undefined)
    return Date.parse(server.updatedAt) >= Date.parse(copy.updatedAt) ? server : copy;
  if (!copy.sent) return isUnsent(server, copy) ? copy : server;
  // An answer from before the save, such as a list loaded meanwhile.
  const old = copy.base?.updatedAt === server.updatedAt && same(server, copy.base);
  return old ? copy : server;
}

export function startPage(p: Progress | null, pageCount: number): number {
  if (!p || p.completed) return 0;
  return Math.min(Math.max(0, p.page), Math.max(0, pageCount - 1));
}

/** The server's record as read, with the copy on this device at that time. */
export interface Known {
  server: Progress | null;
  copy: LocalProgress | null;
}

/** What the server had before a save made now, and the saves it may have got since. */
function before(copy: LocalProgress | null, known?: Known): Pick<LocalProgress, "base" | "tried"> {
  const server = known?.server ?? null;
  // Nothing was saved on this device since the server was asked.
  if (known && copy?.id === known.copy?.id && !isUnsent(server, copy))
    return { base: server, tried: [] };
  if (copy?.sent === undefined) return { base: server, tried: [] };
  if (copy.sent) return { base: position(copy), tried: [] };
  const tried = copy.tried ?? [];
  return { base: copy.base ?? null, tried: copy.refused ? tried : [...tried, position(copy)] };
}

/** Notes the answer to a save. Later saves of this book may have been made meanwhile. */
function answered(key: string, id: string, p: Position, ok: boolean) {
  const copy = read(key);
  if (copy?.sent !== false) return;
  if (copy.id === id) {
    write(key, ok ? { ...copy, sent: true, tried: [] } : { ...copy, refused: true });
    return;
  }
  const tried = copy.tried ?? [];
  const at = tried.map((t) => same(t, p)).lastIndexOf(true);
  if (at < 0) return;
  const later = tried.slice(at + 1);
  if (ok) write(key, { ...copy, base: position(p), tried: later });
  else write(key, { ...copy, tried: [...tried.slice(0, at), ...later] });
}

let count = 0;
async function put(
  client: ApiClient,
  bookId: string,
  key: string | null,
  copy: LocalProgress,
  opts: { keepalive?: boolean } = {},
): Promise<boolean> {
  const id = copy.id ?? "";
  const offline = navigator.onLine === false;
  try {
    await client.putProgress(bookId, position(copy), opts);
    if (key) answered(key, id, copy, true);
    return true;
  } catch (err) {
    console.warn("progress not saved to server; kept on this device", err);
    // Without an answer it may have arrived all the same.
    if (key && (offline || err instanceof ApiError)) answered(key, id, copy, false);
    if (!(err instanceof ApiError) || err.status >= 500) retryLater();
    return false;
  }
}

/** Resolves to true once the server has the position. */
export function saveProgress(
  client: ApiClient,
  server: Endpoint,
  bookId: string,
  page: number,
  completed: boolean,
  opts: { keepalive?: boolean; guide?: boolean; known?: Known } = {},
): Promise<boolean> {
  // A queued volume may already have progress on another device. A local
  // copy here could mask the real position even if the server kept it.
  if (opts.guide) {
    return client.putProgress(bookId, { page, completed, guide: true }).then(
      () => true,
      (err: unknown) => {
        console.warn("next volume could not be queued", err);
        return false;
      },
    );
  }
  const key = contentKey(server, bookId);
  const copy: LocalProgress = {
    page,
    completed,
    updatedAt: new Date().toISOString(),
    revision: client.imageRevision?.(bookId) || undefined,
    id: `${Date.now().toString(36)}.${++count}.${Math.random().toString(36).slice(2, 8)}`,
    sent: false,
    ...before(key ? read(key) : null, opts.known),
  };
  if (key) write(key, copy);
  return put(client, bookId, key, copy, opts.keepalive ? { keepalive: true } : {});
}

/**
 * Sends the positions the server did not get, each only while nobody read on elsewhere
 * since. Resolves to false when a server could not be reached.
 */
async function sendUnsent(): Promise<boolean> {
  let reached = true;
  for (const name of deviceKeys(PREFIX)) {
    const key = name.slice(PREFIX.length);
    const copy = read(key);
    if (copy?.sent !== false) continue;
    try {
      const bookId: string = JSON.parse(key)[2];
      const server = loadServers().find((s) => contentKey(s, bookId) === key);
      if (!server) continue;
      // Not the client of the screens: a reader open on this book must go on naming the
      // pages it was opened with.
      const client = freshClient(server);
      const book = await client.getBook(bookId);
      const now = read(key);
      if (now?.id !== copy.id || now?.sent !== false) continue; // read on here meanwhile
      if (book.progress && same(book.progress, copy)) answered(key, copy.id ?? "", copy, true);
      else if (
        (book.pageRevision || undefined) === copy.revision &&
        isUnsent(book.progress, now) &&
        !(await put(client, bookId, key, now))
      )
        reached = false;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status >= 500) reached = false;
    }
  }
  return reached;
}

const RETRY_MS = 30_000;
const RETRY_MAX_MS = 5 * 60_000;
let pause = RETRY_MS;
let timer: ReturnType<typeof setTimeout> | undefined;
let running: Promise<void> | undefined;

function retryLater() {
  if (timer !== undefined || running) return;
  timer = setTimeout(() => {
    pause = Math.min(pause * 2, RETRY_MAX_MS);
    void resendProgress();
  }, pause);
}

/** Tries again now what could not be sent, and later on as long as a server is away. */
export function resendProgress(): Promise<void> {
  clearTimeout(timer);
  timer = undefined;
  running ??= sendUnsent()
    .catch(() => true)
    .then((reached) => {
      running = undefined;
      if (reached) pause = RETRY_MS;
      else retryLater();
    });
  return running;
}

/** Called once: positions left from before, and those of a time without connection. */
export function watchConnection() {
  const again = () => void resendProgress();
  addEventListener("online", again);
  addEventListener(serversChanged, again);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") again();
  });
  again();
}
