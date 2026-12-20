import { HttpClient } from "../api/http";
import { href } from "../router";
import { clientFor, loadServers } from "../servers";
import { Groups } from "./Groups";

/** Tags and collections of every connection, apart from the manga list. */
export function Tags() {
  const servers = loadServers();
  return (
    <main class="page">
      <h1>タグ・コレクション</h1>
      <p class="muted">
        タグは作品を分類する目印、コレクションは好きな順番で並べた本棚です。選ぶと含まれる作品が表示されます。
      </p>
      {servers.length === 0 && (
        <p role="alert">
          接続先を読み込めません。<a href={href({ name: "settings" })}>設定</a>
          で確認してください。
        </p>
      )}
      {servers.map((server) => {
        const client = clientFor(server);
        return (
          <section key={server.id}>
            {servers.length > 1 && <h2>{server.name}</h2>}
            {client instanceof HttpClient ? (
              <Groups client={client} serverId={server.id} prompt />
            ) : (
              <p class="muted">この接続先ではタグとコレクションを使えません。</p>
            )}
          </section>
        );
      })}
    </main>
  );
}
