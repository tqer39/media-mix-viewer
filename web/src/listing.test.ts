import { afterEach, describe, expect, it, vi } from "vitest";
import { pageOf } from "./api/types";
import { listState, pageCount, storedPageSize, withList, withPageSize } from "./listing";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("list state", () => {
  it("defaults to the first page, the stored size and no filter", () => {
    expect(listState(undefined, "self")).toEqual({ size: 48, page: 1, group: "" });
    expect(listState({ size: "7", "page.self": "-2" }, "self")).toEqual({
      size: 48,
      page: 1,
      group: "",
    });
    expect(listState({ size: "96", "page.a": "3", "group.a": "g" }, "a")).toEqual({
      size: 96,
      page: 3,
      group: "g",
    });
  });

  it("keeps a huge page number within the offsets the server accepts", () => {
    const { page, size } = listState({ size: "48", "page.a": "50000000" }, "a");
    expect((page - 1) * size).toBeLessThanOrEqual(2 ** 31 - 1);
    expect((page - 1) * size).toBeGreaterThan(2 ** 31 - 1 - 48);
  });

  it("keeps each server's page apart and restarts at page 1 for a new filter", () => {
    const params = withList({ "page.a": "4", "page.b": "2" }, "a", { group: "tag" });
    expect(params).toEqual({ "group.a": "tag", "page.b": "2" });
    expect(withList(params, "a", { page: 3 })).toEqual({ ...params, "page.a": "3" });
    expect(withList(params, "b", { page: 1 })).toEqual({ "group.a": "tag" });
  });

  it("keeps the first shown item when the page size changes and remembers the size", () => {
    // Page 3 of 24 starts at item 49, which is on page 2 of 48 and page 1 of 96.
    expect(withPageSize({ size: "24", "page.a": "3" }, 48)).toEqual({ size: "48", "page.a": "2" });
    expect(withPageSize({ size: "24", "page.a": "3" }, 96)).toEqual({ size: "96" });
    expect(storedPageSize()).toBe(96);
    expect(listState({}, "a").size).toBe(96);
  });

  it("ignores unreadable or unknown stored sizes", () => {
    localStorage.setItem("mmv.listPageSize", "{broken");
    expect(storedPageSize()).toBe(48);
    localStorage.setItem("mmv.listPageSize", "1000");
    expect(storedPageSize()).toBe(48);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    expect(storedPageSize()).toBe(48);
  });

  // Runs last: the rejected write stays in effect for the rest of this page session.
  it("keeps the chosen size for this page session when storage rejects writes", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    expect(() => withPageSize({}, 192)).not.toThrow();
    expect(storedPageSize()).toBe(192);
  });

  it("counts at least one page", () => {
    expect(pageCount(0, 48)).toBe(1);
    expect(pageCount(97, 48)).toBe(3);
  });
});

describe("pageOf", () => {
  it("uses the server total", () => {
    expect(pageOf([1, 2], "10", { offset: 0, limit: 2 })).toEqual({ items: [1, 2], total: 10 });
  });
  it("cuts the page out of a full list from a server without paging", () => {
    expect(pageOf([1, 2, 3, 4, 5], null, { offset: 2, limit: 2 })).toEqual({
      items: [3, 4],
      total: 5,
    });
    expect(pageOf([1, 2], null)).toEqual({ items: [1, 2], total: 2 });
  });
});
