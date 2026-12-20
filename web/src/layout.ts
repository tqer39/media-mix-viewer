// Width of the list screens and size of the cards, chosen per device. Values are
// applied as attributes on <html>; style.css maps them to widths. The reader and
// the playback dock do not read them.
import { readPreference, writePreference } from "./views/playback";

export const WIDTHS = [
  { id: "standard", label: "標準" },
  { id: "wide", label: "広い" },
  { id: "full", label: "画面いっぱい" },
] as const;
export const CARD_SIZES = [
  { id: "small", label: "小" },
  { id: "medium", label: "中" },
  { id: "large", label: "大" },
] as const;
export type Width = (typeof WIDTHS)[number]["id"];
export type CardSize = (typeof CARD_SIZES)[number]["id"];
export interface Layout {
  width: Width;
  card: CardSize;
}

const KEY = "listLayout";
const DEFAULT: Layout = { width: "standard", card: "medium" };

export function readLayout(): Layout {
  const stored = readPreference<Partial<Layout> | null>(KEY, null);
  return {
    width: WIDTHS.find((w) => w.id === stored?.width)?.id ?? DEFAULT.width,
    card: CARD_SIZES.find((c) => c.id === stored?.card)?.id ?? DEFAULT.card,
  };
}

export function applyLayout(layout: Layout = readLayout()) {
  const root = globalThis.document?.documentElement;
  if (!root) return;
  root.dataset.listWidth = layout.width;
  root.dataset.cardSize = layout.card;
}

/** Fired on window when the layout changes, so every control shows the new value. */
export const layoutChanged = "mmv:layout-changed";

export function saveLayout(layout: Layout) {
  writePreference(KEY, layout);
  applyLayout(layout);
  globalThis.dispatchEvent?.(new Event(layoutChanged));
}
