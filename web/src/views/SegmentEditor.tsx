import { useState } from "preact/hooks";
import { type ApiClient, ApiError, type Segment, type SegmentInput } from "../api/types";
import { pageRangeLabel } from "../segments";

/** Form values use 1-based page numbers, as people count pages. */
interface Draft {
  title: string;
  start: string;
  end: string;
}

const emptyDraft: Draft = { title: "", start: "", end: "" };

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
  if (err instanceof ApiError && err.status === 409) return "ほかの区切りとページが重なっています";
  if (err instanceof ApiError && err.status === 400) return "名前とページの範囲を確かめてください";
  return err instanceof Error ? err.message : String(err);
}

function DraftForm(props: {
  initial: Draft;
  pageCount: number;
  submitLabel: string;
  onSubmit: (input: SegmentInput) => Promise<void>;
  onCancel?: () => void;
}) {
  const [d, setD] = useState(props.initial);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <form
      class="segment-form"
      onSubmit={async (e) => {
        e.preventDefault();
        const input = toInput(d, props.pageCount);
        if (typeof input === "string") {
          setMsg(input);
          return;
        }
        setBusy(true);
        try {
          await props.onSubmit(input);
          setD(props.initial);
          setMsg("");
        } catch (err) {
          setMsg(describeError(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <input
        aria-label="区切りの名前"
        placeholder="名前（例: 第1話）"
        value={d.title}
        onInput={(e) => {
          const title = e.currentTarget.value;
          setD((prev) => ({ ...prev, title }));
        }}
      />
      <input
        aria-label="始まりのページ"
        type="number"
        min={1}
        max={props.pageCount}
        placeholder="p"
        value={d.start}
        onInput={(e) => {
          const start = e.currentTarget.value;
          setD((prev) => ({ ...prev, start }));
        }}
      />
      <span>〜</span>
      <input
        aria-label="終わりのページ"
        type="number"
        min={1}
        max={props.pageCount}
        placeholder="p"
        value={d.end}
        onInput={(e) => {
          const end = e.currentTarget.value;
          setD((prev) => ({ ...prev, end }));
        }}
      />
      <button type="submit" disabled={busy}>
        {props.submitLabel}
      </button>
      {props.onCancel && (
        <button type="button" onClick={props.onCancel}>
          やめる
        </button>
      )}
      {msg && <span class="error">{msg}</span>}
    </form>
  );
}

/** Lists, adds, edits and removes the segments of one book. */
export function SegmentEditor(props: {
  client: ApiClient;
  bookId: string;
  pageCount: number;
  segments: Segment[];
  onChange: (segments: Segment[]) => void;
  readHref: (page: number) => string;
}) {
  const { client, bookId, pageCount, segments, onChange } = props;
  const [editing, setEditing] = useState<string | null>(null);
  const [error, setError] = useState("");
  const sorted = (list: Segment[]) => [...list].sort((a, b) => a.startPage - b.startPage);

  return (
    <div class="segments">
      {segments.length === 0 && <p class="muted">区切りはまだありません。</p>}
      <ul class="segment-list">
        {segments.map((g) =>
          editing === g.id ? (
            <li key={g.id}>
              <DraftForm
                initial={{
                  title: g.title,
                  start: String(g.startPage + 1),
                  end: String(g.endPage + 1),
                }}
                pageCount={pageCount}
                submitLabel="保存"
                onCancel={() => setEditing(null)}
                onSubmit={async (input) => {
                  const updated = await client.updateSegment(bookId, g.id, input);
                  onChange(sorted(segments.map((x) => (x.id === g.id ? updated : x))));
                  setEditing(null);
                }}
              />
            </li>
          ) : (
            <li key={g.id} class="segment-row">
              <a href={props.readHref(g.startPage)}>{g.title}</a>
              <span class="muted">{pageRangeLabel(g)}</span>
              <button type="button" onClick={() => setEditing(g.id)}>
                編集
              </button>
              <button
                type="button"
                class="danger"
                onClick={async () => {
                  try {
                    await client.deleteSegment(bookId, g.id);
                    onChange(segments.filter((x) => x.id !== g.id));
                    setError("");
                  } catch (err) {
                    setError(describeError(err));
                  }
                }}
              >
                削除
              </button>
            </li>
          ),
        )}
      </ul>
      {error && <p class="error">{error}</p>}
      <h3>区切りを追加</h3>
      <DraftForm
        initial={emptyDraft}
        pageCount={pageCount}
        submitLabel="追加"
        onSubmit={async (input) => {
          const created = await client.createSegment(bookId, input);
          onChange(sorted([...segments, created]));
        }}
      />
    </div>
  );
}
