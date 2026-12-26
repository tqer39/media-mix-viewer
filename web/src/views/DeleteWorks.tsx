// Moves the files of the chosen works to the trash, for administrators of a server with a
// mover. Always asked about first. Unlike hiding, this changes what other programs see.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type TrashPreview } from "../api/types";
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
import { clientFor } from "../servers";
import { useShortcut } from "../shortcuts";
import { carryOut, fileSize, outcome, pace, turnedDown } from "../trash";
import { type Note, stays, useCloseOnMove } from "./BulkGroups";
import { LISTS, movedOn } from "./HideWorks";

/** From this many volumes on, or for books without a folder, their number has to be typed. */
const TYPE_FROM = 20;
/** From this many in the trash on, the room that is left is told. */
const TELL_ROOM_FROM = 900;
const NARROW = "(max-width: 700px)";

const NOTHING = "今回は何も削除していません。";
const volumes = (n: number) => `${n.toLocaleString()} 冊`;

/** Why these works cannot be deleted, as the server would say. */
function obstacle(p: TrashPreview): string | undefined {
  if (p.blocked) return `${p.blocked}。`;
  if (p.elsewhere > 0)
    return `選んだ作品のうち ${volumes(p.elsewhere)}は、削除できない置き場にあります。隠すことはできます。`;
  if (p.books > p.limit)
    return `一度に削除できるのは ${volumes(p.limit)}までです（選んだのは ${volumes(p.books)}）。`;
  if (p.inTrash >= p.totalLimit)
    return `ゴミ箱がいっぱいです（${volumes(p.totalLimit)}）。空けるには、管理の「ゴミ箱」から戻してください。`;
  if (p.left === 0) return "24時間に移せる冊数に達しています。";
  if (p.books > p.left) return `今、ゴミ箱に移せるのは、あと ${volumes(p.left)}です。`;
  return undefined;
}

interface Question {
  /** The choice this is about. */
  keys: ReadonlySet<string>;
  works: ChosenWorks;
  preview: TrashPreview;
}

