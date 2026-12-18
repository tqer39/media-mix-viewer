// Page layout for right-to-left reading.
//
// A spread is the list of page indices shown together, in reading order: the first
// one sits on the right. In two-page mode the cover is shown alone, wide pages are
// shown alone, and the remaining tall pages are paired. "Shift" moves the pairing by
// one page for books whose spreads would otherwise be split across two screens.

export interface PageSize {
  width: number;
  height: number;
}

export interface LayoutOptions {
  double: boolean;
  shift: boolean;
}

export type Spread = number[];

export function isWide(p: PageSize): boolean {
  return p.width > 0 && p.height > 0 && p.width > p.height;
}

export function buildSpreads(pages: PageSize[], opts: LayoutOptions): Spread[] {
  if (!opts.double) return pages.map((_, i) => [i]);

  const spreads: Spread[] = [];
  let i = 0;
  if (pages.length > 0) {
    spreads.push([0]); // cover
    i = 1;
  }
  if (opts.shift && i < pages.length) {
    spreads.push([i]);
    i++;
  }
  while (i < pages.length) {
    const cur = pages[i] as PageSize;
    const next = pages[i + 1];
    if (isWide(cur) || next === undefined || isWide(next)) {
      spreads.push([i]);
      i++;
    } else {
      spreads.push([i, i + 1]);
      i += 2;
    }
  }
  return spreads;
}

/** Index of the spread that contains `page` (0 when out of range). */
export function spreadIndexOf(spreads: Spread[], page: number): number {
  const at = spreads.findIndex((s) => s.includes(page));
  return Math.max(0, at);
}

/** Pages worth fetching ahead of time: the spreads just before and after `at`. */
export function neighbourPages(spreads: Spread[], at: number, ahead = 2, behind = 1): number[] {
  const out: number[] = [];
  for (let k = 1; k <= ahead; k++) out.push(...(spreads[at + k] ?? []));
  for (let k = 1; k <= behind; k++) out.push(...(spreads[at - k] ?? []));
  return out;
}
