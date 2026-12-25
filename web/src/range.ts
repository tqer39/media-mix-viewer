// What Shift+click would do, shown before it is done, and the same by touch: the "範囲"
// button, then the last cover, then a button that says what will happen. Only the range that
// has been shown is ever done: every click, key and tap goes through extendTo, which shows it
// instead if it was not.
import { useLayoutEffect, useState } from "preact/hooks";
import {
  dropRangeNews,
  lastChoice,
  onSelection,
  planRange,
  type RangePlan,
  selectRange,
} from "./selection";
import { isTextEntry } from "./shortcuts";

const COVER = "[data-select]";

/** Shift alone chooses a range. With Ctrl or Cmd the browser keeps its own meaning. */
export const extending = (e: MouseEvent | KeyboardEvent) =>
  e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey;

const coverOf = (target: EventTarget | null) =>
  target instanceof Element ? (target.closest<HTMLElement>(COVER) ?? undefined) : undefined;

/** The cover that a click here would choose: not one whose button for the details is there. */
const clickable = (target: EventTarget | null) =>
  target instanceof Element && target.closest(".cover-details") ? coverOf(target) : undefined;

/** The covers of the list this one is shown in, copies of a looping shelf included. */
const rowOf = (cover: Element) =>
  Array.from(cover.closest("ul")?.querySelectorAll<HTMLElement>(COVER) ?? [], (place) => ({
    key: place.dataset.select ?? "",
    place,
  }));

const same = (a: RangePlan, b?: RangePlan) =>
  a.add === b?.add && a.keys.size === b.keys.size && [...a.keys].every((k) => b.keys.has(k));

/**
 * Chooses or unchooses up to this cover, in the list it is shown in, if that is the range on
 * screen. If not, it only shows and announces it, for the next press to do, and is false.
 */
export function extendTo(inside: Element): boolean {
  const cover = coverOf(inside);
  if (!cover) return false;
  const row = rowOf(cover);
  const plan = planRange(row, cover);
  if (plan && view.end === cover && same(plan, view.plan)) {
    held = undefined;
    selectRange(row, cover);
    if (picking) stopPicking();
    return true;
  }
  leaveText();
  end = held = cover;
  if (!picking) shift = true;
  dropRangeNews();
  update();
  return false;
}
/** A range is not shown while a text field has the focus. */
function leaveText() {
  if (isTextEntry(document.activeElement)) (document.activeElement as HTMLElement).blur();
}

/** The cover of the last choice, if a list on screen has it. */
function startCover(): Element | undefined {
  const { key, place } = lastChoice() ?? {};
  if (key === undefined) return undefined;
  if (place instanceof Element && place.isConnected) return place;
  return [...document.querySelectorAll<HTMLElement>(COVER)].find((c) => c.dataset.select === key);
}

interface View {
  /** Choosing a range by touch: a tap on a cover sets its end. */
  picking: boolean;
  /** There is a choice, and its last work is on screen to start from. */
  ready: boolean;
  start?: unknown;
  end?: Element;
  plan?: RangePlan;
  /** A press only showed the plan: it was not what the screen said before. */
  held?: boolean;
}
let view: View = { picking: false, ready: false };
const listeners = new Set<() => void>();

let shift = false;
let picking = false;
/** The cover under the mouse, with the keyboard's focus, or tapped. */
let end: Element | undefined;
/** The cover whose range a press only showed. */
let held: Element | undefined;

function update() {
  if (!shift || held !== end) held = undefined;
  const from = startCover();
  const ready = !!from && lastChoice()?.some === true;
  if (!ready) picking = false;
  const on =
    (shift || picking) &&
    !isTextEntry(document.activeElement) &&
    !document.querySelector("dialog[open]");
  const cover = on ? end : undefined;
  const plan = cover && planRange(rowOf(cover), cover);
  view = {
    picking,
    ready,
    start: on && ready ? (plan ? plan.start : from) : undefined,
    end: cover,
    plan,
    held: !!plan && !picking && held === cover,
  };
  for (const listener of [...listeners]) listener();
}

export function startPicking() {
  // Details left open would stay over the cover: a tap does not close them now.
  if (coverOf(document.activeElement)) (document.activeElement as HTMLElement).blur();
  picking = true;
  end = undefined;
  dropRangeNews();
  update();
}
export function stopPicking() {
  picking = false;
  end = undefined;
  update();
}
/** Does what is shown. */
export function applyRange() {
  if (view.end) extendTo(view.end);
}

