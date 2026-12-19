import { beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "./api/mock";
import { localProgress, newestProgress, saveProgress, startPage } from "./progress";

describe("progress", () => {
  beforeEach(() => localStorage.clear());

  it("saves to the server and to this device under server+book", async () => {
    const client = new MockClient();
    await saveProgress(client, "srv-a", "b1", 5, false);
    expect(localProgress("srv-a", "b1")?.page).toBe(5);
    expect(localProgress("srv-b", "b1")).toBeNull();
    const cont = await client.listContinue();
    expect(cont.map((c) => [c.book.id, c.progress.page])).toEqual([["b1", 5]]);
  });

  it("still sends progress and shares the session copy when storage throws", async () => {
    const client = new MockClient();
    const blocked = () => {
      throw new Error("disabled");
    };
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
    try {
      await saveProgress(client, "session", "b1", 4, false);
      expect(localProgress("session", "b1")?.page).toBe(4);
      expect((await client.listContinue())[0]?.progress.page).toBe(4);
    } finally {
      vi.restoreAllMocks();
    }
  });
  it("keeps the device copy when the server rejects the write", async () => {
    const client = new MockClient();
    await saveProgress(client, "srv-a", "missing", 1, false);
    expect(localProgress("srv-a", "missing")?.page).toBe(1);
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
