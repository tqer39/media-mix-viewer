// Hides the chosen works from every screen, for administrators. No file is touched, and the
// news that follows offers to take it back. Many volumes at once are asked about first.
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type HidePreview } from "../api/types";
import { booksChanged } from "../groupChanges";
import { currentMedia } from "../media";
import { useRange } from "../range";
import type { Route } from "../router";
import {
  type ChosenWorks,
  chosenByServer,
  clearSelection,
  currentSelection,
  dropFromSelection,
} from "../selection";
import { clientFor, type ServerConfig } from "../servers";
import { useShortcut } from "../shortcuts";
import { type Note, stays, useCloseOnMove } from "./BulkGroups";

/** From this many volumes on, or for books without a folder, a question comes first. */
const ASK_FROM = 20;
/** The screens that list works. The bar is on others too, for a choice made here. */
export const LISTS: Route["name"][] = ["home", "manga", "series"];

/** Said of this attempt only: an earlier one, whose answer was lost, may have hidden them. */
const NOTHING = "今回は何も隠していません。";

const volumes = (n: number) => `${n.toLocaleString()} 冊`;
const editing = (n?: number) =>
  `ページの編集が終わっていない本が${n ? ` ${volumes(n)}` : ""}あります。隠せません。`;

/** Why an administrator's request was turned down, or undefined if the answer does not tell. */
export function refused(error: unknown): string | undefined {
  if (!(error instanceof ApiError) || error.status >= 500) return undefined;
  const why: Record<number, string> = {
    400: "作品が多すぎます。一度に扱えるのは 1,000 件、シリーズの中の巻も合わせて 5,000 冊までです。",
    401: "管理者トークンが必要です。",
    403: "管理者トークンが必要です。",
    404: "このサーバーの版は、作品を隠す操作に対応していません。",
    426: "作品を隠す・戻すには、接続先の HTTPS が必要です。",
  };
  return why[error.status] ?? `サーバーが断りました（HTTP ${error.status}）。`;
}

/** What is no longer as it was when a question about a choice was asked, if anything. */
export function movedOn(keys: ReadonlySet<string>, server: ServerConfig, onList: boolean) {
  const now = currentSelection();
  if (!stays(server)) return "接続先";
  if (now.size !== keys.size || [...now].some((key) => !keys.has(key))) return "選択";
  return onList ? undefined : "画面";
}

interface Question {
  /** The choice this is about. */
  keys: ReadonlySet<string>;
  works: ChosenWorks;
  preview: HidePreview;
}

