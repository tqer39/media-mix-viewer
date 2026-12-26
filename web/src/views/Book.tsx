import { useEffect, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { Segment, WorkMeta } from "../api/types";
import { listHref } from "../listing";
import { localProgress, newestProgress, startPage } from "../progress";
import { href } from "../router";
import { clientFor, endpointTagOf, findServer } from "../servers";
import { useShortcut } from "../shortcuts";
import { Thumb, useAsync, WorkFailure } from "./common";
import { Groups } from "./Groups";
import { Links } from "./Links";
import { MetadataProposals } from "./MetadataProposals";
import { MetaEditor, PublicationDetails } from "./MetaPanel";
import { PageList } from "./PageList";
import { Byline } from "./Search";
import { SegmentEditor } from "./SegmentEditor";
import { WorkTags } from "./WorkTags";

/** Book detail: cover, how far it has been read, and its segments. */
type BookProps = { serverId: string; bookId: string; editPages?: boolean; atPage?: number };
export function Book(props: BookProps) {
  return <BookDetail key={JSON.stringify([props.serverId, props.bookId])} {...props} />;
}
function BookDetail(props: BookProps) {
  const server = findServer(props.serverId);
  const client = server ? clientFor(server) : null;
  const state = useAsync(
    () =>
      client ? client.getBook(props.bookId) : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.bookId],
  );
  const [changed, setSegments] = useState<Segment[]>();
  const [proposalRevision, setProposalRevision] = useState(0);
  const [tagRevision, setTagRevision] = useState(0);
  const segments = changed ?? state.data?.segments ?? [];
  // A correction belongs to one book on one server; the view is reused across both.
  const workKey = JSON.stringify([props.serverId, props.bookId]);
  const [edited, setEdited] = useState<{ key: string; meta: WorkMeta }>();
  const meta = edited?.key === workKey ? edited.meta : undefined;
  const book = state.data;
  const [editRequest, requestEdit] = useState(props.editPages ? 1 : 0);
  // Said when asked for: there is nothing to repair, unlike for the other reasons.
  const readOnly = book?.pageEditBlocked === "readOnly";
  const [deletes, setDeletes] = useState(false);
  const explains = readOnly && editRequest > 0 && client instanceof HttpClient;
  useEffect(() => {
    if (!explains) return;
    let live = true;
    client.getScanStatus().then(
      (status) => live && setDeletes(status.canDelete === true),
      () => {}, // the shorter text is right too
    );
    return () => {
      live = false;
    };
  }, [explains]);
  useShortcut("up", () => {
    location.hash = book
      ? href({ name: "series", serverId: props.serverId, seriesId: book.seriesId })
      : listHref();
  });
  const read = href({ name: "reader", serverId: props.serverId, bookId: props.bookId });
  const progress =
    book && server
      ? newestProgress(book.progress, localProgress(server, book.id, book.pageRevision))
      : null;
  const resume = progress && !progress.completed ? progress : null;

  if (state.error !== undefined)
    return (
      <main class="page">
        <nav class="crumbs" aria-label="現在地">
          <a href={listHref()}>漫画</a>
        </nav>
        <WorkFailure serverId={props.serverId} error={state.error} />
      </main>
    );

  return (
    <main class="page">
      <nav class="crumbs" aria-label="現在地">
        <a href={listHref()}>漫画</a>
        {book && (
          <>
            <span aria-hidden="true"> › </span>
            <a href={href({ name: "series", serverId: props.serverId, seriesId: book.seriesId })}>
              {book.seriesTitle}
            </a>
          </>
        )}
        <span aria-hidden="true"> › </span>
        <span aria-current="page">{(meta ?? book?.meta)?.title ?? book?.title ?? ""}</span>
      </nav>
      <h1>{(meta ?? book?.meta)?.title ?? book?.title ?? ""}</h1>
      <PublicationDetails meta={meta ?? book?.meta} />
      {book && (
        <p>
          <Byline meta={meta ?? book.meta} />
        </p>
      )}
      {state.loading && <p class="muted">読み込み中…</p>}
      {book && client && (
        <>
          <section class="book-head">
            <div class="book-cover">
              <Thumb client={client} serverId={props.serverId} bookId={book.id} alt="" />
            </div>
            <div>
              <div class="actions read-actions">
                <a class="button primary" href={read}>
                  {resume
                    ? `続きから読む（${startPage(resume, book.pageCount) + 1} ページ）`
                    : "最初から読む"}
                </a>
                {resume && (
                  <a
                    class="button"
                    href={href({
                      name: "reader",
                      serverId: props.serverId,
                      bookId: props.bookId,
                      page: 0,
                      at: endpointTagOf(props.serverId),
                    })}
                  >
                    最初から読む
                  </a>
                )}
                {client instanceof HttpClient &&
                  (book.pageEdit || readOnly) &&
                  book.pageCount > 0 && (
                    <button type="button" onClick={() => requestEdit((n) => n + 1)}>
                      ページを編集
                    </button>
                  )}
              </div>
              {readOnly && (
                <div role="status">
                  {editRequest > 0 && (
                    <p class="notice">
                      この本のページは消せません。前からある漫画は、ページ単位の編集に対応していないためです。
                      {deletes ? "作品ごと隠すか、削除できます。" : "作品ごと隠すことはできます。"}
                    </p>
                  )}
                </div>
              )}
              {book.pageEditBlocked && !readOnly && (
                <p class="notice">
                  {book.pageEditBlocked === "unfinished"
                    ? "前回のページ編集の片付けが終わっていないため、この本のページ編集を止めています"
                    : book.pageEditBlocked === "owner"
                      ? "この本のページ編集を止めています"
                      : "この本のページ編集は使えません"}
                  {book.pageEditReason && `: ${book.pageEditReason}`}
                  {book.pageEditBlocked === "owner" && (
                    <>
                      。
                      <a href={href({ name: "admin", server: props.serverId, focus: "mounts" })}>
                        置き場の管理
                      </a>
                      で確かめられます。
                    </>
                  )}
                </p>
              )}
              <p class="muted">
                {book.pageCount} ページ
                {progress?.completed && " · 読了"}
                {segments.length > 0 && ` · チャプター ${segments.length}`}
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
            <MetadataProposals
              serverId={props.serverId}
              key={JSON.stringify(meta)}
              client={client}
              workId={book.id}
              revision={tagRevision}
              onAccepted={async () => {
                setProposalRevision((x) => x + 1);
                const updated = await client.getBook(book.id);
                if (updated.meta) setEdited({ key: workKey, meta: updated.meta });
              }}
            />
          )}
          {client instanceof HttpClient && (
            <WorkTags
              key={JSON.stringify([props.serverId, book.id, proposalRevision])}
              client={client}
              workId={book.id}
              serverId={props.serverId}
              segments={segments}
              onChange={() => setTagRevision((x) => x + 1)}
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
            <h2>チャプター（話・短編）</h2>
            <SegmentEditor
              client={client}
              key={workKey}
              serverId={props.serverId}
              book={book}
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
          <PageList
            edit={book.pageEdit}
            editRequest={editRequest}
            client={client}
            serverId={props.serverId}
            bookId={book.id}
            count={book.pageCount}
            segments={segments}
            atPage={props.atPage}
          />
        </>
      )}
    </main>
  );
}
