// The information files next to the videos of one connection: a person looks, and decides
// what lists show. Nothing chosen or opened here is in the address.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import {
  ApiError,
  type VideoInfoChange,
  type VideoInfoItem,
  type VideoInfoJob,
  type VideoInfoPage,
  type VideoInfoTrialGroup,
} from "../api/types";
import { pageCount } from "../listing";
import { replaceHere } from "../media";
import { href, parseRoute, VIDEO_VIEWS, type VideoView } from "../router";
import { LoadFailure, useAsync } from "./common";
import { Pager } from "./Pager";
import { dockRequests } from "./pairs";
import { CoverSetting, coversOn, VideoCover } from "./VideoCover";
import { VideoTry, videosOf } from "./VideoTry";
import "./video-info.css";

const SIZE = 20;
const TRIAL = 5;

const VIEW_NAMES: Record<VideoView, string> = {
  same: "まとめて選べる",
  check: "1件ずつ確かめる",
  different: "開いて確かめる",
  none: "決めるものがない",
  accepted: "採用済み",
};
type Verdict = NonNullable<VideoInfoItem["verdict"]>;
const RESULTS: Record<Verdict["result"], string> = {
  same: "番号がそのまま同じ",
  head: "先頭の数字を外すと同じ",
  pad: "足された 00 を外すと同じ",
  both: "先頭の数字と 00 を外すと同じ",
  zero: "0 の数だけが違う",
  swap: "文字を置き換えると同じ",
  shape: "「名前:ID」の形でない",
  nocode: "フォルダー名から番号が決まらない",
  noid: "情報に番号がない",
  rest: "番号のほかにも文字や数字がある",
  other: "番号が違う",
};
const REASONS: Record<NonNullable<Verdict["reasons"]>[number], string> = {
  files: "動画が2本以上ある",
  moreinfo: "ほかにも情報ファイルがある",
  twin: "同じ番号の作品がほかにある",
  clash: "ファイル名の番号がフォルダー名と違う",
  replaced: "動画が入れ替わったかもしれない",
  shared: "番号の違う作品に、同じ ID が付いている",
  alias: "番号の違う作品の ID と、同じ番号を指す",
  oddhead: "先頭の数字が、同じ英字の作品の多くと違う",
  untitled: "題名がない",
  vague: "ファイル名に、はっきりしない番号がある",
  before: "前に却下したか、外した",
  update: "採用済みの情報と入れ替わる",
};
const NONE: Record<NonNullable<VideoInfoItem["none"]>, string> = {
  missing: "情報ファイルがない",
  unread: "まだ読んでいない",
  stale: "動画が変わった。もう一度読む",
  unreadable: "情報ファイルを読めない",
  rejected: "却下したか、外した",
};
const CONFLICTS: Record<string, string> = {
  changed: "画面を開いた後に変わったので、何も変えていません。",
  stopped: "まとめて採用は止まっています。何も変えていません。",
  locked: "試しに選んだ作品だけを採用できます。何も変えていません。",
  scan: "先に、置き場の走査を1回終えてください。",
  scanning: "走査の間は読めません。終わってからもう一度押してください。",
  reading: "もう読んでいます。",
};

const why = ({ verdict, marks, none }: Pick<VideoInfoItem, "verdict" | "marks" | "none">) =>
  [
    none && NONE[none],
    verdict && RESULTS[verdict.result],
    ...(verdict?.reasons ?? []).map((r) => REASONS[r]),
    ...(marks ?? []).map((r) => REASONS[r]),
  ].filter((v): v is string => !!v);

/** Watches an answer: a refusal of the token closes all that an administrator sees here. */
type Ask = <T>(answer: Promise<T>) => Promise<T>;
/** How far apart, in pixels, two presses are still at the same place. */
const PLACE = 24;
/**
 * Tells a press that landed on a button by chance: the one before it, at the same place,
 * was on something else, and the screen changed under it. How fast they came says
 * nothing. The place counts as new once the pointer went away, a person scrolled what was
 * pressed away, or a key was used that does more than change others.
 */
