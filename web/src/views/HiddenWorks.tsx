// The works hidden on one connection, and the way back for them. The only place that shows
// their names; the search and the page are in the address.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { HiddenBook } from "../api/types";
import { booksChanged, useBookChanges } from "../groupChanges";
import { pageCount } from "../listing";
import { replaceHere } from "../media";
import { parseRoute } from "../router";
import { LoadFailure, useAsync } from "./common";
import { refused } from "./HideWorks";
import { Pager } from "./Pager";
import "./hidden.css";

const SIZE = 50;

export function HiddenWorks(props: {
  client: HttpClient;
  serverId: string;
  find: string;
  page: number;
}) {
  const { client, serverId, find, page } = props;
  const [attempt, retry] = useState(0);
  const changes = useBookChanges();
  // Typing changes the address at once, but asks the server only after a pause. An address
  // reached in another way, such as with Back, is asked for at once.
  const typed = useRef<string | undefined>(undefined);
  const [paused, pause] = useState(find);
  const asked = typed.current === find ? paused : find;
  useEffect(() => {
    if (typed.current !== find) {
      typed.current = undefined;
      pause(find);
      return;
    }
    const timer = setTimeout(() => pause(find), 200);
    return () => clearTimeout(timer);
  }, [find]);
  const state = useAsync(
    async () => ({
      ...(await client.listHidden(asked.trim(), { offset: (page - 1) * SIZE, limit: SIZE })),
      find: asked,
      page,
    }),
    [client, asked, page, attempt, changes],
    true,
  );
  // By ID, also those that another page or search shows.
  const [chosen, setChosen] = useState<ReadonlySet<string>>(() => new Set());
  const [note, setNote] = useState<{ text: string; failed?: boolean }>();
  const [busy, setBusy] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const news = useRef<HTMLParagraphElement>(null);
  useLayoutEffect(() => {
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus();
  }, []);

  /** Pages and typing correct the address in place: one step back leaves the list. */
  function change(next: { find?: string; page?: number }) {
    const here = parseRoute(location.hash);
    if (here.name !== "admin" || here.focus !== "hidden" || here.server !== serverId) return;
    const to = { find: here.find, page: here.page, ...next };
    replaceHere({
      name: "admin",
      server: serverId,
      focus: "hidden",
      ...(to.find && { find: to.find }),
      ...(to.page && to.page > 1 && { page: to.page }),
    });
  }
  const total = state.data?.total ?? 0;
  useEffect(() => {
    // Only by the answer to this very address: the last search may have had fewer pages.
    if (state.data?.find !== find || state.data.page !== page) return;
    if (page > pageCount(total, SIZE)) change({ page: pageCount(total, SIZE) });
  }, [state.data]);

  async function restore(which: { batch: string } | { books: string[] }) {
    if (busy) return;
    setBusy(true);
    try {
      const count = await client.restoreHidden(which);
      if ("books" in which)
        setChosen((old) => new Set([...old].filter((id) => !which.books.includes(id))));
      setNote({
        text: count > 0 ? `${count.toLocaleString()} 冊を戻しました。` : "もう戻っています。",
      });
    } catch (e) {
      setNote({
        text: refused(e) ?? "戻せたか分かりません。通信状態を確認して、もう一度押してください。",
        failed: true,
      });
    }
    setBusy(false);
    // The pressed button goes away with its row.
    news.current?.focus();
    booksChanged();
  }

  // The list has the books of one operation next to each other.
  const operations: HiddenBook[][] = [];
  for (const book of state.data?.items ?? []) {
    const last = operations.at(-1);
    if (last?.[0]?.batch === book.batch) last.push(book);
    else operations.push([book]);
  }
  const why = refused(state.error);
  const pager = total > SIZE && (
    <Pager
      label="隠した作品のページ"
      page={page}
      size={SIZE}
      total={total}
      onPage={(n) => change({ page: n })}
      jump
    />
  );
  return (
    <section class="hidden-works">
      <h3 ref={heading} tabIndex={-1}>
        隠した作品
      </h3>
      <p class="muted">
        ここにある作品は、管理者にも、ほかの画面では見えません。戻すと、読書の位置やタグも元どおりになります。
      </p>
      <input
        type="search"
        maxLength={200}
        aria-label="隠した作品を検索"
        placeholder="題名・シリーズ名で検索"
        value={find}
        onInput={(e) => {
          typed.current = e.currentTarget.value;
          change({ find: e.currentTarget.value, page: 1 });
        }}
      />
      <p ref={news} role="status" tabIndex={-1} class={note?.failed ? "error" : undefined}>
        {note?.text}
      </p>
      {chosen.size > 0 && (
        <div class="actions">
          <button
            type="button"
            aria-disabled={busy || undefined}
            onClick={() => void restore({ books: [...chosen] })}
          >
            選んだ {chosen.size.toLocaleString()} 冊を戻す
          </button>
          <button type="button" onClick={() => setChosen(new Set())}>
            選択を解除
          </button>
        </div>
      )}
      {state.loading && !state.data && <p class="muted">読み込み中…</p>}
      {why ? (
        <p class="notice" role="alert">
          {why}
        </p>
      ) : (
        state.error !== undefined && (
          <LoadFailure error={state.error} onRetry={() => retry((n) => n + 1)} />
        )
      )}
      {state.data && state.error === undefined && total === 0 && (
        <p class="muted">{asked.trim() ? "合う作品はありません。" : "隠した作品はありません。"}</p>
      )}
      {operations.map(([first, ...rest]) =>
        first ? (
          <section key={first.batch} aria-label={`${when(first)} に隠した作品`}>
            <div class="hidden-when">
              <span>{when(first)} に隠した作品</span>
              {first.batchBooks > 1 && (
                <button
                  type="button"
                  aria-disabled={busy || undefined}
                  onClick={() => void restore({ batch: first.batch })}
                >
                  一緒に隠した {first.batchBooks.toLocaleString()} 冊をまとめて戻す
                </button>
              )}
            </div>
            <ul>
              {[first, ...rest].map((b) => (
                <li key={b.id}>
                  <label>
                    <input
                      type="checkbox"
                      aria-label={`「${b.title}」を選ぶ`}
                      checked={chosen.has(b.id)}
                      onChange={() =>
                        setChosen((old) => {
                          const next = new Set(old);
                          if (!next.delete(b.id)) next.add(b.id);
                          return next;
                        })
                      }
                    />
                    <span>
                      {b.title}
                      <small>
                        {b.seriesTitle} · {b.mountName}
                      </small>
                    </span>
                  </label>
                  <button
                    type="button"
                    aria-label={`「${b.title}」を戻す`}
                    aria-disabled={busy || undefined}
                    onClick={() => void restore({ books: [b.id] })}
                  >
                    戻す
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ) : null,
      )}
      {pager}
    </section>
  );
}

const when = (book: HiddenBook) => new Date(book.hiddenAt).toLocaleString();
