import { describe, expect, it } from "vitest";
import { swipeAction, tapAction } from "./input";

describe("right-to-left input", () => {
  it("maps taps by side", () => {
    expect(tapAction(0.1)).toBe("next");
    expect(tapAction(0.9)).toBe("prev");
    expect(tapAction(0.5)).toBe("menu");
  });
  it("maps horizontal swipes and ignores small or vertical ones", () => {
    // Finger moving left to right turns to the next page.
    expect(swipeAction(80, 5)).toBe("next");
    expect(swipeAction(-80, -5)).toBe("prev");
    expect(swipeAction(20, 0)).toBeNull();
    expect(swipeAction(60, 90)).toBeNull();
  });
});