function usePressPlace() {
  const last = useRef<{ x: number; y: number; on: Element } | undefined>(undefined);
  // Where the page and what was pressed were before a person turned the wheel.
  const still = useRef({ page: 0, top: 0 });
  const turned = useRef(false);
  const chance = useRef(false);
  const near = (e: MouseEvent) =>
    !!last.current &&
    // Some events have whole pixels only.
    Math.hypot(
      Math.trunc(e.clientX) - Math.trunc(last.current.x),
      Math.trunc(e.clientY) - Math.trunc(last.current.y),
    ) <= PLACE;
  const rest = (on: Element) => {
    still.current = { page: scrollY, top: on.getBoundingClientRect().top };
  };
  // Both: an answer moves things without scrolling, and the bar stays while the page goes by.
  const scrolledAway = () => {
    const on = last.current?.on;
    return (
      turned.current &&
      !!on?.isConnected &&
      Math.abs(scrollY - still.current.page) > PLACE &&
      Math.abs(on.getBoundingClientRect().top - still.current.top) > PLACE
    );
  };
  useEffect(() => {
    const moved = (e: PointerEvent) => {
      if (!near(e)) last.current = undefined;
    };
    const wheel = () => {
      turned.current = true;
    };
    // The screen scrolls by itself, too. A wheel may be told of only after it scrolled.
    const scrolled = () => {
      if (!turned.current && last.current?.on.isConnected) rest(last.current.on);
    };
    const typed = (e: KeyboardEvent) => {
      if (!["Shift", "Control", "Alt", "Meta"].includes(e.key)) last.current = undefined;
    };
    addEventListener("pointermove", moved);
    addEventListener("wheel", wheel, { passive: true });
    addEventListener("scroll", scrolled, { passive: true });
    addEventListener("keydown", typed);
    return () => {
      removeEventListener("pointermove", moved);
      removeEventListener("wheel", wheel);
      removeEventListener("scroll", scrolled);
      removeEventListener("keydown", typed);
    };
  }, []);
  return {
    chance,
    onClickCapture: (e: MouseEvent) => {
      const at = e.target as Element;
      const on = at.closest("button") ?? at;
      // Without a pointer there is no place: focus leaves a button that goes away.
      chance.current = e.detail > 0 && near(e) && last.current?.on !== on && !scrolledAway();
      if (e.detail > 0 && !chance.current) {
        last.current = { x: e.clientX, y: e.clientY, on };
        turned.current = false;
        rest(on);
      }
    },
  };
}
type Decision = "accept" | "reject" | "undo" | "wrong" | "off";

