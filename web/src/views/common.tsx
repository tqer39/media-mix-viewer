import { createContext } from "preact";
import { useContext, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { type ApiClient, ApiError } from "../api/types";
import { thumbCache } from "../images";
import { href } from "../router";
import { findServer, loadServers, serversChanged } from "../servers";
import { Connect } from "./Connect";

/** True once `el` is within `margin` of the viewport; false again when it leaves. */
export function useVisible(el: { current: Element | null }, margin = "300px"): boolean {
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const node = el.current;
    if (!node) return;
    if (typeof IntersectionObserver === "undefined") {
      setVisible(true); // no observer (old engines): load right away
      return;
    }
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) setVisible(e.isIntersecting);
      },
      { rootMargin: margin },
    );
    io.observe(node);
    return () => io.disconnect();
  }, [el, margin]);
  return visible;
}

/**
 * List thumbnail. It asks for the image only while it is on (or near) the screen and
 * keeps it pinned in the cache while shown, so long lists neither flood the server
 * nor lose images that are still visible.
 */
export function Thumb(props: {
  client: ApiClient;
  serverId: string;
  bookId: string;
  alt: string;
  /** Show this page (zero-based) instead of the cover. */
  page?: number;
  margin?: string;
}) {
  const { client, serverId, bookId, alt, page } = props;
  const box = useRef<HTMLDivElement>(null);
  const visible = useVisible(box, props.margin);
  const [src, setSrc] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!visible) return;
    let live = true;
    setFailed(false);
    const lease =
      page === undefined
        ? thumbCache.acquire(client, serverId, bookId, "thumb")
        : thumbCache.acquire(client, serverId, bookId, "pagethumb", page);
    lease.url.then(
      (url) => live && setSrc(url),
      (err: unknown) => {
        if (live && !(err instanceof DOMException && err.name === "AbortError")) setFailed(true);
      },
    );
    return () => {
      live = false;
      setSrc(null);
      lease.release();
    };
  }, [visible, client, serverId, bookId, page]);
  return (
    <div ref={box} class="thumb-box">
      {failed ? (
        <div class="thumb thumb-missing" aria-hidden="true" />
      ) : src ? (
        <img class="thumb" src={src} alt={alt} />
      ) : (
        <div class="thumb thumb-loading" aria-hidden="true" />
      )}
    </div>
  );
}

export function useAsync<T>(fn: () => Promise<T>, deps: unknown[], keepPrevious = false) {
  const [state, setState] = useState<{ data?: T; error?: unknown; loading: boolean }>({
    loading: true,
  });
  useEffect(() => {
    let live = true;
    setState((prev) => ({ data: keepPrevious ? prev.data : undefined, loading: true }));
    fn().then(
      (data) => live && setState({ data, loading: false }),
      (error: unknown) =>
        live &&
        setState((prev) => ({ data: keepPrevious ? prev.data : undefined, error, loading: false })),
    );
    return () => {
      live = false;
    };
  }, deps);
  return state;
}

/** Asks for the screen to be built again: a connection works now, or a retry was asked for. */
export const screenRetry = "mmv:screen-retry";

/**
 * The connection of the reader, whose only ErrorNote is the one shown when its book
 * cannot be opened. Inside it every ErrorNote (also by way of LoadFailure on a 401)
 * is a WorkFailure for the whole screen: do not use them for a part of the reader.
 */
export const WorkServer = createContext<string | undefined>(undefined);

/**
 * Shown when the work an address names cannot be opened. The address stays as it is:
 * connecting here opens that same work, and another connection is never tried instead.
 */
export function WorkFailure({ serverId, error }: { serverId: string; error: unknown }) {
  // Connect saves the whole list and compares it with the one it was given. Another tab
  // may change other connections meanwhile, which does not rebuild this screen.
  const [, redraw] = useState(0);
  useLayoutEffect(() => {
    const changed = () => redraw((n) => n + 1);
    addEventListener(serversChanged, changed);
    return () => removeEventListener(serversChanged, changed);
  }, []);
  const server = findServer(serverId);
  const retry = () => dispatchEvent(new Event(screenRetry));
  const status = error instanceof ApiError ? error.status : undefined;
  return (
    <>
      <h1>作品を開けません</h1>
      {!server ? (
        <p class="notice" role="alert">
          接続先が見つかりません。<a href={href({ name: "settings" })}>設定を開く</a>
        </p>
      ) : status === 401 ? (
        <Connect server={server} servers={loadServers()} alone={false} onConnected={retry} />
      ) : status === 404 ? (
        // Never says which: a hidden work must look like one that is gone.
        <p class="notice" role="alert">
          見つかりません。隠されたか、削除された可能性があります。
        </p>
      ) : (
        <LoadFailure error={error} onRetry={retry} />
      )}
    </>
  );
}

export function ErrorNote(props: { error: unknown }) {
  const serverId = useContext(WorkServer);
  if (serverId !== undefined) return <WorkFailure serverId={serverId} error={props.error} />;
  if (props.error instanceof ApiError && props.error.status === 401) {
    return (
      <p class="error">
        この接続先に入るにはトークンが必要です（または保存されたトークンが違います）。
        <a href={href({ name: "home" })}>ホームでトークンを入力</a>
        してください。
      </p>
    );
  }
  const msg = props.error instanceof Error ? props.error.message : String(props.error);
  return <p class="error">読み込めませんでした: {msg}</p>;
}

/** A failed load is not an empty result: say so and offer to try again. */
export function LoadFailure(props: { error: unknown; onRetry: () => void }) {
  const { error } = props;
  if (error instanceof ApiError && error.status === 401) return <ErrorNote error={error} />;
  return (
    <div class="notice" role="alert">
      <p>
        {error instanceof ApiError
          ? `サーバーからエラーが返りました（HTTP ${error.status}）。`
          : error instanceof TypeError
            ? "サーバーに接続できません。通信状態と接続先の URL を確認してください。"
            : "読み込めませんでした。"}
      </p>
      <div class="actions">
        <button type="button" onClick={props.onRetry}>
          再試行
        </button>
        <a href={href({ name: "settings" })}>接続先を確認</a>
      </div>
    </div>
  );
}

export function LinkMark() {
  return (
    <span role="img" aria-label="紐付いた作品あり" title="紐付いた作品あり">
      {" "}
      🔗
    </span>
  );
}
