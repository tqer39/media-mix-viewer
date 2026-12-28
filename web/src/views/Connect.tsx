import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { connectionError, secureConnection, tokenValue } from "../connection";
import { setConnected } from "../deviceState";
import { ownServer, pairingError, parsePairingLink } from "../pairing";
import { href } from "../router";
import { loadServers, type ServerConfig, saveServers, serversChanged } from "../servers";
import { NumberRequest } from "./NumberRequest";
import { clearConflict, reportConflict } from "./StorageNotice";

/**
 * Asks for the token of one connection when it is missing or rejected. The token
 * is checked before it is stored, so a typo never replaces a working value.
 * `alone` fills the screen: nothing else can be shown without a token.
 */
// What was typed into each form survives the screen being rebuilt, for example
// when another rejected connection is saved first.
// A draft belongs to one endpoint and stored credential: if another tab changes
// this connection's URL or token (or removes it), the draft is dropped so it can
// never be sent to a different server.
const drafts = new Map<string, { owner: string; value: string }>();
const owner = (s: ServerConfig) => JSON.stringify([s.baseUrl, s.token]);
globalThis.addEventListener?.(serversChanged, () => {
  const current = new Map(loadServers().map((s) => [s.id, owner(s)]));
  for (const [id, draft] of drafts) if (current.get(id) !== draft.owner) drafts.delete(id);
});
function draftFor(server: ServerConfig) {
  const draft = drafts.get(server.id);
  if (draft && draft.owner !== owner(server)) drafts.delete(server.id);
  return draft?.owner === owner(server) ? draft.value : "";
}

