import { useEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type LibraryOwner } from "../api/types";
import { ErrorNote, useAsync } from "./common";
import "./owner.css";

type Place = LibraryOwner["places"][number];

const day = (iso: string) => new Date(iso).toLocaleDateString();
const time = (iso: string | null) => (iso ? new Date(iso).toLocaleString() : "分かりません");

/** Edits go on in these places. The rest needs something from the administrator. */
const usual = (p: Place) => ["own", "unsure", "waiting"].includes(p.state);

function describe(p: Place, all: Place[]): string {
  switch (p.state) {
    case "own": {
      const made = p.placed && p.since && day(p.since) === day(new Date().toISOString());
      const since = p.since ? `${day(p.since)} から` : "";
      return `${since}この DB が使っています。${made ? "印がなかったので、置きました。" : ""}`;
    }
    case "unsure":
      return "今の DB の置き場では、写しの DB を見分けられません。DB は、サーバーと同じ機械の、普通のディスクに置くのを勧めます。";
    case "waiting": {
      const unclear = all.filter((q) => !usual(q)).map((q) => q.name);
      return `まだ守られていません。${unclear.length ? `確かめられない置き場（${unclear.join("、")}）を直すか、設定から外す` : "すべての置き場を確かめられる"}と、印を置きます。`;
    }
    case "other":
      return `${p.since ? `${day(p.since)} から` : ""}別の DB が使っています。`;
    case "broken":
      return "印が壊れています。";
    case "newer":
      return "新しい版の viewer が書いた印です。新しい版で起動するか、置き場にある .mmv-owner を手で消してください。";
    case "unreadable":
      return "印を読めません。サーバーが読めるように .mmv-owner の権限を直すか、.mmv-owner を置き場から手で消してください。";
    case "unreachable":
      return "置き場が見えません。つながっているか確かめてください。";
    case "changed":
      return "登録したときと違うフォルダーです。外付けのディスクなどがつながっているか確かめてください。";
    case "unwritable":
      return "置き場の一番上のフォルダーに、サーバーが書き込めません。下のフォルダーだけでなく、一番上にも書き込めるようにしてください（権限と空き容量を確かめてください）。";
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
  /** Also list the places where all is well. */
  detail: boolean;
  /** Called after this database became the one in use. */
  onChange: () => void;
}) {
  const { client } = props;
  const [asked, ask] = useState(0);
  const { data, error, loading } = useAsync(() => client.libraryOwner(), [client, asked], true);
  const [confirming, confirm] = useState(false);
  // Earlier servers have no tags, and Mounts explains a missing HTTPS.
  if (error instanceof ApiError && [404, 426].includes(error.status)) return null;
  if (error !== undefined) return <ErrorNote error={error} />;
  if (!data) return null;
  const again = (
    <button type="button" disabled={loading} onClick={() => ask((n) => n + 1)}>
      もう一度確かめる
    </button>
  );
  if (data.state === "replaced")
    return (
      <div class="notice owner-notice" role="alert">
        <p>
          <strong>ページの編集と取り込みを止めています</strong>
        </p>
        <p>DB のファイルが入れ替わりました。サーバーを起動し直してください。</p>
      </div>
    );
  const stopped = data.state !== "ok";
  const trouble = data.places.filter((p) => !usual(p));
  const since = data.places.find((p) => p.state === "other")?.since;
  const places = (list: Place[]) => (
    <ul class="owner-places">
      {list.map((p) => (
        <li key={p.id}>
          {p.name}: {describe(p, data.places)}
        </li>
      ))}
    </ul>
  );
  return (
    <>
      {(stopped || trouble.length > 0) && (
        <div class="notice owner-notice" role="alert">
          <p>
            <strong>
              {stopped
                ? "ページの編集と取り込みを止めています"
                : "一部の置き場で、ページの編集と取り込みを止めています"}
            </strong>
          </p>
          {stopped && (
            <p>
              本の置き場は、{since ? `${day(since)} から` : ""}別の DB が使っています。今の DB
              は、控えや写しかもしれません。読むことと、進み具合やタグの記録はできます。
            </p>
          )}
          {trouble.length > 0 && places(trouble)}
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
          <div class="actions">
            {data.token && (
              <button type="button" disabled={loading} onClick={() => confirm(true)}>
                この DB を本番で使う…
              </button>
            )}
            {again}
          </div>
        </div>
      )}
      {props.detail && data.places.some(usual) && (
        <section aria-label="本の置き場を使っている DB">
          {places(data.places.filter(usual))}
        </section>
      )}
      {confirming && data.token && (
        <Confirm
          client={client}
          report={data}
          token={data.token}
          onClose={(changed) => {
            confirm(false);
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
  report: LibraryOwner;
  token: string;
  onClose: (changed: boolean) => void;
}) {
  const { report } = props;
  const dialog = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const stop = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    dialog.current?.showModal();
    stop.current?.focus(); // Enter must not decide this
  }, []);
  const edited = (report.mismatched ?? 0) > 0;
  const trash = (report.unknownTrash ?? 0) > 0;
  const uncounted = report.mismatched === null || report.unknownTrash === null;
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
    >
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
      <h3>試すためではなく、これからこの DB を本番で使いますか。</h3>
      <p>続けると:</p>
      <ul>
        {report.unfinished > 0 && (
          <li>編集の途中だった {report.unfinished} 冊を、この DB の記録に合わせます。</li>
        )}
        <li>今まで使っていた DB は、本を変えられなくなります。</li>
      </ul>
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
