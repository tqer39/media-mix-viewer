import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type LibraryOwner } from "../api/types";
import { ErrorNote, useAsync } from "./common";
import "./owner.css";

type Place = LibraryOwner["places"][number];

const day = (iso: string) => new Date(iso).toLocaleDateString();
const time = (iso: string | null) => (iso ? new Date(iso).toLocaleString() : "分かりません");

/** Edits go on in these places. The rest needs something from the administrator. */
const usual = (p: Place) => ["own", "unsure", "waiting"].includes(p.state);
/** Taking over ends these. */
const asks = (p: Place) => ["other", "broken"].includes(p.state);

const names = (list: Place[]) => list.map((p) => p.name).join("、");

const maybeOther =
  "別の DB が使っているかもしれません。写しや試しのサーバーなら、何もしないでください。";

/**
 * None of these may suggest removing the tag. The next server that looks would own the
 * place without being asked, and that may be the copy this is read on.
 */
function describe(p: Place, all: Place[], canTake: boolean): string {
  switch (p.state) {
    case "own": {
      const made = p.placed && p.since && day(p.since) === day(new Date().toISOString());
      const since = p.since ? `${day(p.since)} から` : "";
      return `${since}この DB が使っています。${made ? "印がなかったので、置きました。" : ""}`;
    }
    case "unsure":
      return "今の DB の置き場では、写しの DB を見分けられません。DB は、サーバーと同じ機械の、普通のディスクに置くのを勧めます。";
    case "waiting": {
      // Without the other places this one would go to whoever looks first.
      if (all.some((q) => q.state === "other"))
        return "まだ守られていません。別の DB が使っている置き場がある間は、印を置きません。";
      const unclear = all.filter((q) => !usual(q));
      return `まだ守られていません。${unclear.length ? `確かめられない置き場（${names(unclear)}）を直す` : "すべての置き場を確かめられる"}と、印を置きます。`;
    }
    case "other":
      return `${p.since ? `${day(p.since)} から` : ""}別の DB が使っています。`;
    case "broken":
      return `印が壊れています。${maybeOther}この DB が本番のものなら、${canTake ? "下の「この DB を本番で使う」で書き直せます。" : "ほかの置き場を直すと、書き直せるようになります。"}`;
    case "newer":
      return `新しい版の viewer が書いた印です。${maybeOther}本番のサーバーなら、新しい版で開いてください。`;
    case "unreadable":
      return `印を読めません。${maybeOther}本番のサーバーなら、.mmv-owner をサーバーが読めるように権限を直してください。.mmv-owner という名前のフォルダーができているときは、README の「写した DB で本を変えないための印」を見てください。`;
    case "unreachable":
      return "置き場が見えません。つながっているか確かめてください。";
    case "changed":
      return "登録したときと違うフォルダーです。外付けのディスクなどがつながっているか確かめてください。本当に作品を移したのなら、「置き場」の「全作品を移動した場合」で一覧を作り直してください。";
    case "unwritable":
      return "置き場の一番上のフォルダーに、サーバーが書き込めません。写しや試しのサーバーでなければ、下のフォルダーだけでなく、一番上にも書き込めるようにしてください（権限と空き容量を確かめてください）。";
    default:
      return "印を確かめられません。";
  }
}

/** Zero proves nothing: a scan of an earlier start hides the difference. */
function mismatch(n: number | null): string {
  if (n === null) return "数えられませんでした";
  return n > 0 ? `${n} 冊` : "この起動では見つかりませんでした。安全とは限りません";
}

