import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type ContinueItem, type SeriesSummary } from "../api/types";
import { localProgress, newestProgress } from "../progress";
import { href } from "../router";
import { clientFor, type ServerConfig, saveServers, serverState } from "../servers";
import { ErrorNote, LinkMark, secureConnection, Thumb, useAsync } from "./common";
import { Groups } from "./Groups";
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

function Connect({ server, servers }: { server: ServerConfig; servers: ServerConfig[] }) {
  const [token, setToken] = useState("");
  return (
    <form
      class="connect"
      onSubmit={(e) => {
        e.preventDefault();
        if (token.trim())
          saveServers(
            servers.map((s) => (s === server ? { ...s, token: token.trim() } : s)),
            servers,
          );
      }}
    >
      <h2>{server.name} に接続</h2>
      {server.baseUrl && <p>{server.baseUrl}</p>}
      {server.token && (
        <p role="alert" class="error">
          トークンが違います。もう一度入力してください。
        </p>
      )}
      <p>
        サーバーの設定ファイル <code>.env</code> にある閲覧用の <code>MMV_API_TOKEN</code>{" "}
        を入力してください。分からない場合は管理者に確認してください。
      </p>
      <p>
        {secureConnection(server.baseUrl) ? (
          <>
            管理者は <code>MMV_ADMIN_TOKEN</code> を使えます。
          </>
        ) : (
          "管理者トークンは入力せず、画面と接続先を HTTPS にしてください。"
        )}
      </p>
      <label>
        トークン
        <input
          type="password"
          autoComplete="off"
          required
          value={token}
          onInput={(e) => setToken(e.currentTarget.value)}
        />
      </label>
      <div class="actions">
        <button type="submit" disabled={!token.trim()}>
          保存
        </button>
        <small>この端末に保存します</small>
      </div>
    </form>
  );
}

function ServerSeries(props: { server: ServerConfig; servers: ServerConfig[] }) {
  const [filter, setFilter] = useState(false);
  const { server } = props;
  const client = clientFor(server);
  const state = useAsync<SeriesSummary[]>(() => client.listSeries(), [server.id]);
  if (state.error instanceof ApiError && state.error.status === 401) return <Connect {...props} />;
  const scan = href({ name: "settings", scan: server.id });
  return (
    <section>
      <h2>{props.servers.length > 1 ? server.name : "ライブラリ"}</h2>
      {state.data && client instanceof HttpClient && (
        <>
          <div class="actions">
            <a href={scan}>走査・取り込み</a>
            <span class="muted">音声・動画は画面下の「＋」から選べます。</span>
          </div>
          <Groups client={client} serverId={server.id} onFilter={setFilter} />
        </>
      )}
      {!filter && (
        <>
          {state.loading && <p class="muted">読み込み中…</p>}
          {state.error !== undefined && <ErrorNote error={state.error} />}
          {state.data?.length === 0 && (
            <div class="empty">
              <h3>まだ漫画がありません</h3>
              <p>
                漫画のファイルがある場合は、置き場を確認して走査してください。端末の ZIP・CBZ
                は取り込みから追加できます。
              </p>
              <a href={scan}>置き場を登録・走査する／漫画を取り込む →</a>
            </div>
          )}
          {!!state.data?.length && <p class="muted">作品を選び、読みたい巻を開いてください。</p>}
          <ul class="grid">
            {state.data?.map((s) => (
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
        </>
      )}
    </section>
  );
}

export function Home() {
  const { servers, status } = serverState();
  const clients = servers.map(clientFor);
  const linkRevision = useLinkRevision(...clients);
  const cont = useLinkData(() => loadContinue(servers), clients, linkRevision);
  return (
    <main class="page">
      <header class="bar">
        <h1>
          ホーム <small>media-mix-viewer</small>
        </h1>
        <a href={href({ name: "settings" })}>設定</a>
      </header>
      {status === "unsaved" && (
        <p role="alert">
          端末に保存できませんでした。変更はこのタブだけで有効です。設定で保存を再試行してください。
        </p>
      )}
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
        <ServerSeries key={JSON.stringify([s.id, s.baseUrl])} server={s} servers={servers} />
      ))}
    </main>
  );
}
