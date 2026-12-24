// Page layout for right-to-left reading.
//
// A spread is the list of page indices shown together, in reading order: the first
// one sits on the right. In two-page mode the cover is shown alone, wide pages are
// shown alone, and the remaining tall pages are paired. "Single pages" force chosen
// pages to stand alone (pairing restarts after them). "Shift" moves the pairing by one
// page for books whose spreads would otherwise be split across two screens: the first
// page that would be paired stands alone instead. Pages that are alone anyway (cover,
// wide, single) come first in priority, so a shift never lands on one of them and is
// never lost to them.
// The reader and the spread check screen both use this, so what is checked is what
// is read. The server repeats the rule in library/spread.go for page deletion; both are
// tested with api/spread-cases.json.

export interface PageSize {
  width: number;
  height: number;
}

export interface LayoutOptions {
  double: boolean;
  shift: boolean;
  /** Zero-based pages always shown alone. */
  singlePages?: readonly number[];
}

export type Spread = number[];

export function isWide(p: PageSize): boolean {
  return p.width > 0 && p.height > 0 && p.width > p.height;
}

export function buildSpreads(pages: PageSize[], opts: LayoutOptions): Spread[] {
  if (!opts.double) return pages.map((_, i) => [i]);
  const single = new Set(opts.singlePages ?? []);
  const alone = (i: number) => single.has(i) || isWide(pages[i] as PageSize);

  const spreads: Spread[] = [];
  let i = 0;
  if (pages.length > 0) {
    spreads.push([0]); // cover
    i = 1;
  }
  let shift = opts.shift;
  while (i < pages.length) {
    if (alone(i) || i + 1 >= pages.length || alone(i + 1)) {
      spreads.push([i]);
      i++;
    } else if (shift) {
      shift = false;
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

/**
 * False when both layouts show the same spreads from the one holding `page` onwards, for
 * example past a wide page, where pairing has restarted.
 */
export function differsFrom(a: Spread[], b: Spread[], page: number): boolean {
  const rest = (s: Spread[]) => JSON.stringify(s.slice(spreadIndexOf(s, page)));
  return rest(a) !== rest(b);
}

/** Pages worth fetching ahead of time: the spreads just before and after `at`. */
export function neighbourPages(spreads: Spread[], at: number, ahead = 2, behind = 1): number[] {
  const out: number[] = [];
  for (let k = 1; k <= ahead; k++) out.push(...(spreads[at + k] ?? []));
  for (let k = 1; k <= behind; k++) out.push(...(spreads[at - k] ?? []));
  return out;
}
