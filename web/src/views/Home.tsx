import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ContinueItem } from "../api/types";
import { CARD_SIZES, type Layout, readLayout, saveLayout, WIDTHS } from "../layout";
import {
  listPosition,
  listState,
  openList,
  pageCount,
  saveListPosition,
  withList,
  withPageSize,
} from "../listing";
import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, loadServers, type ServerConfig } from "../servers";
import { ErrorNote, LinkMark, Thumb, useAsync } from "./common";
import { Groups } from "./Groups";
import { Pager } from "./Pager";
import { useLinkData, useLinkRevision } from "./pairs";

interface ContinueEntry {
  server: ServerConfig;
  item: ContinueItem;
}

async function loadContinue(servers: ServerConfig[]): Promise<ContinueEntry[]> {
  const results = await Promise.allSettled(
    servers.map(async (server) =>
      (await clientFor(server).listContinue()).map((item) => ({ server, item })),
    ),
  );
  return results
    .flatMap((r) => (r.status === "fulfilled" ? r.value : []))
    .map((e) => {
      const p = newestProgress(e.item.progress, localProgress(e.server, e.item.book.id));
      return p ? { ...e, item: { ...e.item, progress: p } } : e;
    })
    .filter((e) => !e.item.progress.completed)
    .sort((a, b) => b.item.progress.updatedAt.localeCompare(a.item.progress.updatedAt));
}

type ListParams = Record<string, string>;

function go(params: ListParams) {
  location.hash = href({ name: "home", params });
}

function ServerSeries(props: {
  server: ServerConfig;
  showName: boolean;
  params?: ListParams;
  /** The list URL; a section reports when it has loaded what that URL asks for. */
  listKey: string;
  onSettled: (id: string, listKey: string) => void;
}) {
  const { server, params } = props;
  const client = clientFor(server);
  const { size, page, group } = listState(params, server.id);
  const section = useRef<HTMLElement>(null);
  const want = JSON.stringify([page, size, group]);
  // Keep the previous page on screen while the next one loads, so the layout
  // does not collapse; this component never changes server. A filtered view
  // lists the group instead (in Groups), so the series are not fetched.
  const state = useAsync(
    async () => ({
      want,
      page: group ? undefined : await client.listSeries({ offset: (page - 1) * size, limit: size }),
    }),
    [server.id, want],
    true,
  );
  const data = state.data?.page;
  const total = data?.total ?? 0;
  const [groupLoaded, setGroupLoaded] = useState("");
  const settled = group ? groupLoaded === want : !state.loading && state.data?.want === want;
  useEffect(() => {
    if (settled) props.onSettled(server.id, props.listKey);
  }, [settled, props.listKey]);
  useEffect(() => {
    // A page past the end (the library shrank): show the last page instead.
    if (data && page > pageCount(total, size)) {
      location.replace(
        href({
          name: "home",
          params: withList(params, server.id, { page: pageCount(total, size) }),
        }),
      );
    }
  }, [data]);
  const toPage = (next: number) => {
    go(withList(params, server.id, { page: next }));
    // From the lower pager, bring the top of this list back into view.
    const top = section.current?.getBoundingClientRect().top;
    if (top !== undefined && top < 0) section.current?.scrollIntoView();
  };
  const pager = (label: string, withSize: boolean) => (
    <Pager
      label={label}
      page={page}
      size={size}
      total={total}
      onPage={toPage}
      onSize={withSize ? (n) => go(withPageSize(params, n)) : undefined}
    />
  );
  return (
    <section ref={section}>
      <h2>{props.showName ? server.name : "ライブラリ"}</h2>
      {state.data && client instanceof HttpClient && (
        <Groups
          client={client}
          serverId={server.id}
          selected={group}
          onSelect={(id) => go(withList(params, server.id, { group: id }))}
          list={{
            page,
            size,
            onPage: toPage,
            onSize: (n) => go(withPageSize(params, n)),
            onLoaded: () => setGroupLoaded(want),
          }}
        />
      )}
      {!group && (
        <>
          {state.loading && !data && <p class="muted">読み込み中…</p>}
          {state.error !== undefined && <ErrorNote error={state.error} />}
          {data && total === 0 && <p class="muted">作品がありません。</p>}
          {data && total > 0 && pager("ページ（上）", true)}
          <ul class="grid" aria-busy={state.loading}>
            {data?.items.map((s) => (
              <li key={s.id}>
                <a
                  href={href({ name: "series", serverId: server.id, seriesId: s.id })}
                  class="card"
                >
                  <Thumb client={client} serverId={server.id} bookId={s.coverBookId} alt="" />
                  <span class="card-title">{s.title}</span>
                  <span class="card-sub">
                    {s.mountName && `${s.mountName} · `}
                    {s.bookCount} 冊
                  </span>
                </a>
              </li>
            ))}
          </ul>
          {data && total > size && pager("ページ（下）", false)}
        </>
      )}
    </section>
  );
}

