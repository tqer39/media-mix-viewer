import { useEffect, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { BookSummary, ContinueItem, ListFilter, SeriesSummary } from "../api/types";
import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, loadServers, type ServerConfig } from "../servers";
import { ErrorNote, LinkMark, Thumb, useAsync } from "./common";
import { Groups } from "./Groups";
import { useLinkData, useLinkRevision } from "./pairs";
import { Byline, FilterBar, narrows } from "./Search";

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

/** Books matching a search or an author or circle, across series. */
function BookResults(props: { server: ServerConfig; client: HttpClient; filter: ListFilter }) {
  const { server, client, filter } = props;
  const state = useAsync<BookSummary[]>(
    () => client.searchBooks(filter),
    [server.id, JSON.stringify(filter)],
  );
  return (
    <>
      {state.loading && <p class="muted">読み込み中…</p>}
      {state.error !== undefined && <ErrorNote error={state.error} />}
      {state.data && <p class="muted">{state.data.length} 件</p>}
      {state.data?.length === 0 && <p class="muted">見つかりませんでした。</p>}
      {state.data?.length === 500 && <p class="muted">先頭の 500 件を表示しています。</p>}
      <ul class="grid">
        {state.data?.map((b) => (
          <li key={b.id}>
            <a href={href({ name: "book", serverId: server.id, bookId: b.id })} class="card">
              <Thumb client={client} serverId={server.id} bookId={b.id} alt="" />
              <span class="card-title">
                {b.meta?.title ?? b.title}
                {b.linked && <LinkMark />}
              </span>
              <span class="card-sub">
                <Byline meta={b.meta} limit={2} link={false} />
              </span>
            </a>
          </li>
        ))}
      </ul>
    </>
  );
}

function ServerSeries(props: { server: ServerConfig; showName: boolean; filter?: ListFilter }) {
  const [filter, setFilter] = useState(false);
  const { server } = props;
  const client = clientFor(server);
  const byBook = narrows(props.filter) && client instanceof HttpClient;
  // Book results replace the tag panel, so its selection ends with them.
  useEffect(() => {
    if (byBook) setFilter(false);
  }, [byBook]);
  const state = useAsync<SeriesSummary[]>(
    () => (byBook ? Promise.resolve([]) : client.listSeries(props.filter)),
    [server.id, JSON.stringify(props.filter ?? {})],
  );
  if (byBook && props.filter)
    return (
      <section>
        <h2>{props.showName ? server.name : "ライブラリ"}</h2>
        <BookResults server={server} client={client} filter={props.filter} />
      </section>
    );
  return (
    <section>
      <h2>{props.showName ? server.name : "ライブラリ"}</h2>
      {state.data && client instanceof HttpClient && (
        <Groups client={client} serverId={server.id} onFilter={setFilter} />
      )}
      {!filter && (
        <>
          {state.loading && <p class="muted">読み込み中…</p>}
          {state.error !== undefined && <ErrorNote error={state.error} />}
          {state.data?.length === 0 && <p class="muted">作品がありません。</p>}
          <ul class="grid">
            {state.data?.map((s) => (
              <li key={s.id}>
                <a
                  href={href({ name: "series", serverId: server.id, seriesId: s.id })}
                  class="card"
                >
                  <Thumb client={client} serverId={server.id} bookId={s.coverBookId} alt="" />
                  <span class="card-title">{s.meta?.title ?? s.title}</span>
                  <span class="card-sub">
                    <Byline meta={s.meta} limit={2} link={false} />
                    {s.meta && s.meta.authors.length + s.meta.circles.length > 0 && " · "}
                    {s.mountName && `${s.mountName} · `}
                    {s.bookCount} 冊
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

export function Home(props: { filter?: ListFilter }) {
  const servers = loadServers();
  const clients = servers.map(clientFor);
  const linkRevision = useLinkRevision(...clients);
  const cont = useLinkData(() => loadContinue(servers), clients, linkRevision);
  return (
    <main class="page">
      <header class="bar">
        <h1>media-mix-viewer</h1>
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
                    {item.book.meta?.title ?? item.book.title}
                    {item.book.linked && <LinkMark />} · {item.progress.page + 1}/
                    {item.book.pageCount}
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </section>
      )}
      {servers.length > 0 && (
        <FilterBar
          key={JSON.stringify(props.filter ?? {})}
          servers={servers}
          filter={props.filter}
        />
      )}
      {servers.map((s) => (
        <ServerSeries key={s.id} server={s} showName={servers.length > 1} filter={props.filter} />
      ))}
    </main>
  );
}