export function Connect(props: {
  server: ServerConfig;
  servers: ServerConfig[];
  alone: boolean;
  /** The token works and is in use. Saving the same token again changes no connection. */
  onConnected?: () => void;
}) {
  const { server, servers } = props;
  const [token, setToken] = useState(() => draftFor(server));
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState(
    server.token ? "保存されているトークンでは接続できません。" : "",
  );
  const pending = useRef<HttpClient>(undefined);
  useEffect(() => () => pending.current?.dispose(), []);
  // Only at the server of this page: a number belongs to the address it is shown at.
  const here = ownServer(servers)?.id === server.id;
  const [numbers, setNumbers] = useState<{ available: boolean; stopped?: boolean }>();
  useEffect(() => {
    if (!here) return;
    const client = new HttpClient("", "");
    client.numbersAvailable().then(setNumbers, () => {});
    return () => client.dispose();
  }, [here]);
  const field = `token-${server.id}`;
  /** Stores a token that works. True when it is in use. */
  const keep = (value: string) => {
    const result = saveServers(
      servers.map((s) => (s.id === server.id ? { ...s, token: value } : s)),
      servers,
    );
    // The screen is rebuilt after saving; StorageNotice reports what happened.
    if (result.status === "conflict") reportConflict();
    else if (result.status === "ready") clearConflict();
    if (result.status === "ready" || result.status === "unsaved") {
      drafts.delete(server.id);
      props.onConnected?.();
      return true;
    }
    if (result.status === "invalid" || result.status === "unreadable")
      fail("接続先を読み込めません。設定を確認してください。");
    return false;
  };
  const approved = (value: string) => {
    if (!keep(value)) return;
    // Also the first use, which confirms the token. If it fails, the next request does.
    new HttpClient(server.baseUrl, value).ownDevice().then(setConnected, () => {});
  };
  const submit = async () => {
    let value = tokenValue(token);
    if (!value) return;
    pending.current?.dispose();
    pending.current = undefined;
    // A link from 「スマホをつなぐ」: a Home Screen app cannot be opened by the camera.
    const link = parsePairingLink(value);
    if (link) {
      const target = new URL(server.baseUrl || "/", document.baseURI).origin;
      if (link.origin !== target) {
        fail(`このリンクは ${link.origin} 用です。ここでは ${target} のリンクを使ってください。`);
        return;
      }
      const guest = new HttpClient(server.baseUrl, "");
      pending.current = guest;
      setBusy(true);
      fail("");
      try {
        value = await guest.claimPairing(link.code);
      } catch (err) {
        if (pending.current === guest) {
          pending.current = undefined;
          fail(pairingError(err));
          setBusy(false);
        }
        return;
      } finally {
        guest.dispose();
      }
      if (pending.current !== guest) return;
    }
    const client = new HttpClient(server.baseUrl, value, "error");
    pending.current = client;
    setBusy(true);
    fail("");
    try {
      await client.listContinue();
      if (pending.current !== client) return;
      keep(value);
    } catch (err) {
      if (pending.current === client) fail(connectionError(err, value));
    } finally {
      if (pending.current === client) {
        pending.current = undefined;
        setBusy(false);
      }
      client.dispose();
    }
  };
  const form = (
    <form
      class="connect"
      aria-labelledby={`${field}-title`}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <h2 id={`${field}-title`}>
        {numbers?.available
          ? "QR コード、接続用リンク、トークン"
          : props.alone
            ? "ライブラリを開く"
            : `${server.name} に接続`}
      </h2>
      <p class="connect-target">
        {props.alone ? `${server.name}に接続します。` : "トークンを入力すると作品が表示されます。"}
        <a href={href({ name: "settings" })}>接続先を変更</a>
      </p>
      {numbers && !numbers.available && (
        <p class="muted">
          {numbers.stopped
            ? "端末ごとの接続が止まっているため、番号ではつなげません。サーバーの管理者に伝えてください。"
            : "番号でつなぐには、名前のアドレスで開いてください。"}
        </p>
      )}
      <p>
        つながっている PC があれば、入力は要りません。PC の「設定」→「スマホをつなぐ」で QR
        コードを出し、スマホの標準カメラで読み取ってください。接続用リンクは下の欄に貼り付けられます。
      </p>
      <label for={field}>閲覧用トークン、または接続用リンク</label>
      <input
        id={field}
        type="password"
        autoComplete="off"
        placeholder="MMV_API_TOKEN の値を貼り付け"
        aria-invalid={failure ? true : undefined}
        aria-describedby={failure ? `${field}-error` : undefined}
        value={token}
        readOnly={busy}
        onInput={(e) => {
          setToken(e.currentTarget.value);
          drafts.set(server.id, { owner: owner(server), value: e.currentTarget.value });
          fail("");
        }}
      />
      {failure && (
        <p id={`${field}-error`} class="error" role="alert">
          {failure}
        </p>
      )}
      <p class="muted">
        サーバーの設定ファイル（.env）にある MMV_API_TOKEN
        の値です。手元にない場合は管理者に確認してください。この端末にだけ保存します。
      </p>
      <div class="actions">
        <button type="submit" class="primary" disabled={busy || !tokenValue(token)}>
          {busy ? "確認中…" : "保存して開く"}
        </button>
      </div>
      <p class="muted connect-admin">
        {secureConnection(server.baseUrl)
          ? "管理者は MMV_ADMIN_TOKEN も使えます。"
          : "管理者用のトークンは、画面と接続先がともに HTTPS の場合だけ使えます。"}
      </p>
    </form>
  );
  const content = numbers?.available ? (
    <>
      <section class="connect" aria-labelledby={`${field}-number`}>
        <h2 id={`${field}-number`}>{props.alone ? "ライブラリを開く" : `${server.name} に接続`}</h2>
        {failure && server.token && !token && (
          <p class="error" role="alert">
            {failure}
          </p>
        )}
        <p>番号を出して、つながっている管理者の画面で許可します。</p>
        <NumberRequest label="番号を出してつなぐ" onApproved={approved} />
      </section>
      <details class="connect-other" open={token !== ""}>
        <summary>ほかの方法でつなぐ</summary>
        {form}
      </details>
    </>
  ) : (
    form
  );
  if (!props.alone) return content;
  return (
    <div class="connect-screen">
      <p class="connect-brand">media-mix-viewer</p>
      {content}
    </div>
  );
}
