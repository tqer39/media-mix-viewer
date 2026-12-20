import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import type { ApiClient, ScanStatus } from "../api/types";
import { EmptyLibrary } from "./Empty";

const root = document.createElement("div");
afterEach(() => render(null, root));
const base: ScanStatus = {
  running: false,
  startedAt: null,
  finishedAt: null,
  durationMs: null,
  seen: 0,
  added: 0,
  updated: 0,
  unchanged: 0,
  removed: 0,
  failed: 0,
  error: null,
};
function client(status: Partial<ScanStatus>, startScan = vi.fn()) {
  return { getScanStatus: async () => ({ ...base, ...status }), startScan } as unknown as ApiClient;
}
const links = () => Array.from(root.querySelectorAll("a")).map((a) => a.textContent);

it("starts the first scan and reloads the list when it ends", async () => {
  let running = false;
  const startScan = vi.fn(async () => {
    running = true;
  });
  const scanned = vi.fn();
  const c = {
    getScanStatus: async () => {
      const status = { ...base, running, canScan: true, admin: true };
      if (running) running = false;
      return status;
    },
    startScan,
  } as unknown as ApiClient;
  render(<EmptyLibrary client={c} serverId="self" baseUrl="" onScanned={scanned} />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("まだ走査していません"));
  expect(links()).toEqual(["置き場を確認", "漫画を取り込む"]);
  (root.querySelector("button.primary") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(startScan).toHaveBeenCalled());
  await vi.waitFor(() => expect(scanned).toHaveBeenCalledOnce(), { timeout: 3000 });
});

it("asks a viewer to contact the administrator", async () => {
  render(
    <EmptyLibrary
      client={client({ startedAt: "2026-01-01T00:00:00Z", canScan: false })}
      serverId="self"
      baseUrl=""
      onScanned={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("漫画が見つかりませんでした"));
  expect(root.textContent).toContain("管理者に依頼してください");
  expect(root.querySelector("button")).toBeNull();
  expect(links()).toEqual([]);
});

it("does not suggest an administrator token over plain HTTP", async () => {
  render(
    <EmptyLibrary
      client={client({ canScan: false })}
      serverId="self"
      baseUrl="http://viewer.example.test"
      onScanned={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("HTTPS にする必要があります"));
  expect(root.textContent).not.toContain("MMV_ADMIN_TOKEN");
});

it("reloads the list when an accepted scan is already over at the next check", async () => {
  const scanned = vi.fn();
  let started = false;
  const c = {
    getScanStatus: async () => ({
      ...base,
      canScan: true,
      admin: true,
      startedAt: started ? "2026-01-01T00:00:00Z" : null,
    }),
    startScan: vi.fn(async () => {
      started = true;
    }),
  } as unknown as ApiClient;
  render(<EmptyLibrary client={c} serverId="self" baseUrl="" onScanned={scanned} />, root);
  await vi.waitFor(() => expect(root.querySelector("button.primary")).toBeTruthy());
  (root.querySelector("button.primary") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(scanned).toHaveBeenCalledOnce());
});

it("reports a failed scan instead of an empty result and offers to scan again", async () => {
  const startScan = vi.fn(async () => {});
  render(
    <EmptyLibrary
      client={client(
        { startedAt: "2026-01-01T00:00:00Z", error: "open /private/path: denied", canScan: true },
        startScan,
      )}
      serverId="self"
      baseUrl=""
      onScanned={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("前回の走査は失敗しました"));
  expect(root.textContent).not.toContain("見つかりませんでした");
  expect(root.textContent).not.toContain("/private/path");
  (root.querySelector("button.primary") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(startScan).toHaveBeenCalled());
});

it("offers to reload the status when checking it fails", async () => {
  let fail = true;
  const c = {
    getScanStatus: async () => {
      if (fail) throw new TypeError("Failed to fetch");
      return { ...base, canScan: false };
    },
  } as unknown as ApiClient;
  render(<EmptyLibrary client={c} serverId="self" baseUrl="" onScanned={() => {}} />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("状態を再読み込み"));
  fail = false;
  (root.querySelector("button") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(root.textContent).toContain("管理者に依頼してください"));
  expect(root.textContent).not.toContain("状態を再読み込み");
});

it("links storage and import of this connection", async () => {
  render(
    <EmptyLibrary
      client={client({ admin: true, canScan: true })}
      serverId="a/b"
      baseUrl=""
      onScanned={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelectorAll(".actions a")).toHaveLength(2));
  expect(
    Array.from(root.querySelectorAll(".actions a")).map((a) => a.getAttribute("href")),
  ).toEqual(["#/admin?server=a%2Fb&focus=mounts", "#/admin?server=a%2Fb&focus=upload"]);
});

it("keeps a refused scan start visible after the next status check", async () => {
  const { ApiError } = await import("../api/types");
  const c = {
    getScanStatus: async () => ({ ...base, canScan: true, admin: false }),
    startScan: vi.fn(async () => {
      throw new ApiError(503, "POST /api/v1/scan: 503");
    }),
  } as unknown as ApiClient;
  render(<EmptyLibrary client={c} serverId="self" baseUrl="" onScanned={() => {}} />, root);
  await vi.waitFor(() => expect(root.querySelector("button.primary")).toBeTruthy());
  (root.querySelector("button.primary") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(root.textContent).toContain("走査を開始できませんでした"));
  // One message, without the raw request line.
  expect(root.querySelectorAll('[role="alert"]')).toHaveLength(1);
  expect(root.textContent).toContain("HTTP 503");
  expect(root.textContent).not.toContain("/api/v1/scan");
  // The status check that follows the attempt succeeds; the failure stays.
  await new Promise((resolve) => setTimeout(resolve, 30));
  expect(root.textContent).toContain("走査を開始できませんでした");
  expect(root.textContent).toContain("まだ走査していません");
});