export function useDelete(props: {
  /** The chosen works whose server lets this device delete. */
  deleters: ChosenWorks[];
  route: Route | undefined;
  busy: boolean;
  say: (note: Note | undefined) => void;
  /** Called before the focused button may go away. */
  holdFocus: (next?: string) => void;
}) {
  const { deleters, route, busy, say, holdFocus } = props;
  const [question, setQuestion] = useState<Question>();
  const [more, setMore] = useState(false);
  const running = useRef(false);
  const range = useRange();
  const narrow = useNarrow();
  const listed = !!route && LISTS.includes(route.name);
  const available = listed && deleters.length > 0;
  const onList = useRef(listed);
  onList.current = listed;
  useLayoutEffect(() => {
    if (available) return;
    setQuestion(undefined);
    setMore(false);
  }, [available]);
  useCloseOnMove(!!question, () => setQuestion(undefined));

  /** False, with the reason told, if what was asked about is no longer what is on screen. */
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
    if (!works || busy || running.current || question) return;
    const { server } = works;
    if (chosen.length > 1) {
      say({ server, state: "failed", text: "接続先を1つに絞ってください。" });
      return;
    }
    if (!(client instanceof HttpClient)) return;
    running.current = true;
    say({ server, state: "busy", text: "確かめています…" });
    try {
      const preview = await client.previewTrash(works.items);
      if (!still({ keys, works })) return;
      const why = obstacle(preview);
      if (preview.missing.length > 0) {
        holdFocus();
        dropFromSelection({ server, items: preview.missing });
        say({
          server,
          state: "failed",
          text: `選んだ作品のうち ${preview.missing.length.toLocaleString()} 件は、もう一覧にないため選択から外しました。前の操作で移ったのなら、管理の「ゴミ箱」から戻せます。${NOTHING}`,
          untilNext: true,
        });
        booksChanged();
      } else if (why) say({ server, state: "failed", text: `${why}${NOTHING}` });
      else {
        say(undefined);
        setQuestion({ keys, works, preview });
      }
    } catch (e) {
      if (!still({ keys, works })) return;
      const why = turnedDown(e) ?? "確かめられませんでした。通信状態を確認してください。";
      say({ server, state: "failed", text: `${why}${NOTHING}` });
    } finally {
      running.current = false;
    }
  }

  async function remove(asked: Question) {
    const { works, preview } = asked;
    const { server, items } = works;
    if (running.current || !still(asked)) return;
    const client = clientFor(server);
    if (!(client instanceof HttpClient)) return;
    running.current = true;
    setQuestion(undefined);
    const tell = (text: string) => say({ server, state: "busy", text });
    tell("ゴミ箱へ移しています…");
    try {
      const op = await carryOut(
        client,
        () => client.trashBooks(items, preview.revision, preview.batch),
        tell,
        () => stays(server),
        preview.batch,
      );
      const all = op.total > 0 && op.done === op.total;
      holdFocus(".selection-note > span");
      if (all) dropFromSelection(works);
      else {
        // What is still there stays chosen, to be tried again.
        const now = await client.previewTrash(items).catch(() => undefined);
        if (now) dropFromSelection({ server, items: now.missing });
      }
      say({
        server,
        state: all ? "done" : "failed",
        text: outcome(op),
        untilNext: all,
        undo: op.done > 0 && stays(server) ? () => void restore(works, op.batch) : undefined,
      });
    } catch (e) {
      const changed = e instanceof ApiError && e.status === 409 && !e.code;
      if (changed) {
        holdFocus();
        clearSelection();
      }
      const why = changed ? "一覧が変わりました。もう一度選んでください。" : turnedDown(e);
      // The same request came before, and may have moved them.
      const used = e instanceof ApiError && e.code === "used";
      say({
        server,
        state: "failed",
        text: why
          ? `${why}${used ? "" : NOTHING}`
          : !stays(server)
            ? "接続先が変わったため、移せたか分かりません。前の接続先の「ゴミ箱」で確かめてください。"
            : "移せたか分かりません。つながったら、管理の「ゴミ箱」で確かめてください。",
        untilNext: changed,
      });
    } finally {
      running.current = false;
    }
    booksChanged();
  }

  async function restore(works: ChosenWorks, batch: string) {
    const { server } = works;
    const client = clientFor(server);
    if (!(client instanceof HttpClient) || !stays(server) || running.current) return;
    running.current = true;
    const again = () => void restore(works, batch);
    // The button stays, so that it keeps the focus.
    const tell = (text: string) => say({ server, state: "busy", text, undo: again });
    tell("元の場所へ戻しています…");
    let next: Note;
    try {
      const op = await carryOut(
        client,
        () => client.restoreTrash({ batch }),
        tell,
        () => stays(server),
      );
      const all = op.done === op.total;
      next = {
        server,
        state: all ? "done" : "failed",
        text: outcome(op),
        untilNext: all,
        undo: all ? undefined : again,
      };
    } catch (e) {
      const moved = !stays(server);
      const gone = e instanceof ApiError && e.code === "gone";
      next = {
        server,
        state: gone ? "done" : "failed",
        text: gone
          ? "もうゴミ箱にはありません。"
          : moved
            ? "接続先が変わったため、戻せたか分かりません。前の接続先の「ゴミ箱」で確かめてください。"
            : (turnedDown(e) ??
              "戻せたか分かりません。通信状態を確認して、もう一度「元に戻す」を押してください。"),
        undo: gone || moved ? undefined : again,
      };
    } finally {
      running.current = false;
    }
    holdFocus();
    say(next);
    booksChanged();
  }

  useShortcut(
    "deleteSelection",
    (e) => {
      if (e.repeat) return false;
      if (currentMedia()) return false;
      void start();
    },
    { enabled: available && !range.picking },
  );
  useShortcut("back", () => setMore(false), { enabled: more && !range.picking, priority: -5 });
  const button = (
    <button
      type="button"
      aria-label="選んだ作品をゴミ箱へ移す"
      aria-haspopup="dialog"
      aria-keyshortcuts="Delete D"
      aria-disabled={busy || undefined}
      onClick={(e) => {
        // Safari does not focus a clicked button; the question gives the focus back.
        e.currentTarget.focus();
        void start();
      }}
    >
      削除…
    </button>
  );
  return {
    button: available && (
      <span class="selection-delete">
        {narrow ? (
          <>
            <button
              type="button"
              aria-label="ほかの操作"
              aria-expanded={more}
              onClick={() => setMore(!more)}
            >
              その他
            </button>
            {more && button}
          </>
        ) : (
          button
        )}
      </span>
    ),
    question: question && (
      <Ask
        preview={question.preview}
        onClose={() => setQuestion(undefined)}
        onDelete={() => void remove(question)}
      />
    ),
  };
}

