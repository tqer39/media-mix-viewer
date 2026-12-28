// Fetches page images through the API client (so the bearer token travels in a
// header) and hands out blob URLs.
//
// - Images on screen are pinned: acquire() holds a reference until release(), and a
//   pinned URL is never revoked, however many other images are loaded.
// - Unpinned images stay in a small LRU so going back is instant; when it is full the
//   least recently used ones are revoked.
// - Fetches go through a limiter, so a long list asks the server for a few images at
//   a time. A request still waiting in the queue is dropped when its last holder
//   releases it (for example when a thumbnail scrolls out of view).
import type { ApiClient } from "./api/types";

type Kind = "page" | "thumb" | "pagethumb";

/** Runs at most `max` tasks at once; the rest wait in order. */
export class Limiter {
  private running = 0;
  private readonly queue: (() => void)[] = [];

  constructor(readonly max: number) {}

  get active(): number {
    return this.running;
  }

  /** Runs fn when a slot frees up. If `cancelled()` is true by then, fn is skipped. */
  run<T>(fn: () => Promise<T>, cancelled: () => boolean = () => false): Promise<T> {
    return new Promise<T>((resolve, reject) => {
      const start = () => {
        if (cancelled()) {
          reject(new DOMException("cancelled", "AbortError"));
          this.next();
          return;
        }
        this.running++;
        fn()
          .then(resolve, reject)
          .finally(() => {
            this.running--;
            this.next();
          });
      };
      if (this.running < this.max) start();
      else this.queue.push(start);
    });
  }

  private next() {
    if (this.running >= this.max) return;
    this.queue.shift()?.();
  }
}

interface Entry {
  url: Promise<string>;
  refs: number;
  started: boolean;
  dropped: boolean;
}

export interface Lease {
  url: Promise<string>;
  release(): void;
}

export class ImageCache {
  private readonly entries = new Map<string, Entry>();
  // URL or credential changes replace the client. Do not retain it or put secrets in keys.
  private readonly generations = new WeakMap<ApiClient, number>();
  private nextGeneration = 0;

  private key(client: ApiClient, serverId: string, bookId: string, kind: Kind, index: number) {
    let generation = this.generations.get(client);
    if (generation === undefined) {
      generation = this.nextGeneration++;
      this.generations.set(client, generation);
    }
    return `${generation}/${serverId}/${bookId}/${client.imageRevision?.(bookId) ?? ""}/${kind}/${index}`;
  }

  constructor(
    private readonly capacity: number,
    private readonly limiter: Limiter,
  ) {}

  /** Loads (or reuses) an image and pins it until release() is called. */
  acquire(client: ApiClient, serverId: string, bookId: string, kind: Kind, index = 0): Lease {
    const key = this.key(client, serverId, bookId, kind, index);
    const entry = this.load(key, client, bookId, kind, index);
    entry.refs++;
    let released = false;
    return {
      url: entry.url,
      release: () => {
        if (released) return;
        released = true;
        entry.refs--;
        if (entry.refs === 0 && !entry.started) this.drop(key, entry); // still queued: skip it
        this.evict();
      },
    };
  }

  /** Loads an image without pinning it (preloading). */
  prefetch(client: ApiClient, serverId: string, bookId: string, kind: Kind, index = 0): void {
    const key = this.key(client, serverId, bookId, kind, index);
    this.load(key, client, bookId, kind, index).url.catch(() => {});
    this.evict();
  }

  get size(): number {
    return this.entries.size;
  }

  private load(key: string, client: ApiClient, bookId: string, kind: Kind, index: number): Entry {
    const hit = this.entries.get(key);
    if (hit) {
      this.entries.delete(key); // refresh recency
      this.entries.set(key, hit);
      return hit;
    }
    const entry: Entry = { url: Promise.resolve(""), refs: 0, started: false, dropped: false };
    entry.url = this.limiter
      .run(
        () => {
          entry.started = true;
          if (kind === "page") return client.pageImage(bookId, index);
          if (kind === "pagethumb") return client.pageThumbnail(bookId, index);
          return client.thumbnail(bookId);
        },
        () => entry.dropped,
      )
      .then((blob) => {
        const url = URL.createObjectURL(blob);
        if (entry.dropped) {
          URL.revokeObjectURL(url);
          throw new DOMException("dropped", "AbortError");
        }
        return url;
      });
    entry.url.catch(() => {
      if (this.entries.get(key) === entry) this.entries.delete(key);
    });
    this.entries.set(key, entry);
    return entry;
  }

  private evict() {
    if (this.entries.size <= this.capacity) return;
    for (const [key, entry] of this.entries) {
      if (this.entries.size <= this.capacity) return;
      if (entry.refs > 0) continue; // on screen: never revoke
      this.drop(key, entry);
    }
  }

  private drop(key: string, entry: Entry) {
    if (this.entries.get(key) === entry) this.entries.delete(key);
    entry.dropped = true;
    entry.url.then((url) => URL.revokeObjectURL(url)).catch(() => {});
  }
}

/** Pages: few at a time so the page on screen is not stuck behind preloads. */
export const pageCache = new ImageCache(40, new Limiter(4));
/** Thumbnails: a list asks for at most six at once. */
export const thumbCache = new ImageCache(200, new Limiter(6));
/** Covers of videos: the server makes one at a time, and they are not kept. */
export const coverQueue = new Limiter(2);