/** What an administrator must do if the books belong to another database. */
export function OwnerPanel(props: {
  client: HttpClient;
  /** Which connection this is about, for the question. */
  server: string;
  /** Also list the places where all is well. */
  detail: boolean;
  /** Compared again whenever this changes. */
  revision?: string;
  /** Books with an unfinished edit that only this notice speaks of. */
  held?: number;
  /** Told whether the notice is there. */
  onExplain?: (explained: boolean) => void;
  /** Called after this database became the one in use. */
  onChange: () => void;
}) {
  const { client, onExplain, held = 0 } = props;
  const [asked, ask] = useState(0);
  const { data, error, loading } = useAsync(
    () => client.libraryOwner(),
    [client, asked, props.revision],
    true,
  );
  // What the person was shown: a later answer must not change the question.
  const [question, setQuestion] = useState<LibraryOwner>();
  const [said, say] = useState<"took" | "checked">();
  const notice = useRef<HTMLDivElement>(null);
  const word = useRef<HTMLParagraphElement>(null);

  // Earlier servers have no tags, and Mounts explains a missing HTTPS.
  const silent = error instanceof ApiError && [404, 426].includes(error.status);
  const trouble = data?.places.filter((p) => !usual(p)) ?? [];
  const stopped = !!data && data.state !== "ok";
  const explained = !silent && (stopped || trouble.length > 0);
  useEffect(() => {
    if (!loading) onExplain?.(explained);
  }, [loading, explained, onExplain]);
  useEffect(() => {
    // The button that was pressed may be gone, and the focus with it.
    if (!said || loading || question || document.activeElement !== document.body) return;
    (word.current ?? notice.current)?.focus();
  }, [said, loading, question]);

  if (silent) return null;
  const again = (
    // Not disabled while it loads: that would drop the focus.
    <button
      type="button"
      onClick={(e) => {
        e.currentTarget.focus(); // Safari does not
        say("checked");
        ask((n) => n + 1);
      }}
    >
      {loading ? "確かめています…" : "もう一度確かめる"}
    </button>
  );
  const failed = error !== undefined && (
    <>
      <ErrorNote error={error} />
      {data && <p>前に確かめたときの表示です。</p>}
    </>
  );
  if (!data)
    return failed ? (
      <div ref={notice} tabIndex={-1}>
        {failed}
        {again}
      </div>
    ) : null;
  const replaced = data.state === "replaced";
  const all = stopped || trouble.length === data.places.length;
  const since = data.places.find((p) => p.state === "other")?.since;
  const places = (list: Place[]) => (
    <ul class="owner-places">
      {list.map((p) => (
        <li key={p.id}>
          {p.name}: {describe(p, data.places, !!data.token)}
        </li>
      ))}
    </ul>
  );
  const message =
    said === "took" && (loading || failed || !stopped)
      ? "この DB を本番で使うようにしました。"
      : said === "checked" && !loading && !failed && !explained
        ? "確かめました。止まっている置き場はありません。"
        : "";
  return (
    <>
      {message && (
        <p ref={word} role="status" tabIndex={-1}>
          {message}
        </p>
      )}
      {explained ? (
        <div class="notice owner-notice" role="alert" ref={notice} tabIndex={-1}>
          <p>
            <strong>
              {all
                ? "ページの編集と取り込みを止めています"
                : "一部の置き場で、ページの編集と取り込みを止めています"}
            </strong>
          </p>
          {replaced && <p>DB のファイルが入れ替わりました。サーバーを起動し直してください。</p>}
          {stopped && !replaced && (
            <p>
              本の置き場は、{since ? `${day(since)} から` : ""}別の DB が使っています。今の DB
              は、控えや写しかもしれません。読むことと、進み具合やタグの記録はできます。
            </p>
          )}
          {!replaced && trouble.length > 0 && places(trouble)}
          {held > 0 && (
            <p>
              編集の途中の本が {held} 冊あります。残っているファイル（*.old
              など）は、消したり、上書きしたり、名前を変えたりしないでください。
            </p>
          )}
          {data.token && (
            <dl>
              <dt>この DB で最後に読んだ日時</dt>
              <dd>{data.lastRead ? time(data.lastRead) : "記録がありません"}</dd>
              <dt>本の置き場で最後に変わった日時</dt>
              <dd>{time(data.lastChanged)}</dd>
              <dt>この DB の記録と合わない本</dt>
              <dd>{mismatch(data.mismatched)}</dd>
              <dt>この DB が知らない、ゴミ箱のファイル</dt>
              <dd>
                {data.unknownTrash === null ? "数えられませんでした" : `${data.unknownTrash} 個`}
                {!!data.unknownTrash && "（前の版の残りのこともあります）"}
              </dd>
            </dl>
          )}
          {/* Next to the button: on a phone the top is out of sight from there. */}
          {failed}
          <div class="actions">
            {data.token && (
              <button
                type="button"
                aria-haspopup="dialog"
                onClick={(e) => {
                  // Safari does not focus a clicked button; the dialog gives the focus back.
                  e.currentTarget.focus();
                  setQuestion(data);
                }}
              >
                この DB を本番で使う…
              </button>
            )}
            {again}
          </div>
        </div>
      ) : (
        failed && (
          <div ref={notice} tabIndex={-1}>
            {failed}
            {again}
          </div>
        )
      )}
      {props.detail && !replaced && data.places.some(usual) && (
        <section aria-label="本の置き場を使っている DB">
          {places(data.places.filter(usual))}
        </section>
      )}
      {question?.token && (
        <Confirm
          client={client}
          server={props.server}
          report={question}
          token={question.token}
          onClose={(changed) => {
            setQuestion(undefined);
            say(changed ? "took" : undefined);
            ask((n) => n + 1);
            if (changed) props.onChange();
          }}
        />
      )}
    </>
  );
}

