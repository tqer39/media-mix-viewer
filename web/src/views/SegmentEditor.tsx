import { useMemo, useRef, useState } from "preact/hooks";
import {
  type ApiClient,
  ApiError,
  type BookDetail,
  type Segment,
  type SegmentInput,
} from "../api/types";
import { buildSpreads, spreadIndexOf } from "../spread";
import { Thumb } from "./common";
import "./chapters.css";
import { pageRangeLabel } from "../segments";

/** Form values use 1-based page numbers, as people count pages. */
interface Draft {
  title: string;
  start: string;
  end: string;
}

export function toInput(d: Draft, pageCount: number): SegmentInput | string {
  const title = d.title.trim();
  if (!title) return "名前を入れてください";
  const start = Number(d.start);
  const end = Number(d.end || d.start);
  if (!Number.isInteger(start) || !Number.isInteger(end) || start < 1 || end > pageCount) {
    return `ページは 1〜${pageCount} の範囲で入れてください`;
  }
  if (end < start) return "終わりのページは始まりのページより後にしてください";
  return { title, startPage: start - 1, endPage: end - 1 };
}

function describeError(err: unknown): string {
  if (err instanceof ApiError && err.status === 409)
    return "ほかのチャプターとページが重なっています";
  if (err instanceof ApiError && err.status === 400) return "名前とページの範囲を確かめてください";
  return err instanceof Error ? err.message : String(err);
}

type Boundary = "start" | "end";
type ChapterProps = {
  client: ApiClient;
  serverId: string;
  book: BookDetail;
  segments: Segment[];
  onChange: (segments: Segment[]) => void;
  current?: number[];
  shift?: boolean;
  readHref?: (page: number) => string;
  onJump?: (page: number) => void;
};

function Preview({
  book,
  client,
  serverId,
  shift,
  start,
  end,
  boundary,
  choose,
}: Pick<ChapterProps, "book" | "client" | "serverId" | "shift"> & {
  start: number;
  end: number;
  boundary: Boundary;
  choose: (page: number) => void;
}) {
  const spreads = useMemo(
    () =>
      buildSpreads(book.pages, {
        double: true,
        shift: shift ?? book.settings.shift,
        singlePages: book.settings.singlePages,
      }),
    [book.pages, book.settings, shift],
  );
  // Keep pairs intact. The spread containing the adjacent page supplies 1–2 context pages.
  const first = spreadIndexOf(spreads, Math.max(0, start - 2));
  const last = spreadIndexOf(spreads, Math.min(book.pageCount - 1, end));
  return (
    <section class="chapter-preview" aria-label="チャプターの範囲">
      {spreads.slice(first, last + 1).map((pair) => (
        <div class="chapter-pair" key={pair.join("-")}>
          {pair.map((index) => {
            const n = index + 1;
            const included = n >= start && n <= end;
            const label = !included
              ? "範囲外"
              : start === end
                ? "開始・終了"
                : n === start
                  ? "開始"
                  : n === end
                    ? "終了"
                    : "範囲内";
            return (
              <button
                type="button"
                key={index}
                data-page={n}
                class={`chapter-page ${included ? "in-range" : "outside"}`}
                aria-label={`p.${n}（${label}）を${boundary === "start" ? "開始" : "終了"}にする`}
                onClick={() => choose(n)}
              >
                <Thumb client={client} serverId={serverId} bookId={book.id} page={index} alt="" />
                <span>
                  <strong>p.{n}</strong> {label}
                </span>
              </button>
            );
          })}
        </div>
      ))}
    </section>
  );
}

