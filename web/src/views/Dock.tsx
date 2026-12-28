import { Fragment } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { type ApiClient, ApiError, type WorkMeta } from "../api/types";
import { enterVideoFullscreen, fullscreenElement } from "../fullscreen";
import {
  closeMedia,
  currentMedia,
  type ListView,
  listOf,
  openMedia,
  replaceMedia,
  useMedia,
} from "../media";
import { href, navigate, parseRoute, screenOf, useRoute } from "../router";
import { clientFor, loadServers, type ServerConfig, serversChanged } from "../servers";
import { focusKey, useShortcut } from "../shortcuts";
import { useAdminHidden } from "./adminMenu";
import { Links } from "./Links";
import { MediaCatalog, UNPLAYABLE } from "./MediaCatalog";
import { MetaEditor, PublicationDetails } from "./MetaPanel";
import { MEDIA_LIST_ID, reportMediaList } from "./Nav";
import { dockRequests, OpenPair, remember } from "./pairs";
import {
  clock,
  displayMode,
  type Item,
  type Mode,
  PositionWriter,
  readPreference,
  snap,
  splitPercent,
  type Track,
  type Work,
  writePreference,
} from "./playback";
import { coversOn, WorkCover } from "./VideoCover";
import { DockTags } from "./WorkTags";
import { nextPart, titleOf, workNames } from "./workLabels";
import "./dock.css";

function usePreference<T>(key: string, initial: T) {
  const [value, set] = useState<T>(() => readPreference(key, initial));
  return [
    value,
    (next: T) => {
      set(next);
      writePreference(key, next);
    },
  ] as const;
}

