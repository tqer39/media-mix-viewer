import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import {
  type ApiClient,
  ApiError,
  type BookDetail,
  type BookSettingsInput,
  type Progress,
} from "../api/types";
import { pageCache } from "../images";
import { type Action, swipeAction, tapAction } from "../input";
import { listHref } from "../listing";
import { AUTO, isDouble, modeIn, type PageModes } from "../pageMode";
import {
  choose,
  type Known,
  localProgress,
  newestProgress,
  type ReadElsewhere,
  readElsewhere,
  recordNow,
  resendProgress,
  saveProgress,
  startPage,
} from "../progress";
import { href } from "../router";
import { useActiveScreen } from "../screen";
import { nextSegment, pageRangeLabel, previousSegment, segmentForSpread } from "../segments";
import {
  clientFor,
  contentKey,
  type Endpoint,
  findServer,
  freshClient,
  pageTag,
  type ServerConfig,
} from "../servers";
import { characterKeys, openShortcutHelp, useShortcut } from "../shortcuts";
import { buildSpreads, differsFrom, neighbourPages, spreadIndexOf } from "../spread";
import {
  candidates,
  DIRECT_KEY,
  firstOpenable,
  loadSequence,
  type Neighbour,
  rememberStart,
} from "../volumes";
import { EDGE_MS, useWheel } from "../wheel";
import { ErrorNote, Thumb, useAsync } from "./common";
import { readPreference, writePreference } from "./playback";
import { ReaderInfo, useWorkTagList } from "./ReaderInfo";
import { SegmentEditor } from "./SegmentEditor";
import "./reader.css";

/** Pages of the next volume loaded ahead, through the shared cache and its fetch limit. */
const AHEAD = 3;

type Direction = "next" | "prev";

interface Shape {
  /** Undefined until the reader has been measured. */
  landscape?: boolean;
  /** A video takes part of the window, which can make the reader upright on any screen. */
  beside: boolean;
}

