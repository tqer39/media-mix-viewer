// What Shift+click would do, shown before it is done, and the same by touch: the "範囲"
// button, then the last cover, then a button that says what will happen. Both go through
// planRange (selection.ts), so what is shown is what happens.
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

/** Chooses or unchooses up to this cover, in the list it is shown in. */
export function extendTo(inside: Element) {
  const cover = coverOf(inside);
  if (cover) selectRange(rowOf(cover), cover);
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
}
let view: View = { picking: false, ready: false };
const listeners = new Set<() => void>();

let shift = false;
let picking = false;
/** The cover under the mouse, with the keyboard's focus, or tapped. */
let end: Element | undefined;

function update() {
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
  const cover = view.end;
  stopPicking();
  if (cover) extendTo(cover);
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
    // Shift+Space is for the cover with the focus, also if the mouse has been elsewhere since.
    const here =
      !picking && e.type === "keydown" && e.key === " " && e.target instanceof Element
        ? e.target.closest(".cover-select")
        : null;
    point(here ? coverOf(here) : end, extending(e));
  });
  let x: number | undefined;
  let y: number | undefined;
  listen(["pointermove", "pointerover"], (e) => {
    if (e.pointerType !== "mouse" || picking) return;
    // The page may move under a resting mouse, for example to follow the keyboard.
    const moved = e.clientX !== x || e.clientY !== y;
    x = e.clientX;
    y = e.clientY;
    if (!moved && document.activeElement?.matches(".cover-select:focus-visible")) return;
    // Shift may have been pressed or released in another window, but one without the focus
    // may also report keys that are no longer down.
    point(clickable(e.target), document.hasFocus() ? extending(e) : shift);
  });
  // The keyboard may have shown another cover than the one the mouse rests on: show what the
  // click will do before it does it.
  listen(["pointerdown"], (e) => {
    if (e.pointerType === "mouse" && !picking) point(clickable(e.target), extending(e));
  });
  document.documentElement.addEventListener(
    "pointerleave",
    (e) => {
      if (e.pointerType === "mouse" && !picking) point(undefined);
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
    if (e.type === "mousedown" && isTextEntry(document.activeElement))
      (document.activeElement as HTMLElement).blur();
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

/** For the bar. `label` says what the range shown would do. */
export function useRange() {
  return {
    picking: useView(readPicking),
    ready: useView(readReady),
    add: useView(readAdd),
    label: useView(readLabel),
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
