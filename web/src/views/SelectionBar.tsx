import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { clearSelection, useSelection } from "../selection";
import { useShortcut } from "../shortcuts";

/**
 * How many works are chosen, including those on other pages of the list. `children` are
 * the actions on the choice.
 */
export function SelectionBar({ children }: { children?: ComponentChildren }) {
  const { size } = useSelection();
  const bar = useRef<HTMLDivElement>(null);
  const shown = size > 0;
  // Last: Esc first closes whatever is open, one thing at a time.
  useShortcut("back", clearSelection, { enabled: shown, priority: -10 });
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
      style.setProperty("--bar-height", `${el.offsetHeight}px`);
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
      <span role="status">{shown && `${size.toLocaleString()} 件を選択中`}</span>
      {shown && children}
      {shown && (
        <button type="button" onClick={clearSelection}>
          選択を解除
        </button>
      )}
    </div>
  );
}