/** Follows the keys, the mouse and the lists while there is a selection bar. */
export function trackRange(): () => void {
  const abort = new AbortController();
  const { signal } = abort;
  const listen = <K extends keyof WindowEventMap>(
    types: K[],
    run: (e: WindowEventMap[K]) => void,
  ) => {
    // Captured at the window, so that nothing the page does with them hides them.
    for (const type of types) addEventListener(type, run, { capture: true, signal });
  };
  const forget = () => {
    shift = false;
    end = undefined;
    update();
  };
  const point = (cover: Element | undefined, keys = shift) => {
    if (cover === end && keys === shift) return;
    end = cover;
    shift = keys;
    update();
  };
  listen(["keydown", "keyup"], (e) => {
    // Space does what is on screen, so it must not change that first: extendTo decides.
    if (e.key !== " ") point(end, extending(e));
  });
  let last: number[] = [];
  /** The range is where the keyboard is, and the page may move under a resting mouse: to
   * follow the keyboard, or enlarged, or with its window. Only the mouse itself changes its
   * place both in the page and on the screen, which cannot be compared after a change of
   * scale. */
  const rests = (e: PointerEvent) => {
    const now = [e.clientX, e.clientY, e.screenX, e.screenY, devicePixelRatio];
    const differs = (...at: number[]) => at.some((i) => now[i] !== last[i]);
    const moved = !last.length || (differs(0, 1) && differs(2, 3) && !differs(4));
    last = now;
    return !moved && !!document.activeElement?.matches(".cover-select:focus-visible");
  };
  listen(["pointermove", "pointerover"], (e) => {
    if (e.pointerType !== "mouse" || picking || rests(e)) return;
    // Shift may have been pressed or released in another window, but one without the focus
    // may also report keys that are no longer down.
    const keys = document.hasFocus() ? extending(e) : shift;
    // What a press has shown waits for the next one, however the mouse moves meanwhile.
    point(view.held ? end : clickable(e.target), keys);
  });
  // The keyboard may have shown another cover than the one the mouse rests on, or that a
  // finger or pen comes down on: show what the click will do before it does it.
  listen(["pointerdown"], (e) => {
    if (picking) return;
    const cover = clickable(e.target);
    if (cover && extending(e)) leaveText();
    point(cover, extending(e));
  });
  document.documentElement.addEventListener(
    "pointerleave",
    (e) => {
      if (e.pointerType === "mouse" && !picking && !rests(e) && !view.held) point(undefined);
    },
    { signal },
  );
  listen(["focusin"], (e) => {
    const { target } = e;
    if (!picking && target instanceof Element && target.matches(".cover-select:focus-visible"))
      end = coverOf(target);
    // Also for a text field or a dialog, which hide it.
    update();
  });
  listen(["focusout"], (e) => {
    // Another press of the key would no longer be for the range it has shown.
    if (e.target instanceof Element && e.target.matches(".cover-select")) held = undefined;
    if (!picking && end && coverOf(e.target) === end && !end.matches(":hover")) end = undefined;
    // The focus has not moved yet.
    queueMicrotask(update);
  });
  // `blur` also comes, captured, from controls that lose the focus.
  listen(["blur"], (e) => {
    if (!(e.target instanceof Node)) forget();
  });
  document.addEventListener("visibilitychange", () => document.hidden && forget(), { signal });
  // While choosing by touch a cover only sets the end: it neither opens, nor shows its
  // details, nor changes its own choice.
  const take = (e: Event) => {
    const cover = picking ? coverOf(e.target) : undefined;
    if (!cover) return;
    e.stopPropagation();
    if (e.type === "pointerdown") return;
    e.preventDefault();
    if (e.type === "mousedown") leaveText();
    if (e.type === "click") point(cover);
  };
  listen(["pointerdown", "mousedown", "contextmenu", "click"], take);
  // Covers added, removed or moved: the range would no longer be the one shown.
  const covers = (nodes: NodeList) =>
    [...nodes].some((n) => n instanceof Element && (n.matches(COVER) || n.querySelector(COVER)));
  const lists = new MutationObserver((records) => {
    if (!records.some((r) => covers(r.addedNodes) || covers(r.removedNodes))) return;
    end = undefined;
    update();
  });
  lists.observe(document.body, { childList: true, subtree: true });
  const off = onSelection(update);
  update();
  return () => {
    abort.abort();
    lists.disconnect();
    off();
    dropRangeNews();
    picking = false;
    forget();
  };
}

/** Part of the view, drawn again only when that part changes. */
function useView<T extends string | boolean | undefined>(read: () => T): T {
  const [value, setValue] = useState(read);
  useLayoutEffect(() => {
    const change = () => setValue(read());
    listeners.add(change);
    change();
    return () => {
      listeners.delete(change);
    };
  }, [read]);
  return value;
}

const wording = (plan: RangePlan) =>
  `${plan.count.toLocaleString()}件を${plan.add ? "選ぶ" : "外す"}`;
const readPicking = () => view.picking;
const readReady = () => view.ready;
const readAdd = () => view.plan?.add;
const readLabel = () => view.plan && wording(view.plan);
const readHeld = () =>
  view.held && view.plan
    ? `もう一度押すと、${view.plan.count.toLocaleString()} 件を${view.plan.add ? "選びます" : "外します"}。`
    : undefined;

/** For the bar. `label` says what the range shown would do, `held` that a press only showed it. */
export function useRange() {
  return {
    picking: useView(readPicking),
    ready: useView(readReady),
    add: useView(readAdd),
    label: useView(readLabel),
    held: useView(readHeld),
  };
}

/** For a cover: what the range shown would do to it. */
export function useRangeMark(key: string, cover: { current: Element | null }) {
  const [read] = useState(() => ({
    key,
    range: () => (view.plan?.keys.has(read.key) ? (view.plan.add ? "add" : "remove") : undefined),
    start: () => !!view.start && view.start === cover.current,
    label: () => (view.end && view.end === cover.current ? readLabel() : undefined),
  }));
  read.key = key;
  return {
    range: useView(read.range),
    start: useView(read.start),
    label: useView(read.label),
  };
}
