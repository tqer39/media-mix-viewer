import { useEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { BookDetail } from "../api/types";
import { Thumb } from "./common";

export type Selection = { pages: Set<number>; anchor?: number };
type Operation = "delete" | "restore" | "empty";
const labels = {
  delete: "選択ページを削除",
  restore: "直前の削除を復元",
  empty: "この巻のゴミ箱を空にする",
};

export function PageActions({
  client,
  bookId,
  serverId,
  edit,
  range,
  setRange,
}: {
  client: HttpClient;
  bookId: string;
  serverId: string;
  edit: NonNullable<BookDetail["pageEdit"]>;
  range?: Selection;
  setRange: (value: Selection | undefined) => void;
}) {
  const [op, setOp] = useState<Operation>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const [offset, setOffset] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null);
  const live = useRef(false);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  useEffect(() => {
    if (op) dialog.current?.showModal();
    else dialog.current?.close();
  }, [op]);
  const pages = Array.from(range?.pages ?? []).sort((a, b) => a - b);
  const n = pages.length;
  function confirm(action: Operation) {
    setOffset(0);
    setError(false);
    setOp(action);
  }
  async function submit(action: Operation) {
    if (busy) return;
    setBusy(true);
    try {
      await client.editPages(bookId, {
        action: action === "delete" ? "deleteSelected" : action,
        pages: action === "delete" ? pages : undefined,
        version: edit.version,
        first: action === "delete" ? (pages[0] ?? 0) : 0,
        last: action === "delete" ? (pages.at(-1) ?? 0) : 0,
      });
      if (live.current) location.reload();
    } catch {
      if (live.current) {
        setBusy(false);
        setError(true);
      }
    }
  }
  return (
    <div class="page-actions">
      <div class="actions">
        <button
          type="button"
          aria-pressed={!!range}
          disabled={edit.count < 2}
          onClick={() => setRange(range ? undefined : { pages: new Set() })}
        >
          {range ? "選択をやめる" : "範囲を選択"}
        </button>
        {range && n > 0 && (
          <button class="clear-pages" type="button" onClick={() => setRange({ pages: new Set() })}>
            全解除
          </button>
        )}
        {range && n > 0 && (
          <button type="button" disabled={n >= edit.count} onClick={() => confirm("delete")}>
            削除前に確認（{n}枚）
          </button>
        )}
        {edit.depth > 0 && (
          <>
            <button type="button" onClick={() => confirm("restore")}>
              {labels.restore}
            </button>
            <button type="button" onClick={() => confirm("empty")}>
              {labels.empty}（{edit.depth}件）
            </button>
          </>
        )}
      </div>
      {edit.count === 1 && (
        <p role="status">1ページの巻はページを削除できません。最低1ページを残す必要があります。</p>
      )}
      {range && (
        <p aria-live="polite">
          {n}枚選択中 · Shift＋クリック、Shift＋Space
          または各ページの範囲ボタンでまとめて選択・解除できます。
          {n >= edit.count && " 最低1ページを残してください。"}
        </p>
      )}
      <dialog
        ref={dialog}
        onCancel={(e) => {
          if (busy) e.preventDefault();
          else setOp(undefined);
        }}
        aria-label="ページ操作の確認"
      >
        {op && (
          <>
            <h3>{labels[op]}</h3>
            {op === "delete" ? (
              <>
                <p>選択した計{n}枚を削除します。元の巻はゴミ箱に退避します。</p>
                <div class="page-grid">
                  {pages.slice(offset, offset + 12).map((page) => {
                    return (
                      <div key={page}>
                        <Thumb
                          client={client}
                          bookId={bookId}
                          serverId={serverId}
                          page={page}
                          margin="0px"
                          alt=""
                        />
                        {page + 1}
                      </div>
                    );
                  })}
                </div>
                {n > 12 && (
                  <div class="actions">
                    <button type="button" disabled={!offset} onClick={() => setOffset(offset - 12)}>
                      前の12枚
                    </button>
                    <button
                      type="button"
                      disabled={offset + 12 >= n}
                      onClick={() => setOffset(offset + 12)}
                    >
                      次の12枚
                    </button>
                  </div>
                )}
              </>
            ) : (
              <p>
                {op === "restore"
                  ? "この巻を直前の削除前の状態に戻します。"
                  : `この巻の退避ファイル${edit.depth}件を完全に削除します。元に戻せません。`}
              </p>
            )}
            {error && (
              <p role="alert">
                操作を確認できませんでした。再読み込みして巻の状態、権限、空き容量を確認してください。
              </p>
            )}
            <div class="actions">
              <button type="button" disabled={busy} onClick={() => setOp(undefined)}>
                キャンセル
              </button>
              <button type="button" disabled={busy || error} onClick={() => void submit(op)}>
                {busy ? "処理中…" : labels[op]}
              </button>
            </div>
          </>
        )}
      </dialog>
    </div>
  );
}
