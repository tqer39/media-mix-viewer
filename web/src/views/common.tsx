import { useEffect, useState } from "preact/hooks";
import type { ApiClient } from "../api/types";
import { thumbCache } from "../images";

export function Thumb(props: { client: ApiClient; serverId: string; bookId: string; alt: string }) {
  const { client, serverId, bookId, alt } = props;
  const [src, setSrc] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setSrc(null);
    setFailed(false);
    thumbCache
      .get(client, serverId, bookId, "thumb")
      .then((url) => live && setSrc(url))
      .catch(() => live && setFailed(true));
    return () => {
      live = false;
    };
  }, [client, serverId, bookId]);
  if (failed) return <div class="thumb thumb-missing" aria-hidden="true" />;
  if (!src) return <div class="thumb thumb-loading" aria-hidden="true" />;
  return <img class="thumb" src={src} alt={alt} loading="lazy" />;
}

export function useAsync<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [state, setState] = useState<{ data?: T; error?: unknown; loading: boolean }>({
    loading: true,
  });
  useEffect(() => {
    let live = true;
    setState({ loading: true });
    fn().then(
      (data) => live && setState({ data, loading: false }),
      (error: unknown) => live && setState({ error, loading: false }),
    );
    return () => {
      live = false;
    };
  }, deps);
  return state;
}

export function ErrorNote(props: { error: unknown }) {
  const msg = props.error instanceof Error ? props.error.message : String(props.error);
  return <p class="error">読み込めませんでした: {msg}</p>;
}
