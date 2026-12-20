import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError } from "../api/types";
import { href } from "../router";
import {
  clientFor,
  newServerId,
  refreshServers,
  resetInvalidServers,
  type ServerConfig,
  saveServers,
  serverState,
  serversChanged,
} from "../servers";
import { CHARACTER_KEYS, characterKeys, openShortcutHelp, useShortcut } from "../shortcuts";
import { DIRECT_KEY } from "../volumes";
import { readPreference, writePreference } from "./playback";
import { ScanPanel } from "./ScanPanel";
import { ShortcutSummary } from "./ShortcutHelp";

function tokenValue(raw: string) {
  return raw
    .trim()
    .replace(/^MMV_(?:API|ADMIN)_TOKEN\s*=\s*/, "")
    .replace(/^(["'])(.*)\1$/, "$2")
    .trim();
}

function connectionError(error: unknown, token: string) {
  if (error instanceof ApiError) {
    if (error.status === 401)
      return token ? "トークンが違います。値を確認してください。" : "トークンを入力してください。";
    return `接続できません（HTTP ${error.status}）。接続先の URL を確認してください。`;
  }
  return "サーバーに接続できません。URL と通信状態を確認してください。";
}

function ServerForm(props: { initial: ServerConfig; onSave: (s: ServerConfig) => void }) {
  const [s, setS] = useState(props.initial);
  const [status, setStatus] = useState("");
  const [failure, fail] = useState("");
  const testing = useRef<HttpClient | undefined>(undefined);
  // Only reset drafts whose own stored configuration changed.
  useLayoutEffect(() => {
    setS(props.initial);
    fail("");
    setStatus("");
    return () => {
      testing.current?.dispose();
      testing.current = undefined;
    };
  }, [props.initial.name, props.initial.baseUrl, props.initial.token]);
  const cancel = () => {
    testing.current?.dispose();
    testing.current = undefined;
    setStatus("");
    fail("");
  };
  const test = async (save: boolean) => {
    fail("");
    const next = { ...s, token: tokenValue(s.token) };
    testing.current?.dispose();
    const client = new HttpClient(next.baseUrl, next.token);
    testing.current = client;
    setStatus("確認中…");
    try {
      // One item is enough to prove the URL and token; the list itself is not needed.
      const series = await client.listSeries({ offset: 0, limit: 1 });
      if (!Array.isArray(series.items)) throw new Error();
      if (testing.current !== client) return;
      setStatus(save ? "" : "接続できました");
      if (save) {
        setS(next);
        props.onSave(next);
      }
    } catch (err) {
      if (testing.current !== client) return;
      setStatus("");
      fail(connectionError(err, next.token));
    } finally {
      if (testing.current === client) testing.current = undefined;
      client.dispose();
    }
  };
  return (
    <form
      class="server-form"
      data-dirty={
        s.name !== props.initial.name ||
        s.baseUrl !== props.initial.baseUrl ||
        s.token !== props.initial.token
          ? "yes"
          : undefined
      }
      onInput={cancel}
      onSubmit={(e) => {
        e.preventDefault();
        void test(true);
      }}
    >
      <label>
        名前
        <input value={s.name} onInput={(e) => setS({ ...s, name: e.currentTarget.value })} />
      </label>
      <label>
        URL（空欄ならこの画面を配信したサーバー）
        <input
          value={s.baseUrl}
          placeholder="https://viewer.example.test"
          inputMode="url"
          onInput={(e) => setS({ ...s, baseUrl: e.currentTarget.value.trim() })}
        />
      </label>
      <label>
        トークン
        <small>
          閲覧には .env の MMV_API_TOKEN を使います。管理者用の MMV_ADMIN_TOKEN
          は画面と接続先がともに HTTPS の場合だけ使ってください。
        </small>
        <input
          type="password"
          value={s.token}
          autoComplete="off"
          onInput={(e) => setS({ ...s, token: e.currentTarget.value.trim() })}
        />
      </label>
      <div class="actions">
        <button type="submit">保存</button>
        <button type="button" onClick={() => test(false)}>
          接続を確認
        </button>
        <span role="status" class="muted">
          {status}
        </span>
        {failure && (
          <span class="error" role="alert">
            {failure}
          </span>
        )}
      </div>
    </form>
  );
}

// A replacement client resets only that connection's transfer and scan state.
const panelKeys = new WeakMap<object, number>();
let nextPanelKey = 0;
function ConnectionPanel({ server }: { server: ServerConfig }) {
  const client = clientFor(server);
  let key = panelKeys.get(client);
  if (key === undefined) {
    key = ++nextPanelKey;
    panelKeys.set(client, key);
  }
  return <ScanPanel serverId={server.id} key={key} client={client} />;
}

export function Settings() {
  const [{ servers, status }, setState] = useState(serverState);
  const page = useRef<HTMLElement>(null);
  const [saved, setSaved] = useState<string>();
  // Backspace: like "← 戻る". Text fields (URL, token) keep Backspace for editing.
  useShortcut("up", () => {
    location.hash = href({ name: "home" });
  });
  useLayoutEffect(() => {
    if (!saved) return;
    const timer = setTimeout(() => {
      if (page.current?.querySelector("[data-dirty], .upload input[type=file]:disabled")) return;
      location.hash = href({ name: "home" });
    }, 900);
    return () => clearTimeout(timer);
  }, [saved]);
  const update = (list: ServerConfig[], checked?: string) => {
    const result = saveServers(list, servers);
    setState(result);
    setSaved(result.status === "ready" ? checked : undefined);
  };
  useLayoutEffect(() => {
    const refresh = () => {
      setSaved(undefined);
      setState(serverState());
    };
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, []);
  return (
    <main
      class="page"
      ref={page}
      onInput={() => setSaved(undefined)}
      onSubmit={() => setSaved(undefined)}
    >
      <header class="bar">
        <a href={href({ name: "home" })}>← 戻る</a>
        <h1>接続先</h1>
        <button type="button" onClick={openShortcutHelp}>
          ？ 操作ガイド
        </button>
      </header>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={readPreference("continue", true)}
          onChange={(e) => writePreference("continue", e.currentTarget.checked)}
        />{" "}
        リーダーを閉じても再生を続ける
      </label>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={characterKeys()}
          onChange={(e) => writePreference(CHARACTER_KEYS, e.currentTarget.checked)}
        />{" "}
        1文字のショートカット（K で再生／一時停止）を使う
      </label>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={readPreference(DIRECT_KEY, false)}
          onChange={(e) => writePreference(DIRECT_KEY, e.currentTarget.checked)}
        />{" "}
        巻の最後で案内を出さずに次の巻を開く
      </label>
      <p class="muted">
        トークンはこの端末にだけ保存されます。サーバーごとに別のトークンを設定できます。
      </p>
      {status === "invalid" && (
        <p role="alert">
          保存済みの接続先の形式が正しくありません。初期化するとこの端末の接続先とトークンが削除されます。
          <button type="button" onClick={refreshServers}>
            再読み込み
          </button>
          <button
            type="button"
            onClick={() =>
              resetInvalidServers(() =>
                window.confirm(
                  "この端末に保存した接続先とトークンをすべて削除し、初期設定に戻しますか？",
                ),
              )
            }
          >
            接続先を初期化
          </button>
        </p>
      )}
      {status === "unreadable" && (
        <p role="alert">
          接続先を読み込めません。保存済みの接続先を保護するため編集を停止しています。
          <button type="button" onClick={refreshServers}>
            再読み込み
          </button>
        </p>
      )}
      {status === "conflict" && (
        <p role="alert">接続先が変更されたため保存しませんでした。最新の一覧を確認してください。</p>
      )}
      {status === "unsaved" && (
        <p role="alert">
          接続先を端末に保存できませんでした。変更はこのタブだけで有効です。再読み込みすると削除前の接続先やトークンが復元される場合があります。
          <button type="button" onClick={() => update(servers)}>
            保存を再試行
          </button>
        </p>
      )}
      {servers.map((s) => (
        <section key={s.id} class="server">
          <ServerForm
            initial={s}
            onSave={(next) =>
              update(
                servers.map((x) => (x.id === s.id ? next : x)),
                s.id,
              )
            }
          />
          {saved === s.id && (
            <p role="status">
              接続を確認し、保存しました。<a href={href({ name: "home" })}>ホームへ</a>
            </p>
          )}
          <details class="scan-box">
            <summary>ライブラリの走査・取り込み</summary>
            <ConnectionPanel server={s} />
          </details>
          {servers.length > 1 && (
            <button
              type="button"
              class="danger"
              onClick={() => update(servers.filter((x) => x.id !== s.id))}
            >
              この接続先を削除
            </button>
          )}
        </section>
      ))}
      {status !== "unreadable" && status !== "invalid" && (
        <button
          type="button"
          onClick={() =>
            update([
              ...servers,
              { id: newServerId(), name: "新しい接続先", baseUrl: "", token: "" },
            ])
          }
        >
          接続先を追加
        </button>
      )}
      <ShortcutSummary />
    </main>
  );
}
