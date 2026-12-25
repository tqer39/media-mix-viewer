import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { ApiError } from "./api/types";
import {
  isUnsent,
  type LocalProgress,
  localProgress,
  newestProgress,
  resendProgress,
  saveProgress,
  startPage,
  watchConnection,
} from "./progress";
import { clientFor, contentKey, DEFAULT_SERVER, saveServers } from "./servers";

describe("progress", () => {
  beforeEach(() => localStorage.clear());

  it("saves to the server and to this device under server+book", async () => {
    const client = new MockClient();
    await saveProgress(client, { id: "srv-a", baseUrl: "" }, "b1", 5, false);
    expect(localProgress({ id: "srv-a", baseUrl: "" }, "b1")?.page).toBe(5);
    expect(localProgress({ id: "srv-b", baseUrl: "" }, "b1")).toBeNull();
    const cont = await client.listContinue();
    expect(cont.map((c) => [c.book.id, c.progress.page])).toEqual([["b1", 5]]);
  });

  it("does not shadow a shared position with a stale next-volume guide", async () => {
    const client = new MockClient();
    await client.putProgress("b1", { page: 5, completed: true });
    await saveProgress(client, DEFAULT_SERVER, "b1", 0, false, { guide: true });
    expect(localProgress(DEFAULT_SERVER, "b1")).toBeNull();
    expect((await client.getBook("b1")).progress).toMatchObject({ page: 5, completed: true });
  });

  it("still sends progress and shares the session copy when storage throws", async () => {
    const client = new MockClient();
    const blocked = () => {
      throw new Error("disabled");
    };
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
    try {
      await saveProgress(client, { id: "session", baseUrl: "" }, "b1", 4, false);
      expect(localProgress({ id: "session", baseUrl: "" }, "b1")?.page).toBe(4);
      expect(localProgress({ id: "session", baseUrl: "/other" }, "b1")).toBeNull();
      expect((await client.listContinue())[0]?.progress.page).toBe(4);
    } finally {
      vi.restoreAllMocks();
    }
  });
  it("keeps the device copy when the server rejects the write", async () => {
    const client = new MockClient();
    await saveProgress(client, { id: "srv-a", baseUrl: "" }, "missing", 1, false);
    expect(localProgress({ id: "srv-a", baseUrl: "" }, "missing")?.page).toBe(1);
  });

  it("does not use another endpoint's page or an unscoped record", async () => {
    const a = { ...DEFAULT_SERVER, baseUrl: "https://example.test/a" };
    const b = { ...a, baseUrl: "https://example.test/b" };
    saveServers([a]);
    await saveProgress(new MockClient(), a, "b1", 5, false);
    saveServers([b]);
    expect(localProgress(b, "b1")).toBeNull();
    const legacy = "mmv.progress.self/b1";
    localStorage.setItem(
      legacy,
      JSON.stringify({ page: 5, completed: false, updatedAt: new Date().toISOString() }),
    );
    expect(localProgress(b, "b1")).toBeNull();
    expect(JSON.parse(localStorage.getItem(legacy) ?? "null")?.page).toBe(5);
    expect(localProgress({ ...a, baseUrl: `${a.baseUrl}/` }, "b1")?.page).toBe(5);
  });
  it("prefers the newer record while the copy is one of an older version", () => {
    const old = { page: 1, completed: false, updatedAt: "2026-01-01T00:00:00Z" };
    const fresh = { page: 9, completed: false, updatedAt: "2026-01-02T00:00:00Z" };
    expect(newestProgress(old, fresh)).toBe(fresh);
    expect(newestProgress(fresh, old)).toBe(fresh);
    expect(newestProgress(null, old)).toBe(old);
  });

  it("restarts finished books and clamps the page", () => {
    expect(startPage(null, 10)).toBe(0);
    expect(startPage({ page: 4, completed: false, updatedAt: "" }, 10)).toBe(4);
    expect(startPage({ page: 4, completed: true, updatedAt: "" }, 10)).toBe(0);
    expect(startPage({ page: 40, completed: false, updatedAt: "" }, 10)).toBe(9);
  });
});

