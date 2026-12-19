import { useEffect, useRef, useState } from "preact/hooks";
import { useRoute } from "../router";
import { loadServers, type ServerConfig } from "../servers";
import {
  clock,
  displayMode,
  type Item,
  type Mode,
  media,
  originOf,
  type Position,
  snap,
  splitPercent,
  type Work,
} from "./playback";
import "./dock.css";

function usePreference<T>(key: string, initial: T) {
  const [value, set] = useState<T>(() => {
    try {
      return JSON.parse(localStorage.getItem(`mmv.${key}`) ?? "null") ?? initial;
    } catch {
      return initial;
    }
  });
  return [
    value,
    (next: T) => {
      set(next);
      localStorage.setItem(`mmv.${key}`, JSON.stringify(next));
    },
  ] as const;
}

export function Dock() {
  const route = useRoute();
  const reading = route.name === "reader";
  useEffect(() => {
    const reset = () => {
      if (!document.fullscreenElement && player.current) player.current.controls = false;
    };
    document.addEventListener("fullscreenchange", reset);
    return () => document.removeEventListener("fullscreenchange", reset);
  }, []);
  const wasReading = useRef(reading);
  const player = useRef<HTMLVideoElement>(null);
  const box = useRef<HTMLElement>(null);
  const [mode, setMode] = usePreference<Mode>("display", "bar");
  const [ratio, setRatio] = usePreference("ratio", 50);
  const [reverse, setReverse] = usePreference("reverse", false);
  const [corner, setCorner] = usePreference("corner", "right-bottom");
  const [size, setSize] = usePreference("size", 1);
  const [volume, setVolume] = usePreference("volume", 0.8);
  const [visible, show] = useState(false);
  const [panel, open] = useState<"library" | "tracks" | null>(null);
  const [works, list] = useState<Work[]>([]);
  const [selected, select] = useState<{ server: ServerConfig; work: Work }>();
  const [item, current] = useState<Item>();
  const [playing, playState] = useState(false);
  const [seconds, time] = useState(0);
  const [duration, length] = useState(0);
  const [error, fail] = useState("");
  const sequence = useRef(0);
  const issued = useRef(0);
  const lastSave = useRef(0);
  const resume = useRef(0);
  const autoplay = useRef(true);
  const video = !!item?.track.mime.startsWith("video/");
  const display = displayMode(mode, video, reading);
  useEffect(() => {
    document.documentElement.style.setProperty("--video-width", `${ratio}%`);
  }, [ratio]);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const observer = new ResizeObserver(() =>
      document.documentElement.style.setProperty(
        "--dock-height",
        display === "bar" ? `${el.offsetHeight}px` : "48px",
      ),
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [display]);
  const floating = display === "float";
  const split = display === "split";
  const drag = useRef<{ x: number; y: number } | undefined>(undefined);
  const lastTap = useRef(0);
  const servers = loadServers();
  const [serverId, choose] = useState("");
  const server =
    servers.find((s) => s.id === serverId) ??
    servers.find((s) => "serverId" in route && s.id === route.serverId) ??
    servers[0];
  useEffect(() => {
    if (wasReading.current && !reading && localStorage.getItem("mmv.continue") === "false") {
      autoplay.current = false;
      player.current?.pause();
    }
    wasReading.current = reading;
  }, [reading]);
  useEffect(() => {
    if (player.current) player.current.volume = volume;
  }, [volume]);
  useEffect(() => {
    if (panel !== "library" || !server) return;
    let live = true;
    list([]);
    fail("");
    media<Work[]>(server)
      .then((data) => {
        if (live) list(data);
      })
      .catch(() => {
        if (live) fail("再生物を取得できません。接続先を確認してください。");
      });
    return () => {
      live = false;
    };
  }, [panel, server?.id, server?.baseUrl, server?.token]);
  function save() {
    const el = player.current;
    if (!item || !el?.readyState || el.error) return;
    lastSave.current = Date.now();
    media(item.server, `/${item.work.id}/position`, "PUT", {
      trackId: item.track.id,
      seconds: el.currentTime,
    }).catch(() => fail("再生位置を保存できません"));
  }
  useEffect(() => {
    addEventListener("pagehide", save);
    return () => removeEventListener("pagehide", save);
  }, [item]);
  async function start(next: Item, at = 0, auto = true) {
    const request = ++sequence.current;
    fail("");
    const el = player.current;
    if (!el) return;
    try {
      const ticket = await media<{ url: string }>(
        next.server,
        `/${next.work.id}/${next.track.id}/ticket`,
        "POST",
      );
      if (sequence.current !== request) return;
      save();
      el.pause();
      issued.current = Date.now();
      resume.current = at;
      autoplay.current = auto;
      current(next);
      time(at);
      length(0);
      open(null);
      show(false);
      el.src = originOf(next.server) + ticket.url;
      el.load();
    } catch {
      if (sequence.current === request) fail("再生を開始できません");
    }
  }
  async function continueWork(s: ServerConfig, w: Work) {
    const request = ++sequence.current;
    try {
      const pos = await media<Position>(s, `/${w.id}/position`);
      if (sequence.current !== request) return;
      const track =
        w.tracks.find((t) => t.id === pos.trackId && t.mime) || w.tracks.find((t) => t.mime);
      if (track)
        void start({ server: s, work: w, track }, track.id === pos.trackId ? pos.seconds : 0);
    } catch {
      fail("再生位置を取得できません");
    }
  }
  function move(delta: number) {
    if (!item) return;
    const tracks = item.work.tracks.filter((t) => t.mime);
    const next = tracks[tracks.indexOf(item.track) + delta];
    if (next) void start({ ...item, track: next });
  }
  function toggle() {
    const el = player.current;
    if (!el || !item) return;
    if (!el.paused) {
      el.pause();
      return;
    }
    if (el.error || Date.now() - issued.current > 570000) {
      void start(item, el.ended ? 0 : seconds);
      return;
    }
    void el.play().catch(() => fail("再生できません"));
  }
  function tracks() {
    if (item) {
      select(item);
      open("tracks");
    } else open("library");
  }
  return (
    <aside
      ref={box}
      class={`dock ${display} ${reverse ? "reverse" : ""} ${corner} size${size} ${visible || panel ? "visible" : ""}`}
      style={{ "--ratio": `${ratio}%` }}
      aria-label="再生ドック"
    >
      {split && (
        <button
          type="button"
          aria-label="分割幅"
          class="divider"
          onPointerDown={(e) => {
            e.currentTarget.setPointerCapture(e.pointerId);
            const now = Date.now();
            if (now - lastTap.current < 340) setRatio(50);
            lastTap.current = now;
          }}
          onPointerMove={(e) => {
            if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
            const pct =
              innerHeight > innerWidth
                ? e.clientY / innerHeight
                : reverse
                  ? e.clientX / innerWidth
                  : 1 - e.clientX / innerWidth;
            setRatio(splitPercent(pct * 100));
          }}
          onDblClick={() => setRatio(50)}
        />
      )}
      {/* biome-ignore lint/a11y/useMediaCaption: Local library files have no separate caption source. */}
      <video
        ref={player}
        playsInline
        class={video ? "movie" : "sound"}
        onLoadedMetadata={(e) => {
          const el = e.currentTarget;
          length(el.duration);
          el.currentTime = resume.current < el.duration ? resume.current : 0;
          if (autoplay.current) void el.play().catch(() => fail("再生ボタンを押してください"));
        }}
        onDurationChange={(e) =>
          length(Number.isFinite(e.currentTarget.duration) ? e.currentTarget.duration : 0)
        }
        onPlay={() => {
          playState(true);
          fail("");
        }}
        onPause={() => {
          playState(false);
          save();
        }}
        onTimeUpdate={(e) => {
          time(e.currentTarget.currentTime);
          if (!e.currentTarget.paused && Date.now() - lastSave.current > 5000) save();
        }}
        onSeeked={save}
        onEnded={() => move(1)}
        onError={() => {
          if (item && Date.now() - issued.current > 540000) void start(item, seconds, playing);
          else fail("未対応の形式、または読み込みエラー");
        }}
        onPointerDown={(e) => {
          if (!floating || !box.current) return;

          drag.current = { x: e.clientX, y: e.clientY };
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          const d = drag.current,
            b = box.current;
          if (!d || !b) return;
          b.style.transform = `translate(${e.clientX - d.x}px,${e.clientY - d.y}px)`;
        }}
        onPointerCancel={() => {
          drag.current = undefined;
          if (box.current) box.current.style.transform = "";
        }}
        onPointerUp={(e) => {
          const d = drag.current,
            b = box.current;
          if (!d || !b) return;
          const rect = b.getBoundingClientRect();
          b.style.transform = "";
          drag.current = undefined;
          if (Math.hypot(e.clientX - d.x, e.clientY - d.y) < 6) show(!visible);
          else
            setCorner(
              snap(rect.left + rect.width / 2, rect.top + rect.height / 2, innerWidth, innerHeight),
            );
        }}
      />
      <div class="controls">
        <button
          type="button"
          onClick={() => open(panel ? null : "library")}
          aria-label="再生物を選ぶ"
        >
          ＋
        </button>
        {!item && (
          <button type="button" onClick={() => open("library")}>
            音声・動画
          </button>
        )}
        {item && (
          <>
            <button type="button" aria-label="前へ" onClick={() => move(-1)}>
              ⏮
            </button>
            <button type="button" aria-label={playing ? "一時停止" : "再生"} onClick={toggle}>
              {playing ? "Ⅱ" : "▶"}
            </button>
            <button type="button" aria-label="次へ" onClick={() => move(1)}>
              ⏭
            </button>
            <button type="button" class="trackName" onClick={tracks}>
              {item.track.name}
            </button>
            <input
              class="seek"
              type="range"
              aria-label="再生位置"
              min="0"
              max={duration || 1}
              step="0.1"
              value={seconds}
              onInput={(e) => {
                if (player.current) player.current.currentTime = Number(e.currentTarget.value);
              }}
            />
            <small>
              {clock(seconds)} / {clock(duration)}
            </small>
            <input
              class="volume"
              aria-label="音量"
              type="range"
              min="0"
              max="1"
              step=".01"
              value={volume}
              onInput={(e) => setVolume(Number(e.currentTarget.value))}
            />
            {video && (
              <>
                {reading && !split && (
                  <button type="button" onClick={() => setMode("split")}>
                    並べる
                  </button>
                )}
                {split && (
                  <button type="button" onClick={() => setReverse(!reverse)}>
                    左右入替
                  </button>
                )}
                {!floating && (
                  <button type="button" onClick={() => setMode("float")}>
                    小窓
                  </button>
                )}
                {floating && (
                  <button
                    type="button"
                    aria-label="小窓の大きさ"
                    onClick={() => setSize((size + 1) % 3)}
                  >
                    {["小", "中", "大"][size]}
                  </button>
                )}
                {display !== "bar" && (
                  <button type="button" onClick={() => setMode("bar")}>
                    たたむ
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => {
                    const el = player.current;
                    if (el) {
                      el.controls = true;
                      void el.requestFullscreen().catch(() => {
                        el.controls = false;
                        fail("全画面にできません");
                      });
                    }
                  }}
                  aria-label="全画面"
                >
                  ⛶
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => (panel ? open(null) : tracks())}
              aria-label="再生リスト"
            >
              ☷
            </button>
          </>
        )}
      </div>
      {error && (
        <div class="dockError" role="alert">
          {error}
        </div>
      )}
      {panel && (
        <section class="catalog">
          <header>
            <button type="button" onClick={() => open(null)}>
              閉じる
            </button>
            {panel === "tracks" ? (
              <button type="button" onClick={() => open("library")}>
                ← 音声・動画
              </button>
            ) : (
              <select
                aria-label="接続先"
                value={server?.id}
                onChange={(e) => choose(e.currentTarget.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            )}
          </header>
          {panel === "library" && server ? (
            <>
              <h2>音声・動画</h2>
              {!works.length && <p>表示できる作品がありません</p>}
              {works.map((w) => (
                <div class="entry" key={w.id}>
                  <button
                    type="button"
                    onClick={() => {
                      select({ server, work: w });
                      open("tracks");
                    }}
                  >
                    {w.title} · {w.tracks.length} 件
                  </button>
                  {w.tracks.some((t) => t.mime) ? (
                    <button type="button" onClick={() => continueWork(server, w)}>
                      再生
                    </button>
                  ) : (
                    <span>未対応</span>
                  )}
                </div>
              ))}
            </>
          ) : (
            selected && (
              <>
                <h2>{selected.work.title}</h2>
                <button
                  type="button"
                  disabled={!selected.work.tracks.some((t) => t.mime)}
                  onClick={() => continueWork(selected.server, selected.work)}
                >
                  続きから再生
                </button>
                {selected.work.tracks.map((t) => (
                  <button
                    class="entry"
                    type="button"
                    key={t.id}
                    disabled={!t.mime}
                    onClick={() => start({ ...selected, track: t })}
                  >
                    {t.name} · {!t.mime ? "未対応" : t.mime.startsWith("video/") ? "動画" : "音声"}
                  </button>
                ))}
              </>
            )
          )}
        </section>
      )}
    </aside>
  );
}