function useShape(onChange: (next: Shape, before: Shape) => void): Shape {
  const [shape, setShape] = useState<Shape>({ beside: false });
  const known = useRef(shape);
  const changed = useRef(onChange);
  changed.current = onChange;
  useEffect(() => {
    const reader = document.querySelector(".reader");
    if (!reader) return;
    const measure = () => {
      // Hidden under settings the reader measures 0 × 0. Keep the layout, so the spread
      // and the "finished" state of the last page do not change while nobody sees it.
      if (!reader.clientWidth || !reader.clientHeight) return;
      const before = known.current;
      const next = {
        landscape: reader.clientWidth > reader.clientHeight,
        // Showing or closing the video beside the pages always resizes the reader.
        beside: !!document.querySelector(".dock.split"),
      };
      if (next.landscape === before.landscape && next.beside === before.beside) return;
      known.current = next;
      changed.current(next, before);
      setShape(next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(reader);
    return () => observer.disconnect();
  }, []);
  return shape;
}

const isMissing = (err: unknown) => err instanceof ApiError && err.status === 404;

function PageImage(props: {
  client: ApiClient;
  serverId: string;
  bookId: string;
  index: number;
  /** The server has no such page, or no such book any more. */
  onMissing: () => void;
}) {
  const { client, serverId, bookId, index } = props;
  const onMissing = useRef(props.onMissing);
  onMissing.current = props.onMissing;
  const [src, setSrc] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setFailed(false);
    const lease = pageCache.acquire(client, serverId, bookId, "page", index);
    lease.url.then(
      (url) => live && setSrc(url),
      (err: unknown) => {
        if (!live) return;
        setFailed(true);
        if (isMissing(err)) onMissing.current();
      },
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

function VolumeGuide(props: {
  direction: Direction;
  neighbour?: Neighbour;
  /** The look-up failed; reading on tries again. */
  unsure?: boolean;
  server: Endpoint;
  client: ApiClient;
  book: BookDetail;
  list?: string;
  open: (direction: Direction, resume?: boolean) => void;
  unfocus: () => void;
}) {
  const { direction, neighbour, unsure, server, client, book, list, open, unfocus } = props;
  const next = direction === "next";
  const [direct, setDirect] = useState(() => readPreference(DIRECT_KEY, false));
  // Taps on the guide's own controls must not also turn the page.
  const stop = (e: Event) => e.stopPropagation();
  const target = neighbour?.target;
  const progress = target && newestProgress(target.progress, localProgress(server, target.id));
  const resume = next && progress && !progress.completed && progress.page > 0 ? progress : null;
  const noun = list ? "作品" : "巻";
  return (
    <div class="volume-guide" role="status">
      {!neighbour && unsure ? (
        <>
          <h2>
            {next ? "次" : "前"}の{noun}を確認できませんでした
          </h2>
          <p class="muted">
            {next
              ? "もう一度進むと確認し直します。戻る操作でこの巻に戻ります。"
              : "もう一度戻ると確認し直します。進む操作でこの巻に戻ります。"}
          </p>
        </>
      ) : !neighbour ? (
        <p>
          {next ? "次" : "前"}の{noun}を確認しています…
        </p>
      ) : (
        <>
          {neighbour.skipped.map((b) => (
            <p class="muted" key={b.id}>
              「{b.title}」は開けないため飛ばします
            </p>
          ))}
          {target ? (
            <>
              <div class="volume-cover">
                <Thumb client={client} serverId={server.id} bookId={target.id} alt="" />
              </div>
              <p class="muted">
                {next ? "次" : "前"}の{noun}
              </p>
              <h2>
                {list && target.seriesTitle !== book.seriesTitle && `${target.seriesTitle} · `}
                {target.title}
              </h2>
              <p class="volume-actions">
                <button
                  type="button"
                  onClick={(e) => {
                    stop(e);
                    open(direction);
                  }}
                >
                  {next ? `次の${noun}へ` : `前の${noun}の最後へ`}
                </button>
                {resume && (
                  <button
                    type="button"
                    onClick={(e) => {
                      stop(e);
                      open(direction, true);
                    }}
                  >
                    続きから（{resume.page + 1} ページ）
                  </button>
                )}
              </p>
              <p class="muted">
                {next
                  ? "もう一度進む（← キー・左側のタップ・ホイールの下）と開きます。戻る操作でこの巻に戻ります。"
                  : "もう一度戻る（→ キー・右側のタップ・ホイールの上）と開きます。進む操作でこの巻に戻ります。"}
              </p>
            </>
          ) : (
            <>
              <h2>
                {next ? "最後" : "最初"}の{noun}です
              </h2>
              <p>
                <a
                  href={
                    list
                      ? href({ name: "home" })
                      : href({ name: "series", serverId: server.id, seriesId: book.seriesId })
                  }
                  onClick={stop}
                >
                  {list ? "ホームへ戻る" : `「${book.seriesTitle}」の巻の一覧へ戻る`}
                </a>
              </p>
            </>
          )}
          {next && target && (
            // biome-ignore lint/a11y/useKeyWithClickEvents: only stops the tap from turning the page
            <label onClick={stop}>
              <input
                style={{ width: "auto" }}
                type="checkbox"
                checked={direct}
                onChange={(e) => {
                  setDirect(e.currentTarget.checked);
                  writePreference(DIRECT_KEY, e.currentTarget.checked);
                  unfocus();
                }}
              />{" "}
              次からは案内を出さずに続けて開く
            </label>
          )}
        </>
      )}
    </div>
  );
}

/** The page address changes at most this often: Safari takes 100 changes in 30 seconds. */
const ADDRESS_MS = 1000;
/** When it last changed, by any reader: volumes can follow each other quickly. */
let addressAt = Number.NEGATIVE_INFINITY;
/** After the browser refused one. */
const REFUSED_MS = 10_000;

/** The page on screen, kept while the reader is built again (a retry, a new token). */
export interface CurrentPage {
  current: number | undefined;
  /**
   * The page came from the address, or from before the reader was built again: it is not
   * saved until the reader moves, as the book may have been read further since.
   */
  revisit?: boolean;
  /** Opened at its end from the volume after it: only turning a page there is reading. */
  back?: boolean;
  /** pageTag() of the pages `current` counts, when known. For others it says nothing. */
  tag?: string;
}

/** A save without an answer for this long is no longer repeated when the reader closes. */
const LATE_MS = 5000;

/** What is saved instead of the page on screen: a position, or nothing at all. */
type Held = { page: number; last: boolean } | "nothing";

function ReaderBody(props: {
  server: ServerConfig;
  client: ApiClient;
  book: BookDetail;
  startAt?: number;
  list?: string;
  currentPage: CurrentPage;
  writePage?: (page: number, at: string) => boolean;
}) {
  const { server, client, book, list } = props;
  const serverId = server.id;
  const [modes, setModes] = useState<PageModes>(book.settings);
  // Beside a video the switch lasts as long as the video is there: the shape of what is
  // left of the window says nothing about how the book should look on an upright phone.
  const [passing, setPassing] = useState<"double" | "single">();
  const { landscape, beside } = useShape((next, before) => {
    if (before.landscape === undefined) return; // measured for the first time
    // Another shape can group the pages differently, which is not reading on or back.
    setHeld(latest.current);
    if (next.beside || !before.beside || !passing) return;
    setPassing(undefined);
    setNotice(null);
  });
  const mode = modeIn(modes, landscape ?? false);
  const own = landscape !== undefined && isDouble(mode, landscape);
  const double = passing ? passing === "double" : own;
  const chosen = modeIn(modes, true) !== "auto" || modeIn(modes, false) !== "auto";
  const [shift, setShift] = useState(book.settings.shift);
  // What the last press of the shift control did; closed by the next page turn.
  const [notice, setNotice] = useState<{ text: string; check?: boolean; brief?: boolean } | null>(
    null,
  );
  useEffect(() => {
    if (!notice?.brief) return;
    const timer = setTimeout(() => setNotice(null), 4000);
    return () => clearTimeout(timer);
  }, [notice]);
  const [known] = useState<Known>(() => ({
    server: book.progress,
    copy: localProgress(server, book.id, book.pageRevision),
  }));
  const [{ saved, unsent, both, untold, pages: read, finished }] = useState(() => choose(known));
  // Found while the reader is open: read on elsewhere, after what was read here.
  // `kept` until what was read here is on the server: it is not sent by itself any more.
  // So is a copy of an older version, from the start.
  const [found, setFound] = useState<{ page?: number; kept: boolean; seen?: boolean } | undefined>(
    () => (untold ? { kept: true } : undefined),
  );
  useEffect(() => {
    const key = contentKey(server, book.id);
    const look = (e: Event) => {
      const { detail } = e as ReadElsewhere;
      if (detail.key !== key) return;
      const page = detail.record?.completed ? undefined : detail.record?.page;
      // Saving it would undo that the book was finished there: opening it again offers it.
      setFound({ page, kept: !detail.record?.completed });
    };
    addEventListener(readElsewhere, look);
    return () => removeEventListener(readElsewhere, look);
  }, [server, book.id]);
  const [page, showPage] = useState(() =>
    props.startAt !== undefined
      ? Math.min(props.startAt, Math.max(0, book.pageCount - 1))
      : startPage(saved, book.pageCount),
  );
  // Shifting, switching between two pages and one, or another shape of the window regroups
  // the pages without reading on, so the saved position stays as it was before until the
  // reader moves. The same goes for opening the book where it was left, possibly in the
  // other mode. Opening changes neither the position nor whether the book is finished: at
  // another page than the saved one nothing is saved until then. A book without a record
  // gets one at its first page, so that "continue reading" shows it.
  const [held, setHeld] = useState<Held | null>(() => {
    if (props.currentPage.revisit) return "nothing";
    // What is still to be sent goes through resendProgress, which looks first.
    if (saved && (props.startAt !== undefined || saved.completed || both || unsent))
      return "nothing";
    return { page, last: false };
  });
  // Whether it was opened at another page than the saved one, also after reading on.
  const opened = useRef(held === "nothing");
  props.currentPage.current = page;
  props.currentPage.revisit = true; // when it is built again
  const tag = pageTag(server, book.pageRevision);
  props.currentPage.tag = tag;
  useEffect(() => {
    if (unsent) void resendProgress();
  }, [unsent]);
  const [menu, setMenu] = useState(false);
  const [segments, setSegments] = useState(book.segments);
  // Hidden under settings the reader is inert: nothing is fetched, preloaded or saved.
  const active = useActiveScreen();
  const [chapters, setChapters] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    if (chapters && active) dialog.current?.showModal();
    else if (!active) setChapters(false);
  }, [chapters, active]);

  const layout = useCallback(
    (shifted: boolean, two = double) =>
      buildSpreads(book.pages, {
        double: two,
        shift: shifted,
        singlePages: book.settings.singlePages,
      }),
    [book.pages, double, book.settings.singlePages],
  );
  const spreads = useMemo(() => layout(shift), [layout, shift]);
  const at = spreadIndexOf(spreads, page);
  const current = spreads[at] ?? [];
  const last = at >= spreads.length - 1;
  const first = at === 0;

  // A page may be missing because the book was hidden or deleted meanwhile. Asked once for
  // each spread shown, and for both of its pages together. Not told apart by `at`: turning
  // the screen can add a page to the same spread.
  const pagesShown = current.join();
  const [gone, setGone] = useState(false);
  const asked = useRef<object>(undefined);
  useLayoutEffect(
    () => () => {
      asked.current = undefined;
      setGone(false); // the next one is tried: the book may be back
    },
    [pagesShown],
  );
  const askIfGone = () => {
    if (asked.current) return;
    const mine = {};
    asked.current = mine;
    // Not with the client of the reader: it would take the pages on screen for the newest.
    freshClient(server)
      .getBook(book.id)
      .catch((err: unknown) => {
        if (asked.current === mine && isMissing(err)) setGone(true);
      });
  };

  // Only another spread is reading on. Choosing the one on screen (the slider, a chapter)
  // leaves the saved position alone, like every other action that moves nothing.
  const setPage = useCallback(
    (n: number) => {
      showPage(n);
      if (spreadIndexOf(spreads, n) !== at) {
        setHeld(null);
        setFound((f) => f && { ...f, seen: true });
      }
      setNotice(null);
    },
    [spreads, at],
  );

  // The neighbouring volumes are looked up once the reader reaches either end, or when
  // Shift + an arrow asks for one from the middle of the volume.
  const [sequence, setSequence] = useState<Awaited<ReturnType<typeof loadSequence>>>();
  const [neighbours, setNeighbours] = useState<Partial<Record<Direction, Neighbour>>>({});
  const [unsure, setUnsure] = useState<Partial<Record<Direction, boolean>>>({});
  const [edge, setEdge] = useState<Direction | null>(null);
  const looking = useRef<ReturnType<typeof loadSequence>>(undefined);
  const lookUp = useCallback(() => {
    if (!looking.current) {
      const job = loadSequence(client, book, list);
      looking.current = job;
      job.then(setSequence, () => {
        looking.current = undefined; // the next one tries again
      });
    }
    return looking.current;
  }, [client, book, list]);
  const resolving = useRef<Partial<Record<Direction, Promise<Neighbour>>>>({});
  // Only an answer is kept. After a failure the next action asks again.
  const resolve = useCallback(
    (direction: Direction): Promise<Neighbour> => {
      let job = resolving.current[direction];
      if (!job) {
        job = lookUp().then((books) =>
          firstOpenable(client, candidates(books, book.id, direction)),
        );
        resolving.current[direction] = job;
        setUnsure((all) => ({ ...all, [direction]: false }));
        job.then(
          (n) => setNeighbours((all) => ({ ...all, [direction]: n })),
          () => {
            resolving.current[direction] = undefined;
            setUnsure((all) => ({ ...all, [direction]: true }));
          },
        );
      }
      return job;
    },
    [client, lookUp, book.id],
  );
  useEffect(() => {
    if (!active) return;
    const failed = () => {}; // the guide says so
    if (last) {
      resolve("next").then((n) => {
        if (!n.target) return;
        for (let i = 0; i < Math.min(AHEAD, n.target.pageCount); i++)
          pageCache.prefetch(client, serverId, n.target.id, "page", i);
      }, failed);
    }
    if (first) resolve("prev").catch(failed);
  }, [active, last, first, resolve, client, serverId]);

  // Opening another volume replaces this history entry, so Back returns to the page the
  // reader was opened from. The URL always names the volume on screen. Answers what was
  // found when nothing opens, or null when that no longer matters.
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  const open = useCallback(
    async (direction: Direction, resume = false): Promise<"none" | "broken" | "failed" | null> => {
      const n = await resolve(direction).catch(() => null);
      // The reader may have been left, or covered by settings, while this was looked up.
      if (!live.current || !shown.current) return null;
      if (!n) return "failed";
      const target = n.target;
      if (!target) return n.skipped.length ? "broken" : "none";
      // Going back opens the last page as any address does: it stays after a reload, and is
      // not read yet. The first page of the next volume is asked for once: a volume without
      // a record gets one there, and a reload resumes from the record.
      const back = direction === "prev";
      const page = back ? Math.max(0, target.pageCount - 1) : 0;
      const key = contentKey(server, target.id);
      rememberStart(key && !resume ? { key, page, back } : undefined);
      location.replace(
        href({
          name: "reader",
          serverId,
          bookId: target.id,
          ...(list ? { list } : {}),
          ...(back ? { page, at: pageTag(server, target.pageRevision) } : {}),
        }),
      );
      return null;
    },
    [resolve, server, serverId, list],
  );
  // Reaching the end of a volume: "continue reading" points at the next one from now on.
  useEffect(() => {
    const target = neighbours.next?.target;
    if (!active || edge !== "next" || !target) return;
    if (!newestProgress(target.progress, localProgress(server, target.id)))
      void saveProgress(client, server, target.id, 0, false, { guide: true });
  }, [active, edge, neighbours.next, client, server]);
  const tags = useWorkTagList(client, book.id, menu && active);
  // A segment starting anywhere on screen counts as the current one. "Next" looks past
  // the last page shown, "previous" from the first.
  const segment = segmentForSpread(segments, current);
  const nextSeg = nextSegment(segments, current[current.length - 1] ?? 0);
  const prevSeg = previousSegment(segments, current[0] ?? 0);

  // Preload the neighbouring spreads.
  useEffect(() => {
    if (!active) return;
    for (const i of neighbourPages(spreads, at)) {
      pageCache.prefetch(client, serverId, book.id, "page", i);
    }
  }, [active, client, serverId, book.id, spreads, at]);

  // Save the position on every page turn (debounced), and when leaving if that is still to
  // be done. Hidden under settings no save starts: opening settings counts as leaving, and
  // showing the reader again saves nothing.
  const position: Held = held ?? { page: current[0] ?? 0, last };
  const save = position === "nothing" ? null : position;
  const latest = useRef(position);
  latest.current = position;
  const shown = useRef(active);
  shown.current = active;
  // The last position sent; `answered` also when the server refused it or was away.
  const sent = useRef({ position: "", at: 0, answered: false });
  const send = (p: Exclude<Held, "nothing">, opts?: { keepalive: boolean }) => {
    const mine = { position: `${p.page} ${p.last}`, at: performance.now(), answered: false };
    sent.current = mine;
    void saveProgress(client, server, book.id, p.page, p.last, { ...opts, known }).then((ok) => {
      mine.answered = true;
      if (ok) setFound((f) => f && { ...f, kept: false });
    });
  };
  // The button may have been there for long: finished or read further elsewhere meanwhile,
  // the book stays so. The answer may take long as well, and this reader be closed since.
  const keep = async (p: Exclude<Held, "nothing">) => {
    const now = () => JSON.stringify([latest.current, localProgress(server, book.id)]);
    const before = now();
    let record: Progress | null;
    try {
      record = await recordNow(server, book.id);
    } catch {
      return; // the button stays
    }
    if (now() !== before) return; // what was read since is saved by itself
    const { page = 0, completed = false } = record ?? {};
    if (!completed && page > (current[current.length - 1] ?? 0) && page < book.pageCount)
      return setFound((f) => ({ ...f, page, kept: true }));
    if (!completed || p.last) return send(p);
    setFound((f) => f && { ...f, kept: false });
    setNotice({ text: "別の端末で読了になっているため、保存しませんでした" });
  };
  const pending = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => {
    if (!shown.current || !save) return;
    pending.current = setTimeout(() => send(save), 300);
    return () => clearTimeout(pending.current);
  }, [client, server, book.id, save?.page, save?.last]);
  const flush = useRef(() => {});
  flush.current = () => {
    const p = latest.current;
    if (p === "nothing") return;
    // Only what was read just now. The book may have been read further elsewhere since an
    // older save: one that failed is sent by resendProgress, which looks first.
    const { position, at, answered } = sent.current;
    if (position === `${p.page} ${p.last}` && (answered || performance.now() - at > LATE_MS))
      return;
    send(p, { keepalive: true });
  };
  useEffect(() => {
    if (active) return;
    clearTimeout(pending.current);
    flush.current();
  }, [active]);
  useEffect(() => {
    const leave = () => {
      if (shown.current) flush.current();
    };
    addEventListener("pagehide", leave);
    return () => {
      removeEventListener("pagehide", leave);
      leave();
    };
  }, [client, server, book.id]);

  // The address follows the page that is saved, so that a reload, a bookmark and Back show
  // it again: at once after a pause, and while pages are turned quickly once in a while.
  const address = useRef((): boolean => true);
  address.current = () => {
    const before = location.hash;
    const written = props.writePage?.(save?.page ?? page, tag) ?? true;
    // It may have been right already.
    if (!written || location.hash !== before) addressAt = performance.now();
    return written;
  };
  const addressPage = save?.page ?? page;
  // Before the page is drawn: a reload can follow at any time.
  useLayoutEffect(() => {
    if (!active) return;
    let timer: ReturnType<typeof setTimeout>;
    const write = () => {
      if (!address.current()) timer = setTimeout(write, REFUSED_MS);
    };
    const rest = addressAt + ADDRESS_MS - performance.now();
    if (rest > 0) timer = setTimeout(write, rest);
    else write();
    // Not on pagehide: WebKit then loses its place in the history, and Back and Forward stop.
    return () => clearTimeout(timer);
  }, [active, addressPage]);

  // Looking at the end of the volume before and going back again is not reading it. One on
  // screen as a whole was read.
  const finish = useCallback(() => {
    if (!props.currentPage.back || spreads.length < 2) setHeld(null);
  }, [props.currentPage, spreads]);
  const act = useCallback(
    (a: Action) => {
      if (a === "menu") setMenu((m) => !m);
      if (!a || a === "menu") return;
      // Going on from the last spread finishes the book. Not from the guide: it covers the
      // pages, so what was read before it opened stays as it is. Going back from the first
      // one moves nothing; every other step is counted by setPage.
      if (!edge && a === "next" && last) finish();
      setNotice(null);
      const ask = () => void resolve(a).catch(() => {});
      if (edge === a && unsure[a]) ask();
      else if (edge === a) void open(a);
      else if (edge) setEdge(null);
      else if (a === "next" && !last) setPage(spreads[at + 1]?.[0] ?? page);
      else if (a === "prev" && !first) setPage(spreads[at - 1]?.[0] ?? page);
      else if (a === "prev" && sequence && !candidates(sequence, book.id, "prev").length) return;
      else if (readPreference(DIRECT_KEY, false) && neighbours[a]?.target) void open(a);
      else {
        setEdge(a);
        ask();
      }
    },
    [
      spreads,
      at,
      last,
      first,
      page,
      setPage,
      finish,
      edge,
      open,
      resolve,
      sequence,
      book.id,
      neighbours,
      unsure,
    ],
  );

  // The wheel leaves the volume only with a movement made after its end was on screen, so
  // the rest of a long one cannot skip past the guide or the last page.
  const arrived = useRef(0);
  useLayoutEffect(() => {
    arrived.current = performance.now();
  }, [edge, at, edge && unsure[edge]]);
  useWheel((direction, time) => {
    const end = direction === "next" ? last : first;
    const leaves = edge ? edge === direction : end && readPreference(DIRECT_KEY, false);
    if (leaves && time - arrived.current < EDGE_MS) return;
    act(direction);
  }, active);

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
  useShortcut("back", () => setEdge(null), { enabled: !!edge, priority: 5 });
  const volume = (d: Direction) => (e: KeyboardEvent) => {
    if (inDock(e)) return false;
    // Leaving the last spread for the next volume is reading on, as in act(); from
    // the guide the position is already counted.
    if (d === "next" && last && !edge) finish();
    void open(d).then((missing) => {
      if (!missing || edge) return; // the guide on screen says so itself
      const name = `${d === "next" ? "次" : "前"}の${list ? "作品" : "巻"}`;
      setNotice({
        text: {
          none: `${name}はありません`,
          broken: `開ける${name}がありません`,
          failed: `${name}を確認できませんでした`,
        }[missing],
        brief: true,
      });
    });
  };
  useShortcut("up", () => {
    address.current();
    location.hash = href({ name: "book", serverId, bookId: book.id });
  });
  useShortcut("nextVolume", volume("next"));
  useShortcut("prevVolume", volume("prev"));

  const touch = useRef<{ x: number; y: number } | null>(null);
  const swiped = useRef(false);

  // One save at a time, so quick presses reach the server in order.
  const saving = useRef<Promise<void>>(Promise.resolve());
  const latestSave = useRef<{ [K in keyof BookSettingsInput]?: symbol }>({});
  // Sends only what changed: the rest may have been changed on another device meanwhile.
  const saveSettings = (change: BookSettingsInput, failed: string) => {
    const save = Symbol();
    const keys = Object.keys(change) as (keyof BookSettingsInput)[];
    for (const key of keys) latestSave.current[key] = save;
    saving.current = saving.current
      .then(() => client.putSettings(book.id, change))
      .catch((err: unknown) => {
        console.warn("book setting not saved", err);
        // A later press for the same settings is still to be saved and decides the outcome.
        if (!keys.some((key) => latestSave.current[key] === save)) return;
        setNotice({ text: `${failed}を保存できませんでした。次に開くと元に戻ります` });
      });
  };
  const toggleShift = () => {
    if (!double) {
      setNotice({ text: "1ページ表示のため、見開きのずらしは効きません", brief: true });
      return;
    }
    const next = !shift;
    // Past a wide or single page the shift would only regroup pages already read, which
    // may well be right. Leave everything as it is and point to where this can be fixed.
    if (!differsFrom(spreads, layout(next), page)) {
      setNotice({
        text: `ここから先の組は変わらないため、ずらしは${
          shift ? "オン" : "オフ"
        }のままです。途中からのずれは、ずれ始めるページを単独にすると直ります。ずらしの切り替えもこちら：`,
        check: true,
      });
      return;
    }
    setHeld(position);
    setShift(next);
    setEdge(null);
    setNotice({
      text: `見開きのずらしを${next ? "オン" : "オフ"}にしました`,
      brief: true,
    });
    saveSettings({ shift: next }, "見開きのずらし");
  };
  useShortcut("shiftSpread", (e) => {
    if (inDock(e)) return false;
    toggleShift();
  });

  // Shows the current page in one or two, without moving the saved position.
  const regroup = (two: boolean, say: (view: string) => string) => {
    const after = layout(shift, two);
    const pages = (after[spreadIndexOf(after, page)] ?? []).map((i) => i + 1).join("から");
    setHeld(position);
    setEdge(null);
    setNotice({
      text: `${say(two ? "見開き表示" : "1ページ表示")}${pages && `。${pages}ページ`}`,
      brief: true,
    });
  };
  const toggleMode = () => {
    if (landscape === undefined) return;
    const two = !double;
    if (beside) {
      setPassing(two === own ? undefined : two ? "double" : "single");
      regroup(two, (view) =>
        two === own ? `${view}に戻しました` : `動画を並べている間だけ、${view}にしました`,
      );
      return;
    }
    const change = { [landscape ? "landscapeMode" : "portraitMode"]: two ? "double" : "single" };
    setModes({ ...modes, ...change });
    regroup(two, (view) => `${view}にしました`);
    saveSettings(change, "表示の選び方");
  };
  const resetMode = () => {
    if (landscape === undefined) return;
    setModes(AUTO);
    regroup(landscape, (view) => `自動に戻し、${view}にしました`);
    saveSettings(AUTO, "表示の選び方");
  };
  useShortcut("pageMode", (e) => {
    if (inDock(e)) return false;
    toggleMode();
  });

  // A control pressed with the mouse gives its focus up, so that Space closes the menu
  // instead of pressing it again. One reached with the keyboard keeps it.
  const byPointer = useRef(false);
  const unfocus = () => {
    const focused = document.activeElement;
    if (byPointer.current && focused instanceof HTMLElement) focused.blur();
  };
  const pages = `${current.map((i) => i + 1).join("-")} / ${book.pageCount}`;
  // Opened from an address at a page before the one the book was read to, or read elsewhere
  // as well: what is not on screen is offered.
  const further = [
    ...(opened.current ? read : []),
    ...(found?.page === undefined ? [] : [found.page]),
  ]
    .filter((p) => p > (current[current.length - 1] ?? 0) && p < book.pageCount)
    .sort((a, b) => b - a)[0];
  // Read here and not sent, with nothing further to go on to: only the reader can tell.
  const stays =
    save ?? (saved && page === saved.page ? { page, last: saved.completed } : undefined);
  const jump = (to: number, last: boolean, ...text: string[]) => (
    <button
      type="button"
      class="reader-further"
      onClick={() => {
        showPage(to);
        setHeld({ page: to, last });
        setEdge(null);
        setNotice(null);
      }}
    >
      {text.map((part) => (
        <span key={part}>{part}</span>
      ))}
    </button>
  );
  // Over the pages until the reader moves on, then in the menu.
  const offer = held === "nothing" || (!!found && !found.seen);
  const goOn = (
    <>
      {further !== undefined && jump(further, false, `続きは${further + 1}ページ`)}
      {finished !== undefined &&
        !save?.last &&
        jump(
          Math.min(finished, book.pageCount - 1),
          true,
          "この端末では最後まで読んでいます。",
          "読了にする",
        )}
      {further === undefined && finished === undefined && stays && found?.kept && (
        <button type="button" class="reader-further" onClick={() => void keep(stays)}>
          <span>この位置はこの端末だけにあります。</span>
          <span>保存する</span>
        </button>
      )}
    </>
  );

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: only watches its controls
    <div
      class="reader"
      onPointerDown={() => {
        byPointer.current = true;
      }}
      onKeyDown={() => {
        byPointer.current = false;
      }}
    >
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
        {edge ? (
          <VolumeGuide
            direction={edge}
            neighbour={neighbours[edge]}
            unsure={unsure[edge]}
            server={server}
            client={client}
            book={book}
            list={list}
            open={open}
            unfocus={unfocus}
          />
        ) : gone ? (
          // Never says which: a hidden book must look like one that was deleted.
          <div class="spread one">
            <div class="page-missing" role="status">
              この本は今は見られません。元に戻されると、また読めます。
            </div>
          </div>
        ) : (
          <div class={`spread ${current.length > 1 ? "two" : "one"}`}>
            {current.map((i) => (
              <PageImage
                key={i}
                client={client}
                serverId={serverId}
                bookId={book.id}
                index={i}
                onMissing={askIfGone}
              />
            ))}
          </div>
        )}
      </div>
      {chapters && active && (
        <dialog
          ref={dialog}
          class="chapter-dialog"
          aria-labelledby="chapter-heading"
          onCancel={(e) => {
            if (dialog.current?.querySelector("fieldset:disabled")) e.preventDefault();
          }}
          onClose={() => setChapters(false)}
        >
          <header>
            <h2 id="chapter-heading">チャプター（話・短編）</h2>
            <button type="button" onClick={() => dialog.current?.close()}>
              閉じる
            </button>
          </header>
          <SegmentEditor
            serverId={serverId}
            book={book}
            client={client}
            segments={segments}
            shift={shift}
            current={current}
            onChange={setSegments}
            onJump={(n) => {
              setPage(n);
              setEdge(null);
              setMenu(false);
              dialog.current?.close();
            }}
          />
        </dialog>
      )}
      {/* biome-ignore lint/a11y/noStaticElementInteractions: only watches its controls */}
      {/* biome-ignore lint/a11y/useKeyWithClickEvents: the controls inside take the keys */}
      <div
        class="reader-over"
        // Before the button acts: a dialog it opens gives the focus back to what had it.
        onClickCapture={(e) => {
          if (e.detail > 0 && e.target instanceof Element && e.target.closest("button")) unfocus();
        }}
        onClick={(e) => {
          const pressed = e.target instanceof Element && e.target.closest("a, button");
          const other = e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey;
          if (pressed instanceof HTMLAnchorElement && !other) address.current(); // Back returns to the page on screen
        }}
      >
        {menu && (
          <ReaderInfo serverId={serverId} book={book} segment={segment} pages={pages} tags={tags} />
        )}
        <div class="reader-notice" role="status">
          {notice && (
            <p>
              {notice.text}
              {notice.check && (
                <>
                  {" "}
                  <a href={href({ name: "spreads", serverId, bookId: book.id, page })}>
                    見開きの確認
                  </a>
                </>
              )}
            </p>
          )}
        </div>
        {offer && !edge && goOn}
        {menu && (
          <div class="menu">
            <a href={href({ name: "book", serverId, bookId: book.id })}>← {book.seriesTitle}</a>
            {client instanceof HttpClient && book.pageEdit && book.pageCount > 0 && (
              <a
                class="edit-pages"
                href={href({ name: "book", serverId, bookId: book.id, editPages: true })}
              >
                ページを編集
              </a>
            )}
            <span class="menu-pages">{pages}</span>
            {!offer && goOn}
            <button
              type="button"
              onClick={openShortcutHelp}
              aria-label="操作ガイド"
              title="操作ガイド"
            >
              ？
            </button>
            <button type="button" class="page-mode" onClick={toggleMode}>
              表示：{double ? "見開き" : "1ページ"}・
              {passing ? "並べている間だけ" : mode === "auto" ? "自動" : "選択中"}
              {characterKeys() && "（V）"}
            </button>
            {chosen && !beside && (
              <button
                type="button"
                class="page-mode-auto"
                onClick={resetMode}
                title="この本の、横長の窓と縦長の窓の選び方を両方とも消す"
              >
                自動に戻す
              </button>
            )}
            <button
              type="button"
              class="shift-spread"
              onClick={toggleShift}
              aria-pressed={shift}
              disabled={!double}
            >
              見開きを1ページずらす：{shift ? "オン" : "オフ"}
              {!double && "（1ページ表示のため効きません）"}
            </button>
            <button type="button" onClick={() => setChapters(true)}>
              チャプター（{segments.length}）
            </button>
            {segments.length > 0 && (
              <span class="segment-nav">
                <button
                  type="button"
                  disabled={!nextSeg}
                  onClick={() => nextSeg && setPage(nextSeg.startPage)}
                  title="次のチャプター"
                >
                  ← 次のチャプター
                </button>
                <select
                  aria-label="チャプターへ移動"
                  value={segment?.id ?? ""}
                  onChange={(e) => {
                    const g = segments.find((x) => x.id === e.currentTarget.value);
                    if (g) setPage(g.startPage);
                    unfocus();
                  }}
                >
                  {!segment && <option value="">（チャプターの外）</option>}
                  {segments.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.title}（{pageRangeLabel(g)}）
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={!prevSeg}
                  onClick={() => prevSeg && setPage(prevSeg.startPage)}
                  title="前のチャプター"
                >
                  前のチャプター →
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
              aria-valuetext={`${book.pageCount}ページ中 ${current.map((i) => i + 1).join("から")}ページ`}
            />
          </div>
        )}
      </div>
    </div>
  );
}

export function Reader(props: {
  serverId: string;
  bookId: string;
  startAt?: number;
  list?: string;
  currentPage: CurrentPage;
  /** Puts the page into the address; false when the browser refused. */
  writePage?: (page: number, at: string) => boolean;
}) {
  // One object for the life of the reader (it is remounted when the endpoint changes), so
  // re-rendering it, for example under settings, does not trigger another save.
  const server = useMemo(() => findServer(props.serverId), [props.serverId]);
  const client = server ? clientFor(server) : null;
  const state = useAsync(
    () =>
      client ? client.getBook(props.bookId) : Promise.reject(new Error("接続先が見つかりません")),
    [props.serverId, props.bookId],
  );
  // The start page as of opening; currentPage changes with every page turn. One chosen on
  // another endpoint, or before pages were deleted or restored, says nothing here: the book
  // then opens where it was read to, like an address without a page.
  const startAt = useMemo(() => {
    const { currentPage, startAt } = props;
    const { tag } = currentPage;
    if (!server || !state.data || tag === undefined) return startAt;
    if (tag === pageTag(server, state.data.pageRevision)) return startAt;
    Object.assign(currentPage, { current: undefined, revisit: false, back: false });
    return undefined;
  }, [server, state.data]);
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
      list={props.list}
      currentPage={props.currentPage}
      writePage={props.writePage}
    />
  );
}