export function useHide(props: {
  /** The chosen works whose server takes changes from this device. */
  admins: ChosenWorks[];
  route: Route | undefined;
  busy: boolean;
  say: (note: Note | undefined) => void;
  /** Called before the focused button may go away. */
  holdFocus: (next?: string) => void;
}) {
  const { admins, route, busy, say, holdFocus } = props;
  const [question, setQuestion] = useState<Question>();
  // Set at once, unlike the state: a second press can come before the next drawing.
  const running = useRef(false);
  const range = useRange();
  const listed = !!route && LISTS.includes(route.name);
  const available = listed && admins.length > 0;
  // For what goes on after an answer.
  const onList = useRef(listed);
  onList.current = listed;
  useLayoutEffect(() => {
    if (!available) setQuestion(undefined);
  }, [available]);
  useCloseOnMove(!!question, () => setQuestion(undefined));

  /**
   * False, with the reason told, if what was asked about is no longer what is on screen.
   * Nobody would expect works to be hidden that they have just unchosen.
   */
  function still({ keys, works: { server } }: Omit<Question, "preview">) {
    const what = movedOn(keys, server, onList.current);
    if (!what) return true;
    setQuestion(undefined);
    say({
      server,
      state: "failed",
      text: `${what}が変わったため、${NOTHING}`,
      untilNext: true,
    });
    return false;
  }

  async function start() {
    const keys = currentSelection();
    const chosen = chosenByServer(keys);
    const works = chosen[0];
    const client = works && clientFor(works.server);
    if (!works || busy || running.current) return;
    const { server } = works;
    if (chosen.length > 1) {
      say({ server, state: "failed", text: "接続先を1つに絞ってください。" });
      return;
    }
    if (!(client instanceof HttpClient)) return;
    running.current = true;
    say({ server, state: "busy", text: "確かめています…" });
    try {
      const preview = await client.previewHide(works.items);
      if (!still({ keys, works })) return;
      if (preview.missing.length > 0) {
        holdFocus();
        dropFromSelection({ server, items: preview.missing });
        const count = preview.missing.length.toLocaleString();
        say({
          server,
          state: "failed",
          text: `選んだ作品のうち ${count} 件は、もう一覧にないため選択から外しました。前の操作で隠れたのなら、管理の「隠した作品」から戻せます。${NOTHING}`,
          untilNext: true,
        });
        booksChanged();
      } else if (preview.editing > 0)
        say({ server, state: "failed", text: editing(preview.editing) });
      else if (preview.books >= ASK_FROM || preview.folderless) {
        say(undefined);
        setQuestion({ keys, works, preview });
      } else await hide({ keys, works, preview });
    } catch (e) {
      if (!still({ keys, works })) return;
      const why = refused(e) ?? "確かめられませんでした。通信状態を確認してください。";
      say({ server, state: "failed", text: `${why}${NOTHING}` });
    } finally {
      running.current = false;
    }
  }

  async function hide(asked: Question) {
    const { works, preview } = asked;
    const { server, items } = works;
    if (!still(asked)) return;
    const client = clientFor(server);
    if (!(client instanceof HttpClient)) return;
    setQuestion(undefined);
    say({ server, state: "busy", text: "隠しています…" });
    try {
      const { batch, books } = await client.hideBooks(items, preview.revision);
      // On the text: Enter pressed once more must neither close the news nor undo.
      holdFocus(".selection-note > span");
      dropFromSelection(works);
      say({
        server,
        state: "done",
        text: `${volumes(books)}を隠しました。`,
        untilNext: true,
        undo: stays(server) ? () => void restore(works, batch) : undefined,
      });
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        if (e.code === "editing") {
          say({ server, state: "failed", text: editing() });
          return;
        }
        holdFocus();
        clearSelection();
        say({
          server,
          state: "failed",
          text: "一覧が変わりました。もう一度選んでください。今回は何も隠していません。",
          untilNext: true,
        });
      } else {
        const why = refused(e);
        say({
          server,
          state: "failed",
          text: why
            ? `${why}${NOTHING}`
            : !stays(server)
              ? "接続先が変わったため、隠せたか分かりません。前の接続先の「隠した作品」で確かめてください。"
              : "隠せたか分かりません。一覧から消えていれば、管理の「隠した作品」から戻せます。",
        });
      }
    }
    booksChanged();
  }

  async function restore(works: ChosenWorks, batch: string) {
    const { server } = works;
    const client = clientFor(server);
    // The number of the operation means nothing to another server, or worse on a copy.
    if (!(client instanceof HttpClient) || !stays(server)) return;
    const again = () => void restore(works, batch);
    // The button stays, so that it keeps the focus.
    say({ server, state: "busy", text: "元に戻しています…", undo: again });
    let next: Note;
    try {
      const restored = await client.restoreHidden({ batch });
      next = {
        server,
        state: "done",
        text: restored > 0 ? `${volumes(restored)}を戻しました。` : "もう戻っています。",
        untilNext: true,
      };
    } catch (e) {
      const moved = !stays(server);
      next = {
        server,
        state: "failed",
        text: moved
          ? "接続先が変わったため、元に戻せたか分かりません。前の接続先の「隠した作品」で確かめてください。"
          : (refused(e) ??
            "元に戻せたか分かりません。通信状態を確認して、もう一度「元に戻す」を押してください。"),
        undo: moved ? undefined : again,
      };
    }
    holdFocus();
    say(next);
    booksChanged();
  }

  useShortcut(
    "hideSelection",
    (e) => {
      // A key held since before there was a choice.
      if (e.repeat) return false;
      // The list of audio and video is in front: Esc closes that first, too.
      if (currentMedia()) return false;
      void start();
    },
    { enabled: available && !range.picking },
  );
  return {
    button: available && (
      <button
        type="button"
        aria-label="選んだ作品を隠す"
        aria-keyshortcuts="H"
        aria-disabled={busy || undefined}
        onClick={(e) => {
          // Safari does not focus a clicked button; the question gives the focus back.
          e.currentTarget.focus();
          void start();
        }}
      >
        隠す
      </button>
    ),
    question: question && (
      <Ask
        preview={question.preview}
        onClose={() => setQuestion(undefined)}
        onHide={() => void hide(question)}
      />
    ),
  };
}

function Ask(props: { preview: HidePreview; onClose: () => void; onHide: () => void }) {
  const { books, series, folderless } = props.preview;
  const dialog = useRef<HTMLDialogElement>(null);
  const no = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const d = dialog.current;
    const opener = document.activeElement;
    if (d && typeof d.showModal === "function") d.showModal();
    else d?.setAttribute("open", "");
    no.current?.focus();
    return () => {
      // The page is inert until the dialog is closed, not only removed.
      if (d && typeof d.close === "function") d.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={dialog}
      class="bulk"
      aria-labelledby="hide-title"
      aria-describedby="hide-what"
      onCancel={(e) => {
        e.preventDefault();
        props.onClose();
      }}
      // Browsers may close it without asking when Esc is pressed again.
      onClose={(e) => e.currentTarget.isConnected && !e.currentTarget.open && props.onClose()}
    >
      <header>
        <h2 id="hide-title">{volumes(books)}を隠しますか？</h2>
      </header>
      <div id="hide-what">
        <p>
          {series.toLocaleString()}{" "}
          シリーズの中の巻です。閲覧する人にも管理者にも、一覧や検索に出なくなります。ファイルには触りません。管理の「隠した作品」から、いつでも戻せます。
        </p>
        {folderless && (
          <p>
            フォルダーに入っていない本を集めたシリーズを選んでいます。関係のない作品も、一緒に隠れます。
          </p>
        )}
      </div>
      <div class="bulk-choices">
        <button type="button" ref={no} onClick={props.onClose}>
          やめる
        </button>
        <button type="button" class="primary" onClick={props.onHide}>
          {volumes(books)}を隠す
        </button>
      </div>
    </dialog>
  );
}