function useNarrow() {
  const [narrow, setNarrow] = useState(() => !!window.matchMedia?.(NARROW).matches);
  useLayoutEffect(() => {
    const media = window.matchMedia?.(NARROW);
    if (!media) return;
    const changed = () => setNarrow(media.matches);
    changed();
    media.addEventListener?.("change", changed);
    return () => media.removeEventListener?.("change", changed);
  }, []);
  return narrow;
}

/** Full-width digits and separators are fine. */
const typedNumber = (text: string) => text.normalize("NFKC").replace(/[\s,冊]/g, "");

/**
 * False until the question has been there for a moment without a touch: a second tap on what
 * opened it, or on whatever was there before, is no answer to it.
 */
function useSettled() {
  const [settled, setSettled] = useState(false);
  // After it was drawn, however long that took.
  useEffect(() => {
    if (settled) return;
    const settle = () => setTimeout(() => setSettled(true), pace.settle);
    let timer = settle();
    const again = () => {
      clearTimeout(timer);
      timer = settle();
    };
    addEventListener("pointerdown", again, true);
    return () => {
      clearTimeout(timer);
      removeEventListener("pointerdown", again, true);
    };
  }, [settled]);
  return settled;
}

function Ask(props: { preview: TrashPreview; onClose: () => void; onDelete: () => void }) {
  const { books, series, folderless, hidden, size, titles, reading, inTrash, totalLimit } =
    props.preview;
  const dialog = useRef<HTMLDialogElement>(null);
  const no = useRef<HTMLButtonElement>(null);
  const [typed, setTyped] = useState("");
  const asksNumber = books >= TYPE_FROM || folderless;
  const settled = useSettled();
  const ready = settled && (!asksNumber || typedNumber(typed) === String(books));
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
      class="bulk delete-ask"
      aria-labelledby="delete-title"
      aria-describedby="delete-what"
      // Enter or Space held since before decides nothing.
      onKeyDown={(e) => {
        if (
          e.repeat &&
          (e.key === "Enter" || e.key === " ") &&
          e.target instanceof HTMLButtonElement
        )
          e.preventDefault();
      }}
      onCancel={(e) => {
        e.preventDefault();
        props.onClose();
      }}
      // Browsers may close it without asking when Esc is pressed again.
      onClose={(e) => e.currentTarget.isConnected && !e.currentTarget.open && props.onClose()}
    >
      <header>
        <h2 id="delete-title">{volumes(books)}をゴミ箱へ移しますか？</h2>
      </header>
      <div id="delete-what">
        <p>
          ファイルを移すので、Komga からも消えます。Komga
          の読書記録は、戻しても失われることがあります。
        </p>
        <p>
          管理の「ゴミ箱」から戻せます。戻すと、ここでの読書の位置やタグも元どおりになります。まだ自動では消えません。空き容量も増えません。
        </p>
        {folderless && (
          <p>
            フォルダーに入っていない本を集めたシリーズを選んでいます。関係のない作品も、一緒に移ります。
          </p>
        )}
        {hidden > 0 && <p>隠した巻が {volumes(hidden)}あり、移しません。</p>}
        <p>
          {series.toLocaleString()} シリーズ、合計 {fileSize(size)}
          {reading > 0 && `。読みかけの本が ${volumes(reading)}あります`}
        </p>
        <ul class="delete-titles">
          {titles.map((title, i) => (
            <li key={i}>{title}</li>
          ))}
          {books > titles.length && <li>ほか {volumes(books - titles.length)}</li>}
        </ul>
        {inTrash + books > TELL_ROOM_FROM && (
          <p>
            移すと、ゴミ箱の残りは {volumes(Math.max(0, totalLimit - inTrash - books))}になります。
          </p>
        )}
      </div>
      {asksNumber && (
        <label class="delete-number">
          確かめるため、冊数（{books}）を入力してください
          <input
            type="text"
            inputMode="numeric"
            autocomplete="off"
            value={typed}
            onInput={(e) => setTyped(e.currentTarget.value)}
          />
        </label>
      )}
      <div class="bulk-choices">
        {/* On the other side than the button that asked, which is at the right of the bar. */}
        <button type="button" class="danger" disabled={!ready} onClick={props.onDelete}>
          {volumes(books)}をゴミ箱へ移す
        </button>
        <button type="button" ref={no} onClick={props.onClose}>
          やめる
        </button>
      </div>
    </dialog>
  );
}
