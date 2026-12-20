import { afterEach, expect, it, vi } from "vitest";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { clock, displayMode, PositionWriter, snap, splitPercent } from "./playback";

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});
it("does not replay a checkpoint to a different endpoint with identical IDs", async () => {
  const a = { ...DEFAULT_SERVER, baseUrl: "https://example.test/a" };
  const b = { ...a, baseUrl: "https://example.test/b" };
  const pos = { trackId: "one", seconds: 12 };
  const remote = { trackId: "one", seconds: 99 };
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => Response.json(remote));
  vi.stubGlobal("fetch", fetch);
  saveServers([a]);
  const controller = new AbortController();
  const writer = new PositionWriter(a, controller.signal);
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
    fetch.mock.calls.map(([url, init]) => [url, init.method, JSON.parse(String(init.body))]),
  ).toEqual([["https://EXAMPLE.test:443/a/api/v1/playback/mix/position", "PUT", pos]]);
});
it("does not acknowledge another tab's queued checkpoint", async () => {
  saveServers([DEFAULT_SERVER]);
  const remote = { trackId: "one", seconds: 4 };
  const latest = { trackId: "one", seconds: 17 };
  vi.stubGlobal("fetch", async () => Response.json(remote));
  const a = new PositionWriter(DEFAULT_SERVER, new AbortController().signal);
  const controller = new AbortController();
  const b = new PositionWriter(DEFAULT_SERVER, controller.signal);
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
  await client.putPlaybackPosition(work.id, pos);
  expect(await client.playbackPosition(work.id)).toEqual(pos);
});
