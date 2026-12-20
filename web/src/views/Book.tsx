import { useEffect, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { Segment, WorkMeta } from "../api/types";
import { listHref } from "../listing";
import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, endpointTagOf, findServer } from "../servers";
import { useShortcut } from "../shortcuts";
import { ErrorNote, Thumb, useAsync } from "./common";
import { Groups } from "./Groups";
import { Links } from "./Links";
import { MetaEditor } from "./MetaPanel";
import { Byline } from "./Search";
import { SegmentEditor } from "./SegmentEditor";
import { WorkTags } from "./WorkTags";

/** Book detail: cover, how far it has been read, and its segments. */
export function Book(props: { serverId: string; bookId: string }) {
  const server = findServer(props.serverId);
  const client = server ? clientFor(server) : null;
  const state = useAsync(
    () =>
      client ? client.getBook(props.bookId) : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.bookId],
  );
  const [segments, setSegments] = useState<Segment[]>([]);
  // A correction belongs to one book on one server; the view is reused across both.
  const workKey = JSON.stringify([props.serverId, props.bookId]);
  const [edited, setEdited] = useState<{ key: string; meta: WorkMeta }>();
  const meta = edited?.key === workKey ? edited.meta : undefined;
  useEffect(() => {
    if (state.data) setSegments(state.data.segments);
  }, [state.data]);

  const book = state.data;
  useShortcut("up", () => {
    location.hash = book
      ? href({ name: "series", serverId: props.serverId, seriesId: book.seriesId })
      : listHref();
  });
  const read = href({ name: "reader", serverId: props.serverId, bookId: props.bookId });
  const progress =
    book && server ? newestProgress(book.progress, localProgress(server, book.id)) : null;

  return (
    <main class="page">
      <header class="bar">
        {book ? (
          <a href={href({ name: "series", serverId: props.serverId, seriesId: book.seriesId })}>
            ← {book.seriesTitle}
          </a>
        ) : (
          <a href={listHref()}>← 戻る</a>
        )}
        <h1>{(meta ?? book?.meta)?.title ?? book?.title ?? ""}</h1>
      </header>
      {book && (
        <p>
          <Byline meta={meta ?? book.meta} />
        </p>
      )}
      {state.loading && <p class="muted">読み込み中…</p>}
      {state.error !== undefined && <ErrorNote error={state.error} />}
      {book && client && (
        <>
          <section class="book-head">
            <div class="book-cover">
              <Thumb client={client} serverId={props.serverId} bookId={book.id} alt="" />
            </div>
            <div>
              <p>{book.pageCount} ページ</p>
              <p>
                <a class="button" href={read}>
                  {progress && !progress.completed
                    ? `続きから読む（${progress.page + 1} ページ）`
                    : "最初から読む"}
                </a>
              </p>
              <p>
                <a href={href({ name: "spreads", serverId: props.serverId, bookId: book.id })}>
                  見開きを確認・修正する
                </a>
              </p>
              {client instanceof HttpClient && (
                <MetaEditor
                  key={JSON.stringify([props.serverId, book.id])}
                  client={client}
                  workId={book.id}
                  meta={meta ?? book.meta}
                  onChange={(m) => setEdited({ key: workKey, meta: m })}
                />
              )}
            </div>
          </section>
          {client instanceof HttpClient && (
            <WorkTags
              key={JSON.stringify([props.serverId, book.id])}
              client={client}
              workId={book.id}
              segments={segments}
            />
          )}
          {server && <Links key={book.id} server={server} id={book.id} />}
          {client instanceof HttpClient && (
            <Groups
              key={JSON.stringify([props.serverId, book.id])}
              client={client}
              serverId={props.serverId}
              bookId={book.id}
              segments={segments}
            />
          )}
          <section>
            <h2>区切り（話・短編）</h2>
            <SegmentEditor
              client={client}
              bookId={book.id}
              pageCount={book.pageCount}
              segments={segments}
              onChange={setSegments}
              readHref={(page) =>
                href({
                  name: "reader",
                  serverId: props.serverId,
                  bookId: props.bookId,
                  page,
                  at: endpointTagOf(props.serverId),
                })
              }
            />
          </section>
        </>
      )}
    </main>
  );
}
