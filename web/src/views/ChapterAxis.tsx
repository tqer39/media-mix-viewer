import type { Segment } from "../api/types";

type Edge = "start" | "end";

interface Props {
  count: number;
  start: number;
  end: number;
  leftBound: boolean;
  occupied: Segment[];
  split: boolean;
  disabled: boolean;
  move: (edge: Edge, page: number) => void;
  onInteract: () => void;
}

export function ChapterAxis({
  count,
  start,
  end,
  leftBound,
  occupied,
  split,
  disabled,
  move,
  onInteract,
}: Props) {
  const position = (page: number) => (count === 1 ? 50 : (100 * (page - 1)) / (count - 1));
  // Include half a page on each side so even a one-page chapter has a visible band.
  const band = (a: number, b: number) => {
    const half = count === 1 ? 50 : 50 / (count - 1);
    const from = Math.max(0, position(a) - half);
    const to = Math.min(100, position(b) + half);
    return { insetInlineStart: `${from}%`, width: `${to - from}%` };
  };
  return (
    <>
      <div class="chapter-axis" dir={leftBound ? "ltr" : "rtl"}>
        <div class="chapter-rail">
          {occupied.map((g) => (
            <span
              key={g.id}
              class="chapter-occupied"
              style={band(g.startPage + 1, g.endPage + 1)}
              title={`${g.title} p.${g.startPage + 1}–${g.endPage + 1}`}
            />
          ))}
          {!disabled && <span class="chapter-selection" style={band(start, end)} />}
        </div>
        {(["start", "end"] as const).map((edge) => {
          const first = edge === "start";
          const label = first ? "開始" : "終了";
          const page = first ? start : end;
          const fixed = split && !first;
          return (
            <div key={edge} class={`chapter-handle ${edge}`}>
              <input
                type="range"
                min={1}
                max={count}
                step={1}
                value={page}
                disabled={disabled || fixed || count === 1}
                aria-label={`${label}スライダー`}
                aria-valuetext={`p.${page}`}
                onPointerDown={onInteract}
                onInput={(e) => move(edge, e.currentTarget.valueAsNumber)}
              />
              <div class="chapter-marker">
                <span style={{ left: `${leftBound ? position(page) : 100 - position(page)}%` }}>
                  {label}
                </span>
              </div>
            </div>
          );
        })}
      </div>
      <div class="chapter-scale" dir={leftBound ? "ltr" : "rtl"}>
        <span>p.1</span>
        <span class="chapter-key">選択中</span>
        <span class="chapter-key other">他の話</span>
        <span>p.{count}</span>
      </div>
      <p class="chapter-help">
        {leftBound ? "左綴じ" : "右綴じ"}　{leftBound ? "←" : "→"} で開始を1ページ前へ
        {split ? "（終了は固定）" : `、${leftBound ? "→" : "←"} で終了を1ページ後ろへ`}。Shift
        と同時に押すと同じ側を縮めます。入力欄では矢印キーで編集できます。
      </p>
    </>
  );
}
