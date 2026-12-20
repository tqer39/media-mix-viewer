import { afterEach, expect, it, vi } from "vitest";
import { applyLayout, readLayout, saveLayout } from "./layout";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  applyLayout({ width: "standard", card: "medium" });
});

it("stores the width and card size on the device and applies them", () => {
  expect(readLayout()).toEqual({ width: "standard", card: "medium" });
  saveLayout({ width: "full", card: "small" });
  expect(readLayout()).toEqual({ width: "full", card: "small" });
  expect(document.documentElement.dataset.listWidth).toBe("full");
  expect(document.documentElement.dataset.cardSize).toBe("small");
});

it("falls back for unknown values and keeps working when storage fails", () => {
  localStorage.setItem("mmv.listLayout", JSON.stringify({ width: "huge", card: "large" }));
  expect(readLayout()).toEqual({ width: "standard", card: "large" });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  saveLayout({ width: "wide", card: "medium" });
  expect(readLayout()).toEqual({ width: "wide", card: "medium" });
  expect(document.documentElement.dataset.listWidth).toBe("wide");
});