export function VideoReview(props: {
  client: HttpClient;
  serverId: string;
  view: VideoView;
  page: number;
  /** The server refused the token. The parent takes this away, with all it holds. */
  onDenied: () => void;
}) {
  const { client, serverId, view, page } = props;
  const live = useRef(true);
  const ask: Ask = async (answer) => {
    try {
      return await answer;
    } catch (e) {
      if (live.current && e instanceof ApiError && (e.status === 401 || e.status === 403))
        props.onDenied();
      throw e;
    }
  };
  const [revision, setRevision] = useState(0);
  const reload = () => setRevision((n) => n + 1);
  const at = `${view} ${page}`;
  const state = useAsync(
    async () => ({
      at,
      revision,
      list: await ask(client.videoInfo(view, (page - 1) * SIZE, SIZE)),
    }),
    [client, at, revision],
    true,
  );
  const known: VideoInfoPage | undefined = state.data?.list;
  // Never the works of one list under the name of another.
  const items = state.data?.at === at ? state.data.list.items : undefined;
  const [chosen, choose] = useState<ReadonlySet<string>>(() => new Set());
  const [opened, open] = useState<string>();
  const [playing, play] = useState<string>();
  const [covers, setCovers] = useState(coversOn);
  const [note, setNote] = useState<{ text: string; failed?: boolean; twice?: boolean }>();
  const [recent, setRecent] = useState<VideoInfoItem[]>([]);
  const [sending, setSending] = useState(false);
  // Until the list was read again nobody knows what a button would do.
  const reread = state.data?.revision === revision;
  const busy = sending || !reread || state.data?.at !== at;
  // Presses can come faster than the screen is drawn.
  const held = useRef(false);
  useLayoutEffect(() => {
    if (!busy) held.current = false;
  }, [busy, state.data]);
  const { chance, onClickCapture } = usePressPlace();
  const news = useRef<HTMLParagraphElement>(null);
  const top = useRef<HTMLDivElement>(null);
  const decided = useRef<HTMLElement>(null);
  // Set when a page of works was accepted: the next ones start at the top of the list.
  const toTop = useRef(false);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    live.current = true;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus();
    return () => {
      live.current = false;
    };
  }, []);
  // A choice is about what was on the screen: another page or a new answer starts without one.
  useLayoutEffect(() => {
    choose(new Set());
    open(undefined);
    play(undefined);
    if (toTop.current && state.data) {
      toTop.current = false;
      top.current?.scrollIntoView?.({ block: "start" });
    }
  }, [state.data, at]);

  useLayoutEffect(() => setRecent([]), [at]);

  const go = (next: number) =>
    replaceHere({
      name: "admin",
      server: serverId,
      focus: "video-info",
      ...(view !== "same" && { view }),
      ...(next > 1 && { page: next }),
    });
  const total = state.data?.at === at ? state.data.list.total : 0;
  useEffect(() => {
    if (state.data?.at !== at || page <= pageCount(total, SIZE)) return;
    const here = parseRoute(location.hash);
    if (here.name === "admin" && here.focus === "video-info" && here.server === serverId)
      go(pageCount(total, SIZE));
  }, [state.data]);

  /** Runs one request; whatever it answers, the list is read again. */
  async function run<T>(request: () => Promise<T>, done: (result: T) => string) {
    if (busy || held.current) return;
    if (chance.current) {
      setNote((old) => ({ text: "", ...old, twice: true }));
      return;
    }
    held.current = true;
    setSending(true);
    let told: { text: string; failed?: boolean };
    try {
      const result = await ask(request());
      if (!live.current) return;
      told = { text: done(result) };
    } catch (e) {
      if (!live.current) return;
      const text =
        e instanceof ApiError && e.status === 409
          ? CONFLICTS[e.code ?? "changed"]
          : e instanceof ApiError && e.status === 503
            ? "置き場から応答がないので、何も変えていません。"
            : undefined;
      told = {
        text:
          text ?? "結果が分かりません。一覧を読み直した後に見て、必要ならもう一度押してください。",
        failed: true,
      };
    }
    setSending(false);
    // What was chosen is never sent twice, also when the list cannot be read again.
    choose(new Set());
    setNote(told);
    reload();
    news.current?.focus();
  }
  const changed = ({ items: next }: VideoInfoChange) => {
    setRecent((old) => [
      ...next,
      ...old.filter((o) => !next.some((n) => n.id === o.id || n.workId === o.workId)),
    ]);
    // The list of videos shows other titles now.
    dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail: client }));
  };
  const number = known?.bulk.number ?? 0;
  function decide(item: VideoInfoItem, what: Decision) {
    const { id, version } = item;
    const [request, text] = {
      accept: [() => client.acceptVideoInfo(id, version, number), "採用しました。"],
      reject: [() => client.rejectVideoInfo(id, version), "却下しました。"],
      undo: [() => client.undoVideoInfo(id, version), "元に戻しました。"],
      wrong: [
        () => client.removeVideoInfo(id, version, true),
        "外しました。まとめて採用を止めました。同じ理由の採用済みを確かめてください。",
      ],
      off: [() => client.removeVideoInfo(id, version, false), "外しました。"],
    }[what] as [() => Promise<VideoInfoChange>, string];
    return run(request, (change) => {
      changed(change);
      return text;
    });
  }
  const picked = (items ?? []).filter((i) => chosen.has(i.id));
  const acceptPicked = () =>
    picked.length > 0 &&
    run(
      () => client.acceptVideoInfos(picked, number, view === "check"),
      (change) => {
        changed(change);
        toTop.current = true;
        return `${change.items.length} 件を採用しました。`;
      },
    );

  const free = (item: VideoInfoItem) => !!known?.all || item.trial;
  const stopped = !!known?.bulk.stopped;
  const selects = (view === "same" || view === "check") && !stopped;
  const trial = known && (
    <Trial client={client} ask={ask} known={known} revision={revision} busy={busy} run={run} />
  );
  const offered = selects ? (items ?? []).filter(free) : [];
  const row = (item: VideoInfoItem, mode: VideoView | "recent") => {
    const waits = item.state === "pending" && !!item.verdict?.color;
    const key = `${mode} ${item.workId}`;
    return (
      <li key={key}>
        <div class="video-info-row">
          {(mode === "same" || mode === "check") && selects && free(item) && (
            <input
              type="checkbox"
              aria-label={`「${item.folder}」を選ぶ`}
              checked={chosen.has(item.id)}
              disabled={busy}
              onChange={() =>
                choose((old) => {
                  const next = new Set(old);
                  if (!next.delete(item.id)) next.add(item.id);
                  return next;
                })
              }
            />
          )}
          {covers && item.id && (
            <VideoCover
              version={item.cover}
              text={item.code || item.folder}
              source={client}
              load={(signal) => ask(client.videoInfoCover(item.id, signal))}
            />
          )}
          <div class="video-info-text">
            <b>{item.title}</b>
            <span>
              {[item.code, item.studio, item.premiered, item.actors?.join("、")]
                .filter(Boolean)
                .join(" · ")}
            </span>
            <small>フォルダー: {item.folder}</small>{" "}
            {item.tag && <small>情報の ID: {item.tag}</small>}{" "}
            <small class="video-info-why">{why(item).join("。")}</small>{" "}
            {!known?.all && item.trial && <small>試しに選んだ作品</small>}
          </div>
          <div class="actions">
            {videosOf(item).length > 0 ? (
              <button
                type="button"
                aria-label={`「${item.folder}」を再生して確かめる`}
                onClick={() => play(playing === key ? undefined : key)}
              >
                再生して確かめる
              </button>
            ) : (
              <small class="muted">この形式は、ブラウザーで再生できません。</small>
            )}
            {waits && (
              <button
                type="button"
                aria-expanded={opened === key}
                aria-label={`「${item.folder}」を開いて確かめる`}
                onClick={() => open(opened === key ? undefined : key)}
              >
                開いて確かめる
              </button>
            )}
            {item.state === "accepted" && !item.none && (
              <Remove
                item={item}
                busy={busy}
                onRemove={(wrong) => decide(item, wrong ? "wrong" : "off")}
              />
            )}
            {item.undo && (
              <button
                type="button"
                aria-label={`「${item.folder}」を元に戻す`}
                aria-disabled={busy || undefined}
                onClick={() => decide(item, "undo")}
              >
                元に戻す
              </button>
            )}
          </div>
        </div>
        {playing === key && (
          <VideoTry client={client} item={item} ask={ask} onClose={() => play(undefined)} />
        )}
        {waits && opened === key && (
          <Compare item={item}>
            {free(item) ? (
              <button
                type="button"
                aria-disabled={busy || undefined}
                onClick={() => decide(item, "accept")}
              >
                この1件を採用する
              </button>
            ) : (
              <small class="muted">試しの間は、選んだ作品だけを採用できます。</small>
            )}
            <button
              type="button"
              aria-disabled={busy || undefined}
              onClick={() => decide(item, "reject")}
            >
              却下する
            </button>
          </Compare>
        )}
      </li>
    );
  };

  if (state.error instanceof ApiError && state.error.status === 404 && !known)
    return (
      <section class="video-info">
        <h3 ref={heading} tabIndex={-1}>
          動画の情報
        </h3>
        <p>このサーバーは、動画の情報の確認に対応していません。</p>
      </section>
    );
  return (
    <section class="video-info" onClickCapture={onClickCapture}>
      <h3 ref={heading} tabIndex={-1}>
        動画の情報
      </h3>
      <p class="muted">
        動画の隣にある情報ファイル（movie.nfo）を読み、確かめて採用した作品だけを、題名や表紙に使います。読んだだけでは、閲覧する人の画面は変わりません。元のファイルは変えません。
      </p>
      <Reading client={client} ask={ask} scanned={known?.scanned} onDone={reload} />
      <CoverSetting onChange={setCovers} />
      {recent.length > 0 && (
        <section class="notice" aria-label="いま決めた作品" ref={decided} tabIndex={-1}>
          <p>
            いま決めた作品。中身が違う作品だったときは「元に戻す」でなく「外す」から「違う作品だった」を選んでください。
          </p>
          <details open={recent.length <= 3}>
            <summary>{recent.length} 件</summary>
            <ul>{recent.map((item) => row(item, "recent"))}</ul>
          </details>
          <button type="button" onClick={() => setRecent([])}>
            この欄を閉じる
          </button>
        </section>
      )}
      {stopped && (
        <div class="notice" role="alert">
          <p>
            違う作品が見つかったので、まとめて採用を止めています。
            <a
              href={href({
                name: "admin",
                server: serverId,
                focus: "video-info",
                view: "accepted",
              })}
            >
              採用済み
            </a>
            では、同じ情報源で同じ理由の作品を先に並べています。1件ずつ開いて行う採用は続けられます。
          </p>
          <button
            type="button"
            aria-disabled={busy || undefined}
            onClick={() =>
              run(
                () => client.resumeVideoInfo(number),
                () => "まとめて採用を再開しました。",
              )
            }
          >
            まとめて採用を再開する
          </button>
        </div>
      )}
      {!known?.all && trial}
      <nav class="section-links" aria-label="動画の情報の分け方">
        {VIDEO_VIEWS.map((v) => (
          <a
            key={v}
            href={href({
              name: "admin",
              server: serverId,
              focus: "video-info",
              ...(v !== "same" && { view: v }),
            })}
            aria-current={v === view ? "page" : undefined}
          >
            {VIEW_NAMES[v]}
            {known && `（${known.views[v].toLocaleString()}）`}
          </a>
        ))}
      </nav>
      {known && known.counts.length > 0 && (
        <details>
          <summary>理由と情報源ごとの数</summary>
          <ul class="video-info-counts">
            {known.counts.map(({ count, view: v, source, result, reasons, none }) => (
              <li key={JSON.stringify([v, source, result, reasons, none])}>
                {VIEW_NAMES[v]}: {count.toLocaleString()} 件（
                {[source, ...why({ none, ...(result && { verdict: { result, reasons } }) })]
                  .filter(Boolean)
                  .join("、")}
                ）
              </li>
            ))}
          </ul>
        </details>
      )}
      {/* Scrolled to in place of the bar, which is always in view already. */}
      <div class="video-info-top" ref={top} />
      <div class="video-info-bar">
        {(offered.length > 0 || recent.length > 0) && (
          // Each button has its own place and is there before it can be used: what one press
          // changes never puts another button under the next one. So the message is below, and
          // only the button that chooses nothing is between choosing and accepting.
          <div class="video-info-buttons">
            {offered.length > 0 && view === "same" && (
              <button
                type="button"
                class="all"
                aria-disabled={busy || picked.length === offered.length || undefined}
                onClick={() => !busy && choose(new Set(offered.map((i) => i.id)))}
              >
                この画面の作品を全部選ぶ
              </button>
            )}
            {offered.length > 0 && (
              <>
                <button
                  type="button"
                  class="clear"
                  aria-disabled={picked.length === 0 || undefined}
                  onClick={() => choose(new Set())}
                >
                  選択を
                  <wbr />
                  解除
                </button>
                <button
                  type="button"
                  class="accept"
                  aria-disabled={busy || picked.length === 0 || undefined}
                  onClick={acceptPicked}
                >
                  選んだ {picked.length} 件を
                  <wbr />
                  採用する
                </button>
              </>
            )}
            {recent.length > 0 && (
              <button
                type="button"
                class="decided"
                onClick={() => {
                  const list = decided.current?.querySelector("details");
                  if (list) list.open = true;
                  decided.current?.scrollIntoView?.({ block: "start" });
                  decided.current?.focus({ preventScroll: true });
                }}
              >
                いま決めた {recent.length} 件を
                <wbr />
                見る
              </button>
            )}
          </div>
        )}
        <p ref={news} role="status" tabIndex={-1} class={note?.failed ? "error" : undefined}>
          {note?.text}
          {note?.failed &&
            (reread
              ? "一覧を読み直しました。"
              : state.error === undefined
                ? "一覧を読み直しています…"
                : "一覧を読み直せていないので、操作を止めています。")}
          {note?.twice &&
            "同じ場所で続けて押した分は、送っていません。送るときは、少し離れた所に触れてから押してください。"}
        </p>
      </div>
      {state.error !== undefined && <LoadFailure error={state.error} onRetry={reload} />}
      {!items && state.error === undefined && <p class="muted">読み込み中…</p>}
      {items?.length === 0 && <p class="muted">この分け方の作品はありません。</p>}
      <ul>{items?.map((item) => row(item, view))}</ul>
      {total > SIZE && (
        <Pager label="動画の情報のページ" page={page} size={SIZE} total={total} onPage={go} jump />
      )}
      {known?.all && trial}
    </section>
  );
}

