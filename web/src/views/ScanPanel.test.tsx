import { render } from "preact";
import { describe, expect, it, vi } from "vitest";
import type { ApiClient, ScanStatus } from "../api/types";
import { formatDuration, ScanPanel } from "./ScanPanel";

const base: ScanStatus = {
  running: true,
  startedAt: "2026-01-01T00:00:00Z",
  finishedAt: null,
  durationMs: 61000,
  seen: 10,
  added: 9,
  updated: 0,
  unchanged: 0,
  removed: 0,
  failed: 1,
  error: null,
};

describe("ScanPanel", () => {
  it("polls while a scan runs and stops when it ends", async () => {
    const states: ScanStatus[] = [
      base,
      { ...base, seen: 20 },
      { ...base, running: false, finishedAt: "2026-01-01T00:02:00Z", durationMs: 120000 },
    ];
    const getScanStatus = vi.fn(async () => states.shift() ?? { ...base, running: false });
    const client = { getScanStatus, startScan: vi.fn() } as unknown as ApiClient;
    const el = document.createElement("div");
    render(<ScanPanel client={client} pollMs={1} />, el);
    await vi.waitFor(() => expect(el.textContent).toContain("走査済み"), { timeout: 2000 });
    // Once the scan has ended it stops asking.
    await new Promise((r) => setTimeout(r, 50));
    expect(getScanStatus).toHaveBeenCalledTimes(3);
    expect(el.textContent).toContain("2分0秒");
  });

  it("formats durations", () => {
    expect(formatDuration(null)).toBe("-");
    expect(formatDuration(4000)).toBe("4秒");
    expect(formatDuration(61000)).toBe("1分1秒");
    expect(formatDuration(3_180_000)).toBe("53分0秒");
    expect(formatDuration(3_900_000)).toBe("1時間5分");
  });
});
