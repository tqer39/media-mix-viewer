import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { WorkMeta } from "../api/types";
import { listHref } from "../listing";
import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, findServer } from "../servers";
import { useShortcut } from "../shortcuts";
import { ErrorNote, LinkMark, Thumb } from "./common";
import { MetaEditor } from "./MetaPanel";
import { useLinkData, useLinkRevision } from "./pairs";
import { Byline } from "./Search";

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
  // A correction belongs to one series on one server; the view is reused across both.
  const workKey = JSON.stringify([props.serverId, props.seriesId]);
  const [edited, setEdited] = useState<{ key: string; meta: WorkMeta }>();
  const shown = (edited?.key === workKey ? edited.meta : undefined) ?? state.data?.meta;
  useShortcut("up", () => {
    location.hash = listHref();
  });
  return (
    <main class="page list-page">
      <header class="bar">
        <a href={listHref()}>← 戻る</a>
        <h1>{shown?.title ?? state.data?.title ?? ""}</h1>
      </header>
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
        <ul class="grid">
          {state.data.books.map((b) => {
            const p = newestProgress(b.progress, localProgress(server, b.id));
            const status = !p ? "未読" : p.completed ? "読了" : `${p.page + 1}/${b.pageCount}`;
            return (
              <li key={b.id}>
                <a href={href({ name: "book", serverId: server.id, bookId: b.id })} class="card">
                  <Thumb client={clientFor(server)} serverId={server.id} bookId={b.id} alt="" />
                  <span class="card-title">
                    {b.title}
                    {b.linked && <LinkMark />}
                  </span>
                  <span class="card-sub">
                    {b.pageCount} ページ · {status}
                  </span>
                </a>
              </li>
            );
          })}
        </ul>
      )}
    </main>
  );
}
