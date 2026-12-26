import { render } from "preact";
import { describe, expect, it, vi } from "vitest";
import { type ApiClient, ApiError, type ScanStatus } from "../api/types";
import { formatDuration, ScanPanel } from "./ScanPanel";
import { uploadProblem } from "./Upload";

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
    render(<ScanPanel serverId="self" client={client} pollMs={1} />, el);
    await vi.waitFor(() => expect(el.textContent).toContain("走査済み"), { timeout: 2000 });
    // Once the scan has ended it stops asking.
    await new Promise((r) => setTimeout(r, 50));
    expect(getScanStatus).toHaveBeenCalledTimes(3);
    expect(el.textContent).toContain("2分0秒");
    // Unmount before the environment is torn down, so no effect runs afterwards.
    render(null, el);
  });

  it("formats durations", () => {
    expect(formatDuration(null)).toBe("-");
    expect(formatDuration(4000)).toBe("4秒");
    expect(formatDuration(61000)).toBe("1分1秒");
    expect(formatDuration(3_180_000)).toBe("53分0秒");
    expect(formatDuration(3_900_000)).toBe("1時間5分");
  });
});

it("shows free space and registration only to administrators", async () => {
  const el = document.createElement("div");
  let enabled = false;
  const listMounts = vi.fn(async () => [
    { id: "extra", name: "別冊", writable: true, enabled, freeBytes: 2 ** 31 },
    { id: "backup", name: "予備", enabled: false, freeBytes: null },
  ]);
  const registerMount = vi.fn(async (_id: string, next: boolean) => {
    enabled = next;
  });
  const startScan = vi.fn();
  const client = (admin: boolean) =>
    ({
      getScanStatus: async () => ({ ...base, running: false, admin, canScan: admin }),
      uploads: {},
      listMounts,
      registerMount,
      startScan,
    }) as unknown as ApiClient;
  render(<ScanPanel serverId="self" client={client(false)} />, el);
  await vi.waitFor(() => expect(el.textContent).toContain("走査済み"));
  expect(el.textContent).toContain("走査・置き場の登録・漫画の取り込みは管理者に依頼してください");
  expect(listMounts).not.toHaveBeenCalled();
  expect(el.querySelector(".scan-stats")?.closest("[hidden]")).toBeTruthy();
  expect(el.querySelector("button")).toBeNull();
  render(<ScanPanel serverId="self" client={client(true)} />, el);
  await vi.waitFor(() => expect(el.textContent).toContain("空き 2 GiB"));
  expect(el.textContent).toContain("空き容量を取得できません");
  const button = (text: string) =>
    Array.from(el.querySelectorAll("button")).find((b) => b.textContent === text);
  expect(button("登録")?.getAttribute("aria-label")).toContain("別冊（extra）");
  expect(el.querySelector(".upload")).toBeNull();
  expect(el.textContent).toContain("取り込み先がありません");
  expect(el.textContent).not.toContain("閲覧用で接続しています");
  button("登録")?.click();
  await vi.waitFor(() => expect(button("登録を解除")).toBeDefined());
  expect(el.textContent).not.toContain("取り込み先がありません");
  expect(el.querySelector(".upload select")?.textContent).toContain("別冊");
  expect(el.querySelector(".upload select")?.textContent).not.toContain("予備");
  const input = el.querySelector(".upload input");
  const calls = listMounts.mock.calls.length;
  button("空き容量を更新")?.click();
  await vi.waitFor(() => expect(listMounts.mock.calls.length).toBeGreaterThan(calls));
  expect(el.querySelector(".upload input")).toBe(input);
  expect(registerMount).toHaveBeenCalledWith("extra", true);
  expect(button("この置き場を走査")?.getAttribute("aria-label")).toContain("別冊（extra）");
  button("この置き場を走査")?.click();
  await vi.waitFor(() => expect(startScan).toHaveBeenCalledWith("extra"));
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  try {
    button("一覧を作り直す")?.click();
    expect(startScan).toHaveBeenCalledTimes(1);
    button("一覧を作り直す")?.click();
    await vi.waitFor(() => expect(startScan).toHaveBeenCalledWith("extra", true));
  } finally {
    confirm.mockRestore();
  }
  render(null, el);
});

it("lists books whose page edit is unfinished", async () => {
  const el = document.createElement("div");
  const client = {
    getScanStatus: async () => ({
      ...base,
      running: false,
      admin: true,
      pageEditIssues: [
        { bookId: "a", title: "見本", mount: "編集用", kind: "files", reason: "理由A" },
        { bookId: "b", title: "", mount: "", kind: "row", reason: "理由B" },
      ],
    }),
    listMounts: async () => [],
  } as unknown as ApiClient;
  render(<ScanPanel serverId="self" client={client} />, el);
  await vi.waitFor(() => expect(el.querySelectorAll("[role=alert] li")).toHaveLength(2));
  const items = Array.from(el.querySelectorAll("[role=alert] li"), (li) => li.textContent);
  expect(items).toEqual(["見本（編集用）: 理由A", "一覧にない本: 理由B"]);
  render(null, el);
});

it("asks for catalogue verification before resuming on a changed mount", () => {
  expect(uploadProblem(new ApiError(412, "catalogue"))).toContain("置き場の接続と内容を確認");
});

it("asks for updated admin credentials when upload authorization expires", () => {
  expect(uploadProblem(new ApiError(401, "unauthorized"))).toContain(
    "設定で管理者トークンを保存し直してください",
  );
});