/** The folder and the file side by side. */
function Compare({ item, children }: { item: VideoInfoItem; children: ComponentChildren }) {
  return (
    <section class="video-info-compare" aria-label={`「${item.folder}」を確かめる`}>
      <div>
        <h4>フォルダー</h4>
        <p>{item.folder}</p>
        <ul>
          {item.tracks.map((t) => (
            <li key={t.id}>{t.name}</li>
          ))}
        </ul>
      </div>
      <div>
        <h4>情報ファイル</h4>
        <dl>
          {(
            [
              ["ID", item.tag || "なし"],
              ["出す題名", item.title],
              ["メーカー", item.studio],
              ["発売日", item.premiered],
              ["出演者", item.actors?.join("、")],
            ] as const
          ).map(
            ([name, value]) =>
              value && (
                <div key={name}>
                  <dt>{name}</dt>
                  <dd>{value}</dd>
                </div>
              ),
          )}
        </dl>
      </div>
      <div class="video-info-differs">
        <h4>確かめる所</h4>
        <ul>
          {why(item).map((text) => (
            <li key={text}>{text}</li>
          ))}
        </ul>
        {!!item.others?.length && <p>重なる作品のフォルダー: {item.others.join("、")}</p>}
        <div class="actions">{children}</div>
      </div>
    </section>
  );
}

