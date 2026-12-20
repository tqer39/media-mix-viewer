import { listHref } from "../listing";
import { localProgress, newestProgress, startPage } from "../progress";
import { nextToRead, readingState, stateLabel } from "../reading";
import { href } from "../router";
import { clientFor, findServer } from "../servers";
import { ErrorNote, LinkMark, Thumb } from "./common";
import { useLinkData, useLinkRevision } from "./pairs";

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
  );
  const books =
    (server &&
      state.data?.books.map((b) => ({
        book: b,
        progress: newestProgress(b.progress, localProgress(server, b.id)),
      }))) ||
    [];
  const next = nextToRead(books, (b) => b.progress);
  const read = (bookId: string) => href({ name: "reader", serverId: props.serverId, bookId });
  return (
    <main class="page list-page">
      <nav class="crumbs" aria-label="現在地">
        <a href={listHref()}>漫画</a>
        <span aria-hidden="true"> › </span>
        <span aria-current="page">{state.data?.title ?? ""}</span>
      </nav>
      <h1>{state.data?.title ?? ""}</h1>
      {state.loading && !state.data && <p class="muted">読み込み中…</p>}
      {state.error !== undefined && <ErrorNote error={state.error} />}
      {server && state.data && (
        <>
          <div class="actions read-actions">
            {next ? (
              <a class="button primary" href={read(next.book.id)}>
                {next.progress
                  ? `「${next.book.title}」の続きから読む（${startPage(next.progress, next.book.pageCount) + 1} ページ）`
                  : `「${next.book.title}」から読む`}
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
                  <a href={href({ name: "book", serverId: server.id, bookId: b.id })} class="card">
                    <Thumb client={clientFor(server)} serverId={server.id} bookId={b.id} alt="" />
                    <span class="card-title">
                      {b.title}
                      {b.linked && <LinkMark />}
                    </span>
                    <span class="card-sub">
                      <span class={`state state-${kind}`}>{stateLabel[kind]}</span>{" "}
                      {kind === "reading" && p
                        ? `${startPage(p, b.pageCount) + 1}/${b.pageCount}`
                        : `${b.pageCount} ページ`}
                    </span>
                  </a>
                </li>
              );
            })}
          </ul>
        </>
      )}
    </main>
  );
}