function Confirm(props: {
  client: HttpClient;
  server: string;
  report: LibraryOwner;
  token: string;
  onClose: (changed: boolean) => void;
}) {
  const { report } = props;
  const dialog = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const stop = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const d = dialog.current;
    const opener = document.activeElement;
    d?.showModal();
    // Right away: the browser puts it on the first button, and Enter must not decide this.
    stop.current?.focus();
    return () => {
      // The page is inert until the dialog is closed, not only removed.
      if (typeof d?.close === "function") d.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  useEffect(() => {
    if (!busy) stop.current?.focus(); // again after a failure
  }, [busy]);
  const edited = (report.mismatched ?? 0) > 0;
  const trash = (report.unknownTrash ?? 0) > 0;
  const uncounted = report.mismatched === null || report.unknownTrash === null;
  const left = report.places.filter((p) => !usual(p) && !asks(p));
  const submit = async () => {
    setBusy(true);
    setProblem("");
    try {
      await props.client.takeOverLibrary(props.token);
      props.onClose(true);
    } catch (e) {
      setProblem(takeOverProblem(e));
      setBusy(false);
    }
  };
  return (
    <dialog
      ref={dialog}
      class="owner-confirm"
      aria-label="この DB を本番で使う"
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) props.onClose(false);
      }}
      // Browsers close it without asking when Esc is pressed again and again. The
      // answer is still to come then, so it has to stay.
      onClose={(e) => {
        const d = e.currentTarget;
        if (!d.isConnected || d.open) return;
        if (busy) d.showModal();
        else props.onClose(false);
      }}
    >
      <p class="owner-server">接続先: {props.server}</p>
      {(edited || trash || uncounted) && (
        <p class="notice">
          ⚠{" "}
          {edited
            ? "別の DB で編集した跡があります。"
            : trash
              ? "ゴミ箱に、この DB が知らないファイルがあります。別の DB で編集した跡か、前の版の残りです。"
              : "別の DB で編集した跡がないか、確かめられませんでした。"}
          控えから戻したのでなければ、やめてください。
        </p>
      )}
      {left.length > 0 && (
        <p class="notice">
          確かめられない置き場（{names(left)}
          ）は、切り替わりません。先に直してください。このまま続けると、後で使えるようになったときに、またすべての置き場が止まることがあります。
        </p>
      )}
      <h3>試すためではなく、これからこの DB を本番で使いますか。</h3>
      <p>続けると:</p>
      <ul>
        {report.unfinished > 0 && (
          <li>編集の途中だった {report.unfinished} 冊を、この DB の記録に合わせます。</li>
        )}
        <li>今まで使っていた DB は、本を変えられなくなります。</li>
      </ul>
      {busy && <p role="status">切り替えています…</p>}
      {problem && <p role="alert">{problem}</p>}
      <div class="actions">
        <button type="button" disabled={busy} onClick={() => void submit()}>
          本番で使う
        </button>
        <button ref={stop} type="button" disabled={busy} onClick={() => props.onClose(false)}>
          やめる
        </button>
      </div>
    </dialog>
  );
}

function takeOverProblem(e: unknown): string {
  if (!(e instanceof ApiError)) return "通信に失敗しました。もう一度確かめてください。";
  if (e.status !== 409) return `サーバーからエラーが返りました（HTTP ${e.status}）。`;
  switch (e.message) {
    case "scan running":
      return "走査中です。終わってから、もう一度押してください。";
    case "library tags changed":
      return "確かめている間に、置き場の状態が変わりました。「やめる」を押して、もう一度確かめてください。";
    default:
      return e.message; // the server says what to do
  }
}