/** Taking accepted information off, which needs the reason. */
function Remove(props: { item: VideoInfoItem; busy: boolean; onRemove: (wrong: boolean) => void }) {
  const [asking, ask] = useState(false);
  const { busy, onRemove } = props;
  if (!asking)
    return (
      <button type="button" aria-label={`「${props.item.folder}」を外す`} onClick={() => ask(true)}>
        外す…
      </button>
    );
  return (
    <fieldset class="video-info-remove">
      <legend>外す理由</legend>
      <button type="button" aria-disabled={busy || undefined} onClick={() => onRemove(true)}>
        違う作品だった（まとめて採用も止める）
      </button>
      <button type="button" aria-disabled={busy || undefined} onClick={() => onRemove(false)}>
        ほかの理由
      </button>
      <button type="button" onClick={() => ask(false)}>
        やめる
      </button>
    </fieldset>
  );
}

function Reading(props: {
  client: HttpClient;
  ask: Ask;
  scanned: boolean | undefined;
  onDone: () => void;
  pollMs?: number;
}) {
  const { client, ask, pollMs = 1000 } = props;
  const [job, setJob] = useState<VideoInfoJob>();
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);
  const running = useRef(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    ask(client.videoInfoJob()).then(
      (next) => {
        if (!live) return;
        setJob(next);
        if (next.running) timer = setTimeout(() => setTick((n) => n + 1), pollMs);
        else if (running.current) props.onDone();
        running.current = next.running;
      },
      () => {
        // Try again only while a run is known to go on.
        if (live && running.current) timer = setTimeout(() => setTick((n) => n + 1), pollMs * 5);
      },
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick, pollMs]);
  const control = async (start: boolean) => {
    setError("");
    try {
      await ask(client.controlVideoInfoJob(start));
      // A short run may end before the first look at it.
      if (start) running.current = true;
    } catch (e) {
      setError((e instanceof ApiError && e.code && CONFLICTS[e.code]) || "操作できませんでした。");
    }
    setTick((n) => n + 1);
  };
  const done = job ? job.read + job.missing + job.unreadable : 0;
  return (
    <div class="video-info-job">
      {props.scanned === false && (
        <p class="notice">
          この版での走査がまだ終わっていません。「走査・進捗」で走査を1回終えると、読めるようになります。
        </p>
      )}
      {error && <p role="alert">{error}</p>}
      {job && (job.running || job.total > 0) && (
        <p>
          <progress value={done} max={Math.max(job.total, 1)} /> {done.toLocaleString()} /{" "}
          {job.total.toLocaleString()} 作品（情報あり {job.read.toLocaleString()}、なし{" "}
          {job.missing.toLocaleString()}、読めない {job.unreadable.toLocaleString()}）
          {job.error && `・${job.error}`}
        </p>
      )}
      {job?.running ? (
        <button type="button" onClick={() => control(false)}>
          止める
        </button>
      ) : (
        <button type="button" disabled={!props.scanned} onClick={() => control(true)}>
          情報ファイルを読む
        </button>
      )}
    </div>
  );
}

