import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { useSelection } from "../selection";

export function ResumeShelf<T>({
  items,
  keyOf,
  children,
}: {
  items: T[];
  keyOf: (item: T) => string;
  children: (item: T, copy: boolean) => ComponentChildren;
}) {
  const list = useRef<HTMLUListElement>(null);
  const [step, setStep] = useState(0);
  const [paused, setPaused] = useState(false);
  const [hover, setHover] = useState(false);
  const [focus, setFocus] = useState(false);
  const [touch, setTouch] = useState(false);
  const [hidden, setHidden] = useState(document.hidden);
  const [reduced, setReduced] = useState(
    () => window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false,
  );
  const [index, setIndex] = useState(0);
  const cycle = step * items.length;
  // Keep a chosen work where the reader left it instead of moving it out of view.
  const selection = useSelection();
  const held = items.some((item) => selection.has(keyOf(item)));
  useLayoutEffect(() => {
    const el = list.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const first = el.children[0],
        last = el.children[items.length - 1];
      if (!first || !last) return;
      const width = last.getBoundingClientRect().right - first.getBoundingClientRect().left;
      const gap = parseFloat(getComputedStyle(el).columnGap) || 0;
      setStep(width > el.clientWidth + 0.5 ? (width + gap) / items.length : 0);
    };
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    measure();
    return () => observer.disconnect();
  }, [items.length]);
  useEffect(() => {
    const media = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    const motion = () => setReduced(media.matches);
    const visibility = () => setHidden(document.hidden);
    media?.addEventListener("change", motion);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      media?.removeEventListener("change", motion);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, []);
  useEffect(() => {
    const el = list.current;
    if (!el || !cycle || held || paused || hover || focus || touch || hidden || reduced) return;
    let frame = 0,
      previous = performance.now(),
      fraction = 0;
    // Preserve subpixel movement on browsers that round scrollLeft to integers.
    const tick = (now: number) => {
      fraction += Math.min(64, now - previous) * 0.018;
      previous = now;
      if (fraction >= 1) {
        el.scrollLeft = (el.scrollLeft + Math.floor(fraction)) % cycle;
        fraction %= 1;
      }
      frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, [cycle, held, paused, hover, focus, touch, hidden, reduced]);
  function move(delta: number) {
    const el = list.current;
    if (el && cycle)
      el.scrollLeft =
        ((Math.round(el.scrollLeft / step) + delta + items.length) % items.length) * step;
  }
  return (
    <section
      class="resume-shelf"
      onPointerEnter={(e) => {
        if (e.pointerType === "mouse") setHover(true);
      }}
      onPointerLeave={() => setHover(false)}
      onFocusIn={() => setFocus(true)}
      onFocusOut={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocus(false);
      }}
      onTouchStart={() => setTouch(true)}
      onTouchEnd={() => setTouch(false)}
      onTouchCancel={() => setTouch(false)}
    >
      <div class="resume-head">
        <h2>続きから読む</h2>
        {cycle > 0 && (
          <>
            <button type="button" aria-label="前の作品" onClick={() => move(-1)}>
              ‹
            </button>
            <span>
              {index + 1} / {items.length}
            </span>
            <button type="button" aria-label="次の作品" onClick={() => move(1)}>
              ›
            </button>
            {!reduced && (
              <button
                type="button"
                disabled={held}
                aria-label={
                  held ? "選択中は自動送りを停止" : paused ? "自動送りを再開" : "自動送りを一時停止"
                }
                onClick={(event) => {
                  setPaused(!paused);
                  // Touch activation can leave focus on the button in Chromium.
                  if (event.detail > 0 && !event.currentTarget.matches(":focus-visible"))
                    event.currentTarget.blur();
                }}
              >
                {paused || held ? "▶" : "Ⅱ"}
              </button>
            )}
          </>
        )}
      </div>
      <ul
        ref={list}
        class="resume-list"
        onScroll={(e) => {
          if (step) setIndex(Math.round(e.currentTarget.scrollLeft / step) % items.length);
        }}
      >
        {items.map((item) => children(item, false))}
        {cycle > 0 && items.map((item) => children(item, true))}
      </ul>
    </section>
  );
}
