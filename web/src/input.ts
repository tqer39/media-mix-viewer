// Maps user input to reader actions. Right-to-left reading: the next page is on the
// left, so the left arrow and a tap on the left side go forward. A swipe goes forward
// when the finger moves from left to right, like turning a paper page of a
// right-bound book.

export type Action = "next" | "prev" | "menu" | null;

export function keyAction(key: string): Action {
  if (key === "ArrowLeft" || key === "PageDown" || key === " ") return "next";
  if (key === "ArrowRight" || key === "PageUp") return "prev";
  return null;
}

/** x is the tap position relative to the reader width (0 = left edge, 1 = right edge). */
export function tapAction(x: number): Action {
  if (x < 0.35) return "next";
  if (x > 0.65) return "prev";
  return "menu";
}

export const SWIPE_MIN_PX = 40;

/** dx/dy is the finger movement in pixels; positive dx means it moved to the right. */
export function swipeAction(dx: number, dy: number): Action {
  if (Math.abs(dx) < SWIPE_MIN_PX || Math.abs(dx) < Math.abs(dy) * 1.5) return null;
  return dx > 0 ? "next" : "prev";
}
