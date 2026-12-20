import { useEffect, useRef, useState } from "preact/hooks";
import { type ApiClient, ApiError, type ScanStatus } from "../api/types";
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
export function EmptyLibrary(props: {
  client: ApiClient;
  serverId: string;
  baseUrl: string;
  onScanned: () => void;
}) {
  const { client } = props;
  const [status, setStatus] = useState<ScanStatus>();
  // Checking the state and starting a scan fail separately: a later successful
  // check must not hide that the start was refused.
  const [error, setError] = useState<unknown>();
  const [startError, setStartError] = useState<unknown>();
  const [tick, setTick] = useState(0);
  // Set once a scan is accepted, so its end reloads the list even when the
  // scan was already over by the time of the next status check.
  const waiting = useRef(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    client.getScanStatus().then(
      (next) => {
        if (!live) return;
        setStatus(next);
        setError(undefined);
        if (next.running) {
          waiting.current = true;
          timer = setTimeout(() => setTick((n) => n + 1), 2000);
        } else if (waiting.current) {
          waiting.current = false;
          props.onScanned();
        }
      },
      (err: unknown) => live && setError(err),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick]);
  const start = async () => {
    setStartError(undefined);
    try {
      await client.startScan();
      waiting.current = true;
    } catch (err) {
      setStartError(err);
    }
    setTick((n) => n + 1);
  };
  const admin = (focus: "mounts" | "upload") =>
    href({ name: "admin", server: props.serverId, focus });
  const idle = status && !status.running;
  const canScan = status?.canScan !== false;
  return (
    <div class="empty" role="status">
      <h3>まだ漫画がありません</h3>
      {error !== undefined && (
        <>
          <ErrorNote error={error} />
          <button type="button" onClick={() => setTick((n) => n + 1)}>
            状態を再読み込み
          </button>
        </>
      )}
      {startError !== undefined && (
        <p class="error" role="alert">
          {startError instanceof ApiError && startError.status === 401
            ? "走査を開始できませんでした。トークンを確かめてください。"
            : startError instanceof ApiError && startError.status === 403
              ? "走査を開始できませんでした。この接続先のトークンでは走査できません。"
              : startError instanceof ApiError
                ? `走査を開始できませんでした（HTTP ${startError.status}）。時間をおいてもう一度試してください。`
                : "走査を開始できませんでした。通信状態を確かめてから、もう一度試してください。"}
        </p>
      )}
      {status?.running && <p>走査しています。終わると作品が並びます。</p>}
      {idle && status.error && (
        <p class="error">
          前回の走査は失敗しました。{status.admin ? "管理画面で" : "管理者に"}
          置き場の状態を確認してから、もう一度走査してください。
        </p>
      )}
      {idle && !status.error && !status.startedAt && canScan && (
        <p>まだ走査していません。走査すると置き場の漫画が並びます。</p>
      )}
      {idle && !status.error && status.startedAt && (
        <p>走査しましたが、漫画が見つかりませんでした。</p>
      )}
      {idle && canScan && (!status.startedAt || status.error) && (
        <button type="button" class="primary" onClick={start}>
          {status.startedAt ? "もう一度走査" : "走査を開始"}
        </button>
      )}
      {status?.admin ? (
        <>
          <p>漫画の置き場を登録して走査するか、端末の ZIP・CBZ を取り込んでください。</p>
          <div class="actions">
            <a class="button" href={admin("mounts")}>
              置き場を確認
            </a>
            <a class="button" href={admin("upload")}>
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
