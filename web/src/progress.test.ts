import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { ApiError, type BookDetail, type Progress } from "./api/types";
import {
  choose,
  isUnsent,
  type LocalProgress,
  localProgress,
  newestProgress,
  resendProgress,
  saveProgress,
  startPage,
  watchConnection,
} from "./progress";
import { clientFor, contentKey, DEFAULT_SERVER, saveServers, serversChanged } from "./servers";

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

const at = (page: number, updatedAt = "2026-01-01T00:00:00Z", completed = false) => ({
  page,
  completed,
  updatedAt,
});

// The time in `base` is the server's; the one of the device is only shown.
describe("the copy on this device and the server's record", () => {
  const copy = (page: number, more: Partial<LocalProgress>, updatedAt?: string) => ({
    ...at(page, updatedAt),
    id: "x",
    ...more,
  });
  const EARLY = "1990-01-01T00:00:00Z";
  const LATE = "2999-01-01T00:00:00Z";
  it.each([EARLY, LATE])("does not ask the clock of the device: %s", (clock) => {
    const unsent = copy(8, { sent: false, base: at(5) }, clock);
    expect(newestProgress(at(5), unsent)).toBe(unsent);
    expect(isUnsent(at(5), unsent)).toBe(true);
    // Read elsewhere: further or not, finished, or back at the same page.
    for (const other of [at(20), at(2), at(5, undefined, true), at(5, LATE), at(5, EARLY)]) {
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
  it("sends nothing by itself when in doubt", () => {
    expect(isUnsent(null, copy(4, { sent: false, base: null }))).toBe(true);
    for (const more of [
      { base: null },
      { base: at(0, "") }, // the time is not known
      { base: at(0), other: true as const }, // seen to differ before
      {},
    ])
      expect(isUnsent(at(0), copy(4, { sent: false, ...more }))).toBe(false);
    expect(isUnsent(at(0), copy(4, { base: at(0) }))).toBe(false); // an older version
  });
  it("offers what was read here, also to the end", () => {
    const on = (server: Progress, c: LocalProgress) => choose({ server, copy: c });
    const unsent = { sent: false, base: at(9) };
    expect(on(at(12), copy(15, unsent))).toMatchObject({ both: true, pages: [12, 12, 15] });
    expect(on(at(23, LATE, true), copy(4, unsent))).toMatchObject({ both: true, pages: [4] });
    const end = { ...copy(23, unsent, LATE), completed: true };
    expect(on(at(12), end)).toMatchObject({ saved: at(12), finished: 23 });
    // An older version, whatever its clock said.
    for (const clock of [EARLY, LATE])
      expect(on(at(12), at(23, clock, true))).toMatchObject({ saved: at(12), finished: 23 });
    expect(on(at(23, LATE, true), end)).toMatchObject({ both: false, pages: [] });
    expect(on(at(9), end)).toMatchObject({ saved: end, unsent: true, both: false });
  });
});

describe("two devices and a bad connection", () => {
  type How = "ok" | "away" | "lost" | "refused" | "none" | "none, arrived";
  let how: How = "ok";
  /** A server that does not answer a save with its record. */
  let older = false;
  // Two server entries for the same server: each has its own copies, like a device.
  const A = { ...DEFAULT_SERVER, id: "a", baseUrl: "https://a.example.test" };
  const B = { ...DEFAULT_SERVER, id: "b", baseUrl: "https://b.example.test" };
  type Client = { baseUrl: string };
  let book: BookDetail;
  let server: Progress | null;
  let clock: number;
  const write = (page: number, completed = false) => {
    server = at(page, `write ${++clock}`, completed);
  };
  const onPut = vi.fn<(from: string, page: number, completed: boolean) => void>();
  /** May delay the answer, fail, or answer with another record. */
  const onGet = vi.fn<(from: Client) => Promise<Progress | undefined> | undefined>();
  const settle = () => vi.advanceTimersByTimeAsync(0);
  beforeEach(async () => {
    localStorage.clear();
    saveServers([A, B]);
    book = await new MockClient().getBook("b1");
    server = null;
    clock = 0;
    how = "ok";
    older = false;
    onPut.mockReset();
    onGet.mockReset();
    vi.useFakeTimers();
    vi.spyOn(console, "warn").mockImplementation(() => {});
    const proto = Object.getPrototypeOf(clientFor(A));
    vi.spyOn(proto, "getBook").mockImplementation(async function (this: unknown) {
      const answer = { ...book, progress: server };
      const other = await onGet(this as Client);
      return other ? { ...answer, progress: other } : answer;
    });
    vi.spyOn(proto, "putProgress").mockImplementation(async function (this: unknown, _, p) {
      const way = how;
      const { page, completed } = p as Progress;
      if (way === "refused") throw new ApiError(401, "no");
      if (way === "away") throw new TypeError("Failed to fetch");
      if (way !== "none") {
        onPut((this as Client).baseUrl, page, completed);
        write(page, completed);
      }
      const record = older ? undefined : (server ?? undefined);
      if (way === "lost") throw new TypeError("Failed to fetch");
      if (way !== "ok") await new Promise(() => {});
      return record;
    });
  });
  afterEach(async () => {
    // Nothing is left on its way, and no timer of the module either.
    onGet.mockReset();
    how = "ok";
    localStorage.clear();
    await vi.advanceTimersByTimeAsync(60_000);
    await resendProgress();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });
  const open = async (device: typeof A) => {
    await settle();
    const known = { server, copy: localProgress(device, "b1") };
    return {
      page: choose(known).saved?.page,
      async turn(page: number, way: How = "ok", completed = false) {
        how = way;
        void saveProgress(clientFor(device), device, "b1", page, completed, { known });
        how = "ok";
        await settle();
      },
    };
  };

  it("sends what was read without connection, once there is one", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(6, "away");
    await a.turn(7, "refused");
    expect(server?.page).toBe(5);
    await resendProgress();
    expect(server?.page).toBe(7);
    expect(localProgress(A, "b1")?.sent).toBe(true);
    onPut.mockClear();
    await resendProgress();
    expect(onPut).not.toHaveBeenCalled();
  });
  it("goes on after what arrived meanwhile", async () => {
    const a = await open(A);
    void a.turn(5);
    void a.turn(6);
    await a.turn(7, "away");
    await resendProgress();
    expect(server?.page).toBe(7);
    // An older server is asked for the time: read on while that answer is on its way.
    older = true;
    let answer = () => {};
    onGet.mockReturnValueOnce(new Promise((resolve) => (answer = () => resolve(undefined))));
    await a.turn(8);
    await a.turn(9, "away");
    await resendProgress(); // not yet
    expect(server?.page).toBe(8);
    expect(localProgress(A, "b1")?.other).toBeUndefined();
    answer();
    await settle();
    await resendProgress();
    expect(server?.page).toBe(9);
  });
  it("asks nothing after a save, unless the server is an older one", async () => {
    const a = await open(A);
    for (const page of [1, 2, 3]) await a.turn(page);
    expect(onPut).toHaveBeenCalledTimes(3);
    expect(onGet).not.toHaveBeenCalled();
    expect(localProgress(A, "b1")?.record).toEqual(server);
    older = true;
    await a.turn(4);
    expect(onGet).toHaveBeenCalledTimes(1);
    expect(localProgress(A, "b1")?.record).toEqual(server);
  });
  it("does not take the record of another device for its own when an answer is late", async () => {
    older = true;
    const a = await open(A);
    onGet.mockImplementationOnce(async () => {
      write(20);
      return server ?? undefined;
    });
    await a.turn(11);
    await a.turn(12, "away");
    await resendProgress();
    expect(server?.page).toBe(20);
  });
  it("nor one at the page it read to itself", async () => {
    const a = await open(A);
    await a.turn(7, "away");
    write(7);
    await resendProgress();
    await a.turn(8, "away");
    await resendProgress();
    expect(server?.page).toBe(7);
    expect(choose({ server, copy: localProgress(A, "b1") }).pages).toContain(8);
  });
  it("keeps to the later save when answers come in another order", async () => {
    const a = await open(A);
    const answers: ((p: Progress) => void)[] = [];
    const proto = Object.getPrototypeOf(clientFor(A));
    for (let i = 0; i < 2; i++)
      vi.mocked(proto.putProgress).mockImplementationOnce(
        () => new Promise((resolve) => answers.push(resolve)),
      );
    await a.turn(5);
    await a.turn(6);
    await a.turn(7, "away");
    write(5);
    const five = server as Progress;
    write(6);
    answers[1]?.(server as Progress);
    await settle();
    answers[0]?.(five);
    await settle();
    await resendProgress();
    expect(server?.page).toBe(7);
  });
  it("does not take back what another device read since", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(7, "away");
    await (await open(B)).turn(12);
    await resendProgress();
    expect(server?.page).toBe(12);
    expect((await open(A)).page).toBe(12);
  });
  it("leaves a finished book finished again elsewhere", async () => {
    write(23, true);
    await (await open(A)).turn(4, "away");
    const b = await open(B);
    await b.turn(0);
    await b.turn(23, "ok", true);
    await resendProgress();
    expect(server).toMatchObject({ page: 23, completed: true });
  });
  it("never sends a copy once found to differ, whatever comes after", async () => {
    write(9);
    const a = await open(A);
    await a.turn(11, "away");
    await a.turn(15, "away");
    const b = await open(B);
    await b.turn(19);
    await resendProgress();
    onGet.mockClear();
    for (const page of [23, 11, 9]) {
      await b.turn(page);
      onPut.mockClear();
      await resendProgress();
      expect(server?.page).toBe(page);
      expect(onPut).not.toHaveBeenCalled();
    }
    expect(onGet.mock.calls.every(([c]) => c.baseUrl === B.baseUrl)).toBe(true); // not asked again
    expect(choose({ server, copy: localProgress(A, "b1") }).pages).toContain(15);
    // Nor what is read on from it, until something arrives.
    await a.turn(16, "away");
    onGet.mockClear();
    await resendProgress();
    expect(onGet).not.toHaveBeenCalled();
    await a.turn(17);
    await a.turn(18, "away");
    await resendProgress();
    expect(server?.page).toBe(18);
  });
  it("leaves it to the reader when an arrived save had no answer and was read on from", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(6, "lost");
    await a.turn(7, "away");
    await resendProgress();
    expect(server?.page).toBe(6); // maybe of another device
    expect(choose({ server, copy: localProgress(A, "b1") }).pages).toContain(7);
  });
  it("goes on after the tab closed before the answer", async () => {
    await (await open(A)).turn(5);
    await (await open(A)).turn(6, "none, arrived");
    await (await open(A)).turn(7, "away");
    await resendProgress();
    expect(server?.page).toBe(7);
    await (await open(A)).turn(8, "none");
    expect((await open(A)).page).toBe(8);
    await vi.advanceTimersByTimeAsync(50_000); // given up after 15 s, tried again after 30
    expect(server?.page).toBe(8);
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
    expect(server?.page).toBe(9);
  });
  it("tries again by itself after a while", async () => {
    const a = await open(A);
    await a.turn(5);
    await a.turn(6, "away");
    await vi.advanceTimersByTimeAsync(29_000);
    expect(server?.page).toBe(5);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(server?.page).toBe(6);
  });
  it("sends when the app starts, when it is shown again, and for changed servers", async () => {
    const a = await open(A);
    await a.turn(5, "away");
    watchConnection();
    await settle();
    expect(server?.page).toBe(5);
    let page = 5;
    for (const [target, type] of [
      [document, "visibilitychange"],
      [window, "online"],
      [window, serversChanged],
    ] as const) {
      await a.turn(++page, "away");
      target.dispatchEvent(new Event(type));
      await settle();
      expect(server?.page).toBe(page);
    }
  });
  it("does not send pages of a book whose pages changed", async () => {
    await (await open(A)).turn(5, "away");
    const key = `mmv.progress.v2.${contentKey(A, "b1")}`;
    localStorage.setItem(key, JSON.stringify({ ...localProgress(A, "b1"), revision: "old" }));
    await resendProgress();
    expect(server).toBeNull();
  });
  it("sends to the server a book was read on, and to no other", async () => {
    await (await open(B)).turn(5, "away");
    saveServers([A]);
    await resendProgress();
    await settle();
    expect(onGet).not.toHaveBeenCalled();
    expect(server).toBeNull();
    // The same entry with another address is another server.
    saveServers([A, { ...B, baseUrl: "https://c.example.test" }]);
    await resendProgress();
    expect(onGet).not.toHaveBeenCalled();
    saveServers([A, B]);
    await resendProgress();
    expect(onPut.mock.calls).toEqual([[B.baseUrl, 5, false]]);
  });
  it("asks with a client of its own, and gives way to what is read meanwhile", async () => {
    const a = await open(A);
    await a.turn(5, "away");
    let answer = () => {};
    onGet.mockReturnValueOnce(new Promise((resolve) => (answer = () => resolve(undefined))));
    const sending = resendProgress();
    await settle();
    expect(onGet.mock.calls[0]?.[0]).not.toBe(clientFor(A));
    await a.turn(6);
    answer();
    await sending;
    expect(onPut.mock.calls.map(([, page]) => page)).toEqual([6]);
    expect(localProgress(A, "b1")).toMatchObject({ page: 6, sent: true });
    expect(localProgress(A, "b1")?.other).toBeUndefined();
  });
  it("gives a check without an answer up after 15 seconds", async () => {
    await (await open(A)).turn(5, "away");
    onGet.mockReturnValueOnce(new Promise(() => {}));
    void resendProgress();
    await vi.advanceTimersByTimeAsync(14_000);
    void resendProgress();
    expect(onGet).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(2_000);
    void resendProgress();
    await settle();
    expect(server?.page).toBe(5);
  });
  it.each([
    ["away", new TypeError("Failed to fetch")],
    ["refusing", new ApiError(401, "no")],
  ])("asks a server that is %s for one book only", async (_, error) => {
    for (const device of [A, B])
      for (const id of ["b1", "b2", "b3"]) {
        how = "away";
        await saveProgress(clientFor(device), device, id, 5, false);
        how = "ok";
      }
    onGet.mockImplementation(async (c) => {
      if (c.baseUrl === A.baseUrl) throw error;
      return undefined;
    });
    await resendProgress();
    const asked = onGet.mock.calls.map(([c]) => c.baseUrl);
    expect(asked.filter((url) => url === A.baseUrl)).toHaveLength(1);
    expect(onPut.mock.calls.filter(([url]) => url === B.baseUrl).length).toBeGreaterThan(0);
  });

  const randomly = (seed: number) => {
    let state = seed * 7919 + 1;
    const random = (n: number) => {
      state = (state * 48271) % 2147483647;
      return state % n;
    };
    return { random, pick: <T>(list: readonly T[]) => list[random(list.length)] as T };
  };
  const offline = () => Promise.reject(new TypeError("Failed to fetch"));

  // One device only: whatever fails in between, its last page gets there by itself. Not so
  // where a save arrived without its answer: that could be the one of another device.
  it.each(Array.from({ length: 200 }, (_, seed) => seed))(
    "one device and a bad connection, series %i",
    async (seed) => {
      const { random, pick } = randomly(seed);
      let reader = await open(A);
      let last: { page: number; completed: boolean } | undefined;
      const story: string[] = [];
      let cut = false;
      onGet.mockImplementation(async () => (cut || random(3) === 0 ? offline() : undefined));
      for (let i = 0; i < 20; i++) {
        const event = pick(["turn", "turn", "turn", "finish", "open", "check", "wait"]);
        if (event === "turn" || event === "finish") {
          const way = pick(["ok", "ok", "away", "away", "refused", "none"] as const);
          const completed = event === "finish";
          last = { page: completed ? 23 : random(6), completed };
          story.push(`${last.page}${completed ? " end" : ""} ${way}`);
          await reader.turn(last.page, way, completed);
        } else if (event === "open") {
          story.push("opens");
          reader = await open(A);
        } else {
          how = pick(["ok", "away"] as const);
          cut = how === "away";
          story.push(`${event} ${how}`);
          if (event === "wait") await vi.advanceTimersByTimeAsync(20_000);
          else await resendProgress();
          await settle();
          how = "ok";
          cut = false;
        }
      }
      onGet.mockReset(); // connected, for good
      await vi.advanceTimersByTimeAsync(20_000);
      await resendProgress();
      await settle();
      if (last) expect(server, story.join(", ")).toMatchObject(last);
    },
  );

  // Every order of events, on pages read once, again and to the end:
  // 1. a record another device made is replaced only by the hand of someone who could see it;
  // 2. what was read last on a device is on the server, or offered there.
  it.each(Array.from({ length: 300 }, (_, seed) => seed))(
    "random events, series %i",
    async (seed) => {
      const { random, pick } = randomly(seed);
      older = seed % 3 === 0;
      const devices = { a: A, b: B };
      type Name = keyof typeof devices;
      const readers = { a: await open(A), b: await open(B) };
      /** The last page turned to on each device, and whether the server got it. */
      const last: Partial<Record<Name, { page: number; completed: boolean; arrived: boolean }>> =
        {};
      const seen = { a: 0, b: 0 };
      let writer: Name | undefined;
      let turning: Name | undefined;
      const story: string[] = [];
      onPut.mockImplementation((from) => {
        const who = from === A.baseUrl ? "a" : "b";
        if (turning !== who && writer !== who && clock > seen[who])
          throw new Error(`replaced by itself: ${story.join(", ")}`);
        writer = who;
        seen[who] = clock + 1;
      });
      const kept = (who: Name) => {
        const l = last[who];
        if (!l || l.arrived || (server?.page === l.page && server.completed === l.completed))
          return;
        const c = choose({ server, copy: localProgress(devices[who], "b1") });
        const own = c.saved?.page === l.page && c.saved.completed === l.completed;
        const offered = l.completed ? c.finished === l.page : c.pages.includes(l.page);
        if (!own && !offered) throw new Error(`lost on ${who}: ${story.join(", ")}`);
      };
      const failed: unknown[] = [];
      const check = (f: () => void) => {
        try {
          f();
        } catch (err) {
          failed.push(err);
        }
      };
      // The server was seen to have it, whoever sent it.
      let connected = false;
      onGet.mockImplementation(async ({ baseUrl }) => {
        if (!connected && random(4) === 0) return offline();
        const l = last[baseUrl === A.baseUrl ? "a" : "b"];
        if (l && server?.page === l.page && server.completed === l.completed) l.arrived = true;
        return undefined;
      });
      const rule = onPut.getMockImplementation();
      onPut.mockImplementation((from, page, completed) => {
        check(() => rule?.(from, page, completed));
        const l = last[from === A.baseUrl ? "a" : "b"];
        if (l?.page === page && l.completed === completed) l.arrived = true;
      });
      for (let i = 0; i < 25; i++) {
        const who = pick(["a", "b"] as const);
        const event = pick(["turn", "turn", "turn", "finish", "open", "check", "check", "wait"]);
        if (event === "turn" || event === "finish") {
          const way = pick([
            "ok",
            "ok",
            "away",
            "away",
            "lost",
            "refused",
            "none",
            "none, arrived",
          ]);
          const completed = event === "finish";
          const page = completed ? 23 : random(6); // few pages, so that they come again
          story.push(`${who} ${page}${completed ? " end" : ""} ${way}`);
          last[who] = { page, completed, arrived: false };
          turning = who;
          await readers[who].turn(page, way as How, completed);
          turning = undefined;
        } else if (event === "open") {
          story.push(`${who} opens`);
          await settle();
          check(() => kept(who));
          readers[who] = await open(devices[who]);
          seen[who] = clock;
        } else if (event === "wait") {
          story.push("a while");
          await vi.advanceTimersByTimeAsync(20_000);
        } else {
          how = pick(["ok", "ok", "away", "lost"] as const);
          story.push(`check ${how}`);
          await resendProgress();
          how = "ok";
          await settle();
        }
      }
      connected = true;
      await vi.advanceTimersByTimeAsync(20_000);
      for (let i = 0; i < 3; i++) await resendProgress();
      await settle();
      check(() => kept("a"));
      check(() => kept("b"));
      expect(failed).toEqual([]);
    },
  );
});