function LayoutControls() {
  const [layout, setLayout] = useState(readLayout);
  const change = (next: Layout) => {
    saveLayout(next);
    setLayout(next);
  };
  return (
    <div class="layout-controls">
      <label>
        幅
        <select
          value={layout.width}
          onChange={(e) => change({ ...layout, width: e.currentTarget.value as Layout["width"] })}
        >
          {WIDTHS.map((w) => (
            <option key={w.id} value={w.id}>
              {w.label}
            </option>
          ))}
        </select>
      </label>
      <label>
        サムネイル
        <select
          value={layout.card}
          onChange={(e) => change({ ...layout, card: e.currentTarget.value as Layout["card"] })}
        >
          {CARD_SIZES.map((c) => (
            <option key={c.id} value={c.id}>
              {c.label}
            </option>
          ))}
        </select>
      </label>
    </div>
  );
}

/**
 * Returns to the saved scroll position of this list URL once every list on the
 * page has loaded, unless the user has started scrolling by then.
 */
function useListScroll(hash: string, ready: boolean) {
  const touched = useRef(false);
  useEffect(() => {
    touched.current = false;
    const stop = () => {
      touched.current = true;
    };
    let frame = 0;
    const save = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => saveListPosition(hash, scrollY));
    };
    const events = ["wheel", "touchstart", "keydown"] as const;
    for (const e of events) addEventListener(e, stop, { passive: true });
    addEventListener("scroll", save, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      for (const e of events) removeEventListener(e, stop);
      removeEventListener("scroll", save);
    };
  }, [hash]);
  useLayoutEffect(() => {
    const y = listPosition(hash);
    if (ready && y !== undefined && !touched.current) scrollTo(0, y);
  }, [hash, ready]);
}

export function Home(props: { params?: ListParams }) {
  const servers = loadServers();
  const hash = openList({ name: "home", params: props.params });
  const [settled, setSettled] = useState<ReadonlyMap<string, string>>(() => new Map());
  const onSettled = useCallback(
    (id: string, key: string) =>
      setSettled((prev) => (prev.get(id) === key ? prev : new Map(prev).set(id, key))),
    [],
  );
  const clients = servers.map(clientFor);
  const linkRevision = useLinkRevision(...clients);
  const cont = useLinkData(() => loadContinue(servers), clients, linkRevision);
  useListScroll(hash, !cont.loading && servers.every((s) => settled.get(s.id) === hash));
  return (
    <main class="page list-page">
      <header class="bar">
        <h1>media-mix-viewer</h1>
        <LayoutControls />
        <a href={href({ name: "settings" })}>設定</a>
      </header>
      {servers.length === 0 && (
        <p role="alert">接続先を読み込めません。設定から再読み込みしてください。</p>
      )}
      {cont.data && cont.data.length > 0 && (
        <section>
          <h2>続きから読む</h2>
          <ul class="row">
            {cont.data.map(({ server, item }) => (
              <li key={`${server.id}/${item.book.id}`}>
                <a
                  href={href({ name: "reader", serverId: server.id, bookId: item.book.id })}
                  class="card"
                >
                  <Thumb
                    client={clientFor(server)}
                    serverId={server.id}
                    bookId={item.book.id}
                    alt=""
                  />
                  <span class="card-title">{item.book.seriesTitle}</span>
                  <span class="card-sub">
                    {item.book.title}
                    {item.book.linked && <LinkMark />} · {item.progress.page + 1}/
                    {item.book.pageCount}
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </section>
      )}
      {servers.map((s) => (
        <ServerSeries
          key={s.id}
          server={s}
          showName={servers.length > 1}
          params={props.params}
          listKey={hash}
          onSettled={onSettled}
        />
      ))}
    </main>
  );
}
