// Fetches page images through the API client (so the bearer token travels in a
// header) and hands out blob URLs. A small LRU keeps recently shown and preloaded
// pages; evicted URLs are revoked so memory stays bounded.
import type { ApiClient } from "./api/types";

type Kind = "page" | "thumb";

export class ImageCache {
  private readonly entries = new Map<string, Promise<string>>();

  constructor(private readonly capacity = 40) {}

  get(client: ApiClient, serverId: string, bookId: string, kind: Kind, index = 0): Promise<string> {
    const key = `${serverId}/${bookId}/${kind}/${index}`;
    const hit = this.entries.get(key);
    if (hit) {
      this.entries.delete(key); // refresh recency
      this.entries.set(key, hit);
      return hit;
    }
    const load = (
      kind === "page" ? client.pageImage(bookId, index) : client.thumbnail(bookId)
    ).then((blob) => URL.createObjectURL(blob));
    load.catch(() => this.entries.delete(key));
    this.entries.set(key, load);
    this.evict();
    return load;
  }

  private evict() {
    while (this.entries.size > this.capacity) {
      const oldest = this.entries.keys().next().value;
      if (oldest === undefined) return;
      const p = this.entries.get(oldest);
      this.entries.delete(oldest);
      p?.then((url) => URL.revokeObjectURL(url)).catch(() => {});
    }
  }
}

export const pageCache = new ImageCache(40);
export const thumbCache = new ImageCache(200);
