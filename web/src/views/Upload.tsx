import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { ApiError, type Mount, type UploadApi } from "../api/types";
import { discardDevice, readDevice, writeDevice } from "../deviceStorage";
import { guardLeaving, href } from "../router";

const chunk = 4 * 1024 * 1024;
export function uploadProblem(e: unknown) {
  if (e instanceof ApiError) {
    switch (e.status) {
      case 401:
        return "認証に失敗しました。設定で管理者トークンを保存し直してください。";
      case 403:
        return "管理者権限と置き場の登録を確認してください。";
      case 404:
        return "再開期限が切れました。もう一度選択してください。";
      case 409:
        return "一覧や保存先の同名の本、別の転送、走査中または置き場の変更を確認してください。画面を開き直すと、取り込みを止めた理由が出ることがあります。";
      case 412:
        return "登録済みの本を確認できません。置き場の接続と内容を確認し、本を復元するか、移動済みなら一覧を作り直してから再開してください。";
      case 426:
        return "管理用の接続先には HTTPS を指定してください。";
      case 422:
        return "画像だけの正常な ZIP / CBZ を選んでください。";
      case 503:
        return "置き場が応答しません。時間をおいて再開してください。";
      case 507:
        return "空き容量と書き込み権限を確認してください。";
      case 400:
        return "ファイル名、サイズまたは内容を確認してください。";
    }
  }
  return "通信に失敗しました。同じファイルで再開できます。";
}

function readMark(key: string): string | undefined {
  try {
    const name = JSON.parse(readDevice(key) ?? "null")?.name;
    return typeof name === "string" ? name : undefined;
  } catch {
    return undefined;
  }
}

