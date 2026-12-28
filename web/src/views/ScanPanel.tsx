import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { type ApiClient, ApiError, type Mount, type ScanStatus } from "../api/types";
import { secureConnection } from "../connection";
import { type AdminFocus, hasList, href, type VideoView } from "../router";
import { findServer } from "../servers";
import { offered } from "../shortcuts";
import { ComicInfoPanel } from "./ComicInfoPanel";
import { ErrorNote, useAsync } from "./common";
import { ViewerNote } from "./Empty";
import { HiddenWorks } from "./HiddenWorks";
import { OwnerPanel } from "./OwnerPanel";
import { TrashWorks } from "./TrashWorks";
import { Upload } from "./Upload";
import { VideoReview } from "./VideoReview";

export function formatDuration(ms: number | null): string {
  if (ms === null) return "-";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}秒`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}分${s % 60}秒`;
  return `${Math.floor(m / 60)}時間${m % 60}分`;
}

function formatTime(iso: string | null): string {
  return iso ? new Date(iso).toLocaleString() : "-";
}

/** Shows the library scan state of one server and lets the user start a rescan. */
export function ScanPanel(props: {
  serverId: string;
  client: ApiClient;
  pollMs?: number;
  baseUrl?: string;
  /** Moves focus to this part once it is shown (administrators only). */
  focus?: AdminFocus;
  /** The search and the page of the hidden or deleted works. */
  find?: string;
  page?: number;
  /** The list of the information next to the videos. */
  view?: VideoView;
}) {
  const baseUrl = props.baseUrl ?? "";
  const { client, pollMs = 2000 } = props;
  const [status, setStatus] = useState<ScanStatus | null>(null);
  const [error, setError] = useState<unknown>(undefined);
  const [scanError, setScanError] = useState<unknown>();
  const [tick, setTick] = useState(0);
  const [explained, setExplained] = useState(true); // until OwnerPanel knows better
  const [registered, setRegistered] = useState(0);
  // The server refused what only administrators may do: what they saw is gone until a person
  // asks for it again, whatever the right turns out to be.
  const [denied, setDenied] = useState(false);
  const finished = useRef<string | null>(null);

  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    client.getScanStatus().then(
      (st) => {
        if (!live) return;
        setStatus(st);
        if (st.canDelete) offered.add("deleteSelection");
        setError(undefined);
        if (st.running) timer = setTimeout(() => setTick((n) => n + 1), pollMs);
      },
      (err: unknown) => live && setError(err),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick, pollMs]);

  const rescan = async (id?: string, confirmReplacement = false) => {
    setScanError(undefined);
    try {
      if (confirmReplacement) await client.startScan(id, true);
      else await client.startScan(id);
    } catch (err) {
      setScanError(err);
    }
    setTick((n) => n + 1);
  };

  // The reasons shown may be older than what OwnerPanel just saw.
  useEffect(() => {
    if (!explained) setTick((n) => n + 1);
  }, [explained]);

  const scanHeading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (props.focus === "scan" && status?.admin) {
      scanHeading.current?.scrollIntoView?.({ block: "start" });
      scanHeading.current?.focus();
    }
  }, [props.focus, status?.admin]);
  if (error instanceof ApiError && error.status === 401)
    return (
      <p class="muted">
        <a href={href({ name: "home" })}>ホームでトークンを入力</a>
        すると、走査の状態を確認できます。
      </p>
    );
  if (error !== undefined)
    return (
      <>
        <ErrorNote error={error} />
        {denied && (
          <button type="button" onClick={() => setTick((n) => n + 1)}>
            接続をもう一度確かめる
          </button>
        )}
      </>
    );
  if (!status) return <p class="muted">走査の状態を読み込み中…</p>;
  if (!status.running) finished.current = status.finishedAt;
  const parts: AdminFocus[] = ["mounts", "scan", "upload", "video-info", "hidden"];
  if (status.canDelete) parts.push("trash");
  const section = status.admin ? (props.focus ?? "mounts") : "scan";
  const away = hasList(section);
  const issues = status.pageEditIssues ?? [];
  // OwnerPanel explains the books of places that are stopped as a whole, if it can.
  const unfinished =
    explained && client instanceof HttpClient
      ? issues.filter((issue) => !["owner", "replaced", "tag"].includes(issue.kind))
      : issues;
  // Below the heading that opening a part scrolls to, or a small screen would hide it.
  const owner = status.admin && client instanceof HttpClient && (
    <OwnerPanel
      client={client}
      server={`${findServer(props.serverId)?.name ?? props.serverId}（${new URL(baseUrl || "/", document.baseURI).host}）`}
      detail={section === "mounts"}
      revision={`${finished.current} ${registered}`}
      held={issues.length - unfinished.length}
      onExplain={setExplained}
      onChange={() => setTick((n) => n + 1)}
    />
  );
  return (
    <div class="scan">
      <p>
        {status.running ? "走査中" : status.startedAt ? "走査済み" : "まだ走査していません"}
        {status.error && <span class="error">（失敗: {status.error}）</span>}
      </p>
      {status.admin ? (
        <>
          <p class="muted">管理者用トークンで接続しています。</p>
          <nav class="section-links" aria-label="ライブラリ管理">
            {parts.map((part) => (
              <a
                key={part}
                href={href({ name: "admin", server: props.serverId, focus: part })}
                aria-current={section === part ? "page" : undefined}
              >
                {
                  {
                    mounts: "置き場",
                    scan: "走査・進捗",
                    upload: "取り込み",
                    "video-info": "動画の情報",
                    hidden: "隠した作品",
                    trash: "ゴミ箱",
                  }[part]
                }
              </a>
            ))}
          </nav>
        </>
      ) : (
        <ViewerNote
          baseUrl={baseUrl}
          task={`${status.canScan === false ? "走査・" : ""}置き場の登録・漫画の取り込み`}
        />
      )}
      {unfinished.length > 0 && (
        <div class="notice" role="alert">
          <p>
            ページ編集の片付けが終わっていない本があります（{unfinished.length}
            冊）。その本のページ編集だけを止めています。残っているファイル（*.old
            など）は、消したり、上書きしたり、名前を変えたりしないでください。原因を直して viewer
            を再起動すると、自動でやり直します。それでも直らないときは、手順書（docs/page-edit.md
            の「片付けが終わらない本を直す」）に従ってください。
          </p>
          <ul>
            {unfinished.map((issue) => (
              <li key={issue.bookId}>
                {issue.title || "一覧にない本"}
                {issue.mount && `（${issue.mount}）`}: {issue.reason}
              </li>
            ))}
          </ul>
        </div>
      )}
      {scanError !== undefined && <ErrorNote error={scanError} />}
      {away && owner}
      {section === "hidden" && client instanceof HttpClient && (
        <HiddenWorks
          client={client}
          serverId={props.serverId}
          find={props.find ?? ""}
          page={props.page ?? 1}
        />
      )}
      {denied && (props.focus === "video-info" || section === "video-info") && (
        <Denied admin={status.admin} onOpen={() => setDenied(false)} />
      )}
      {section === "video-info" && !denied && client instanceof HttpClient && (
        <VideoReview
          client={client}
          onDenied={() => {
            setDenied(true);
            setTick((n) => n + 1);
          }}
          serverId={props.serverId}
          view={props.view ?? "same"}
          page={props.page ?? 1}
        />
      )}
      {section === "trash" &&
        client instanceof HttpClient &&
        (status.canDelete ? (
          <TrashWorks
            client={client}
            serverId={props.serverId}
            find={props.find ?? ""}
            page={props.page ?? 1}
          />
        ) : (
          <p>このサーバーには、ゴミ箱がつながっていません。</p>
        ))}
      <section hidden={section !== "scan" || (!status.admin && status.canScan === false)}>
        <h3 ref={scanHeading} tabIndex={-1}>
          走査・進捗
        </h3>
        {section === "scan" && owner}
        <dl class="scan-stats">
          {status.seen !== undefined && (
            <>
              <dt>見た冊数</dt>
              <dd>{status.seen}</dd>
              <dt>追加</dt>
              <dd>{status.added}</dd>
              <dt>更新</dt>
              <dd>{status.updated}</dd>
              <dt>削除</dt>
              <dd>{status.removed}</dd>
              <dt>失敗</dt>
              <dd>{status.failed}</dd>
            </>
          )}
          <dt>開始</dt>
          <dd>{formatTime(status.startedAt)}</dd>
          <dt>終了</dt>
          <dd>{formatTime(status.finishedAt)}</dd>
          <dt>{status.running ? "経過" : "かかった時間"}</dt>
          <dd>{formatDuration(status.durationMs)}</dd>
        </dl>
        {status.canScan !== false && (
          <button type="button" onClick={() => rescan()} disabled={status.running}>
            {status.startedAt ? "ライブラリを走査し直す" : "走査を開始"}
          </button>
        )}
        {status.canScan && !status.admin && status.error && (
          <button
            type="button"
            disabled={status.running}
            onClick={() => {
              if (
                window.confirm(
                  "接続先を確認しましたか？ 以前と同じ場所に作品がなくても、見つからない作品を一覧から削除します。",
                )
              )
                rescan(undefined, true);
            }}
          >
            一覧を作り直す
          </button>
        )}
        {status.admin && client instanceof HttpClient && <ComicInfoPanel client={client} />}
      </section>
      {status.admin && (
        <Mounts
          secure={secureConnection(baseUrl)}
          serverId={props.serverId}
          client={client}
          running={status.running}
          scan={rescan}
          focus={props.focus}
          owner={section === "scan" || away ? null : owner}
          onRegister={() => setRegistered((n) => n + 1)}
        />
      )}
    </div>
  );
}

