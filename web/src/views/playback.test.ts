import { afterEach, expect, it, vi } from "vitest";
import { contentKey, DEFAULT_SERVER, saveServers } from "../servers";
import { clock, displayMode, PositionWriter, snap, splitPercent } from "./playback";

function positionServer(remote: { trackId: string; seconds: number }) {
  const stored = new Map<string, unknown>();
  return async (url: string, init: RequestInit) => {
    const key = new URL(url, document.baseURI).href;
    if (init.body) stored.set(key, JSON.parse(String(init.body)));
    return Response.json(stored.get(key) ?? { ...remote, revision: "" });
  };
}
afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});
it.each([
  { aFirst: true, trackId: "one", seconds: 1800 },
  { aFirst: false, trackId: "one", seconds: 650 },
  { aFirst: true, trackId: "two", seconds: 4 },
  { aFirst: false, trackId: "two", seconds: 4 },
])(
  "recovers the winning writer across pagehide order and retries $aFirst $trackId $seconds",
  async ({ aFirst, trackId, seconds }) => {
    saveServers([DEFAULT_SERVER]);
    let stored = { trackId: "one", seconds: 0, revision: "" };
    let offline = false;
    const puts: string[] = [];
    vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
      if (init.body) {
        const body = String(init.body);
        puts.push(body);
        if (offline) throw Error("offline");
        const update = JSON.parse(body);
        const same = stored.revision.slice(0, 32) === update.revision.slice(0, 32);
        if (same ? stored.revision < update.revision : stored.revision === update.base)
          stored = { trackId: update.trackId, seconds: update.seconds, revision: update.revision };
      }
      return Response.json(stored);
    });
    const writer = () => new PositionWriter(DEFAULT_SERVER, new AbortController().signal);
    const a = writer(),
      b = writer();
    await Promise.all([a.resume("mix"), b.resume("mix")]);
    await a.save("mix", { trackId: "one", seconds: 12 });
    offline = true;
    const saves = Promise.allSettled([
      a.save("mix", { trackId, seconds }),
      b.save("mix", { trackId: "one", seconds: 7 }),
    ]);
    for (const tab of aFirst ? [a, b] : [b, a]) tab.checkpoint();
    await saves;
    const original = puts.slice(1).sort();
    puts.length = 0;
    await expect(writer().resume("mix")).rejects.toThrow("offline");
    expect(puts.sort()).toEqual(original);
    offline = false;
    puts.length = 0;
    const results = await Promise.all([writer().resume("mix"), writer().resume("mix")]);
    expect(results).toEqual([
      { trackId, seconds },
      { trackId, seconds },
    ]);
    expect(puts.sort()).toEqual([...original, ...original].sort());
    expect(Object.keys(localStorage).filter((k) => k.startsWith("mmv.playback-recovery."))).toEqual(
      [],
    );
    puts.length = 0;
    expect(await writer().resume("mix")).toEqual({ trackId, seconds });
    expect(puts).toEqual([]);
  },
);
it("retries only the failed writer and never sends a mismatched revision", async () => {
  saveServers([DEFAULT_SERVER]);
  const key = contentKey(DEFAULT_SERVER, "mix");
  const prefix = `mmv.playback-recovery.v3.${key}.`;
  const a = { base: "", revision: `${"a".repeat(32)}:000000000002`, trackId: "one", seconds: 650 };
  const b = { ...a, revision: `${"b".repeat(32)}:000000000001`, seconds: 7 };
  const legacy = `mmv.playback-recovery.v2.${key}`;
  localStorage.setItem(prefix + a.revision, JSON.stringify(a));
  localStorage.setItem(prefix + b.revision, JSON.stringify(a));
  localStorage.setItem(legacy, JSON.stringify(b));
  const puts: string[] = [];
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    if (init.body) {
      puts.push(JSON.parse(String(init.body)).revision);
      if (puts.length === 1) return new Response(null, { status: 503 });
    }
    return Response.json(a);
  });
  const resume = () =>
    new PositionWriter(DEFAULT_SERVER, new AbortController().signal).resume("mix");
  await expect(resume()).rejects.toThrow("503");
  expect(localStorage.getItem(prefix + a.revision)).toBe(JSON.stringify(a));
  expect(localStorage.getItem(`${legacy}.ack`)).toBe(JSON.stringify(b.revision));
  expect(await resume()).toEqual({ trackId: "one", seconds: 650 });
  expect(puts).toEqual([a.revision, b.revision, a.revision]);
  expect(localStorage.getItem(prefix + a.revision)).toBeNull();
});
it("keeps the accepted base when overlapping position GETs finish in reverse order", async () => {
  saveServers([DEFAULT_SERVER]);
  const accepted = { trackId: "one", seconds: 12, revision: `${"a".repeat(32)}:000000000001` };
  const other = { trackId: "two", seconds: 99, revision: `${"b".repeat(32)}:000000000001` };
  let release!: (response: Response) => void;
  const delayed = new Promise<Response>((resolve) => {
    release = resolve;
  });
  const fetch = vi
    .fn(async (_url: string, _init: RequestInit) => Response.json(other))
    .mockReturnValueOnce(delayed)
    .mockResolvedValueOnce(Response.json(accepted));
  vi.stubGlobal("fetch", fetch);
  const writer = new PositionWriter(DEFAULT_SERVER, new AbortController().signal);
  const earlier = writer.resume("mix");
  expect(await writer.resume("mix")).toEqual({ trackId: "one", seconds: 12 });
  release(Response.json(other));
  await earlier;
  await expect(writer.save("mix", { trackId: "one", seconds: 17 })).rejects.toThrow(
    "changed elsewhere",
  );
  expect(fetch.mock.calls.map(([, init]) => init.method ?? "GET")).toEqual(["GET", "GET", "PUT"]);
  expect(JSON.parse(String(fetch.mock.calls[2]?.[1].body))).toMatchObject({
    base: accepted.revision,
    trackId: "one",
    seconds: 17,
  });
});
it("does not start a saving session for a read cancelled by the dock", async () => {
  saveServers([DEFAULT_SERVER]);
  vi.stubGlobal("fetch", async () => Response.json({ trackId: "one", seconds: 12, revision: "" }));
  const writer = new PositionWriter(DEFAULT_SERVER, new AbortController().signal);
  await writer.resume("mix", () => false);
  await expect(writer.save("mix", { trackId: "one", seconds: 17 })).rejects.toThrow(
    "Position not loaded",
  );
});
it("does not replay a checkpoint to a different endpoint with identical IDs", async () => {
  const a = { ...DEFAULT_SERVER, baseUrl: "https://example.test/a" };
  const b = { ...a, baseUrl: "https://example.test/b" };
  const pos = { trackId: "one", seconds: 12 };
  const remote = { trackId: "one", seconds: 99 };
  const fetch = vi.fn(positionServer(remote));
  vi.stubGlobal("fetch", fetch);
  saveServers([a]);
  const controller = new AbortController();
  const writer = new PositionWriter(a, controller.signal);
  await writer.resume("mix");
  const saving = writer.save("mix", pos);
  writer.checkpoint();
  controller.abort();
  saveServers([b]);
  fetch.mockClear();
  expect(await new PositionWriter(b, new AbortController().signal).resume("mix")).toEqual(remote);
  expect(fetch.mock.calls.map(([url, init]) => [url, init.method ?? "GET"])).toEqual([
    ["https://example.test/b/api/v1/playback/mix/position", "GET"],
  ]);
  await saving;
  // Returning to A with an equivalent URL must still replay the interrupted PUT.
  const equivalent = { ...a, baseUrl: "https://EXAMPLE.test:443/a/" };
  saveServers([equivalent]);
  fetch.mockClear();
  expect(await new PositionWriter(equivalent, new AbortController().signal).resume("mix")).toEqual(
    pos,
  );
  expect(
    fetch.mock.calls.map(([url, init]) => [
      url,
      init.method ?? "GET",
      init.body && JSON.parse(String(init.body)),
    ]),
  ).toEqual([
    [
      "https://EXAMPLE.test:443/a/api/v1/playback/mix/position",
      "PUT",
      expect.objectContaining({
        ...pos,
        base: "",
        revision: expect.stringMatching(/:000000000001$/),
      }),
    ],
    ["https://EXAMPLE.test:443/a/api/v1/playback/mix/position", "GET", undefined],
  ]);
});
it("does not acknowledge another tab's queued checkpoint", async () => {
  saveServers([DEFAULT_SERVER]);
  const remote = { trackId: "one", seconds: 4 };
  const latest = { trackId: "one", seconds: 17 };
  vi.stubGlobal("fetch", positionServer(remote));
  const a = new PositionWriter(DEFAULT_SERVER, new AbortController().signal);
  const controller = new AbortController();
  const b = new PositionWriter(DEFAULT_SERVER, controller.signal);
  await Promise.all([a.resume("mix"), b.resume("mix")]);
  const first = a.save("mix", remote);
  a.checkpoint();
  const second = b.save("mix", remote);
  void b.save("mix", latest);
  b.checkpoint();
  controller.abort();
  await Promise.all([first, second]);
  expect(
    await new PositionWriter(DEFAULT_SERVER, new AbortController().signal).resume("mix"),
  ).toEqual(latest);
});
it.each([200, 404])(
  "adopts the newer remote track after replay (%i) without retrying",
  async (status) => {
    saveServers([DEFAULT_SERVER]);
    const initial = { trackId: "one", seconds: 1, revision: `${"a".repeat(32)}:000000000001` };
    const latest = { trackId: "two", seconds: 99, revision: `${"b".repeat(32)}:000000000001` };
    const fetch = vi
      .fn(async (_url: string, _init: RequestInit) => Response.json(latest))
      .mockResolvedValueOnce(Response.json(initial))
      .mockResolvedValueOnce(Response.json(initial))
      .mockResolvedValueOnce(Response.json(latest, { status }));
    vi.stubGlobal("fetch", fetch);
    const controller = new AbortController();
    const old = new PositionWriter(DEFAULT_SERVER, controller.signal);
    await old.resume("mix");
    const sent = old.save("mix", { trackId: "one", seconds: 12 });
    old.checkpoint();
    controller.abort();
    await sent;
    for (let i = 0; i < 2; i++)
      expect(
        await new PositionWriter(DEFAULT_SERVER, new AbortController().signal).resume("mix"),
      ).toEqual({ trackId: "two", seconds: 99 });
    expect(fetch.mock.calls.map(([, init]) => init.method ?? "GET")).toEqual([
      "GET",
      "PUT",
      "PUT",
      "GET",
      "GET",
    ]);
    expect(fetch.mock.calls[2]?.[1].body).toBe(fetch.mock.calls[1]?.[1].body);
    expect(JSON.parse(String(fetch.mock.calls[2]?.[1].body)).base).toBe(initial.revision);
  },
);
it("discards unscoped recovery data without a PUT", async () => {
  const key = "mmv.playback-recovery.self/mix";
  localStorage.setItem(key, JSON.stringify({ trackId: "one", seconds: 12 }));
  const fetch = vi.fn(async (_url: string, _init: RequestInit) =>
    Response.json({ trackId: "one", seconds: 99 }),
  );
  vi.stubGlobal("fetch", fetch);
  saveServers([DEFAULT_SERVER]);
  expect(
    (await new PositionWriter(DEFAULT_SERVER, new AbortController().signal).resume("mix")).seconds,
  ).toBe(99);
  expect(fetch.mock.calls.map(([, init]) => init.method ?? "GET")).toEqual(["GET"]);
  expect(localStorage.getItem(key)).toBeNull();
});
it("keeps both panes visible", () => {
  expect([0, 50, 90].map(splitPercent)).toEqual([25, 50, 75]);
});
it("snaps to the closest corner", () => {
  expect(
    [
      [5, 5],
      [90, 5],
      [5, 90],
      [90, 90],
    ].map(([x, y]) => snap(x ?? 0, y ?? 0, 100, 100)),
  ).toEqual(["left-top", "right-top", "left-bottom", "right-bottom"]);
});
it("collapses audio and keeps split inside the reader", () => {
  expect(displayMode("float", false, true)).toBe("bar");
  expect(displayMode("split", true, false)).toBe("bar");
  expect(displayMode("split", true, true)).toBe("split");
  expect(clock(65.7)).toBe("1:05");
});

it("provides a generated silent playback work in mock mode", async () => {
  vi.stubEnv("MODE", "mock");
  vi.resetModules();
  const { clientFor, DEFAULT_SERVER } = await import("../servers");
  vi.unstubAllEnvs();
  const client = clientFor(DEFAULT_SERVER);
  const [work] = await client.listPlayback();
  if (!work) throw Error("missing demo work");
  const track = work.tracks[0];
  if (!track) throw Error("missing demo track");
  expect(await client.playbackUrl(work.id, track.id)).toMatch(/^data:audio\/wav/);
  const pos = { trackId: track.id, seconds: 1 };
  const revision = `${"a".repeat(32)}:000000000001`;
  await client.putPlaybackPosition(work.id, { ...pos, revision, base: "" });
  expect(await client.playbackPosition(work.id)).toEqual({ ...pos, revision });
});
