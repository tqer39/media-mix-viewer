import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import {
  type ApiClient,
  ApiError,
  type BookDetail,
  type Segment,
  type SegmentInput,
} from "../api/types";
import { composing } from "../shortcuts";
import { buildSpreads, spreadIndexOf } from "../spread";
import { ChapterAxis } from "./ChapterAxis";
import { Thumb, useAsync } from "./common";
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
  leftBound,
  split,
}: Pick<ChapterProps, "book" | "client" | "serverId" | "shift"> & {
  start: number;
  end: number;
  boundary: Boundary;
  choose: (page: number) => void;
  leftBound: boolean;
  split?: Segment;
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
    <section dir={leftBound ? "ltr" : "rtl"} class="chapter-preview" aria-label="チャプターの範囲">
      {spreads.slice(first, last + 1).map((pair) => (
        <div
          class="chapter-pair"
          data-layout={pair.length === 2 ? "見開き" : "単ページ"}
          key={pair.join("-")}
        >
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
                disabled={!!split && (index <= split.startPage || index > split.endPage)}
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

function SplitReview({
  source,
  client,
  bookId,
  start,
  title,
}: {
  source: Segment;
  client: ApiClient;
  bookId: string;
  start: number;
  title: string;
}) {
  const tags = useAsync(async () => {
    if (!(client instanceof HttpClient)) return [];
    const [groups, members] = await Promise.all([
      client.listGroups(),
      client.workMemberships(bookId),
    ]);
    const ids = new Set(members.filter((m) => m.segmentId === source.id).map((m) => m.groupId));
    return groups.filter((g) => g.kind === "tag" && ids.has(g.id)).map((g) => g.name);
  }, [client, bookId, source.id]);
  return (
    <div class="split-review" aria-live="polite">
      <strong>分割後の範囲とタグ</strong>
      <p>
        前半　{source.title}（{pageRangeLabel({ ...source, endPage: start - 2 })}）
      </p>
      <small>
        元のタグをすべて保持します。
        {tags.loading
          ? "確認中…"
          : tags.error
            ? "タグ名を取得できませんでした。"
            : tags.data?.join("、") || "タグなし"}
      </small>
      <p>
        後半　{title.trim() || "新しい話"}（{pageRangeLabel({ ...source, startPage: start - 1 })}）
      </p>
      <small>タグなし。後半にはコピーしません。</small>
    </div>
  );
}

function DraftForm(
  props: ChapterProps & { initial: Draft; editing?: string; source?: Segment; onClose: () => void },
) {
  const { client, book, segments, editing, onChange, onClose } = props;
  const [d, setD] = useState(props.initial);
  const [split, setSplit] = useState(props.source);
  const [leftBound, setLeftBound] = useState(false);
  const [boundary, setBoundary] = useState<Boundary>(props.source ? "start" : "end");
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const touched = useRef(false);
  const analysis = useRef<AbortController | null>(null);
  const [status, setStatus] = useState("");
  const anchor = Number(props.initial.start) - 1;
  useEffect(() => {
    if (
      editing ||
      split ||
      !client.suggestChapter ||
      touched.current ||
      segments.some((g) => g.startPage <= anchor && anchor <= g.endPage)
    )
      return;
    const controller = new AbortController();
    analysis.current = controller;
    setStatus("候補を調べています。手入力もできます。");
    client
      .suggestChapter(book.id, anchor, controller.signal)
      .then((value) => {
        if (controller.signal.aborted || touched.current) return;
        if (
          value.startPage > anchor ||
          value.endPage < anchor ||
          value.startPage < 0 ||
          value.endPage >= book.pageCount ||
          segments.some((g) => g.startPage <= value.endPage && g.endPage >= value.startPage)
        )
          throw Error();
        setD({
          title: value.title,
          start: String(value.startPage + 1),
          end: String(value.endPage + 1),
        });
        setStatus("未確定の候補です。名前と範囲を確認してください。");
      })
      .catch(() => {
        if (!controller.signal.aborted && !touched.current)
          setStatus("候補を取得できませんでした。手動で調整できます。");
      });
    return () => controller.abort();
  }, [client, book.id, book.pageCount, anchor, editing, split, segments]);
  function touch() {
    touched.current = true;
    analysis.current?.abort();
    setStatus("");
  }
  const start = Number(d.start);
  const end = Number(d.end || d.start);
  const valid =
    Number.isInteger(start) &&
    Number.isInteger(end) &&
    start >= 1 &&
    end >= start &&
    end <= book.pageCount &&
    (!split || (start > split.startPage + 1 && end === split.endPage + 1));
  const overlap =
    valid &&
    segments.find(
      (g) => g.id !== editing && g.id !== split?.id && g.startPage < end && g.endPage >= start - 1,
    );
  const change = (field: keyof Draft, value: string) => {
    touch();
    setD((prev) => ({ ...prev, [field]: value }));
    setMsg("");
  };
  const occupied = segments.filter((g) => g.id !== editing && g.id !== split?.id);
  let lower = split ? split.startPage + 2 : 1;
  let upper = split ? split.endPage + 1 : book.pageCount;
  for (const g of occupied) {
    if (g.endPage + 1 < start) lower = Math.max(lower, g.endPage + 2);
    if (g.startPage + 1 > end) upper = Math.min(upper, g.startPage);
  }
  function move(which: Boundary, page: number) {
    if (!valid || busy || (split && which === "end")) return;
    const min = which === "start" ? lower : start;
    const max = which === "end" ? upper : end;
    const next = Math.min(max, Math.max(min, page));
    setBoundary(which);
    change(which, String(next));
  }
  // The native reader dialog initially focuses its close button, outside this form.
  useLayoutEffect(() => {
    const host: HTMLElement | null = form.current?.closest("dialog") ?? form.current;
    function key(e: KeyboardEvent) {
      if (
        e.defaultPrevented ||
        composing(e) ||
        e.ctrlKey ||
        e.altKey ||
        e.metaKey ||
        !["ArrowLeft", "ArrowRight"].includes(e.key)
      )
        return;
      if (
        e.target instanceof Element &&
        e.target.closest('input:not([type="range"]),textarea,select,[contenteditable]')
      )
        return;
      e.preventDefault();
      e.stopPropagation();
      const extendEnd = (e.key === "ArrowRight") === leftBound;
      const delta = e.shiftKey ? -1 : 1;
      move(extendEnd ? "end" : "start", extendEnd ? end + delta : start - delta);
    }
    host?.addEventListener("keydown", key);
    return () => host?.removeEventListener("keydown", key);
  });
  function select(which: Boundary) {
    setBoundary(which);
    const page = which === "start" ? start : end;
    form.current?.querySelector(`[data-page="${page}"]`)?.scrollIntoView?.({ block: "nearest" });
  }
  function pick(n: number) {
    if (split && (n <= split.startPage + 1 || n > split.endPage + 1)) return;
    touch();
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
        if (busy || overlap || !valid) return;
        const input = toInput(d, book.pageCount);
        if (typeof input === "string") {
          setMsg(input);
          return;
        }
        touch();
        setBusy(true);
        try {
          let saved: Segment[];
          if (split) {
            const { title, startPage, endPage } = split;
            saved = await client.splitSegment(book.id, split.id, {
              expected: { title, startPage, endPage },
              splitPage: input.startPage,
              title: input.title,
            });
          } else {
            saved = [
              editing
                ? await client.updateSegment(book.id, editing, input)
                : await client.createSegment(book.id, input),
            ];
          }
          onChange(
            [...segments.filter((g) => g.id !== (split?.id ?? editing)), ...saved].sort(
              (a, b) => a.startPage - b.startPage,
            ),
          );
          onClose();
        } catch (err) {
          setMsg(
            split && err instanceof ApiError && err.status === 409
              ? "元のチャプターが変更されました。再読み込みして範囲を確認してください。"
              : describeError(err),
          );
          setBusy(false);
        }
      }}
    >
      <fieldset disabled={busy}>
        <legend>
          {split ? "チャプターを分割" : editing ? "チャプターを編集" : "チャプターを追加"}
        </legend>
        <label>
          {split ? "後半の名前" : "名前"}
          <input
            aria-label="チャプターの名前"
            placeholder="例：第1話"
            value={d.title}
            onInput={(e) => change("title", e.currentTarget.value)}
          />
        </label>
        {status && <small aria-live="polite">{status}</small>}
        <div class="chapter-bounds">
          {(["start", "end"] as const).map((which) => {
            if (split && which === "end") return null;
            const label = which === "start" ? "開始" : "終了";
            const n = which === "start" ? start : end;
            const min = which === "start" ? lower : Math.max(1, start);
            const max = which === "end" ? upper : end;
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
                  min={split ? min : 1}
                  max={split ? max : book.pageCount}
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
        <ChapterAxis
          count={book.pageCount}
          start={valid ? start : 1}
          end={valid ? end : book.pageCount}
          leftBound={leftBound}
          occupied={occupied}
          split={!!split}
          disabled={!valid}
          move={move}
          onInteract={touch}
        />
        <div class="chapter-binding">
          <button
            type="button"
            aria-label="右綴じ"
            aria-pressed={!leftBound}
            onClick={() => setLeftBound(false)}
          >
            右綴じ
          </button>
          <button
            type="button"
            aria-label="左綴じ"
            aria-pressed={leftBound}
            onClick={() => setLeftBound(true)}
          >
            左綴じ
          </button>
          <small>このプレビューのみ</small>
        </div>
        {props.current && (
          <div class="chapter-current">
            表示中のページ
            {props.current.map((i, k) => (
              <button
                key={i}
                type="button"
                disabled={!!split && (i <= split.startPage || i > split.endPage)}
                onClick={() => pick(i + 1)}
              >
                {props.current?.length === 2 ? ((k === 0) !== leftBound ? "右 " : "左 ") : ""}p.
                {i + 1} を{boundary === "start" ? "開始" : "終了"}に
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
              位置が変わります。見開きは{leftBound ? "左から右" : "右から左"}に読みます。
            </p>
            <Preview
              leftBound={leftBound}
              split={split}
              {...props}
              start={start}
              end={end}
              boundary={boundary}
              choose={pick}
            />
          </>
        )}
        {split && valid && (
          <SplitReview
            source={split}
            client={client}
            bookId={book.id}
            start={start}
            title={d.title}
          />
        )}
        {overlap && (
          <p role="alert" class="error">
            「{overlap.title}」（{pageRangeLabel(overlap)}）と重なっています。
            {!editing &&
              !split &&
              (overlap.startPage < overlap.endPage ? (
                <button
                  type="button"
                  class="chapter-split-offer"
                  onClick={() => {
                    touch();
                    setSplit(overlap);
                    setBoundary("start");
                    setMsg("");
                    setD({
                      ...d,
                      start: String(Math.max(overlap.startPage + 2, start)),
                      end: String(overlap.endPage + 1),
                    });
                  }}
                >
                  「{overlap.title}」を分割する
                </button>
              ) : (
                "1ページのチャプターは分割できません。"
              ))}
          </p>
        )}
        {msg && (
          <p role="alert" class="error">
            {msg}
          </p>
        )}
        <div class="chapter-actions">
          <button type="submit" class="primary" disabled={!valid || !!overlap}>
            {busy ? "保存中…" : split ? "分割を確定して保存" : "確定して保存"}
          </button>
          <button type="button" class="chapter-reject" onClick={onClose}>
            却下
          </button>
        </div>
      </fieldset>
    </form>
  );
}

function initialDraft({ segments, current, book }: ChapterProps, auto: boolean) {
  const free = (p: number) => !segments.some((g) => g.startPage <= p && p <= g.endPage);
  const visible = current?.filter(free);
  if (auto && !visible?.length) return;
  const first = book.pages.find((p) => free(p.index))?.index;
  const page = visible?.[0] ?? current?.[0] ?? first ?? 0;
  const last = visible?.at(-1) ?? current?.at(-1) ?? page;
  return {
    initial: {
      title: `p.${page + 1}（仮）`,
      start: String(page + 1),
      end: String(last + 1),
    },
  };
}
export function SegmentEditor(props: ChapterProps) {
  const { client, book, segments, onChange, current } = props;
  const [draft, setDraft] = useState<
    { initial: Draft; editing?: string; source?: Segment } | undefined
  >(() => initialDraft(props, true));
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
              class="chapter-split"
              disabled={deleting || g.startPage === g.endPage}
              title={g.startPage === g.endPage ? "1ページのチャプターは分割できません" : undefined}
              onClick={() => {
                setError("");
                const at =
                  current?.find((i) => i > g.startPage && i <= g.endPage) ?? g.startPage + 1;
                setDraft({
                  source: g,
                  initial: { title: "", start: String(at + 1), end: String(g.endPage + 1) },
                });
              }}
            >
              分割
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
          setDraft(initialDraft(props, false));
        }}
      >
        ＋ チャプターを追加
      </button>
    </div>
  );
}
