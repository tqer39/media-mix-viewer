import { useEffect, useRef, useState } from "preact/hooks";
import { CARD_SIZES, type Layout, layoutChanged, readLayout, saveLayout, WIDTHS } from "../layout";
import { PAGE_SIZES } from "../listing";
import { useShortcut } from "../shortcuts";

/**
 * Display options above a list: items per page, width and thumbnail size. On
 * narrow screens they fold into one "表示" menu.
 */
export function ListTools(props: { size: number; onSize: (size: number) => void }) {
  // One control per connection on the home screen; all show the shared setting.
  const [layout, setLayout] = useState(readLayout);
  useEffect(() => {
    const refresh = () => setLayout(readLayout());
    addEventListener(layoutChanged, refresh);
    return () => removeEventListener(layoutChanged, refresh);
  }, []);
  const menu = useRef<HTMLDetailsElement>(null);
  useShortcut(
    "back",
    () => {
      const el = menu.current;
      // Left open on a narrow screen, it is out of sight on a wide one.
      if (!el?.open || getComputedStyle(el).display === "none") return false;
      el.open = false;
      el.querySelector("summary")?.focus({ preventScroll: true });
    },
    { priority: 4 },
  );
  const change = (next: Layout) => saveLayout(next);
  const controls = (
    <>
      <select
        aria-label="1 ページの件数"
        value={String(props.size)}
        onChange={(e) => props.onSize(Number(e.currentTarget.value))}
      >
        {PAGE_SIZES.map((n) => (
          <option key={n} value={String(n)}>
            {n}件 / ページ
          </option>
        ))}
      </select>
      <label>
        幅
        <select
          value={layout.width}
          onChange={(e) => change({ ...layout, width: e.currentTarget.value as Layout["width"] })}
        >
          {WIDTHS.map((w) => (
            <option key={w.id} value={w.id}>
              {w.label}
            </option>
          ))}
        </select>
      </label>
      <label>
        サムネイル
        <select
          value={layout.card}
          onChange={(e) => change({ ...layout, card: e.currentTarget.value as Layout["card"] })}
        >
          {CARD_SIZES.map((c) => (
            <option key={c.id} value={c.id}>
              {c.label}
            </option>
          ))}
        </select>
      </label>
    </>
  );
  return (
    <div class="list-tools">
      <div class="list-tools-wide">{controls}</div>
      <details ref={menu} class="list-tools-narrow">
        <summary>表示</summary>
        <div>{controls}</div>
      </details>
    </div>
  );
}
