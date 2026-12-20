import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { ApiClient, BookDetail } from "../api/types";
import { pageCache } from "../images";
import { type Action, swipeAction, tapAction } from "../input";
import { listHref } from "../listing";
import { localProgress, newestProgress, saveProgress, startPage } from "../progress";
import { href } from "../router";
import { useActiveScreen } from "../screen";
import { nextSegment, pageRangeLabel, previousSegment, segmentForSpread } from "../segments";
import { clientFor, type Endpoint, findServer } from "../servers";
import { openShortcutHelp, useShortcut } from "../shortcuts";
import { buildSpreads, neighbourPages, spreadIndexOf } from "../spread";
import { ErrorNote, useAsync } from "./common";

function useLandscape(): boolean {
  const [match, setMatch] = useState(false);
  useEffect(() => {
    const reader = document.querySelector(".reader");
    if (!reader) return;
    const measure = () => {
      // Hidden under settings the reader measures 0 × 0. Keep the layout, so the spread
      // and the "finished" state of the last page do not change while nobody sees it.
      if (!reader.clientWidth || !reader.clientHeight) return;
      setMatch(reader.clientWidth > reader.clientHeight);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(reader);
    return () => observer.disconnect();
  }, []);
  return match;
}

function PageImage(props: { client: ApiClient; serverId: string; bookId: string; index: number }) {
  const { client, serverId, bookId, index } = props;
  const [src, setSrc] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setFailed(false);
    const lease = pageCache.acquire(client, serverId, bookId, "page", index);
    lease.url.then(
      (url) => live && setSrc(url),
      () => live && setFailed(true),
    );
    return () => {
      live = false;
      lease.release();
    };
  }, [client, serverId, bookId, index]);
  if (failed) return <div class="page-missing">ページ {index + 1} を表示できません</div>;
  if (!src) return <div class="page-loading" />;
  return <img class="page-img" src={src} alt={`ページ ${index + 1}`} draggable={false} />;
}