/** Takes the place of what was closed, so that nobody waits for it. */
function Denied({ admin, onOpen }: { admin: boolean | undefined; onOpen: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => box.current?.focus(), []);
  return (
    <div class="notice" role="alert" tabIndex={-1} ref={box}>
      <p>
        サーバーが管理の操作を断ったので、動画の情報を閉じました。選んだ作品も消しました。
        <a href={href({ name: "settings" })}>設定</a>
        で、接続とトークンを確かめてください。
      </p>
      {admin && (
        <button type="button" onClick={onOpen}>
          動画の情報を開き直す
        </button>
      )}
    </div>
  );
}

function Mounts({
  focus,
  owner,
  onRegister,
  secure,
  serverId,
  client,
  running,
  scan,
}: {
  focus?: AdminFocus;
  owner: ComponentChildren;
  onRegister: () => void;
  secure: boolean;
  serverId: string;
  client: ApiClient;
  running: boolean;
  scan: (id: string, confirmReplacement?: boolean) => void;
}) {
  const [revision, refresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const state = useAsync(() => client.listMounts(), [client, revision], true);
  const { blocked, problem } = importProblem(client, secure, state.data);
  const heading = useRef<HTMLHeadingElement>(null);
  const uploadArea = useRef<HTMLElement>(null);
  // Apply each requested part once, and again whenever the URL asks for another.
  const focused = useRef<AdminFocus | undefined>(undefined);
  useEffect(() => {
    if (!focus) focused.current = undefined;
    if (focus === "scan" || hasList(focus)) {
      focused.current = undefined;
      return;
    }
    if (!focus || focused.current === focus || state.loading) return;
    focused.current = focus;
    const target = focus === "upload" ? uploadArea.current : heading.current;
    target?.scrollIntoView?.({ block: "start" });
    target?.focus();
  }, [focus, state.loading]);
  const register = async (id: string, enabled: boolean) => {
    setBusy(true);
    setError(undefined);
    try {
      await client.registerMount(id, enabled);
    } catch (err) {
      setError(err);
    } finally {
      refresh((n) => n + 1);
      onRegister();
      setBusy(false);
    }
  };
  return (
    // Hidden, not removed: an import goes on.
    <section hidden={hasList(focus)}>
      <div hidden={focus === "upload" || focus === "scan"}>
        <h3 ref={heading} tabIndex={-1}>
          置き場の管理
        </h3>
        <p class="muted">登録後に走査すると作品が並びます。登録を解除しても読書記録は残ります。</p>
        {focus !== "upload" && owner}
      </div>
      {state.error instanceof ApiError && state.error.status === 426 ? (
        <p>置き場の管理と取り込みには、接続先の HTTPS が必要です。</p>
      ) : (
        state.error !== undefined && <ErrorNote error={state.error} />
      )}
      {error !== undefined && <ErrorNote error={error} />}
      <section
        hidden={focus !== "upload"}
        ref={uploadArea}
        tabIndex={-1}
        aria-label="漫画の取り込み"
      >
        {focus === "upload" && owner}
        {blocked && <h3>漫画の取り込み</h3>}
        {problem && <p class="notice">{problem}</p>}
        {client.uploads && !blocked && (
          <Upload
            serverId={serverId}
            api={client.uploads}
            mounts={(state.data ?? []).filter((m) => m.enabled && m.writable)}
          />
        )}
      </section>
      <div hidden={focus === "scan" || focus === "upload"}>
        {state.data?.length === 0 && (
          <p class="muted">置き場の候補がありません。サーバーの設定を確認してください。</p>
        )}
        {state.data?.map((m) => (
          <div class="server-form" key={m.id}>
            <strong>
              {m.name}（{m.id}）
            </strong>
            <span>
              {m.enabled ? "登録済み" : "未登録"} ・ {m.writable ? "書き込み可" : "読み取り専用"}
            </span>
            <span>
              {m.freeBytes === null
                ? "空き容量を取得できません"
                : `空き ${(m.freeBytes / 2 ** 30).toLocaleString(undefined, { maximumFractionDigits: 2 })} GiB`}
            </span>
            <div class="actions">
              {m.enabled && (
                <button
                  type="button"
                  aria-label={`この置き場を走査 ${m.name}（${m.id}）`}
                  disabled={running || busy}
                  onClick={() => scan(m.id)}
                >
                  この置き場を走査
                </button>
              )}
              {m.enabled && (
                <details>
                  <summary>全作品を移動した場合</summary>
                  <button
                    type="button"
                    disabled={running || busy}
                    aria-label={`一覧を作り直す ${m.name}（${m.id}）`}
                    onClick={() => {
                      if (
                        window.confirm(
                          `${m.name}（${m.id}）の接続先を確認しましたか？ 以前と同じ場所に作品がなくても、見つからない作品を一覧から削除します。`,
                        )
                      )
                        scan(m.id, true);
                    }}
                  >
                    一覧を作り直す
                  </button>
                </details>
              )}
              {m.id !== "library" && (
                <button
                  type="button"
                  disabled={running || busy}
                  aria-label={`${m.enabled ? "登録を解除" : "登録"} ${m.name}（${m.id}）`}
                  onClick={() => register(m.id, !m.enabled)}
                >
                  {m.enabled ? "登録を解除" : "登録"}
                </button>
              )}
            </div>
          </div>
        ))}
        <button type="button" disabled={state.loading} onClick={() => refresh((n) => n + 1)}>
          空き容量を更新
        </button>
      </div>
    </section>
  );
}

/** Why importing cannot work here, if it cannot; `blocked` hides the form itself. */
function importProblem(client: ApiClient, secure: boolean, mounts: Mount[] | undefined) {
  if (!client.uploads)
    return { blocked: true, problem: "この接続先は漫画の取り込みに対応していません。" };
  if (!secure)
    return { blocked: true, problem: "取り込みには、画面と接続先を HTTPS にしてください。" };
  if (!globalThis.crypto?.subtle)
    return {
      blocked: true,
      problem: "この環境ではファイルを検証できないため、取り込みを使えません。",
    };
  if (mounts && !mounts.some((m) => m.enabled && m.writable))
    return {
      blocked: false,
      problem:
        "取り込み先がありません。サーバーの MMV_MOUNTS で書き込みを許可した漫画の置き場を用意し、下の一覧で「登録」を押してください。",
    };
  return { blocked: false, problem: "" };
}
