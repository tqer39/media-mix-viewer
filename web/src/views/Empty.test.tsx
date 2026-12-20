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
  render(<EmptyLibrary client={c} baseUrl="" onScanned={scanned} />, root);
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
      baseUrl="http://viewer.example.test"
      onScanned={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("HTTPS にする必要があります"));
  expect(root.textContent).not.toContain("MMV_ADMIN_TOKEN");
});