// Clocks of devices are wrong, and the server's counts whole seconds: times never decide
// about a position that did not arrive.
describe("the copy on this device and the server's record", () => {
  const at = (page: number, updatedAt = "2026-01-01T00:00:00Z", completed = false) => ({
    page,
    completed,
    updatedAt,
  });
  const copy = (page: number, more: Partial<LocalProgress>, updatedAt?: string) => ({
    ...at(page, updatedAt),
    id: "x",
    ...more,
  });
  const EARLY = "1990-01-01T00:00:00Z";
  const LATE = "2999-01-01T00:00:00Z";
  it.each([EARLY, LATE])("does not ask the clock of the device: %s", (clock) => {
    const unsent = copy(8, { sent: false, base: at(5) }, clock);
    // Nobody read on: the copy goes on, also when the same page was saved again.
    expect(newestProgress(at(5), unsent)).toBe(unsent);
    expect(newestProgress(at(5, LATE), unsent)).toBe(unsent);
    expect(isUnsent(at(5), unsent)).toBe(true);
    // Read elsewhere, further or not, or finished there.
    for (const other of [at(20), at(2), at(5, undefined, true)]) {
      expect(newestProgress(other, unsent)).toBe(other);
      expect(isUnsent(other, unsent)).toBe(false);
    }
    // One that arrived never comes back.
    const sent = copy(8, { sent: true, base: at(5) }, clock);
    expect(newestProgress(at(3, LATE), sent)?.page).toBe(3);
    expect(newestProgress(at(5, LATE), sent)?.page).toBe(5);
    // But an answer from before it does not hide it.
    expect(newestProgress(at(5), sent)).toBe(sent);
  });
  it("knows its own saves whose answer was lost", () => {
    const c = copy(9, { sent: false, base: at(5), tried: [at(7), at(8)] });
    expect(isUnsent(at(7), c)).toBe(true);
    expect(isUnsent(at(9), c)).toBe(false); // it arrived itself
    expect(isUnsent(at(6), c)).toBe(false);
  });
  it("takes a record at the start for none, as a queued volume has one", () => {
    const c = copy(4, { sent: false, base: null });
    expect(isUnsent(null, c)).toBe(true);
    expect(isUnsent(at(0), c)).toBe(true);
    expect(isUnsent(at(0, undefined, true), c)).toBe(false);
    expect(isUnsent(at(2), c)).toBe(false);
  });
});

