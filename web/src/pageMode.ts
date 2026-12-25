// Two pages or one in the reader. The choice belongs to the book and is kept on the
// server, separately for landscape and portrait windows, like the other book settings.

import type { BookSettings, PageMode } from "./api/types";

export type PageModes = Pick<BookSettings, "landscapeMode" | "portraitMode">;

export const AUTO = { landscapeMode: "auto", portraitMode: "auto" } as const;

/** The mode for one shape of window. A server without page modes sends none: auto. */
export function modeIn(modes: PageModes, landscape: boolean): PageMode {
  return (landscape ? modes.landscapeMode : modes.portraitMode) ?? "auto";
}

export function isDouble(mode: PageMode, landscape: boolean): boolean {
  return mode === "auto" ? landscape : mode === "double";
}
