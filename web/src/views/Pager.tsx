import { useState } from "preact/hooks";
import { pageCount } from "../listing";

/** "← 前 2 / 6 ページ 次 →", placed above and below a list. */
export function Pager(props: {
  label: string;
  page: number;
  size: number;
  total: number;
  onPage: (page: number) => void;
  /** Adds a page number field (the lower pager). */
  jump?: boolean;
}) {
  const { page, size, total, onPage } = props;
  const count = pageCount(total, size);
  const [target, setTarget] = useState("");
  const go = () => {
    const n = Number(target);
    if (!target || !Number.isInteger(n)) return;
    const clamped = Math.min(count, Math.max(1, n));
    setTarget("");
    if (clamped !== page) onPage(clamped);
  };
  return (
    <nav class="pager" aria-label={props.label}>
      <button
        type="button"
        class="pager-btn"
        aria-label="前のページ"
        disabled={page <= 1}
        onClick={() => onPage(page - 1)}
      >
        ← 前
      </button>
      <span class="pager-at">
        {page.toLocaleString()} / {count.toLocaleString()} ページ
      </span>
      {props.jump && count > 1 && (
        <form
          class="pager-jump"
          // Out-of-range numbers are clamped below, not rejected by the browser.
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            go();
          }}
        >
          <input
            type="number"
            min={1}
            max={count}
            inputMode="numeric"
            aria-label="ページ指定"
            placeholder="ページ指定"
            value={target}
            onInput={(e) => setTarget(e.currentTarget.value)}
          />
          <button type="submit" class="pager-btn" disabled={!target}>
            移動
          </button>
        </form>
      )}
      <button
        type="button"
        class="pager-btn"
        aria-label="次のページ"
        disabled={page >= count}
        onClick={() => onPage(page + 1)}
      >
        次 →
      </button>
    </nav>
  );
}
