import { useEffect, useRef, useState } from "preact/hooks";
import type { ApiClient, ScanStatus } from "../api/types";
import { secureConnection } from "../connection";
import { href } from "../router";
import { ErrorNote } from "./common";

/** What a viewer without administrator rights can do about missing content. */
export function ViewerNote(props: { baseUrl: string; task: string }) {
  return (
    <p>
      閲覧用で接続しています。{props.task}は管理者に依頼してください。
      {secureConnection(props.baseUrl)
        ? "管理者は設定でトークンを MMV_ADMIN_TOKEN に変えると操作できます。"
        : "管理者の操作には、画面と接続先を HTTPS にする必要があります。"}
    </p>
  );
}

/**
 * Shown instead of an empty grid: says why there is no manga yet and offers the
 * one step that helps, depending on the scan state and on the user's rights.
 */
export function EmptyLibrary(props: { client: ApiClient; baseUrl: string; onScanned: () => void }) {
  const { client } = props;
  const [status, setStatus] = useState<ScanStatus>();
  const [error, setError] = useState<unknown>();
  const [tick, setTick] = useState(0);
  const running = useRef(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    client.getScanStatus().then(
      (next) => {
        if (!live) return;
        setStatus(next);
        // A scan started here finished: load the list again.
        if (running.current && !next.running) props.onScanned();
        running.current = next.running;
        if (next.running) timer = setTimeout(() => setTick((n) => n + 1), 2000);
      },
      (err: unknown) => live && setError(err),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick]);
  const start = async () => {
    setError(undefined);
    try {
      await client.startScan();
    } catch (err) {
      setError(err);
    }
    setTick((n) => n + 1);
  };
  const admin = href({ name: "admin" });
  return (
    <div class="empty" role="status">
      <h3>まだ漫画がありません</h3>
      {error !== undefined && <ErrorNote error={error} />}
      {status?.running && <p>走査しています。終わると作品が並びます。</p>}
      {status && !status.running && !status.startedAt && status.canScan !== false && (
        <>
          <p>まだ走査していません。走査すると置き場の漫画が並びます。</p>
          <button type="button" class="primary" onClick={start}>
            走査を開始
          </button>
        </>
      )}
      {status && !status.running && status.startedAt && (
        <p>走査しましたが、漫画が見つかりませんでした。</p>
      )}
      {status?.admin ? (
        <>
          <p>漫画の置き場を登録して走査するか、端末の ZIP・CBZ を取り込んでください。</p>
          <div class="actions">
            <a class="button" href={admin}>
              置き場を確認
            </a>
            <a class="button" href={admin}>
              漫画を取り込む
            </a>
          </div>
        </>
      ) : (
        status && <ViewerNote baseUrl={props.baseUrl} task="置き場の登録・漫画の取り込み" />
      )}
    </div>
  );
}
