// Two pages or one in the reader. Without a choice the shape of the window decides. A
// choice is kept on this device, separately for landscape and portrait windows. Where and
// how it is remembered is decided in this file only.

import { readDevice, writeDevice } from "./deviceStorage";

export type PageMode = "double" | "single";
export type PageModes = { landscape?: PageMode; portrait?: PageMode };

const KEY = "mmv.pageMode";

const valid = (mode: unknown): PageMode | undefined =>
  mode === "double" || mode === "single" ? mode : undefined;

export function readPageModes(): PageModes {
  try {
    const stored = JSON.parse(readDevice(KEY) ?? "null");
    return { landscape: valid(stored?.landscape), portrait: valid(stored?.portrait) };
  } catch {
    return {};
  }
}

/** Remembers the choice for one shape of window and returns all choices. */
export function writePageMode(landscape: boolean, mode: PageMode): PageModes {
  const modes = { ...readPageModes(), [landscape ? "landscape" : "portrait"]: mode };
  writeDevice(KEY, JSON.stringify(modes));
  return modes;
}

export function isDouble(modes: PageModes, landscape: boolean): boolean {
  const mode = landscape ? modes.landscape : modes.portrait;
  return mode ? mode === "double" : landscape;
}
