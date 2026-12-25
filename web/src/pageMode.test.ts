import { expect, it } from "vitest";
import { isDouble, modeIn } from "./pageMode";

it.each([
  ["auto", true, true],
  ["auto", false, false],
  ["single", true, false],
  ["double", false, true],
] as const)("%s in a window that is landscape: %s", (mode, landscape, double) => {
  expect(isDouble(mode, landscape)).toBe(double);
});

it("reads the mode for the shape of the window, and auto from a server that has none", () => {
  const settings = { landscapeMode: "single", portraitMode: "double" } as const;
  expect(modeIn(settings, true)).toBe("single");
  expect(modeIn(settings, false)).toBe("double");
  expect(modeIn({}, true)).toBe("auto");
});
