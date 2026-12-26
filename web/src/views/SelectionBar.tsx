import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { applyRange, startPicking, stopPicking, trackRange, useRange } from "../range";
import { clearSelection, lastPlace, rangeNews, useSelection } from "../selection";
import { useShortcut } from "../shortcuts";

/** With the keyboard, continue from the last chosen cover instead of from the page's start. */
function toCover(bar: HTMLElement | null, act: () => void) {
  const back = !!bar?.querySelector(":focus-visible");
  act();
  const cover = lastPlace();
  if (back && cover instanceof Element && !cover.closest("[aria-hidden]"))
    cover.querySelector<HTMLElement>(".cover-select")?.focus();
}
const clear = (bar: HTMLElement | null) => toCover(bar, clearSelection);

/** What a screen reader hears before the count, once, after a range was chosen or unchosen. */
function RangeNews({ left }: { left: boolean }) {
  const news = rangeNews();
  if (!news) return null;
  const did = `${news.count.toLocaleString()} 件を${news.add ? "選びました" : "外しました"}。`;
  return <span class="visually-hidden">{left ? did : `${did}選択はありません`}</span>;
}
/** A range by touch is for screens like those that show ⓘ (style.css). */
const touch = () => !!window.matchMedia?.("(hover: none), (any-pointer: coarse)").matches;

/**
 * How many works are chosen, including those on other pages of the list. `children` are
 * the actions on the choice, after the button that must always be in view. `note` tells what
 * the last one did; it stays when the choice is gone, until it is closed.
 */
export function SelectionBar(props: {
  children?: ComponentChildren;
  /** Always there, so that a screen reader hears it change; `noted` says it has a text. */
  note?: ComponentChildren;
  noted?: boolean;
  onCloseNote?: () => void;
  hidden?: boolean;
  /** Not for this screen: the choice is kept but not shown. A note is. */
  aside?: boolean;
}) {
  const { children, noted, hidden, aside } = props;
  const { size } = useSelection();
  const bar = useRef<HTMLDivElement>(null);
  const some = size > 0 && !hidden && !aside;
  const shown = !hidden && (some || !!noted);
  const range = useRange();
  const picking = some && range.picking;
  useLayoutEffect(() => (hidden ? undefined : trackRange()), [hidden]);
  const esc = () => {
    if (picking) stopPicking();
    else if (some) clear(bar.current);
    else props.onCloseNote?.();
  };
  // Last: Esc first closes whatever is open, one thing at a time.
  useShortcut("back", esc, {
    enabled: some || (shown && !!props.onCloseNote),
    priority: -10,
  });
  // The dock's list and the end of the page stay clear of the bar, however tall it is: large
  // text and more actions wrap it onto several lines.
  useLayoutEffect(() => {
    const el = bar.current;
    if (!shown || !el || typeof ResizeObserver === "undefined") return;
    const { style } = document.documentElement;
    const measure = () => style.setProperty("--bar-height", `${el.offsetHeight}px`);
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    measure();
    return () => {
      observer.disconnect();
      style.removeProperty("--bar-height");
    };
  }, [shown]);
  // Pinching enlarges the page without moving what is fixed to its edges, so the bar would
  // be left outside the screen. Follow the visible part, at the same size on the screen.
  useLayoutEffect(() => {
    const view = globalThis.visualViewport;
    const el = bar.current;
    if (!shown || !view || !el) return;
    const { style } = el;
    const follow = () => {
      const pinched = view.scale > 1.01;
      const gap = 10 / view.scale;
      const set = (name: string, value: string) =>
        pinched ? style.setProperty(name, value) : style.removeProperty(name);
      const below = document.documentElement.clientHeight - view.offsetTop - view.height;
      set("--view-bottom", `${Math.max(0, below) + gap}px`);
      set("--view-center", `${view.offsetLeft + view.width / 2}px`);
      set("--view-height", `${view.height - gap}px`);
      set("--view-scale", `${1 / view.scale}`);
    };
    follow();
    view.addEventListener("resize", follow);
    view.addEventListener("scroll", follow);
    return () => {
      view.removeEventListener("resize", follow);
      view.removeEventListener("scroll", follow);
    };
  }, [shown]);
  return (
    <div ref={bar} class={shown ? "selection-bar" : undefined}>
      <span role="status">
        {!hidden && !aside && !picking && <RangeNews left={some} />}
        {!hidden && !aside && range.held && <span class="visually-hidden">{range.held}</span>}
        {picking ? "終わりの表紙をタップ" : some && `${size.toLocaleString()} 件を選択中`}
      </span>
      {picking && range.label && (
        <button
          type="button"
          class={range.add ? "range-apply" : "range-apply remove"}
          onClick={() => toCover(bar.current, applyRange)}
        >
          {range.label}
        </button>
      )}
      {some && !picking && (
        <button type="button" onClick={() => clear(bar.current)}>
          選択を解除
        </button>
      )}
      {/* One button for both, so that it keeps the focus. */}
      {some && (picking || (range.ready && touch())) && (
        <button type="button" onClick={picking ? stopPicking : startPicking}>
          {picking ? "やめる" : "範囲"}
        </button>
      )}
      {some && !picking && children && <div class="selection-actions">{children}</div>}
      {props.note}
    </div>
  );
}
