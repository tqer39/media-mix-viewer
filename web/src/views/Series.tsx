import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, findServer } from "../servers";
import { ErrorNote, LinkMark, Thumb, useAsync } from "./common";
import { useLinkRevision } from "./pairs";

export function Series(props: { serverId: string; seriesId: string }) {
  const server = findServer(props.serverId);
  const linkRevision = useLinkRevision(server && clientFor(server));
  const state = useAsync(
    () =>
      server
        ? clientFor(server).getSeries(props.seriesId)
        : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.seriesId, linkRevision],
  );
  return (
    <main class="page">
      <header class="bar">
        <a href={href({ name: "home" })}>← 戻る</a>
        <h1>{state.data?.title ?? ""}</h1>
      </header>
      {state.loading && <p class="muted">読み込み中…</p>}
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
