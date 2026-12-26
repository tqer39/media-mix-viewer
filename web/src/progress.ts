// Reading position, saved to the server and mirrored on the device under
// (server ID, API URL, book ID), so a position saved while the server was unreachable is
// not lost.
//
// One rule decides about a copy the server did not get. It is sent by itself only while the
// server's record is the very one this device last knew, its time included. (That time is
// the server's own; the clock of a device is never asked.) Anything else was saved since,
// maybe on another device: the copy then stays here for good, and the reader offers it.

import { type ApiClient, ApiError, type Progress } from "./api/types";
import { deviceKeys, readDevice, writeDevice } from "./deviceStorage";
import {
  contentKey,
  type Endpoint,
  freshClient,
  loadServers,
  type ServerConfig,
  serversChanged,
} from "./servers";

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
  /** The server's record once it had this. */
  record?: Progress;
  /** The server's record before, null for none. Its time is empty while it is not known. */
  base?: Progress | null;
  /** The save that made `base`, while its time is still to be asked for. */
  by?: string;
  /** Saves before this one that were still on their way. */
  earlier?: string[];
  /** The server was seen to have something else than `base`. */
  other?: true;
}

const same = (a: Position, b: Position) => a.page === b.page && a.completed === b.completed;
const position = ({ page, completed }: Position): Position => ({ page, completed });
const sameRecord = (a: Progress | null, b: Progress | null) =>
  a && b ? same(a, b) && a.updatedAt === b.updatedAt : a === b;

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

/** The server did not get this copy yet, and its record is still the one from before. */
export function isUnsent(server: Progress | null, copy: LocalProgress | null): boolean {
  return (
    copy?.sent === false && !copy.other && copy.base !== undefined && sameRecord(server, copy.base)
  );
}

/** The record that counts, of the server's and the copy on this device. */
export function newestProgress(
  server: Progress | null,
  copy: LocalProgress | null,
): Progress | null {
  if (!copy) return server;
  if (!server) return copy;
  if (copy.sent === undefined) {
    // An older version: no telling whether it arrived. That it was finished here is offered.
    if (copy.completed && !server.completed) return server;
    return Date.parse(server.updatedAt) >= Date.parse(copy.updatedAt) ? server : copy;
  }
  if (!copy.sent) return isUnsent(server, copy) ? copy : server;
  // An answer from before the save, such as a list loaded meanwhile.
  return copy.base && sameRecord(server, copy.base) ? copy : server;
}

/** The server's record as read, with the copy on this device at that time. */
export interface Known {
  server: Progress | null;
  copy: LocalProgress | null;
}

/** What a reader opens with, and what it leaves to the person reading. */
export interface Choice {
  saved: Progress | null;
  /** `saved` is still to be sent. */
  unsent: boolean;
  /** Read here and elsewhere: nothing is saved before the reader moves. */
  both: boolean;
  /** `saved` is a copy of an older version: nothing tells that the server ever had it. */
  untold?: true;
  /** Pages the book was read to, here or elsewhere. */
  pages: number[];
  /** The page it was finished at on this device, which the server does not know. */
  finished?: number;
}

export function choose({ server, copy }: Known): Choice {
  const saved = newestProgress(server, copy);
  const unsent = isUnsent(server, copy);
  // A copy of an older version may have arrived or not: the same.
  const both = !!server && !!copy && !unsent && copy.sent !== true && !same(server, copy);
  const pages = (both ? [saved, server, copy] : [saved]).flatMap((p) =>
    p && !p.completed ? [p.page] : [],
  );
  return {
    saved,
    unsent,
    both,
    pages,
    // Saving it over a book finished since would undo that.
    ...(both && saved === copy && !server.completed ? { untold: true } : {}),
    ...(both && copy.completed ? { finished: copy.page } : {}),
  };
}

export function startPage(p: Progress | null, pageCount: number): number {
  if (!p || p.completed) return 0;
  return Math.min(Math.max(0, p.page), Math.max(0, pageCount - 1));
}

type Before = Pick<LocalProgress, "base" | "by" | "earlier" | "other">;
/** What the server had before a save made now, as far as this device knows. */
function before(copy: LocalProgress | null, known?: Known): Before {
  // Nothing was saved or sent on this device since the server was asked.
  const { id, sent } = known?.copy ?? {};
  if (known && copy?.id === id && copy?.sent === sent) return { base: known.server };
  if (copy?.sent === undefined) return { base: known?.server ?? null };
  if (copy.sent)
    return copy.record
      ? { base: copy.record }
      : { base: { ...position(copy), updatedAt: "" }, by: copy.id };
  const earlier = [...(copy.earlier ?? []), copy.id ?? ""].filter((id) => onTheWay.has(id));
  return { base: copy.base, by: copy.by, other: copy.other, earlier };
}

/** Saves of this tab without an answer yet, or with the time of their record asked for. */
const onTheWay = new Set<string>();

