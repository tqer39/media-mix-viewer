import { afterEach, expect, it, vi } from "vitest";
import { isDouble, readPageModes, writePageMode } from "./pageMode";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

it("follows the shape of the window until a mode is chosen", () => {
  expect(isDouble(readPageModes(), true)).toBe(true);
  expect(isDouble(readPageModes(), false)).toBe(false);
});

it("remembers landscape and portrait windows separately on the device", () => {
  writePageMode(true, "single");
  expect(isDouble(readPageModes(), true)).toBe(false);
  expect(isDouble(readPageModes(), false)).toBe(false);
  writePageMode(false, "double");
  expect(isDouble(readPageModes(), true)).toBe(false);
  expect(isDouble(readPageModes(), false)).toBe(true);
});

it.each(["not json", "null", "3", '"single"', '{"landscape":"triple","portrait":1}'])(
  "ignores an unusable stored value: %s",
  (value) => {
    localStorage.setItem("mmv.pageMode", value);
    expect(isDouble(readPageModes(), true)).toBe(true);
    expect(isDouble(readPageModes(), false)).toBe(false);
    writePageMode(true, "single");
    expect(isDouble(readPageModes(), true)).toBe(false);
  },
);
