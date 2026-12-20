import { beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { localProgress, newestProgress, saveProgress, startPage } from "./progress";
import { DEFAULT_SERVER, saveServers } from "./servers";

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
  it("prefers the newer record", () => {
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
