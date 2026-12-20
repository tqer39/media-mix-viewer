import { PAGE_SIZES, pageCount } from "../listing";

/** Page numbers to show: first, last and two on each side of the current page. */
export function pageNumbers(page: number, count: number): (number | "gap")[] {
  const shown = new Set([1, count]);
  for (let p = page - 2; p <= page + 2; p++) if (p >= 1 && p <= count) shown.add(p);
  const out: (number | "gap")[] = [];
  let last = 0;
  for (const p of [...shown].sort((a, b) => a - b)) {
    if (p - last > 1) out.push("gap");
    out.push(p);
    last = p;
  }
  return out;
}

export function Pager(props: {
  label: string;
  page: number;
  size: number;
  total: number;
  onPage: (page: number) => void;
  onSize?: (size: number) => void;
}) {
  const { page, size, total, onPage } = props;
  const count = pageCount(total, size);
  const from = total === 0 ? 0 : Math.min(total, (page - 1) * size + 1);
  const to = Math.min(total, page * size);
  const step = (target: number, text: string, label: string) => (
    <button
      type="button"
      class="pager-btn"
      aria-label={label}
      disabled={target < 1 || target > count || target === page}
      onClick={() => onPage(target)}
    >
      {text}
    </button>
  );
  return (
    <nav class="pager" aria-label={props.label}>
      <span class="pager-count">
        {total.toLocaleString()} 件中 {from.toLocaleString()}–{to.toLocaleString()} 件
      </span>
      <span class="pager-pages">
        {step(1, "«", "先頭のページ")}
        {step(page - 1, "‹ 前へ", "前のページ")}
        {pageNumbers(page, count).map((p, i) =>
          p === "gap" ? (
            <span key={`gap${i}`} class="pager-gap">
              …
            </span>
          ) : (
            <button
              type="button"
              class="pager-btn"
              key={p}
              aria-label={`${p} ページ`}
              aria-current={p === page ? "page" : undefined}
              onClick={() => p !== page && onPage(p)}
            >
              {p}
            </button>
          ),
        )}
        {step(page + 1, "次へ ›", "次のページ")}
        {step(count, "»", "最後のページ")}
      </span>
      {props.onSize && (
        <label class="pager-size">
          表示件数
          <select
            value={String(size)}
            onChange={(e) => props.onSize?.(Number(e.currentTarget.value))}
          >
            {PAGE_SIZES.map((n) => (
              <option key={n} value={String(n)}>
                {n}
              </option>
            ))}
          </select>
        </label>
      )}
    </nav>
  );
}
