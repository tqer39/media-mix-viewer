import { expect, it, vi } from "vitest";
import { clock, displayMode, snap, splitPercent } from "./playback";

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
