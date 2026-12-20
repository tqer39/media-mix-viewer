import { useLayoutEffect, useState } from "preact/hooks";
import { type AdminFocus, href } from "../router";
import { clientFor, loadServers, type ServerConfig, serversChanged } from "../servers";
import { ScanPanel } from "./ScanPanel";

// A replacement client resets only that connection's transfer and scan state.
const panelKeys = new WeakMap<object, number>();
let nextPanelKey = 0;
function ConnectionPanel({ server, focus }: { server: ServerConfig; focus?: AdminFocus }) {
  const client = clientFor(server);
  let key = panelKeys.get(client);
  if (key === undefined) {
    key = ++nextPanelKey;
    panelKeys.set(client, key);
  }
  return (
    <ScanPanel
      serverId={server.id}
      key={key}
      client={client}
      baseUrl={server.baseUrl}
      focus={focus}
    />
  );
}

/** Library administration, kept apart from reading: scan, storage and import. */
/** `server` and `focus` bring one connection's storage list or import form into view. */
export function Admin(props: { server?: string; focus?: AdminFocus }) {
  const [servers, setServers] = useState(loadServers);
  useLayoutEffect(() => {
    const refresh = () => setServers(loadServers());
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, []);
  return (
    <main class="page">
      <h1>ライブラリ管理</h1>
      <p class="muted">
        置き場の登録、走査と進捗の確認、漫画の取り込みを行います。使える操作は、接続先ごとのトークンの権限で変わります。
      </p>
      {servers.length === 0 && (
        <p role="alert">
          接続先を読み込めません。<a href={href({ name: "settings" })}>設定</a>
          で確認してください。
        </p>
      )}
      {servers.map((s) => (
        <section key={s.id} class="server">
          <h2>{s.name}</h2>
          <ConnectionPanel server={s} focus={props.server === s.id ? props.focus : undefined} />
        </section>
      ))}
    </main>
  );
}