function DraftForm(
  props: ChapterProps & { initial: Draft; editing?: string; onClose: () => void },
) {
  const { client, book, segments, editing, onChange, onClose } = props;
  const [d, setD] = useState(props.initial);
  const [boundary, setBoundary] = useState<Boundary>("end");
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const start = Number(d.start);
  const end = Number(d.end || d.start);
  const valid =
    Number.isInteger(start) &&
    Number.isInteger(end) &&
    start >= 1 &&
    end >= start &&
    end <= book.pageCount;
  const overlap =
    valid && segments.find((g) => g.id !== editing && g.startPage < end && g.endPage >= start - 1);
  const change = (field: keyof Draft, value: string) => {
    setD((prev) => ({ ...prev, [field]: value }));
    setMsg("");
  };
  function select(which: Boundary) {
    setBoundary(which);
    const page = which === "start" ? start : end;
    form.current?.querySelector(`[data-page="${page}"]`)?.scrollIntoView?.({ block: "nearest" });
  }
  function pick(n: number) {
    // When a new boundary crosses the other, start a one-page selection there.
    if ((boundary === "start" && n > end) || (boundary === "end" && n < start)) {
      setD((prev) => ({ ...prev, start: String(n), end: String(n) }));
      setMsg("");
    } else change(boundary, String(n));
  }
  return (
    <form
      ref={form}
      class="chapter-form"
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy || overlap) return;
        const input = toInput(d, book.pageCount);
        if (typeof input === "string") {
          setMsg(input);
          return;
        }
        setBusy(true);
        try {
          const saved = editing
            ? await client.updateSegment(book.id, editing, input)
            : await client.createSegment(book.id, input);
          onChange(
            [...segments.filter((g) => g.id !== editing), saved].sort(
              (a, b) => a.startPage - b.startPage,
            ),
          );
          onClose();
        } catch (err) {
          setMsg(describeError(err));
          setBusy(false);
        }
      }}
    >
      <fieldset disabled={busy}>
        <legend>{editing ? "チャプターを編集" : "チャプターを追加"}</legend>
        <label>
          名前
          <input
            aria-label="チャプターの名前"
            placeholder="例：第1話"
            value={d.title}
            onInput={(e) => change("title", e.currentTarget.value)}
          />
        </label>
        <div class="chapter-bounds">
          {(["start", "end"] as const).map((which) => {
            const label = which === "start" ? "開始" : "終了";
            const n = which === "start" ? start : end;
            const min = which === "start" ? 1 : Math.max(1, start);
            const max = which === "end" ? book.pageCount : end;
            return (
              <div class="chapter-bound" key={which}>
                <button
                  type="button"
                  aria-label={`${label}ページを選ぶ`}
                  aria-pressed={boundary === which}
                  onClick={() => select(which)}
                >
                  {label}
                </button>
                <button
                  type="button"
                  aria-label={`${label}を1ページ前に`}
                  disabled={n <= min}
                  onClick={() => {
                    setBoundary(which);
                    change(which, String(n - 1));
                  }}
                >
                  −
                </button>
                <input
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={book.pageCount}
                  aria-label={`${label}ページ`}
                  value={d[which]}
                  onFocus={() => setBoundary(which)}
                  onInput={(e) => change(which, e.currentTarget.value)}
                />
                <button
                  type="button"
                  aria-label={`${label}を1ページ後に`}
                  disabled={n >= max}
                  onClick={() => {
                    setBoundary(which);
                    change(which, String(n + 1));
                  }}
                >
                  ＋
                </button>
              </div>
            );
          })}
        </div>
        {props.current && (
          <div class="chapter-current">
            表示中のページ
            {props.current.map((i, k) => (
              <button key={i} type="button" onClick={() => pick(i + 1)}>
                {props.current?.length === 2 ? (k === 0 ? "右 " : "左 ") : ""}p.{i + 1} を
                {boundary === "start" ? "開始" : "終了"}に
              </button>
            ))}
          </div>
        )}
        <p class="chapter-summary" aria-live="polite">
          {valid ? (
            <>
              <strong>
                p.{start} – {end}　計 {end - start + 1} ページ
              </strong>
              　青枠が範囲内です。
            </>
          ) : (
            "開始と終了のページを確認してください。"
          )}
        </p>
        {valid && (
          <>
            <p class="chapter-help">
              ページを押すと{boundary === "start" ? "開始" : "終了"}
              位置が変わります。見開きは右から左に読みます。
            </p>
            <Preview {...props} start={start} end={end} boundary={boundary} choose={pick} />
          </>
        )}
        {overlap && (
          <p role="alert" class="error">
            「{overlap.title}」（{pageRangeLabel(overlap)}）と重なっています。
          </p>
        )}
        {msg && (
          <p role="alert" class="error">
            {msg}
          </p>
        )}
        <div class="chapter-actions">
          <button type="submit" class="primary" disabled={!valid || !!overlap}>
            {busy ? "保存中…" : "確定して保存"}
          </button>
          <button type="button" class="chapter-reject" onClick={onClose}>
            却下
          </button>
        </div>
      </fieldset>
    </form>
  );
}

export function SegmentEditor(props: ChapterProps) {
  const { client, book, segments, onChange, current } = props;
  const [draft, setDraft] = useState<{ initial: Draft; editing?: string }>();
  const [error, setError] = useState("");
  const [deleting, setDeleting] = useState(false);
  if (draft) return <DraftForm {...props} {...draft} onClose={() => setDraft(undefined)} />;
  return (
    <div class="segments">
      {segments.length === 0 && (
        <p class="muted">チャプターはまだありません。話の範囲を指定して追加できます。</p>
      )}
      <ul class="segment-list">
        {segments.map((g) => (
          <li class="segment-row" key={g.id}>
            {props.readHref ? (
              <a href={props.readHref(g.startPage)}>{g.title}</a>
            ) : (
              <button type="button" onClick={() => props.onJump?.(g.startPage)}>
                {g.title}
              </button>
            )}
            <span class="muted">{pageRangeLabel(g)}</span>
            <button
              type="button"
              disabled={deleting}
              onClick={() => {
                setError("");
                setDraft({
                  editing: g.id,
                  initial: {
                    title: g.title,
                    start: String(g.startPage + 1),
                    end: String(g.endPage + 1),
                  },
                });
              }}
            >
              編集
            </button>
            <button
              type="button"
              class="danger"
              disabled={deleting}
              onClick={async () => {
                if (
                  !window.confirm(
                    "「" +
                      g.title +
                      "」を削除しますか？ このチャプターのタグとの関連も削除されます。",
                  )
                )
                  return;
                setDeleting(true);
                setError("");
                try {
                  await client.deleteSegment(book.id, g.id);
                  onChange(segments.filter((x) => x.id !== g.id));
                } catch (err) {
                  setError(describeError(err));
                } finally {
                  setDeleting(false);
                }
              }}
            >
              削除
            </button>
          </li>
        ))}
      </ul>
      {error && (
        <p class="error" role="alert">
          {error}
        </p>
      )}
      <button
        type="button"
        class="chapter-add"
        disabled={deleting || !book.pageCount}
        onClick={() => {
          setError("");
          let first = 0;
          for (const g of segments) {
            if (g.startPage > first) break;
            first = Math.max(first, g.endPage + 1);
          }
          const start = (current?.[0] ?? (first < book.pageCount ? first : 0)) + 1;
          const end = current?.length ? (current[current.length - 1] ?? 0) + 1 : start;
          setDraft({ initial: { title: "", start: String(start), end: String(end) } });
        }}
      >
        ＋ チャプターを追加
      </button>
    </div>
  );
}