describe("two devices and a bad connection", () => {
  let mock: MockClient;
  type How = "ok" | "away" | "lost" | "refused" | "none" | "none, arrived";
  let how: How = "ok";
  // Two server entries for the same server: each has its own copies, like a device.
  const A = { ...DEFAULT_SERVER, id: "a" };
  const B = { ...DEFAULT_SERVER, id: "b" };
  beforeEach(() => {
    localStorage.clear();
    saveServers([A, B]);
    mock = new MockClient();
    how = "ok";
    vi.spyOn(console, "warn").mockImplementation(() => {});
    const proto = Object.getPrototypeOf(clientFor(A));
    vi.spyOn(proto, "getBook").mockImplementation((id) => mock.getBook(String(id)));
    vi.spyOn(proto, "putProgress").mockImplementation(async (id, p) => {
      const way = how;
      if (way === "refused") throw new ApiError(401, "no");
      if (way === "away") throw new TypeError("Failed to fetch");
      if (way !== "none")
        await mock.putProgress(String(id), p as { page: number; completed: boolean });
      if (way === "lost") throw new TypeError("Failed to fetch");
      if (way !== "ok") await new Promise(() => {});
    });
  });
  afterEach(() => vi.restoreAllMocks());
  const record = async () => (await mock.getBook("b1")).progress;
  const open = async (device: typeof A) => {
    const known = { server: await record(), copy: localProgress(device, "b1") };
    return {
      page: newestProgress(known.server, known.copy)?.page,
      async turn(page: number, way: How = "ok") {
        how = way;
        const saved = saveProgress(clientFor(device), device, "b1", page, false, { known });
        await (way.startsWith("none") ? new Promise((r) => setTimeout(r, 0)) : saved);
        how = "ok";
      },
    };
  };

  it("sends what was read without connection, once there is one", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(6, "away");
    await a.turn(7, "refused");
    expect((await record())?.page).toBe(5);
    await resendProgress();
    expect((await record())?.page).toBe(7);
    expect(localProgress(A, "b1")?.sent).toBe(true);
    const put = vi.spyOn(mock, "putProgress");
    await resendProgress();
    expect(put).not.toHaveBeenCalled();
  });
  it("does not take back what another device read since", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(7, "away");
    await (await open(B)).turn(12);
    await resendProgress();
    expect((await record())?.page).toBe(12);
    expect((await open(A)).page).toBe(12);
  });
  it("goes on after a save that arrived although its answer did not", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(6, "lost");
    await a.turn(7, "away");
    await resendProgress();
    expect((await record())?.page).toBe(7);
  });
  it("knows that another device read to a page this one read, if the save was refused", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(7, "refused");
    await a.turn(8, "refused");
    await (await open(B)).turn(7);
    await resendProgress();
    expect((await record())?.page).toBe(7);
  });
  it("sends what was read on without connection from another device's page", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(15, "away");
    await (await open(B)).turn(8);
    const again = await open(A);
    expect(again.page).toBe(8);
    await again.turn(9, "away");
    await resendProgress();
    expect((await record())?.page).toBe(9);
  });
  it("goes on after the tab closed before the answer", async () => {
    await (await open(A)).turn(5);
    await (await open(A)).turn(6, "none, arrived");
    await (await open(A)).turn(7, "away");
    await resendProgress();
    expect((await record())?.page).toBe(7);
    await (await open(A)).turn(8, "none");
    expect((await open(A)).page).toBe(8);
    await resendProgress();
    expect((await record())?.page).toBe(8);
  });
  it("tries again by itself after a while", async () => {
    const a = await open(A);
    await a.turn(5);
    await resendProgress(); // no timer is left from before
    vi.useFakeTimers();
    try {
      await a.turn(6, "away");
      await vi.advanceTimersByTimeAsync(29_000);
      expect((await record())?.page).toBe(5);
      await vi.advanceTimersByTimeAsync(2_000);
      expect((await record())?.page).toBe(6);
    } finally {
      vi.useRealTimers();
    }
  });
  it("sends when the app starts, and when it is shown again", async () => {
    const a = await open(A);
    await a.turn(5, "away");
    watchConnection();
    await vi.waitFor(async () => expect((await record())?.page).toBe(5));
    await a.turn(6, "away");
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.waitFor(async () => expect((await record())?.page).toBe(6));
  });
  it("does not send pages of a book whose pages changed", async () => {
    await (await open(A)).turn(5, "away");
    const key = `mmv.progress.v2.${contentKey(A, "b1")}`;
    localStorage.setItem(key, JSON.stringify({ ...localProgress(A, "b1"), revision: "old" }));
    await resendProgress();
    expect(await record()).toBeNull();
  });

  // Every order of events: nothing but reading replaces what another device read.
  it.each(Array.from({ length: 40 }, (_, seed) => seed))(
    "random events, series %i",
    async (seed) => {
      let state = seed + 1;
      const random = (n: number) => {
        state = (state * 48271) % 2147483647;
        return state % n;
      };
      const pick = <T>(list: readonly T[]) => list[random(list.length)] as T;
      const readers = { a: await open(A), b: await open(B) };
      /** The last page each device turned to, and the server's records each device knows of. */
      const last: { a?: number; b?: number } = {};
      let page = 0;
      let owner: "a" | "b" | undefined;
      const seen = {
        a: new Set<number | undefined>([undefined]),
        b: new Set<number | undefined>([undefined]),
      };
      for (let i = 0; i < 20 && page < 23; i++) {
        const who = pick(["a", "b"] as const);
        const device = who === "a" ? A : B;
        const event = pick(["turn", "turn", "turn", "open", "resend"]);
        const was = (await record())?.page;
        if (event === "turn") {
          const way = pick([
            "ok",
            "ok",
            "away",
            "lost",
            "refused",
            "none",
            "none, arrived",
          ] as const);
          page++; // each page once, so that a record tells who read it
          await readers[who].turn(page, way);
          last[who] = page;
          seen[who].add(page);
          const now = (await record())?.page;
          if (now === page) owner = who;
          else expect(now).toBe(was);
        } else if (event === "open") {
          readers[who] = await open(device);
          expect((await record())?.page).toBe(was);
          // Either what the server has, or this device's last page if nobody read on since.
          if (readers[who].page !== was) {
            expect(readers[who].page).toBe(last[who]);
            expect(owner === who || seen[who].has(was)).toBe(true);
          }
          seen[who].add(was);
        } else {
          await resendProgress();
          const now = (await record())?.page;
          if (now !== was) {
            const by = now === last.a ? "a" : "b";
            expect(now).toBe(last[by]);
            expect(seen[by].has(was)).toBe(true);
            owner = by;
          }
        }
      }
      // In the end a device that nobody read on after has its last page on the server.
      await resendProgress();
      const end = (await record())?.page;
      expect([last.a, last.b]).toContain(end);
    },
  );
});