export function Dock() {
  const adminHidden = useAdminHidden();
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
  // What the address says is open. Opening an address shows it and plays nothing.
  const media = useMedia();
  const wanted = typeof media === "object" && "work" in media ? media : undefined;
  const panel = !media ? null : wanted ? "tracks" : "library";
  // The connection the address names. Another one never takes its place.
  const named =
    typeof media === "object" ? ("list" in media ? media.list || null : media.server) : null;
  const [linkRevision, refreshLinks] = useState(0);
  useLayoutEffect(() => {
    const changed = (event: Event) => {
      if (server && event instanceof CustomEvent && event.detail === clientFor(server))
        refreshLinks((n) => n + 1);
    };
    dockRequests.addEventListener("linksChanged", changed);
    return () => dockRequests.removeEventListener("linksChanged", changed);
  });
  useLayoutEffect(() => {
    const show = () => {
      focusList.current = true;
      openList();
    };
    const hide = closeMedia;
    dockRequests.addEventListener("openCatalog", show);
    dockRequests.addEventListener("closeCatalog", hide);
    return () => {
      dockRequests.removeEventListener("openCatalog", show);
      dockRequests.removeEventListener("closeCatalog", hide);
    };
  });
  // Opening the list from the menu moves focus into it.
  const focusList = useRef(false);
  useLayoutEffect(() => {
    if (panel && focusList.current) catalog.current?.focus();
    focusList.current = false;
    reportMediaList(panel !== null);
  }, [panel]);
  const catalog = useRef<HTMLElement>(null);
  // Coming back from a work, the list is where it was left.
  const listTop = useRef(0);
  useLayoutEffect(() => {
    if (catalog.current) catalog.current.scrollTop = panel === "library" ? listTop.current : 0;
  }, [panel, wanted?.server, wanted?.work]);
  // undefined while the list has not loaded for this connection yet.
  const [catalogError, setCatalogError] = useState<boolean>();
  const [works, list] = useState<Work[]>([]);
  const [loaded, select] = useState<{ server: ServerConfig; work: Work }>();
  const selected =
    loaded && wanted && loaded.server.id === wanted.server && loaded.work.id === wanted.work
      ? loaded
      : undefined;
  const [workError, setWorkError] = useState<{ of: unknown; status?: number }>();
  const [attempt, retry] = useState(0);
  const [item, current] = useState<Item>();
  const [playing, playState] = useState(false);
  const [seconds, time] = useState(0);
  const [duration, length] = useState(0);
  const [error, fail] = useState("");
  const sequence = useRef(0);
  const pendingPair = useRef<{ request: number; book: string } | null>(null);
  const renewingSeek = useRef<{ request: number; play: boolean } | null>(null);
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
  const [servers, setServers] = useState(loadServers);
  const readerServer = reading ? servers.find((s) => s.id === route.serverId) : undefined;
  // The connection last chosen in the list, for opening it again.
  const [serverId, choose] = useState("");
  const chosen = servers.find((s) => s.id === serverId);
  const usual = "serverId" in route ? servers.find((s) => s.id === route.serverId) : servers[0];
  const server =
    named !== null
      ? servers.find((s) => s.id === named)
      : panel === "library"
        ? usual
        : (chosen ?? usual);
  // With several connections the address always says which one: "the usual one" would
  // quietly become another once a connection is removed.
  function openList(of = chosen ?? usual, view: ListView = {}) {
    openMedia({ list: of && (servers.length > 1 || of !== usual) ? of.id : "", ...view });
  }
  // How the list was looked at when a work was opened from it, for the way back.
  const left = useRef<{ server: string; view: ListView }>(undefined);
  useEffect(() => {
    if (!panel) left.current = undefined;
  }, [panel]);
  const connections = useRef(
    new Map<
      string,
      { server: ServerConfig; controller: AbortController; writer: PositionWriter }
    >(),
  );
  function same(a: ServerConfig, b: ServerConfig) {
    return a.id === b.id && a.token === b.token && a.baseUrl === b.baseUrl;
  }
  function connection(s: ServerConfig) {
    if (!loadServers().some((v) => same(s, v))) return;
    let entry = connections.current.get(s.id);
    if (!entry) {
      const controller = new AbortController();
      entry = { server: s, controller, writer: new PositionWriter(s, controller.signal) };
      connections.current.set(s.id, entry);
    }
    return same(s, entry.server) ? entry : undefined;
  }
  useLayoutEffect(() => {
    const refresh = () => {
      const next = loadServers();
      const removed = (s: ServerConfig) => !next.some((v) => same(s, v));
      for (const [id, entry] of connections.current) {
        if (removed(entry.server)) {
          entry.controller.abort();
          connections.current.delete(id);
        }
      }
      if (item && removed(item.server)) {
        autoplay.current = false;
        const el = player.current;
        el?.pause();
        el?.removeAttribute("src");
        el?.load();
        current(undefined);
        playState(false);
        time(0);
        length(0);
        fail("");
      }
      if (loaded && removed(loaded.server)) {
        select(undefined);
        if (selected) closeMedia();
      }
      // A first token only connects: what the address names can be shown now.
      if (readerServer?.token && removed(readerServer)) closeMedia();
      setServers(next);
    };
    addEventListener(serversChanged, refresh);

    return () => {
      removeEventListener(serversChanged, refresh);
    };
  }, [item, loaded, selected, server, readerServer]);
  useEffect(
    () => () => {
      for (const c of connections.current.values()) c.controller.abort();
    },
    [],
  );

  useLayoutEffect(() => {
    if (wasReading.current && !reading && !readPreference("continue", true)) {
      sequence.current++;
      autoplay.current = false;
      player.current?.pause();
    }
    wasReading.current = reading;
  }, [reading]);
  useEffect(() => {
    if (player.current) player.current.volume = volume;
  }, [volume]);
  useLayoutEffect(() => {
    list([]);
    fail("");
    setCatalogError(undefined);
    listTop.current = 0;
    if (catalog.current) catalog.current.scrollTop = 0;
  }, [server?.id, server?.baseUrl, server?.token]);
  useEffect(() => {
    if (panel !== "library" || !server) return;
    let live = true;
    const signal = connection(server)?.controller.signal;
    if (!signal) return;
    // Each opening reloads the list; until it answers, an empty list is not "none".
    setCatalogError(undefined);
    clientFor(server)
      .listPlayback(signal)
      .then((data) => {
        if (live && !signal.aborted) {
          list(data);
          setCatalogError(false);
        }
      })
      .catch(() => {
        if (live && !signal.aborted) setCatalogError(true);
      });
    return () => {
      live = false;
    };
  }, [panel, server?.id, server?.baseUrl, server?.token, linkRevision]);
  // A work the address names that was not chosen here: after a reload, or from a bookmark.
  const wantedServer = wanted && servers.find((s) => s.id === wanted.server);
  useEffect(() => {
    setWorkError(undefined);
    if (!wanted || !wantedServer || selected) return;
    const signal = connection(wantedServer)?.controller.signal;
    if (!signal) return;
    let live = true;
    clientFor(wantedServer)
      .getPlayback(wanted.work, signal)
      .then((work) => {
        if (live && !signal.aborted) select({ server: wantedServer, work });
      })
      .catch((e) => {
        if (live && !signal.aborted)
          setWorkError({ of: media, status: e instanceof ApiError ? e.status : undefined });
      });
    return () => {
      live = false;
    };
  }, [
    wanted?.server,
    wanted?.work,
    wantedServer?.baseUrl,
    wantedServer?.token,
    selected === undefined,
    attempt,
  ]);
  function save() {
    const el = player.current;
    if (!item || !el?.readyState || !el.hasAttribute("src") || el.error) return;
    lastSave.current = Date.now();
    const writer = connection(item.server)?.writer;
    writer
      ?.save(item.work.id, {
        trackId: item.track.id,
        seconds: el.currentTime,
      })
      .catch(() =>
        fail(
          writer.hasConflict(item.work.id)
            ? "別の端末で再生位置が更新されました。再生リストで「続きから再生」を選んでください。"
            : "再生位置を保存できません",
        ),
      );
  }
  useEffect(() => {
    const flush = () => {
      save();
      for (const entry of connections.current.values()) entry.writer.checkpoint();
    };
    addEventListener("pagehide", flush);
    return () => removeEventListener("pagehide", flush);
  }, [item]);
  async function start(next: Item, at = 0, auto: boolean | "preserve" = true, book?: string) {
    const request = ++sequence.current;
    fail("");
    const el = player.current;
    const signal = connection(next.server)?.controller.signal;
    if (!el || !signal) return;
    const seek = auto === "preserve" ? { request, play: false } : null;
    renewingSeek.current = seek;
    try {
      const url = await clientFor(next.server).playbackUrl(next.work.id, next.track.id, signal);
      if (signal.aborted || sequence.current !== request) return;
      // A seek can outlive a pause or play command. Sample before replacing the source.
      const shouldPlay = auto === "preserve" ? seek?.play === true || !el.paused : auto;
      save();
      el.pause();
      issued.current = Date.now();
      resume.current = at;
      autoplay.current = shouldPlay;
      pendingPair.current = book ? { request, book } : null;
      current(next);
      time(at);
      length(0);
      closeMedia();
      show(false);
      el.src = url;
      el.load();
    } catch {
      if (!signal.aborted && sequence.current === request) fail("再生を開始できません");
    } finally {
      if (renewingSeek.current === seek) renewingSeek.current = null;
    }
  }
  async function continueWork(
    s: ServerConfig,
    w: Work,
    selectedTrack?: Work["tracks"][number],
    book?: string,
  ) {
    const entry = connection(s);
    if (!entry) return;
    const signal = entry.controller.signal;
    if (item && same(s, item.server) && item.work.id === w.id && player.current) {
      if (!entry.writer.hasConflict(w.id)) {
        if (selectedTrack) return start({ server: s, work: w, track: selectedTrack });
        sequence.current++;
        closeMedia();
        const el = player.current;
        if (el.paused) toggle(book);
        else if (book && el.readyState >= 3 && !el.ended && !el.error) remember(s, book, w.id);
        else if (book) pendingPair.current = { request: sequence.current, book };
        return;
      }
      // Detach the stale media before a fresh base can authorize any saves.
      player.current.removeAttribute("src");
      player.current.load();
      current(undefined);
      playState(false);
    }
    const request = ++sequence.current;
    try {
      const pos = await entry.writer.resume(w.id, () => sequence.current === request);
      if (signal.aborted || sequence.current !== request) return;
      if (selectedTrack) return start({ server: s, work: w, track: selectedTrack });
      const track =
        w.tracks.find((t) => t.id === pos.trackId && t.mime) || w.tracks.find((t) => t.mime);
      if (track)
        void start(
          { server: s, work: w, track },
          track.id === pos.trackId ? pos.seconds : 0,
          true,
          book,
        );
    } catch {
      if (!signal.aborted && sequence.current === request) fail("再生位置を取得できません");
    }
  }
  useLayoutEffect(() => {
    async function handle(event: Event) {
      if (!(event instanceof OpenPair)) return;
      const { server: s, book, media: id } = event;
      fail("");
      const origin = screenOf(parseRoute(location.hash));
      const signal = connection(s)?.controller.signal;
      if (!signal) return;
      const request = ++sequence.current;
      try {
        const w = await clientFor(s).getPlayback(id, signal);
        if (signal.aborted || request !== sequence.current) return;
        if (origin !== screenOf(parseRoute(location.hash))) return;
        if (!w.tracks.some((t) => t.mime)) {
          fail("再生できるファイルがありません");
          return;
        }
        if (book) {
          if (route.name !== "reader" || route.serverId !== s.id || route.bookId !== book) {
            if (!navigate({ name: "reader", serverId: s.id, bookId: book })) return;
          }
        }
        await continueWork(s, w, undefined, book);
      } catch {
        if (!signal.aborted && request === sequence.current) fail("作品を取得できません");
      }
    }
    dockRequests.addEventListener("openPair", handle);
    return () => dockRequests.removeEventListener("openPair", handle);
  });
  function ended() {
    if (!autoplay.current || !item) return;
    if (!item.track.mime.startsWith("video/")) return move(1);
    const track = nextPart(item.work, item.track);
    if (track) void start({ ...item, track });
  }
  function move(delta: number) {
    if (!item) return;
    const tracks = item.work.tracks.filter((t) => t.mime);
    const next = tracks[tracks.indexOf(item.track) + delta];
    if (next) void start({ ...item, track: next });
  }
  function toggle(book?: string) {
    const el = player.current;
    if (!el || !item) return;
    if (!el.paused) {
      // Keep a pending seek target, but cancel an automatic track change.
      if (renewingSeek.current?.request === sequence.current) renewingSeek.current.play = false;
      else sequence.current++;
      autoplay.current = false;
      el.pause();
      return;
    }
    if (renewingSeek.current?.request === sequence.current) {
      renewingSeek.current.play = true;
      return;
    }
    if (el.error || Date.now() - issued.current > 570000) {
      void start(item, el.ended ? 0 : el.currentTime, true, book);
      return;
    }
    if (book) pendingPair.current = { request: sequence.current, book };
    void el.play().catch(() => fail("再生できません"));
  }
  // In the reader Space opens its menu, so play and pause there with K or from the dock.
  useShortcut("playPause", (e) => {
    if (!item) return false;
    const fromDock = e.target instanceof Element && !!e.target.closest(".dock");
    if (e.key === " " && reading && !fromDock) return false;
    toggle();
  });
  useShortcut("back", closeMedia, { enabled: !!panel, priority: 20 });
  async function fullscreenVideo() {
    const el = player.current;
    if (!el) return;
    el.controls = true;
    try {
      await enterVideoFullscreen(el, () => {
        el.controls = false;
      });
    } catch {
      el.controls = false;
      fail("全画面にできません");
    }
  }
  // F shows only the video when there is no reader, or when the dock has focus. In the
  // reader the page handler (main.tsx) takes the whole screen, dock included.
  useShortcut(
    "fullscreen",
    (e) => {
      if (!video || !item || fullscreenElement()) return false;
      const fromDock = e.target instanceof Element && !!e.target.closest(".dock");
      if (reading && !fromDock) return false;
      void fullscreenVideo();
    },
    { priority: 10 },
  );
  function tracks() {
    if (item) showWork(item);
    else openList();
  }
  function showWork(chosen: { server: ServerConfig; work: Work }) {
    select(chosen);
    openMedia({ server: chosen.server.id, work: chosen.work.id });
  }
  /** Shows a title corrected here at once, also where the work is linked. */
  async function corrected(s: ServerConfig, work: Work) {
    const show = (next: Work) =>
      select((now) =>
        now?.server === s && now.work.id === work.id ? { ...now, work: next } : now,
      );
    show(work);
    dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail: clientFor(s) }));
    // Only the server knows the name behind a title that was dropped.
    const signal = connection(s)?.controller.signal;
    try {
      const next = await clientFor(s).getPlayback(work.id, signal);
      if (!signal?.aborted) show(next);
    } catch {
      // The correction is saved; the next opening shows it.
    }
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
          aria-label={`動画の表示割合 ${Math.round(ratio)}%`}
          onKeyDown={(e) => {
            const vertical = innerHeight >= innerWidth;
            const positive = vertical ? "ArrowDown" : "ArrowRight";
            const negative = vertical ? "ArrowUp" : "ArrowLeft";
            if (focusKey("splitReset", e)) {
              e.preventDefault();
              setRatio(50);
              return;
            }
            if (!focusKey("splitResize", e) || (e.key !== positive && e.key !== negative)) return;
            e.preventDefault();
            const direction = vertical !== reverse ? 1 : -1;
            setRatio(splitPercent(ratio + direction * (e.key === positive ? 5 : -5)));
          }}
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
              innerHeight >= innerWidth
                ? reverse
                  ? 1 - e.clientY / innerHeight
                  : e.clientY / innerHeight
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
        tabIndex={floating ? 0 : undefined}
        onKeyDown={(e) => {
          if (!floating || document.fullscreenElement || !focusKey("floatMove", e)) return;
          const [x, y] = corner.split("-");
          switch (e.key) {
            case "ArrowLeft":
              setCorner(`left-${y}`);
              break;
            case "ArrowRight":
              setCorner(`right-${y}`);
              break;
            case "ArrowUp":
              setCorner(`${x}-top`);
              break;
            case "ArrowDown":
              setCorner(`${x}-bottom`);
              break;
            default:
              return;
          }
          e.preventDefault();
        }}
        onFocus={(e) => {
          // Keep controls mounted across the blur between video and first button.
          if (floating && e.currentTarget.matches(":focus-visible")) show(true);
        }}
        onVolumeChange={(e) => setVolume(e.currentTarget.volume)}
        class={video ? "movie" : "sound"}
        onLoadedMetadata={(e) => {
          const el = e.currentTarget;
          length(Number.isFinite(el.duration) ? el.duration : 0);
          el.currentTime = resume.current < el.duration ? resume.current : 0;
          if (autoplay.current) void el.play().catch(() => fail("再生ボタンを押してください"));
        }}
        onDurationChange={(e) =>
          length(Number.isFinite(e.currentTarget.duration) ? e.currentTarget.duration : 0)
        }
        onPlaying={() => {
          const pending = pendingPair.current;
          if (pending && pending.request === sequence.current && item && connection(item.server)) {
            remember(item.server, pending.book, item.work.id);
            pendingPair.current = null;
          }
        }}
        onPlay={() => {
          autoplay.current = true;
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
        onEnded={ended}
        onError={(e) => {
          if (item && Date.now() - issued.current > 540000) {
            const pending = pendingPair.current;
            void start(
              item,
              e.currentTarget.currentTime,
              autoplay.current && playing,
              pending?.request === sequence.current ? pending.book : undefined,
            );
          } else fail("未対応の形式、または読み込みエラー");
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
        onTouchEnd={(e) => {
          // The click after a tap would land on the button this tap has just shown.
          if (floating && !e.currentTarget.controls) e.preventDefault();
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
          class="pick"
          onClick={() => (panel ? closeMedia() : openList())}
          aria-label="音声・動画を選ぶ"
          title="音声・動画を選ぶ"
        >
          ＋ {item ? "選ぶ" : "音声・動画を選ぶ"}
        </button>
        {item && (
          <>
            <button type="button" aria-label="前へ" onClick={() => move(-1)}>
              ⏮
            </button>
            <button
              type="button"
              aria-label={playing ? "一時停止" : "再生"}
              onClick={() => toggle()}
            >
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
              disabled={!duration}
              max={duration || 1}
              step="0.1"
              value={seconds}
              onInput={(e) => {
                const el = player.current;
                if (!el) return;
                const target = Number(e.currentTarget.value);
                if (Date.now() - issued.current > 570000) {
                  void start(item, target, "preserve");
                } else el.currentTime = target;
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
              onInput={(e) => {
                if (player.current) player.current.muted = false;
                setVolume(Number(e.currentTarget.value));
              }}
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
                    入れ替え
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
                <button type="button" onClick={fullscreenVideo} aria-label="全画面">
                  ⛶
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => (panel ? closeMedia() : tracks())}
              aria-label="再生リスト"
            >
              <span aria-hidden="true">☷</span> 再生リスト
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
        <section
          class="catalog"
          ref={catalog}
          id={MEDIA_LIST_ID}
          aria-label="音声・動画の一覧"
          tabIndex={-1}
          onScroll={(e) => {
            const now = currentMedia();
            if (now && !(typeof now === "object" && "work" in now))
              listTop.current = e.currentTarget.scrollTop;
          }}
        >
          <header>
            <button type="button" onClick={closeMedia}>
              閉じる
            </button>
            {panel === "tracks" ? (
              <button
                type="button"
                onClick={() => {
                  if (wantedServer) choose(wantedServer.id);
                  const { current } = left;
                  openList(
                    wantedServer,
                    current && current.server === wantedServer?.id ? current.view : {},
                  );
                }}
              >
                ← 音声・動画の一覧
              </button>
            ) : (
              <select
                aria-label="接続先"
                value={server?.id ?? ""}
                onChange={(e) => {
                  const { value } = e.currentTarget;
                  choose(value);
                  openList(servers.find((s) => s.id === value));
                }}
              >
                {!server && (
                  <option value="" disabled>
                    接続先を選ぶ
                  </option>
                )}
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
              {reading && readerServer && (
                <Links
                  key={JSON.stringify([readerServer.id, readerServer.baseUrl, route.bookId])}
                  reader
                  server={readerServer}
                  id={route.bookId}
                  playing={item && same(item.server, readerServer) ? item.work.id : undefined}
                />
              )}
              <h2>{reading ? "全体から選ぶ" : "音声・動画"}</h2>
              {catalogError && (
                <p role="alert">再生物を取得できません。接続先を確認してください。</p>
              )}
              {catalogError === undefined && !works.length && <p class="muted">読み込み中…</p>}
              {catalogError === false && !works.length && (
                <p>
                  音声・動画がありません。音声か動画の置き場を登録して走査すると、ここに並びます（管理者の操作）。{" "}
                  {!adminHidden && <a href={href({ name: "admin" })}>管理を開く</a>}
                </p>
              )}
              {works.length > 0 && (
                <MediaCatalog
                  key={server.id}
                  server={server}
                  works={works}
                  bookId={
                    reading && readerServer && same(readerServer, server) ? route.bookId : undefined
                  }
                  view={listOf(media) ?? {}}
                  onType={(q) => {
                    const now = listOf(currentMedia());
                    return !!now && replaceMedia({ ...now, q });
                  }}
                  onView={(view) => {
                    const now = listOf(currentMedia());
                    if (now) openMedia({ ...now, ...view });
                  }}
                  onShow={(work) => {
                    const { list: _, ...view } = listOf(currentMedia()) ?? { list: "" };
                    left.current = { server: server.id, view };
                    showWork({ server, work });
                  }}
                  onPlay={(work) => continueWork(server, work)}
                />
              )}
            </>
          ) : !selected ? (
            !server ? (
              <p class="notice" role="alert">
                接続先が見つかりません。
                <a href={href({ name: "settings", section: "servers" })}>設定を開く</a>
              </p>
            ) : !wantedServer ? null : !workError || workError.of !== media ? (
              <p class="muted">読み込み中…</p>
            ) : workError.status === 401 ? (
              <p class="notice" role="alert">
                {wantedServer.name}
                のトークンがないか、違います。画面の接続の欄か
                <a href={href({ name: "settings", section: "servers" })}>設定</a>
                で入力すると、ここに表示します。
              </p>
            ) : workError.status === 404 ? (
              // The same words as for a book: never says which.
              <p class="notice" role="alert">
                見つかりません。隠されたか、削除された可能性があります。
              </p>
            ) : (
              <div class="notice" role="alert">
                <p>作品を取得できません。接続先を確認してください。</p>
                <button type="button" onClick={() => retry((n) => n + 1)}>
                  再試行
                </button>
              </div>
            )
          ) : (
            <>
              <WorkHead
                key={`${selected.server.id}/${selected.work.id}`}
                server={selected.server}
                work={selected.work}
                onChange={(work) => corrected(selected.server, work)}
              />
              <Links key={selected.work.id} media server={selected.server} id={selected.work.id} />
              <DockTags server={selected.server} workId={selected.work.id} />
              <button
                type="button"
                disabled={!selected.work.tracks.some((t) => t.mime)}
                onClick={() => continueWork(selected.server, selected.work)}
              >
                続きから再生
              </button>
              <Files
                work={selected.work}
                onPlay={(t) => continueWork(selected.server, selected.work, t)}
              />
            </>
          )}
        </section>
      )}
    </aside>
  );
}

/** The name of one work, and for administrators the form that corrects it. */
function WorkHead(props: { server: ServerConfig; work: Work; onChange: (work: Work) => void }) {
  const { server, work } = props;
  const client = clientFor(server);
  const name = workNames([work]).get(work.id);
  // The form starts from what is shown, which can come from a file name.
  const { meta, displayTitle, displaySource } = work;
  const shown: WorkMeta | undefined =
    meta && displayTitle && displaySource
      ? { ...meta, title: displayTitle, titleSource: displaySource }
      : meta;
  return (
    <>
      <h2>{titleOf(work)}</h2>
      {!!name?.details.length && <p class="muted">{name.details.join(" · ")}</p>}
      {work.info && <WorkInfo client={client} work={work} />}
      <PublicationDetails meta={meta} />
      {shown && client instanceof HttpClient && (
        <MetaEditor
          client={client}
          workId={work.id}
          meta={shown}
          onChange={(next) =>
            props.onChange({
              ...work,
              meta: next,
              ...(next.overrides.includes("title")
                ? { displayTitle: next.title, displaySource: "manual" }
                : {}),
            })
          }
        />
      )}
    </>
  );
}

/** What an administrator accepted about the video. */
function WorkInfo({ client, work }: { client: ApiClient; work: Work }) {
  const { studio, premiered, actors } = work.info ?? {};
  return (
    <div class="work-info">
      {coversOn() && client instanceof HttpClient && <WorkCover client={client} work={work} />}
      <dl>
        {(
          [
            ["メーカー", studio],
            ["発売日", premiered],
            ["出演者", actors?.join("、")],
          ] as const
        ).map(
          ([name, value]) =>
            value && (
              <Fragment key={name}>
                <dt>{name}</dt>
                <dd>{value}</dd>
              </Fragment>
            ),
        )}
      </dl>
    </div>
  );
}

/** The files of one work under their own names. */
function Files({ work, onPlay }: { work: Work; onPlay: (track: Track) => void }) {
  const { tracks } = work;
  const kinds = new Set(tracks.map((t) => t.mime.split("/")[0]).filter(Boolean));
  const several = tracks.some((t) => t.code);
  return (
    <>
      <h3>ファイル</h3>
      {work.title !== titleOf(work) && <p class="muted">フォルダー: {work.title}</p>}
      {tracks.map((t, i) => (
        <Fragment key={t.id}>
          {several && (i === 0 || t.code !== tracks[i - 1]?.code) && (
            <h4>{t.code ?? "品番を決められないファイル"}</h4>
          )}
          <button class="entry" type="button" disabled={!t.mime} onClick={() => onPlay(t)}>
            {t.name}
            {!t.mime
              ? " · 開けない形式"
              : kinds.size > 1 && (t.mime.startsWith("video/") ? " · 動画" : " · 音声")}
          </button>
        </Fragment>
      ))}
      {tracks.some((t) => !t.mime) && <p class="muted">{UNPLAYABLE}</p>}
    </>
  );
}
