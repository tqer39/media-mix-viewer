import { useEffect, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { type ApiClient, ApiError, type ScanStatus } from "../api/types";
import { href } from "../router";
import { ComicInfoPanel } from "./ComicInfoPanel";
import { ErrorNote, useAsync } from "./common";
import { Upload } from "./Upload";

export function formatDuration(ms: number | null): string {
  if (ms === null) return "-";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}秒`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}分${s % 60}秒`;
  return `${Math.floor(m / 60)}時間${m % 60}分`;
}

function formatTime(iso: string | null): string {
  return iso ? new Date(iso).toLocaleString() : "-";
}

/** Shows the library scan state of one server and lets the user start a rescan. */
export function ScanPanel(props: { serverId: string; client: ApiClient; pollMs?: number }) {
  const { client, pollMs = 2000 } = props;
  const [status, setStatus] = useState<ScanStatus | null>(null);
  const [error, setError] = useState<unknown>(undefined);
  const [scanError, setScanError] = useState<unknown>();
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    client.getScanStatus().then(
      (st) => {
        if (!live) return;
        setStatus(st);
        setError(undefined);
        if (st.running) timer = setTimeout(() => setTick((n) => n + 1), pollMs);
      },
      (err: unknown) => live && setError(err),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick, pollMs]);

  const rescan = async (id?: string, confirmReplacement = false) => {
    setScanError(undefined);
    try {
      if (confirmReplacement) await client.startScan(id, true);
      else await client.startScan(id);
    } catch (err) {
      setScanError(err);
    }
    setTick((n) => n + 1);
  };

  if (error instanceof ApiError && error.status === 401)
    return (
      <p class="muted">
        <a href={href({ name: "home" })}>ホームでトークンを入力</a>
        すると、走査の状態を確認できます。
      </p>
    );
  if (error !== undefined) return <ErrorNote error={error} />;
  if (!status) return <p class="muted">走査の状態を読み込み中…</p>;
  return (
    <div class="scan">
      <p>
        {status.running ? "走査中" : status.startedAt ? "走査済み" : "まだ走査していません"}
        {status.error && <span class="error">（失敗: {status.error}）</span>}
      </p>
      <p class="muted">
        {status.admin
          ? "管理者用トークンで接続しています。"
          : status.canScan
            ? "この接続先では走査できます。置き場の登録と漫画の取り込みには管理者用トークンが必要です。"
            : "閲覧用トークンで接続しています。走査・置き場の登録・漫画の取り込みには管理者用トークンが必要です。"}
      </p>
      {scanError !== undefined && <ErrorNote error={scanError} />}
      <dl class="scan-stats">
        <dt>見た冊数</dt>
        <dd>{status.seen}</dd>
        <dt>追加</dt>
        <dd>{status.added}</dd>
        <dt>更新</dt>
        <dd>{status.updated}</dd>
        <dt>削除</dt>
        <dd>{status.removed}</dd>
        <dt>失敗</dt>
        <dd>{status.failed}</dd>
        <dt>開始</dt>
        <dd>{formatTime(status.startedAt)}</dd>
        <dt>終了</dt>
        <dd>{formatTime(status.finishedAt)}</dd>
        <dt>{status.running ? "経過" : "かかった時間"}</dt>
        <dd>{formatDuration(status.durationMs)}</dd>
      </dl>
      {status.canScan !== false && (
        <button type="button" onClick={() => rescan()} disabled={status.running}>
          ライブラリを走査し直す
        </button>
      )}
      {status.canScan && !status.admin && status.error && (
        <button
          type="button"
          disabled={status.running}
          onClick={() => {
            if (
              window.confirm(
                "接続先を確認しましたか？ 以前と同じ場所に作品がなくても、見つからない作品を一覧から削除します。",
              )
            )
              rescan(undefined, true);
          }}
        >
          一覧を作り直す
        </button>
      )}
      {status.admin && (
        <Mounts serverId={props.serverId} client={client} running={status.running} scan={rescan} />
      )}
      {status.admin && client instanceof HttpClient && <ComicInfoPanel client={client} />}
    </div>
  );
}

function Mounts({
  serverId,
  client,
  running,
  scan,
}: {
  serverId: string;
  client: ApiClient;
  running: boolean;
  scan: (id: string, confirmReplacement?: boolean) => void;
}) {
  const [revision, refresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const state = useAsync(() => client.listMounts(), [client, revision], true);
  const register = async (id: string, enabled: boolean) => {
    setBusy(true);
    setError(undefined);
    try {
      await client.registerMount(id, enabled);
    } catch (err) {
      setError(err);
    } finally {
      refresh((n) => n + 1);
      setBusy(false);
    }
  };
  return (
    <section>
      <h3>置き場の管理</h3>
      <p class="muted">登録後に走査すると作品が並びます。登録を解除しても読書記録は残ります。</p>
      {state.error !== undefined && <ErrorNote error={state.error} />}
      {error !== undefined && <ErrorNote error={error} />}
      {client.uploads && (
        <Upload
          serverId={serverId}
          api={client.uploads}
          mounts={(state.data ?? []).filter((m) => m.enabled && m.writable)}
        />
      )}
      {state.data?.map((m) => (
        <div class="server-form" key={m.id}>
          <strong>
            {m.name}（{m.id}）
          </strong>
          <span>
            {m.freeBytes === null
              ? "空き容量を取得できません"
              : `空き ${(m.freeBytes / 2 ** 30).toLocaleString(undefined, { maximumFractionDigits: 2 })} GiB`}
          </span>
          <div class="actions">
            {m.enabled && (
              <button
                type="button"
                aria-label={`この置き場を走査 ${m.name}（${m.id}）`}
                disabled={running || busy}
                onClick={() => scan(m.id)}
              >
                この置き場を走査
              </button>
            )}
            {m.enabled && (
              <details>
                <summary>全作品を移動した場合</summary>
                <button
                  type="button"
                  disabled={running || busy}
                  aria-label={`一覧を作り直す ${m.name}（${m.id}）`}
                  onClick={() => {
                    if (
                      window.confirm(
                        `${m.name}（${m.id}）の接続先を確認しましたか？ 以前と同じ場所に作品がなくても、見つからない作品を一覧から削除します。`,
                      )
                    )
                      scan(m.id, true);
                  }}
                >
                  一覧を作り直す
                </button>
              </details>
            )}
            {m.id !== "library" && (
              <button
                type="button"
                disabled={running || busy}
                aria-label={`${m.enabled ? "登録を解除" : "登録"} ${m.name}（${m.id}）`}
                onClick={() => register(m.id, !m.enabled)}
              >
                {m.enabled ? "登録を解除" : "登録"}
              </button>
            )}
          </div>
        </div>
      ))}
      <button type="button" disabled={state.loading} onClick={() => refresh((n) => n + 1)}>
        空き容量を更新
      </button>
    </section>
  );
}
