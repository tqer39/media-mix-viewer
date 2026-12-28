// Looks into a video to check what it is. This is not the player of the dock: it neither
// asks for nor stores a position, sends none that waits on this device, and leaves the dock
// and the address alone. It starts at the beginning, without sound.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { VideoInfoItem } from "../api/types";

export const videosOf = (item: VideoInfoItem) =>
  item.tracks.filter((t) => t.mime.startsWith("video/"));

export function VideoTry(props: {
  client: HttpClient;
  item: VideoInfoItem;
  /** Sees every answer about the right to watch. */
  ask: <T>(answer: Promise<T>) => Promise<T>;
  onClose: () => void;
}) {
  const { client, item } = props;
  const videos = videosOf(item);
  const [track, choose] = useState(videos[0]?.id);
  const [attempt, retry] = useState(0);
  const [src, setSrc] = useState<string>();
  const [failed, fail] = useState(false);
  const player = useRef<HTMLVideoElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => close.current?.focus(), []);
  useEffect(() => {
    if (!track) return;
    // Closing, another file or another connection: an answer that comes later starts nothing.
    const gone = new AbortController();
    setSrc(undefined);
    fail(false);
    props.ask(client.playbackUrl(item.workId, track, gone.signal)).then(
      (url) => {
        if (!gone.signal.aborted) setSrc(url);
      },
      () => {
        if (!gone.signal.aborted) fail(true);
      },
    );
    return () => gone.abort();
  }, [client, item.workId, track, attempt]);
  useLayoutEffect(() => {
    const el = player.current;
    if (!el || !src) return;
    el.muted = true;
    el.src = src;
    void el.play()?.catch(() => {}); // the controls are there
    return () => {
      // Taking the element away would go on loading.
      el.pause();
      el.removeAttribute("src");
      el.load();
    };
  }, [src]);
  return (
    <section class="video-try" aria-label={`「${item.folder}」を確かめる再生`}>
      {/* biome-ignore lint/a11y/useMediaCaption: Local library files have no separate caption source. */}
      <video ref={player} controls playsInline onError={() => src && fail(true)} />
      {failed && (
        <p role="alert">
          再生できません。{" "}
          <button type="button" onClick={() => retry((n) => n + 1)}>
            もう一度
          </button>
        </p>
      )}
      <div class="actions">
        {videos.length > 1 &&
          videos.map((t) => (
            <button
              key={t.id}
              type="button"
              aria-pressed={t.id === track}
              onClick={() => choose(t.id)}
            >
              {t.name}
            </button>
          ))}
        <button type="button" ref={close} onClick={props.onClose}>
          再生を閉じる
        </button>
        <small class="muted">音を切って頭から始めます。続きの位置は変わりません。</small>
      </div>
    </section>
  );
}
