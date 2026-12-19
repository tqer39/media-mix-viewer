import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ApiClient } from "./api/types";
import { ImageCache, Limiter } from "./images";
import { clientFor, DEFAULT_SERVER, saveServers } from "./servers";

let made = 0;
const revoked: string[] = [];

beforeEach(() => {
  made = 0;
  revoked.length = 0;
  vi.stubGlobal("URL", {
    ...URL,
    createObjectURL: () => `blob:${++made}`,
    revokeObjectURL: (u: string) => revoked.push(u),
  });
});
afterEach(() => vi.unstubAllGlobals());

/** A client whose thumbnail requests resolve only when the test says so. */
function slowClient() {
  const pending: (() => void)[] = [];
  let calls = 0;
  const client = {
    thumbnail: () => {
      calls++;
      return new Promise<Blob>((resolve) => pending.push(() => resolve(new Blob(["x"]))));
    },
    pageImage: () => Promise.resolve(new Blob(["x"])),
  } as unknown as ApiClient;
  return {
    client,
    calls: () => calls,
    finishAll: async () => {
      while (pending.length) pending.shift()?.();
      await new Promise((r) => setTimeout(r, 0));
    },
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe("ImageCache", () => {
  it("never revokes images that are still on screen, however many are loaded", async () => {
    const cache = new ImageCache(3, new Limiter(100));
    const client = { thumbnail: async () => new Blob(["x"]) } as unknown as ApiClient;
    // 345 thumbnails on screen at once, far more than the capacity.
    const leases = Array.from({ length: 345 }, (_, i) =>
      cache.acquire(client, "s", `b${i}`, "thumb"),
    );
    const urls = await Promise.all(leases.map((l) => l.url));
    await flush();
    expect(new Set(urls).size).toBe(345);
    expect(revoked).toEqual([]);

    // Once they scroll away, the cache shrinks back to its capacity, oldest first.
    for (const l of leases) l.release();
    await flush();
    expect(cache.size).toBe(3);
    expect(revoked.length).toBe(342);
    expect(revoked[0]).toBe(urls[0]);
  });

  it("reuses a loaded image", async () => {
    const cache = new ImageCache(10, new Limiter(2));
    const fetch = vi.fn(async () => new Blob(["x"]));
    const client = { thumbnail: fetch } as unknown as ApiClient;
    const a = cache.acquire(client, "s", "b1", "thumb");
    const b = cache.acquire(client, "s", "b1", "thumb");
    expect(await a.url).toBe(await b.url);
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it.each(["URL", "credentials"])(
    "isolates released pages after a change of %s",
    async (change) => {
      const cache = new ImageCache(10, new Limiter(2));
      const fetch = vi.fn(async () => new Response("dummy image"));
      vi.stubGlobal("fetch", fetch);
      const next = {
        ...DEFAULT_SERVER,
        ...(change === "URL" ? { baseUrl: "/other" } : { token: crypto.randomUUID() }),
      };
      saveServers([DEFAULT_SERVER]);
      try {
        const old = cache.acquire(clientFor(DEFAULT_SERVER), "self", "b1", "page", 2);
        const oldUrl = await old.url;
        old.release();
        saveServers([next]);
        const client = clientFor(next);
        const fresh = cache.acquire(client, "self", "b1", "page", 2);
        const freshUrl = await fresh.url;
        fresh.release();
        expect(freshUrl).not.toBe(oldUrl);
        cache.prefetch(client, "self", "b1", "page", 2);
        const again = cache.acquire(client, "self", "b1", "page", 2);
        expect(await again.url).toBe(freshUrl);
        again.release();
        expect(fetch).toHaveBeenCalledTimes(2);
      } finally {
        saveServers([DEFAULT_SERVER]);
      }
    },
  );

  it("keeps a late prefetch from an old client out of the new client's cache", async () => {
    const cache = new ImageCache(10, new Limiter(2));
    const old = slowClient();
    const fresh = slowClient();
    cache.prefetch(old.client, "s", "b1", "thumb");
    cache.prefetch(fresh.client, "s", "b1", "thumb");
    expect(fresh.calls()).toBe(1);
    const first = cache.acquire(fresh.client, "s", "b1", "thumb");
    await fresh.finishAll();
    const url = await first.url;
    first.release();
    await old.finishAll();
    const again = cache.acquire(fresh.client, "s", "b1", "thumb");
    expect(await again.url).toBe(url);
    expect(fresh.calls()).toBe(1);
    again.release();
  });

  it("keys images by server as well as book", async () => {
    const cache = new ImageCache(10, new Limiter(2));
    const client = { thumbnail: async () => new Blob(["x"]) } as unknown as ApiClient;
    const a = await cache.acquire(client, "server-a", "b1", "thumb").url;
    const b = await cache.acquire(client, "server-b", "b1", "thumb").url;
    expect(a).not.toBe(b);
  });

  it("asks the server for a few images at a time and drops queued ones no longer shown", async () => {
    const slow = slowClient();
    const cache = new ImageCache(100, new Limiter(6));
    const leases = Array.from({ length: 50 }, (_, i) =>
      cache.acquire(slow.client, "s", `b${i}`, "thumb"),
    );
    for (const l of leases) l.url.catch(() => {});
    expect(slow.calls()).toBe(6);

    // The user scrolls past everything still waiting.
    for (const l of leases.slice(6)) l.release();
    await slow.finishAll();
    await slow.finishAll();
    expect(slow.calls()).toBe(6);
    await expect(leases[0]?.url).resolves.toMatch(/^blob:/);
    await expect(leases[10]?.url).rejects.toMatchObject({ name: "AbortError" });
  });
});

describe("Limiter", () => {
  it("never runs more than max at once", async () => {
    const limiter = new Limiter(3);
    let peak = 0;
    const tasks = Array.from({ length: 20 }, () =>
      limiter.run(async () => {
        peak = Math.max(peak, limiter.active);
        await flush();
      }),
    );
    await Promise.all(tasks);
    expect(peak).toBe(3);
  });
});