export function Upload({
  api,
  mounts,
  serverId,
}: {
  api: UploadApi;
  mounts: Mount[];
  serverId: string;
}) {
  const [mount, setMount] = useState("");
  const [file, setFile] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [id, setId] = useState("");
  const [book, setBook] = useState("");
  const [message, setMessage] = useState("");
  const [percent, setPercent] = useState(0);
  const stop = useRef(false);
  // A transfer cut off by leaving 管理 (or closing the page) leaves a mark on this
  // device, so the next visit says how to resume it. Removed when a run ends here.
  const markKey = `mmv.upload.interrupted.${serverId}`;
  const [interrupted, setInterrupted] = useState(() => readMark(markKey));
  const left = useRef(false);
  useEffect(
    () => () => {
      stop.current = true;
      left.current = true;
    },
    [],
  );
  // While a file is actually being read or sent, ask before the app leaves 管理
  // through a link or the menu, and before the page is closed. The browser's back
  // and forward are not stopped; the mark above covers them.
  useLayoutEffect(() => {
    if (!busy) return;
    const unload = (e: Event) => e.preventDefault();
    addEventListener("beforeunload", unload);
    const release = guardLeaving(
      (next) =>
        next.name === "admin" ||
        window.confirm(
          "漫画を送信中です。移動すると送信を中断します（同じ置き場とファイルを選ぶと続きから送信できます）。移動しますか？",
        ),
    );
    return () => {
      release();
      removeEventListener("beforeunload", unload);
    };
  }, [busy]);
  const unavailable = mount !== "" && !mounts.some((m) => m.id === mount);
  useEffect(() => {
    if (!unavailable) return;
    stop.current = true;
    if (busy) return;
    setMount("");
    setId("");
    setBook("");
    setPercent(0);
    setMessage("選択した置き場は利用できません。保存先を選び直してください。");
  }, [unavailable, busy]);
  if (!mounts.length && !busy && !id) return null;
  async function run(f: File) {
    if (!crypto.subtle) {
      setMessage("HTTPS で開いてください。");
      return;
    }
    if (!f.size || f.size > 224 * 1024 * 1024 || !/\.(zip|cbz)$/i.test(f.name)) {
      setMessage("224 MiB 以下の ZIP / CBZ を選んでください。");
      return;
    }
    stop.current = false;
    setInterrupted(undefined);
    writeDevice(markKey, JSON.stringify({ name: f.name }));
    setBusy(true);
    setBook("");
    setMessage("ファイルを照合中…");
    setPercent(0);
    try {
      const hashes: string[] = [];
      for (let i = 0; i < f.size; i += chunk) {
        const hash = await crypto.subtle.digest(
          "SHA-256",
          await f.slice(i, i + chunk).arrayBuffer(),
        );
        hashes.push(
          Array.from(new Uint8Array(hash), (b) => b.toString(16).padStart(2, "0")).join(""),
        );
        if (stop.current) {
          setMessage("一時停止しました。");
          return;
        }
      }
      let result = await api.begin(mount, { name: f.name, size: f.size, hashes });
      setId(result.id);
      while (result.offset < f.size) {
        setPercent(Math.floor((100 * result.offset) / f.size));
        if (stop.current) {
          setMessage("一時停止しました。");
          return;
        }
        setMessage(result.offset + chunk >= f.size ? "最終部分を送信し、画像を検証中…" : "送信中…");
        result = await api.append(
          mount,
          result.id,
          result.offset,
          f.slice(result.offset, result.offset + chunk),
        );
      }
      setPercent(100);
      setBook(result.bookId ?? "");
      setId("");
      setMessage("取り込みました。");
    } catch (e) {
      setMessage(uploadProblem(e));
      if (e instanceof ApiError && [403, 404, 422].includes(e.status)) setId("");
    } finally {
      if (!left.current) discardDevice(markKey);
      setBusy(false);
    }
  }
  async function cancel() {
    setBusy(true);
    try {
      const published = await api.cancel(mount, id);
      setId("");
      if (published) {
        setBook(published);
        setPercent(100);
        setMessage("この本はすでに登録済みです。取り消しは行っていません。");
        return;
      }
      setPercent(0);
      setMessage("転送を取り消しました。");
    } catch (e) {
      setMessage(
        e instanceof ApiError && e.status === 503
          ? "取り消しを確認できません。時間をおいてもう一度キャンセルしてください。"
          : uploadProblem(e),
      );
      if (e instanceof ApiError && [403, 404].includes(e.status)) setId("");
    } finally {
      setBusy(false);
    }
  }
  return (
    <div class="server-form upload">
      <strong>漫画を取り込む</strong>
      {interrupted && (
        <p class="notice" role="status">
          前回の取り込み（{interrupted}
          ）は中断されました。同じ置き場とファイルを選ぶと続きから再開できます（最後の通信から24時間まで）。{" "}
          <button
            type="button"
            onClick={() => {
              discardDevice(markKey);
              setInterrupted(undefined);
            }}
          >
            閉じる
          </button>
        </p>
      )}
      <label>
        保存する置き場
        <select
          value={mount}
          disabled={busy || !!id}
          onChange={(e) => {
            setMount(e.currentTarget.value);
            setMessage("");
            setBook("");
            setPercent(0);
          }}
        >
          <option value="">選択してください</option>
          {mounts.map((m) => (
            <option key={m.id} value={m.id}>
              {m.name}（{m.id}）
            </option>
          ))}
        </select>
      </label>
      <label>
        画像だけの ZIP / CBZ（224 MiB まで）
        <input
          type="file"
          accept=".zip,.cbz"
          disabled={busy || !!id}
          onChange={(e) => {
            setFile(e.currentTarget.files?.[0]);
            setMessage("");
            setBook("");
            setPercent(0);
          }}
        />
      </label>
      <small>
        中断後は同じ置き場とファイルを選ぶと続きから送信できます。再開期限は最後の通信から24時間です。
      </small>
      <progress aria-label="送信の進み具合" value={percent} max={100} />
      <span role="status">
        {percent}% {message}
      </span>
      <div class="actions">
        {busy ? (
          <button
            type="button"
            onClick={() => {
              stop.current = true;
              setMessage("処理中の部分が終わると停止します。");
            }}
          >
            一時停止
          </button>
        ) : (
          <button
            type="button"
            disabled={!file || !mount || unavailable || !!book}
            onClick={() => file && run(file)}
          >
            {id ? "再開" : "取り込み・再開"}
          </button>
        )}
        {id && !busy && (
          <button type="button" onClick={cancel}>
            キャンセル
          </button>
        )}
        {book && <a href={href({ name: "book", serverId, bookId: book })}>本を開く</a>}
      </div>
    </div>
  );
}
