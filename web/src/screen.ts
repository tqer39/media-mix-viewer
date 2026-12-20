// Whether the screen is shown. The reader stays mounted but hidden under settings; a
// hidden screen must be inert: no fetching, preloading, saving or URL changes, and no
// keys (see useShortcut). This is the one place that tells screens which state they are in.
import { createContext } from "preact";
import { useContext } from "preact/hooks";

export const ActiveScreen = createContext(true);

export function useActiveScreen(): boolean {
  return useContext(ActiveScreen);
}
