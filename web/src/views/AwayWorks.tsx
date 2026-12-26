// Works that are out of all lists, hidden or deleted, and the way back for them. The only
// place that shows their names; the search and the page are in the address.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { ListWindow, Paged } from "../api/types";
import { booksChanged, useBookChanges } from "../groupChanges";
import { pageCount } from "../listing";
import { replaceHere } from "../media";
import { parseRoute } from "../router";
import { LoadFailure, useAsync } from "./common";
import { Pager } from "./Pager";
import "./hidden.css";

const SIZE = 50;

export interface AwayWork {
  /** What brings it back. */
  key: string;
  title: string;
  /** Where it belongs, in small letters. */
  detail: string;
  at: string;
  batch: string;
  batchBooks: number;
  /** Why a person has to look at it. */
  problem?: string;
}
export type Which = { batch: string } | { keys: string[] };
export interface News {
  text: string;
  failed?: boolean;
}

export function AwayWorks(props: {
  focus: "hidden" | "trash";
  serverId: string;
  find: string;
  page: number;
  title: string;
  /** Like "隠した", to be put before a noun. */
  did: string;
  /** Changes with the connection. */
  source: unknown;
  load: (find: string, window: ListWindow) => Promise<Paged<AwayWork>>;
  /** Never throws. */
  restore: (which: Which, tell: (text: string) => void) => Promise<News>;
  /** Why the list was refused, if the answer tells. */
  why: (error: unknown) => string | undefined;
  /** Nothing can be put back now. */
  stopped?: boolean;
  children: ComponentChildren;
}) {
  const { focus, serverId, find, page, did, source, load, stopped } = props;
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
      ...(await load(asked.trim(), { offset: (page - 1) * SIZE, limit: SIZE })),
      find: asked,
      page,
    }),
    [source, asked, page, attempt, changes],
    true,
  );
  // By key, also those that another page or search shows.
  const [chosen, setChosen] = useState<ReadonlySet<string>>(() => new Set());
  const [note, setNote] = useState<News>();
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
    if (here.name !== "admin" || here.focus !== focus || here.server !== serverId) return;
    const to = { find: here.find, page: here.page, ...next };
    replaceHere({
      name: "admin",
      server: serverId,
      focus,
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

  const still = busy || stopped;
  async function restore(which: Which) {
    if (still) return;
    setBusy(true);
    const told = await props.restore(which, (text) => setNote({ text }));
    if ("keys" in which && !told.failed)
      setChosen((old) => new Set([...old].filter((key) => !which.keys.includes(key))));
    setNote(told);
    setBusy(false);
    // The pressed button goes away with its row.
    news.current?.focus();
    booksChanged();
  }

  // The list has the books of one operation next to each other.
  const operations: AwayWork[][] = [];
  for (const book of state.data?.items ?? []) {
    const last = operations.at(-1);
    if (last?.[0]?.batch === book.batch) last.push(book);
    else operations.push([book]);
  }
  const why = props.why(state.error);
  const pager = total > SIZE && (
    <Pager
      label={`${props.title}のページ`}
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
        {props.title}
      </h3>
      {props.children}
      <input
        type="search"
        maxLength={200}
        aria-label={`${props.title}を検索`}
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
            aria-disabled={still || undefined}
            onClick={() => void restore({ keys: [...chosen] })}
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
        <p class="muted">{asked.trim() ? "合う作品はありません。" : `${did}作品はありません。`}</p>
      )}
      {operations.map(([first, ...rest]) =>
        first ? (
          <section key={first.batch} aria-label={`${when(first)} に${did}作品`}>
            <div class="hidden-when">
              <span>
                {when(first)} に{did}作品
              </span>
              {first.batchBooks > 1 && (
                <button
                  type="button"
                  aria-disabled={still || undefined}
                  onClick={() => void restore({ batch: first.batch })}
                >
                  一緒に{did} {first.batchBooks.toLocaleString()} 冊をまとめて戻す
                </button>
              )}
            </div>
            <ul>
              {[first, ...rest].map((b) => (
                <li key={b.key}>
                  <label>
                    <input
                      type="checkbox"
                      aria-label={`「${b.title}」を選ぶ`}
                      checked={chosen.has(b.key)}
                      onChange={() =>
                        setChosen((old) => {
                          const next = new Set(old);
                          if (!next.delete(b.key)) next.add(b.key);
                          return next;
                        })
                      }
                    />
                    <span>
                      {b.title}
                      <small>{b.detail}</small>
                      {b.problem && <small class="error">{b.problem}</small>}
                    </span>
                  </label>
                  <button
                    type="button"
                    aria-label={`「${b.title}」を戻す`}
                    aria-disabled={still || undefined}
                    onClick={() => void restore({ keys: [b.key] })}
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

const when = (work: AwayWork) => new Date(work.at).toLocaleString();
