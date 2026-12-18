import { useEffect, useState } from "preact/hooks";
import type { ApiClient, ScanStatus } from "../api/types";
import { ErrorNote } from "./common";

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
export function ScanPanel(props: { client: ApiClient; pollMs?: number }) {
  const { client, pollMs = 2000 } = props;
  const [status, setStatus] = useState<ScanStatus | null>(null);
  const [error, setError] = useState<unknown>(undefined);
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

  const rescan = async () => {
    try {
      await client.startScan();
    } catch (err) {
      setError(err);
    }
    setTick((n) => n + 1);
  };

  if (error !== undefined) return <ErrorNote error={error} />;
  if (!status) return <p class="muted">走査の状態を読み込み中…</p>;
  return (
    <div class="scan">
      <p>
        {status.running ? "走査中" : status.startedAt ? "走査済み" : "まだ走査していません"}
        {status.error && <span class="error">（失敗: {status.error}）</span>}
      </p>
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
      <button type="button" onClick={rescan} disabled={status.running}>
        ライブラリを走査し直す
      </button>
    </div>
  );
}