function ReaderBody(props: {
  server: Endpoint;
  client: ApiClient;
  book: BookDetail;
  startAt?: number;
  currentPage: { current: number | undefined };
}) {
  const { server, client, book } = props;
  const serverId = server.id;
  const landscape = useLandscape();
  const [shift, setShift] = useState(book.settings.shift);
  const [page, setPage] = useState(() =>
    props.startAt !== undefined
      ? Math.min(props.startAt, Math.max(0, book.pageCount - 1))
      : startPage(newestProgress(book.progress, localProgress(server, book.id)), book.pageCount),
  );
  props.currentPage.current = page;
  const [menu, setMenu] = useState(false);

  const spreads = useMemo(
    () =>
      buildSpreads(book.pages, {
        double: landscape,
        shift,
        singlePages: book.settings.singlePages,
      }),
    [book.pages, landscape, shift, book.settings.singlePages],
  );
  const at = spreadIndexOf(spreads, page);
  const current = spreads[at] ?? [];
  const last = at >= spreads.length - 1;
  // A segment starting anywhere on screen counts as the current one. "Next" looks past
  // the last page shown, "previous" from the first.
  const segment = segmentForSpread(book.segments, current);
  const nextSeg = nextSegment(book.segments, current[current.length - 1] ?? 0);
  const prevSeg = previousSegment(book.segments, current[0] ?? 0);

  // Hidden under settings the reader is inert: nothing is preloaded or saved.
  const active = useActiveScreen();

  // Preload the neighbouring spreads.
  useEffect(() => {
    if (!active) return;
    for (const i of neighbourPages(spreads, at)) {
      pageCache.prefetch(client, serverId, book.id, "page", i);
    }
  }, [active, client, serverId, book.id, spreads, at]);

  // Save the position on every page turn (debounced), and once more when leaving. Only a
  // position that changed since the last save is sent, so showing the reader again,
  // re-rendering it or leaving it never re-sends an older position over a newer one
  // saved elsewhere.
  const latest = useRef({ page, last });
  latest.current = { page: current[0] ?? 0, last };
  // "confirmed" is what the server accepted. A failed save stays unconfirmed, so the next
  // chance (settings opening, pagehide, leaving) sends it again even without a new page.
  type Position = { page: number; last: boolean };
  const same = (a: Position | null, b: Position) => a?.page === b.page && a.last === b.last;
  const confirmed = useRef<Position | null>(null);
  const sending = useRef<Position | null>(null);
  const persist = useRef((_opts?: { keepalive?: boolean }) => {});
  persist.current = (opts) => {
    const pos = { ...latest.current };
    if (same(confirmed.current, pos)) return;
    // A keepalive send (page closing) goes out even if a normal one is still running.
    if (!opts?.keepalive && same(sending.current, pos)) return;
    sending.current = pos;
    void saveProgress(client, server, book.id, pos.page, pos.last, opts).then((ok) => {
      if (ok) confirmed.current = pos;
      if (sending.current === pos) sending.current = null;
    });
  };
  useEffect(() => {
    if (!active) {
      // A page turned just before settings opened is still saved, once.
      persist.current();
      return;
    }
    const t = setTimeout(() => persist.current(), 300);
    return () => clearTimeout(t);
  }, [active, current[0], last]);
  useEffect(() => {
    const flush = () => persist.current({ keepalive: true });
    addEventListener("pagehide", flush);
    return () => {
      removeEventListener("pagehide", flush);
      flush();
    };
  }, []);

  const act = useCallback(
    (a: Action) => {
      if (a === "next" && !last) setPage(spreads[at + 1]?.[0] ?? page);
      else if (a === "prev" && at > 0) setPage(spreads[at - 1]?.[0] ?? page);
      else if (a === "menu") setMenu((m) => !m);
    },
    [spreads, at, last, page],
  );

  // Keys aimed at the playback dock stay there.
  const inDock = (e: KeyboardEvent) => e.target instanceof Element && !!e.target.closest(".dock");
  const key = (a: Action) => (e: KeyboardEvent) => {
    if (inDock(e)) return false;
    act(a);
  };
  useShortcut("next", key("next"));
  useShortcut("prev", key("prev"));
  useShortcut("menu", key("menu"));
  useShortcut("back", () => setMenu(false), { enabled: menu, priority: 10 });

  const touch = useRef<{ x: number; y: number } | null>(null);
  const swiped = useRef(false);

  const toggleShift = () => {
    const next = !shift;
    setShift(next);
    client
      .putSettings(book.id, { shift: next, singlePages: book.settings.singlePages })
      .catch((err: unknown) => {
        console.warn("shift setting not saved", err);
      });
  };

  return (
    <div class="reader">
      {/* biome-ignore lint/a11y/noStaticElementInteractions: keyboard is handled on window */}
      {/* biome-ignore lint/a11y/useKeyWithClickEvents: keyboard is handled on window */}
      <div
        class="stage"
        onClick={(e) => {
          if (swiped.current) {
            swiped.current = false;
            return;
          }
          const r = e.currentTarget.getBoundingClientRect();
          act(tapAction((e.clientX - r.left) / r.width));
        }}
        onTouchStart={(e) => {
          const t = e.touches[0];
          touch.current = t ? { x: t.clientX, y: t.clientY } : null;
        }}
        onTouchEnd={(e) => {
          const s = touch.current;
          const t = e.changedTouches[0];
          touch.current = null;
          if (!s || !t) return;
          const a = swipeAction(t.clientX - s.x, t.clientY - s.y);
          if (a) {
            swiped.current = true;
            act(a);
          }
        }}
      >
        <div class={`spread ${current.length > 1 ? "two" : "one"}`}>
          {current.map((i) => (
            <PageImage key={i} client={client} serverId={serverId} bookId={book.id} index={i} />
          ))}
        </div>
      </div>
      {menu && (
        <div class="menu">
          <a href={href({ name: "book", serverId, bookId: book.id })}>← {book.seriesTitle}</a>
          <span class="menu-title">
            {book.title}
            {segment && <span class="menu-segment"> · {segment.title}</span>}
          </span>
          <span>
            {current.map((i) => i + 1).join("-")} / {book.pageCount}
          </span>
          <button
            type="button"
            onClick={openShortcutHelp}
            aria-label="操作ガイド"
            title="操作ガイド"
          >
            ？
          </button>
          {landscape && (
            <button type="button" onClick={toggleShift} aria-pressed={shift}>
              ずらし {shift ? "オン" : "オフ"}
            </button>
          )}
          {book.segments.length > 0 && (
            <span class="segment-nav">
              <button
                type="button"
                disabled={!nextSeg}
                onClick={() => nextSeg && setPage(nextSeg.startPage)}
                title="次の区切り"
              >
                ← 次の区切り
              </button>
              <select
                aria-label="区切りへ移動"
                value={segment?.id ?? ""}
                onChange={(e) => {
                  const g = book.segments.find((x) => x.id === e.currentTarget.value);
                  if (g) setPage(g.startPage);
                }}
              >
                {!segment && <option value="">（区切りの外）</option>}
                {book.segments.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.title}（{pageRangeLabel(g)}）
                  </option>
                ))}
              </select>
              <button
                type="button"
                disabled={!prevSeg}
                onClick={() => prevSeg && setPage(prevSeg.startPage)}
                title="前の区切り"
              >
                前の区切り →
              </button>
            </span>
          )}
          <input
            type="range"
            class="seek"
            dir="rtl"
            min={0}
            max={Math.max(0, spreads.length - 1)}
            value={at}
            onInput={(e) => setPage(spreads[Number(e.currentTarget.value)]?.[0] ?? 0)}
            aria-label="ページ移動"
          />
        </div>
      )}
    </div>
  );
}

export function Reader(props: {
  serverId: string;
  bookId: string;
  startAt?: number;
  currentPage: { current: number | undefined };
}) {
  // One object for the life of the reader (it is remounted when the endpoint changes), so
  // re-rendering it, for example under settings, does not trigger another save.
  const server = useMemo(() => findServer(props.serverId), [props.serverId]);
  // The start page as of opening; currentPage changes with every page turn.
  const [startAt] = useState(props.startAt);
  const client = server ? clientFor(server) : null;
  const state = useAsync(
    () =>
      client ? client.getBook(props.bookId) : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.bookId],
  );
  if (state.error !== undefined) {
    return (
      <main class="page">
        <a href={listHref()}>← 戻る</a>
        <ErrorNote error={state.error} />
      </main>
    );
  }
  // A reader hidden under settings before its book was ever on screen waits: no page
  // images, no saves, nothing marked as read until it is seen.
  const active = useActiveScreen();
  const seen = useRef(false);
  if (active && state.data) seen.current = true;
  if (!state.data || !client || !server || !seen.current) return <div class="reader" />;
  return (
    <ReaderBody
      key={`${props.bookId}/${startAt ?? ""}`}
      server={server}
      client={client}
      book={state.data}
      startAt={startAt}
      currentPage={props.currentPage}
    />
  );
}