/** Notes that a save arrived. Later saves of this book may have been made meanwhile. */
function arrived(key: string, id: string, p: Position) {
  const copy = read(key);
  if (copy?.sent !== false) return;
  const { by: _by, other: _other, earlier = [], ...rest } = copy;
  if (copy.id === id) write(key, { ...rest, sent: true });
  else if (earlier.includes(id))
    write(key, {
      ...rest,
      base: { ...position(p), updatedAt: "" },
      by: id,
      earlier: earlier.slice(earlier.indexOf(id) + 1),
    });
}

/** Notes the record a save made. Without its time the next copy could not be sent. */
function recorded(key: string, id: string, p: Position, record: Progress | null) {
  if (!record || !same(record, p)) return; // read on since
  const copy = read(key);
  if (copy?.id === id && copy.sent) write(key, { ...copy, record });
  else if (copy?.by === id) {
    const { by: _by, ...rest } = copy;
    write(key, { ...rest, base: record });
  }
}

/** Without an answer for this long a server counts as away. */
const ANSWER_MS = 15_000;
function inTime<T>(answer: Promise<T>, late?: () => void): Promise<T> {
  let timer: ReturnType<typeof setTimeout>;
  const limit = new Promise<never>((_, reject) => {
    timer = setTimeout(() => {
      reject(new Error("no answer"));
      late?.();
    }, ANSWER_MS);
  });
  return Promise.race([answer, limit]).finally(() => clearTimeout(timer));
}

const serverOf = (key: string) => {
  const bookId: string = JSON.parse(key)[2];
  return { bookId, server: loadServers().find((s) => contentKey(s, bookId) === key) };
};
/**
 * Asks with a client of its own, not the one of the screens: a reader open on this book must
 * go on naming the pages it was opened with.
 */
async function ask(server: ServerConfig, bookId: string) {
  const client = freshClient(server);
  const stop = () => "dispose" in client && (client.dispose as () => void)();
  return { client, book: await inTime(client.getBook(bookId), stop) };
}

/** The server's record as it is now. */
export const recordNow = async (server: ServerConfig, bookId: string) =>
  (await ask(server, bookId)).book.progress;

const awayFrom = (err: unknown) => !(err instanceof ApiError) || err.status >= 500;

async function put(
  client: ApiClient,
  bookId: string,
  key: string | null,
  copy: LocalProgress,
  opts: { keepalive?: boolean } = {},
): Promise<void> {
  const id = copy.id ?? "";
  onTheWay.add(id);
  const late = new AbortController();
  let asked: Promise<unknown> | undefined;
  try {
    const { signal } = late;
    const record = await inTime(
      client.putProgress(bookId, position(copy), { ...opts, signal }),
      () => late.abort(),
    );
    if (!key) return;
    arrived(key, id, copy);
    if (record) return recorded(key, id, copy, record);
    // An older server does not tell the time of its record.
    const { server } = serverOf(key);
    const after = read(key);
    if (server && (after?.id === id || after?.by === id))
      asked = ask(server, bookId).then(
        ({ book }) => recorded(key, id, copy, book.progress),
        () => {}, // its time stays unknown
      );
  } finally {
    if (asked) void asked.then(() => onTheWay.delete(id));
    else onTheWay.delete(id);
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
  return put(client, bookId, key, copy, opts.keepalive ? { keepalive: true } : {}).then(
    () => true,
    (err: unknown) => {
      console.warn("progress not saved to server; kept on this device", err);
      if (awayFrom(err)) retryLater();
      return false;
    },
  );
}
let count = 0;

/** A copy was found not to follow what the server has: `detail` has both. */
export const readElsewhere = "mmv:read-elsewhere";
export type ReadElsewhere = CustomEvent<{ key: string; record: Progress | null }>;

/**
 * Sends the positions the server did not get, each only while its record is the one from
 * before. Resolves to false when a server could not be reached.
 */
async function sendUnsent(): Promise<boolean> {
  let reached = true;
  const silent = new Set<string>();
  for (const name of deviceKeys(PREFIX)) {
    const key = name.slice(PREFIX.length);
    const copy = read(key);
    if (copy?.sent !== false || copy.other) continue;
    // Its answer, or the time of the record it follows, is still to come.
    if (onTheWay.has(copy.id ?? "") || onTheWay.has(copy.by ?? "")) {
      reached = false;
      continue;
    }
    let from = "";
    try {
      const { bookId, server } = serverOf(key);
      if (!server) continue;
      from = contentKey(server, "") ?? "";
      if (silent.has(from)) continue;
      const { client, book } = await ask(server, bookId);
      const now = read(key);
      if (now?.id !== copy.id || now?.sent !== false) continue; // read on here meanwhile
      const record = book.progress;
      // Nothing to send. Another device may have made it: `record` stays unknown.
      if (record && same(record, copy)) write(key, { ...now, sent: true });
      else if ((book.pageRevision || undefined) === copy.revision && isUnsent(record, now))
        await put(client, bookId, key, now);
      else {
        write(key, { ...now, other: true });
        dispatchEvent(new CustomEvent(readElsewhere, { detail: { key, record } }));
      }
    } catch (err) {
      const away = awayFrom(err);
      if (away) reached = false;
      // The other books there would fare the same.
      if (away || (err instanceof ApiError && err.status === 401)) silent.add(from);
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
