import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { href } from "../router";
import { clientFor, loadServers, newServerId, type ServerConfig, saveServers } from "../servers";
import { readPreference, writePreference } from "./playback";
import { ScanPanel } from "./ScanPanel";

function ServerForm(props: { initial: ServerConfig; onSave: (s: ServerConfig) => void }) {
  const [s, setS] = useState(props.initial);
  const [status, setStatus] = useState("");
  const test = async () => {
    setStatus("確認中…");
    try {
      await new HttpClient(s.baseUrl, s.token).listSeries();
      setStatus("接続できました");
    } catch (err) {
      setStatus(`接続できません: ${err instanceof Error ? err.message : String(err)}`);
    }
  };
  return (
    <form
      class="server-form"
      onSubmit={(e) => {
        e.preventDefault();
        props.onSave(s);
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
        <input
          type="password"
          value={s.token}
          autoComplete="off"
          onInput={(e) => setS({ ...s, token: e.currentTarget.value.trim() })}
        />
      </label>
      <div class="actions">
        <button type="submit">保存</button>
        <button type="button" onClick={test}>
          接続を確認
        </button>
        <span class="muted">{status}</span>
      </div>
    </form>
  );
}

export function Settings() {
  const [servers, setServers] = useState(loadServers);
  const [revision, setRevision] = useState(0);
  const update = (list: ServerConfig[]) => {
    saveServers(list);
    setServers(list);
    setRevision((n) => n + 1);
  };
  return (
    <main class="page">
      <header class="bar">
        <a href={href({ name: "home" })}>← 戻る</a>
        <h1>接続先</h1>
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
      <p class="muted">
        トークンはこの端末にだけ保存されます。サーバーごとに別のトークンを設定できます。
      </p>
      {servers.map((s) => (
        <section key={s.id} class="server">
          <ServerForm
            initial={s}
            onSave={(next) => update(servers.map((x) => (x.id === s.id ? next : x)))}
          />
          <details class="scan-box">
            <summary>ライブラリの走査</summary>
            <ScanPanel key={revision} client={clientFor(s)} />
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
      <button
        type="button"
        onClick={() =>
          update([...servers, { id: newServerId(), name: "新しい接続先", baseUrl: "", token: "" }])
        }
      >
        接続先を追加
      </button>
    </main>
  );
}
