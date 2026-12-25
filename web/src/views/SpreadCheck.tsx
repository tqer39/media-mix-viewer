import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { ApiClient, BookDetail } from "../api/types";
import { href } from "../router";
import { clientFor, endpointTagOf, findServer } from "../servers";
import { useShortcut } from "../shortcuts";
import { buildSpreads, isWide } from "../spread";
import { Thumb, useAsync, WorkFailure } from "./common";

/** Why a page is shown alone without the user asking for it, if it is. */
function inherentReason(book: BookDetail, index: number): string | null {
  if (index === 0) return "表紙";
  const p = book.pages[index];
  return p && isWide(p) ? "横長" : null;
}

function sameSet(a: readonly number[], b: Set<number>): boolean {
  return a.length === b.size && a.every((x) => b.has(x));
}

function CheckBody(props: {
  serverId: string;
  client: ApiClient;
  book: BookDetail;
  page?: number;
}) {
  const { serverId, client, book, page } = props;
  const [saved, setSaved] = useState(book.settings);
  const [shift, setShift] = useState(book.settings.shift);
  const [single, setSingle] = useState(() => new Set(book.settings.singlePages));
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);

  // Same layout function as the reader, in two-page mode.
  const spreads = useMemo(
    () => buildSpreads(book.pages, { double: true, shift, singlePages: [...single] }),
    [book.pages, shift, single],
  );
  const dirty = shift !== saved.shift || !sameSet(saved.singlePages, single);

  // Coming from the reader: show the spread that was on screen, not the start of the book.
  const here = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (page !== undefined) here.current?.scrollIntoView?.({ block: "center" });
  }, [page]);

  const toggle = (i: number) => {
    setSingle((prev) => {
      const next = new Set(prev);
      if (next.has(i)) next.delete(i);
      else next.add(i);
      return next;
    });
    setMessage("");
  };

  const save = async () => {
    setBusy(true);
    const settings = { shift, singlePages: [...single].sort((a, b) => a - b) };
    try {
      await client.putSettings(book.id, settings);
      setSaved(settings);
      setMessage("保存しました");
    } catch (err) {
      setMessage(`保存できませんでした: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <div class="check-bar">
        <label>
          <input
            type="checkbox"
            checked={shift}
            onChange={(e) => {
              setShift(e.currentTarget.checked);
              setMessage("");
            }}
          />
          1ページずらす
        </label>
        <span class="muted">
          最初に2ページの組になるところから組を1ページずらします。表紙・横長・単独のページが優先で、その後は組み直します。
        </span>
        <span class="muted">ページを押すと「単独で表示」を切り替えます</span>
        <button type="button" onClick={save} disabled={!dirty || busy}>
          保存
        </button>
        <button
          type="button"
          disabled={!dirty || busy}
          onClick={() => {
            setShift(saved.shift);
            setSingle(new Set(saved.singlePages));
            setMessage("");
          }}
        >
          元に戻す
        </button>
        <span class="muted">{message || (dirty ? "未保存の変更があります" : "")}</span>
      </div>
      <ol class="check-grid">
        {spreads.map((spread) => {
          const reading = page !== undefined && spread.includes(page);
          return (
            <li
              key={spread.join("-")}
              ref={reading ? here : undefined}
              aria-current={reading ? "location" : undefined}
              class={`check-spread ${spread.length > 1 ? "two" : "one"}`}
            >
              {reading && <span class="check-here">読んでいたページ</span>}
              <div class="check-pages">
                {spread.map((i) => {
                  const reason = inherentReason(book, i);
                  const forced = single.has(i);
                  return (
                    <button
                      type="button"
                      key={i}
                      class={`check-page${forced ? " forced" : ""}`}
                      disabled={reason !== null}
                      aria-pressed={forced}
                      title={reason ?? (forced ? "単独表示をやめる" : "単独で表示する")}
                      onClick={() => toggle(i)}
                    >
                      <Thumb
                        client={client}
                        serverId={serverId}
                        bookId={book.id}
                        page={i}
                        alt={`ページ ${i + 1}`}
                      />
                      <span class="check-label">
                        {i + 1}
                        {reason ? `・${reason}` : forced ? "・単独" : ""}
                      </span>
                    </button>
                  );
                })}
              </div>
              <a
                class="check-read"
                href={href({
                  name: "reader",
                  serverId,
                  bookId: book.id,
                  page: spread[0] ?? 0,
                  at: endpointTagOf(serverId),
                })}
              >
                ここから読む
              </a>
            </li>
          );
        })}
      </ol>
    </>
  );
}

/** Lists the book's spreads as thumbnails so mismatched pairs can be fixed in place. */
export function SpreadCheck(props: { serverId: string; bookId: string; page?: number }) {
  const server = findServer(props.serverId);
  const client = server ? clientFor(server) : null;
  useShortcut("up", () => {
    location.hash = href({ name: "book", serverId: props.serverId, bookId: props.bookId });
  });
  const state = useAsync(
    () =>
      client ? client.getBook(props.bookId) : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.bookId],
  );
  if (state.error !== undefined)
    return (
      <main class="page">
        <a href={href({ name: "book", serverId: props.serverId, bookId: props.bookId })}>
          ← 作品詳細
        </a>
        <WorkFailure serverId={props.serverId} error={state.error} />
      </main>
    );
  return (
    <main class="page">
      <header class="bar">
        <a href={href({ name: "book", serverId: props.serverId, bookId: props.bookId })}>
          ← 作品詳細
        </a>
        <h1>見開きの確認{state.data ? `: ${state.data.title}` : ""}</h1>
      </header>
      {state.loading && <p class="muted">読み込み中…</p>}
      {state.data && client && (
        <CheckBody serverId={props.serverId} client={client} book={state.data} page={props.page} />
      )}
    </main>
  );
}
