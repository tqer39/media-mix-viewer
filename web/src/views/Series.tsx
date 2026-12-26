import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type WorkMeta } from "../api/types";
import { useBookChanges } from "../groupChanges";
import { listHref } from "../listing";
import { localProgress, newestProgress, startPage } from "../progress";
import { nextToRead, readingState, stateLabel } from "../reading";
import { href } from "../router";
import { selectionKey } from "../selection";
import { clientFor, endpointTagOf, findServer } from "../servers";
import { useShortcut } from "../shortcuts";
import { CoverCard } from "./CoverCard";
import { ErrorNote, LinkMark, Thumb, WorkFailure } from "./common";
import { MetaEditor } from "./MetaPanel";
import { useLinkData, useLinkRevision } from "./pairs";
import { Byline, homeHref } from "./Search";

export function Series(props: { serverId: string; seriesId: string }) {
  const server = findServer(props.serverId);
  const client = server && clientFor(server);
  const linkRevision = useLinkRevision(client);
  const state = useLinkData(
    () =>
      server
        ? clientFor(server).getSeries(props.seriesId)
        : Promise.reject(new Error("接続先が見つかりません")),
    [client, props.seriesId],
    linkRevision,
    useBookChanges(),
  );
  // A correction belongs to one series on one server; the view is reused across both.
  const workKey = JSON.stringify([props.serverId, props.seriesId]);
  const [edited, setEdited] = useState<{ key: string; meta: WorkMeta }>();
  const shown = (edited?.key === workKey ? edited.meta : undefined) ?? state.data?.meta;
  const books =
    (server &&
      state.data?.books.map((b) => ({
        book: b,
        progress: newestProgress(b.progress, localProgress(server, b.id)),
      }))) ||
    [];
  const title = shown?.title ?? state.data?.title;
  const next = nextToRead(books, (b) => b.progress);
  const read = (bookId: string) => href({ name: "reader", serverId: props.serverId, bookId });
  useShortcut("up", () => {
    location.hash = listHref();
  });
  // A failed refresh keeps the list on screen and says so there, unless the series is gone:
  // its last volume may have been hidden here.
  const gone = state.error instanceof ApiError && state.error.status === 404;
  if (state.error !== undefined && (!state.data || gone))
    return (
      <main class="page list-page">
        <nav class="crumbs" aria-label="現在地">
          <a href={listHref()}>漫画</a>
        </nav>
        <WorkFailure serverId={props.serverId} error={state.error} />
      </main>
    );
  return (
    <main class="page list-page">
      <nav class="crumbs" aria-label="現在地">
        <a href={listHref()}>漫画</a>
        <span aria-hidden="true"> › </span>
        <span aria-current="page">{shown?.title ?? state.data?.title ?? ""}</span>
      </nav>
      <h1>{title && title !== "/" ? <a href={homeHref({ series: title })}>{title}</a> : title}</h1>
      {state.data && (
        <p>
          <Byline meta={shown} />{" "}
          {client instanceof HttpClient && (
            <MetaEditor
              key={workKey}
              client={client}
              workId={props.seriesId}
              meta={shown}
              onChange={(m) => setEdited({ key: workKey, meta: m })}
            />
          )}
        </p>
      )}
      {state.loading && !state.data && <p class="muted">読み込み中…</p>}
      {state.error !== undefined && <ErrorNote error={state.error} />}
      {server && state.data && (
        <>
          <div class="actions read-actions">
            {next ? (
              <a class="button primary" href={read(next.book.id)}>
                {next.progress
                  ? `「${next.book.meta?.title ?? next.book.title}」の続きから読む（${startPage(next.progress, next.book.pageCount) + 1} ページ）`
                  : `「${next.book.meta?.title ?? next.book.title}」から読む`}
              </a>
            ) : (
              books[0] && (
                <>
                  <span class="muted">すべて読み終えました。</span>
                  <a
                    class="button"
                    href={href({
                      name: "reader",
                      serverId: props.serverId,
                      bookId: books[0].book.id,
                      page: 0,
                      at: endpointTagOf(props.serverId),
                    })}
                  >
                    最初の巻から読み直す
                  </a>
                </>
              )
            )}
          </div>
          <h2>全 {books.length} 冊</h2>
          <ul class="grid">
            {books.map(({ book: b, progress: p }) => {
              const kind = readingState(p);
              return (
                <li key={b.id}>
                  <CoverCard
                    selectKey={selectionKey(server, "book", b.id)}
                    readHref={href({ name: "reader", serverId: server.id, bookId: b.id })}
                    href={href({ name: "book", serverId: server.id, bookId: b.id })}
                    title={b.meta?.title ?? b.title}
                    meta={b.meta}
                    series={b.seriesTitle}
                    cover={
                      <Thumb client={clientFor(server)} serverId={server.id} bookId={b.id} alt="" />
                    }
                    progress={
                      kind === "reading" && p
                        ? { at: startPage(p, b.pageCount) + 1, total: b.pageCount }
                        : undefined
                    }
                  >
                    <span class="card-title">
                      {b.meta?.title ?? b.title}
                      {b.linked && <LinkMark />}
                    </span>
                    <span class="card-sub">
                      <span class={`state state-${kind}`}>{stateLabel[kind]}</span>{" "}
                      {kind !== "reading" && `${b.pageCount} ページ`}
                    </span>
                  </CoverCard>
                </li>
              );
            })}
          </ul>
        </>
      )}
    </main>
  );
}
