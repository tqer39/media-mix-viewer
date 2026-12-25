import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { connectionError, secureConnection, tokenValue } from "../connection";
import { pairingError, parsePairingLink } from "../pairing";
import { href } from "../router";
import { loadServers, type ServerConfig, saveServers, serversChanged } from "../servers";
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
  const field = `token-${server.id}`;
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
    const client = new HttpClient(server.baseUrl, value);
    pending.current = client;
    setBusy(true);
    fail("");
    try {
      await client.listContinue();
      if (pending.current !== client) return;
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
      } else if (result.status === "invalid" || result.status === "unreadable")
        fail("接続先を読み込めません。設定を確認してください。");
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
      <h2 id={`${field}-title`}>{props.alone ? "ライブラリを開く" : `${server.name} に接続`}</h2>
      <p class="connect-target">
        {props.alone ? `${server.name}に接続します。` : "トークンを入力すると作品が表示されます。"}
        <a href={href({ name: "settings" })}>接続先を変更</a>
      </p>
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
  if (!props.alone) return form;
  return (
    <div class="connect-screen">
      <p class="connect-brand">media-mix-viewer</p>
      {form}
    </div>
  );
}