it("leaves authentication errors to the connection form", async () => {
  const client = {
    getScanStatus: async () => {
      throw new ApiError(401, "unauthorized");
    },
  } as unknown as ApiClient;
  const el = document.createElement("div");
  render(<ScanPanel serverId="self" client={client} />, el);
  await vi.waitFor(() => expect(el.textContent).toContain("ホームでトークンを入力"));
  expect(el.querySelector("a")?.getAttribute("href")).toBe("#/");
  expect(el.querySelector(".error")).toBeNull();
  render(null, el);
});

it("explains rights per connection when one token may scan", async () => {
  const el = document.createElement("div");
  const client = {
    getScanStatus: async () => ({ ...base, running: false, admin: false, canScan: true }),
  } as unknown as ApiClient;
  render(<ScanPanel serverId="self" client={client} />, el);
  await vi.waitFor(() =>
    expect(el.textContent).toContain("置き場の登録・漫画の取り込みは管理者に依頼してください"),
  );
  expect(el.textContent).not.toContain("走査・置き場");
  expect(el.querySelector("button")?.textContent).toBe("ライブラリを走査し直す");
  render(null, el);
});

it("leaves out the numbers the server does not tell", async () => {
  const { seen, added, updated, unchanged, removed, failed, ...told } = base;
  const el = document.createElement("div");
  const client = {
    getScanStatus: async () => ({ ...told, running: false, admin: false, canScan: true }),
  } as unknown as ApiClient;
  render(<ScanPanel serverId="self" client={client} />, el);
  await vi.waitFor(() => expect(el.querySelector(".scan-stats")).not.toBeNull());
  expect([...el.querySelectorAll("dt")].map((x) => x.textContent)).toEqual([
    "開始",
    "終了",
    "かかった時間",
  ]);
  render(null, el);
});

it("moves focus to the import form it was opened for", async () => {
  const el = document.createElement("div");
  document.body.append(el);
  const client = {
    getScanStatus: async () => ({ ...base, running: false, admin: true, canScan: true }),
    listMounts: async () => [],
    uploads: {},
  } as unknown as ApiClient;
  try {
    render(<ScanPanel serverId="self" client={client} focus="upload" />, el);
    await vi.waitFor(() =>
      expect(document.activeElement?.getAttribute("aria-label")).toBe("漫画の取り込み"),
    );
    expect(document.activeElement?.textContent).toContain("取り込み先がありません");
  } finally {
    render(null, el);
    el.remove();
  }
});

it("hides the import form when this environment cannot verify files", async () => {
  vi.stubGlobal("crypto", {});
  const el = document.createElement("div");
  const client = {
    getScanStatus: async () => ({ ...base, running: false, admin: true, canScan: true }),
    listMounts: async () => [
      { id: "extra", name: "別冊", writable: true, enabled: true, freeBytes: 1 },
    ],
    uploads: {},
  } as unknown as ApiClient;
  try {
    render(<ScanPanel serverId="self" client={client} />, el);
    await vi.waitFor(() => expect(el.textContent).toContain("ファイルを検証できない"));
    expect(el.querySelector(".upload")).toBeNull();
  } finally {
    render(null, el);
    vi.unstubAllGlobals();
  }
});

it("moves focus again when the URL asks for another part of the same panel", async () => {
  const el = document.createElement("div");
  document.body.append(el);
  const client = {
    getScanStatus: async () => ({ ...base, running: false, admin: true, canScan: true }),
    listMounts: async () => [],
    uploads: {},
  } as unknown as ApiClient;
  try {
    render(<ScanPanel serverId="self" client={client} focus="upload" />, el);
    await vi.waitFor(() =>
      expect(document.activeElement?.getAttribute("aria-label")).toBe("漫画の取り込み"),
    );
    render(<ScanPanel serverId="self" client={client} focus="mounts" />, el);
    await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("置き場の管理"));
    render(<ScanPanel serverId="self" client={client} />, el);
    render(<ScanPanel serverId="self" client={client} focus="mounts" />, el);
    (document.activeElement as HTMLElement | null)?.blur();
    render(<ScanPanel serverId="self" client={client} focus="upload" />, el);
    await vi.waitFor(() =>
      expect(document.activeElement?.getAttribute("aria-label")).toBe("漫画の取り込み"),
    );
  } finally {
    render(null, el);
    el.remove();
  }
});

it("separates management sections without discarding the transfer panel", async () => {
  const el = document.createElement("div");
  const client = {
    getScanStatus: async () => ({ ...base, running: false, admin: true, canScan: true }),
    listMounts: async () => [],
  } as unknown as ApiClient;
  render(<ScanPanel serverId="a/b" client={client} focus="upload" />, el);
  await vi.waitFor(() => expect(el.querySelector('[aria-label="漫画の取り込み"]')).toBeTruthy());
  const upload = el.querySelector<HTMLElement>('[aria-label="漫画の取り込み"]');
  expect(el.querySelector('a[aria-current="page"]')?.getAttribute("href")).toBe(
    "#/admin?server=a%2Fb&focus=upload",
  );
  expect(upload?.hidden).toBe(false);
  render(<ScanPanel serverId="a/b" client={client} focus="scan" />, el);
  expect(el.querySelector('[aria-label="漫画の取り込み"]')).toBe(upload);
  expect(upload?.hidden).toBe(true);
  expect(el.querySelector(".scan-stats")?.closest("[hidden]")).toBeNull();
  render(null, el);
});