/** Before everything may be accepted, a person tries it with a few works. */
function Trial(props: {
  client: HttpClient;
  ask: Ask;
  known: VideoInfoPage;
  revision: number;
  busy: boolean;
  run: <T>(request: () => Promise<T>, done: (result: T) => string) => Promise<void>;
}) {
  const { client, known, busy, run } = props;
  const left = TRIAL - known.trial;
  const [ending, end] = useState(false);
  const [groups, setGroups] = useState<VideoInfoTrialGroup[]>();
  const [chosen, choose] = useState<ReadonlySet<string>>(() => new Set());
  useEffect(() => {
    let live = true;
    choose(new Set());
    if (known.all || left <= 0) setGroups([]);
    else
      props.ask(client.videoInfoTrial()).then(
        (next) => live && setGroups(next),
        () => live && setGroups([]), // the list above tells what is wrong
      );
    return () => {
      live = false;
    };
  }, [client, known.all, left, props.revision]);
  const scope = (all: boolean) =>
    run(
      () => client.setVideoInfoScope(all),
      () => {
        end(false);
        return all
          ? "試しを終えました。採用は増えていません。"
          : "採用できる作品を、試しに選んだ作品だけに戻しました。";
      },
    );
  if (known.all)
    return (
      <details>
        <summary>採用できる作品を、試しに選んだ作品だけに戻す…</summary>
        <p class="muted">
          いまは、どの作品も採用できます。戻すと、試しに選んだ作品（{TRIAL} 件まで。いま{" "}
          {known.trial}{" "}
          件）のほかは、もう一度「試しを終える」まで採用できません。採用済みの作品と、閲覧する人の画面は変わりません。
        </p>
        <button type="button" aria-disabled={busy || undefined} onClick={() => scope(false)}>
          試しに選んだ作品だけに戻す
        </button>
      </details>
    );
  const picked = (groups ?? []).flatMap((g) => g.items).filter((i) => chosen.has(i.id));
  const waits = (groups ?? [])
    .map((g) => ({ ...g, items: g.items.filter((i) => !i.trial) }))
    .filter((g) => g.items.length > 0);
  return (
    <section class="notice" aria-label="試し">
      <p>
        試しの間は、選んだ {TRIAL} 件までの作品だけを採用できます（いま {known.trial} 件）。
        {known.trial > 0 && "下の一覧にも、その作品だけを出しています。"}
        選んだ作品は減らせません。採用する前に、再生して中身を確かめてください。
      </p>
      {left > 0 && waits.length > 0 && (
        <details open={known.trial === 0}>
          <summary>試す作品を選ぶ（あと {left} 件）</summary>
          {waits.map((g) => (
            <fieldset key={`${g.view} ${g.result} ${g.source}`}>
              <legend>
                {[VIEW_NAMES[g.view], RESULTS[g.result], g.source].filter(Boolean).join(" · ")}
              </legend>
              {g.items.map((i) => (
                <label key={i.id}>
                  <input
                    type="checkbox"
                    checked={chosen.has(i.id)}
                    disabled={!chosen.has(i.id) && picked.length >= left}
                    onChange={() =>
                      choose((old) => {
                        const next = new Set(old);
                        if (!next.delete(i.id)) next.add(i.id);
                        return next;
                      })
                    }
                  />{" "}
                  {i.folder} — {i.title}
                </label>
              ))}
            </fieldset>
          ))}
          <button
            type="button"
            disabled={picked.length === 0}
            aria-disabled={busy || undefined}
            onClick={() =>
              run(
                () => client.chooseVideoInfoTrial(picked),
                () => `${picked.length} 件を試しに選びました。`,
              )
            }
          >
            選んだ {picked.length} 件を試す
          </button>
        </details>
      )}
      {ending ? (
        <fieldset>
          <legend>試しを終えますか？</legend>
          <p>全部の作品を採用できるようになります。終えるだけでは、採用は増えません。</p>
          <div class="actions">
            <button type="button" aria-disabled={busy || undefined} onClick={() => scope(true)}>
              試しを終える
            </button>
            <button type="button" onClick={() => end(false)}>
              やめる
            </button>
          </div>
        </fieldset>
      ) : (
        <button type="button" onClick={() => end(true)}>
          試しを終える…
        </button>
      )}
    </section>
  );
}
