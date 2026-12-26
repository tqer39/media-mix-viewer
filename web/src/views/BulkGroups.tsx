// Tags and collections of all chosen works at once, for administrators. A dialog says how
// many volumes a change is about before it is made; the bar then tells what happened and
// offers to take it back. One change is about one server and applies as a whole or not at all.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type Group, type GroupSelectionEdit } from "../api/types";
import { groupsChanged } from "../groupChanges";
import { parseRoute, type Route } from "../router";
import { type ChosenWorks, chosenByServer, dropFromSelection, useSelection } from "../selection";
import { clientFor, findServer, type ServerConfig, serversChanged } from "../servers";
import { offered } from "../shortcuts";
import { useAsync } from "./common";
import { useDelete } from "./DeleteWorks";
import { useHide } from "./HideWorks";
import { filterFromParams, narrows } from "./Search";
import { SelectionBar } from "./SelectionBar";
import "./bulk.css";

type Kind = "tag" | "collection";
const nouns = { tag: "タグ", collection: "コレクション" };
/** The server's limit for one request (library.MaxBulkItems). */
const MAX_ITEMS = 1000;

/** What an edit is about, in the words the screen uses. */
interface Target {
  server: ServerConfig;
  kind: Kind;
  name: string;
}
/** What the last action did, or does. */
export interface Note {
  server: ServerConfig;
  text: string;
  state: "busy" | "done" | "failed";
  undo?: () => void;
  /** It goes away when the next choice begins. */
  untilNext?: boolean;
}

const volumes = (n: number) => `${n.toLocaleString()} 冊`;
export const same = (a: ServerConfig, b: ServerConfig | undefined) =>
  a.baseUrl === b?.baseUrl && a.token === b.token;
const lostKey = ({ server, kind, name }: Target) =>
  JSON.stringify([server.baseUrl, kind, plain(name)]);
/** Compares names like the server (metadata.Clean), so that a name in use is not offered as new. */
const plain = (name: string) =>
  name
    .normalize("NFKC")
    .replace(/\p{Bidi_Control}/gu, "")
    .replace(/[\s\p{Cc}]+/gu, " ")
    .trim()
    .toLowerCase();

/** The chosen works' servers that take changes from this device, and those that can delete. */
function useAdmins(chosen: ChosenWorks[]) {
  const known = useRef(new WeakMap<object, { admin?: boolean; deletes?: boolean }>());
  const [, update] = useState(0);
  const clients = chosen.map((c) => clientFor(c.server));
  useEffect(() => {
    for (const client of clients) {
      if (!(client instanceof HttpClient) || known.current.has(client)) continue;
      known.current.set(client, {});
      client.getScanStatus().then(
        (status) => {
          const deletes = status.canDelete === true;
          known.current.set(client, { admin: status.admin === true, deletes });
          if (deletes) offered.add("deleteSelection");
          update((n) => n + 1);
        },
        // Asked again with the next choice.
        () => known.current.delete(client),
      );
    }
  }, [chosen]);
  const about = (i: number) => known.current.get(clients[i] as object);
  return {
    admins: chosen.filter((_, i) => about(i)?.admin),
    deleters: chosen.filter((_, i) => about(i)?.deletes),
  };
}

/** Whether what is known about a server still goes for the connection in use. */
export const stays = (server: ServerConfig) => same(server, findServer(server.id));

/**
 * Closes a dialog with the browser's Back and Forward, which leave the screen it was opened
 * on. The app itself moves nowhere while one is in front.
 */
export function useCloseOnMove(open: boolean, close: () => void) {
  useEffect(() => {
    if (!open) return;
    addEventListener("popstate", close);
    return () => removeEventListener("popstate", close);
  }, [open]);
}

const NOTHING = "何も変えていません。";
/** After an answer was lost, what was asked for before may be why it is refused now. */
const NOTHING_NOW = `今回は${NOTHING}返事が途切れた前の操作で、もう変わっているかもしれません。`;

/** Why nothing was changed, or undefined when the answer does not tell. */
function refusal(
  error: unknown,
  name: string,
  isNew: boolean,
  nothing: string,
): string | undefined {
  if (!(error instanceof ApiError) || error.status >= 500) return undefined;
  const why: Record<number, string> = {
    400: "この名前か、選んだ作品の数では変更できません。",
    401: "変更するには管理者トークンが必要です。",
    403: "変更するには管理者トークンが必要です。",
    404: `選んだ作品か「${name}」が見つかりません。`,
    409: isNew
      ? `「${name}」が名前か別名として既に使われているか、確かめた後に対象の巻が変わりました。`
      : `確かめた後に、対象の巻か「${name}」の付き方・名前・種類が変わりました。`,
  };
  return `${why[error.status] ?? `サーバーが断りました（HTTP ${error.status}）。`}${nothing}もう一度開いて確かめてください。`;
}

/** After a lost answer: how things are now. A change is never made in part. */
async function lookAgain(client: HttpClient, chosen: ChosenWorks, target: Target, id?: string) {
  const lost =
    "通信が途切れて、結果を受け取れませんでした。変更は、全部か、全くなしのどちらかです。";
  try {
    const [state, groups] = await Promise.all([
      client.groupSelection(chosen.items),
      id ? [] : client.listGroups(),
    ]);
    const found =
      id ?? groups.find((g) => g.kind === target.kind && plain(g.name) === plain(target.name))?.id;
    const now = state.groups.find((g) => g.groupId === found)?.attached ?? 0;
    return `${lost}今は、対象 ${volumes(state.books)}のうち ${volumes(now)}に「${target.name}」が付いています。`;
  } catch {
    return stays(target.server)
      ? `${lost}つながったら、もう一度開いて確かめてください。`
      : `${lost}接続先が変わったため、前の接続先で確かめてください。`;
  }
}

const CLOSE = ".selection-note .close";

/** The bar of chosen works with what can be done to them. */
export function BulkGroups({ hidden, route }: { hidden?: boolean; route?: Route }) {
  const selected = useSelection();
  const [chosen, setChosen] = useState<ChosenWorks[]>([]);
  useLayoutEffect(() => setChosen(chosenByServer(selected)), [selected]);
  const { admins, deleters } = useAdmins(chosen);
  const [open, setOpen] = useState<Kind>();
  const [note, setNote] = useState<Note>();
  const busy = note?.state === "busy";
  /** Tags and collections with a change whose end is not known. */
  const lost = useRef(new Set<string>());
  const line = useRef<HTMLDivElement>(null);
  /** What gets the focus, or false. */
  const keepFocus = useRef<string | false>(false);
  // These two have a choice of their own, with buttons where the bar would be.
  const aside = route?.name === "admin" && (route.focus === "hidden" || route.focus === "trash");
  const visible = selected.size > 0 && !hidden && !aside;
  /** Before the focused button in the bar goes away: see the last effect. */
  const holdFocus = (next = CLOSE) => {
    const bar = line.current?.closest(".selection-bar");
    keepFocus.current = !!bar?.contains(document.activeElement) && next;
  };
  const hide = useHide({ admins, route, busy, say: setNote, holdFocus });
  const deletion = useDelete({ deleters, route, busy, say: setNote, holdFocus });
  const some = selected.size > 0;
  useEffect(() => {
    if (some) setNote((n) => (n?.untilNext ? undefined : n));
  }, [some]);
  useEffect(() => {
    if (!visible) setOpen(undefined);
  }, [visible]);
  useCloseOnMove(!!open, () => setOpen(undefined));
  useEffect(() => {
    // What the note is about may be gone, and must not be taken back somewhere else.
    const changed = () => setNote((n) => (n && !stays(n.server) ? undefined : n));
    addEventListener(serversChanged, changed);
    return () => removeEventListener(serversChanged, changed);
  }, []);
  useLayoutEffect(() => {
    // With large text the bar may be too tall for the screen and scroll: start at the news.
    const bar = line.current?.closest(".selection-bar");
    if (note && bar && line.current) bar.scrollTop = line.current.offsetTop;
  }, [note]);
  useLayoutEffect(() => {
    // The button that was pressed went away with its note.
    const first = keepFocus.current;
    if (!first) return;
    keepFocus.current = false;
    if (document.activeElement && document.activeElement !== document.body) return;
    const bar = line.current?.closest(".selection-bar") ?? document.querySelector(".selection-bar");
    for (const next of [first, CLOSE, ".selection-actions button", "button"]) {
      const button = bar?.querySelector<HTMLElement>(next);
      if (button) {
        button.focus();
        return;
      }
    }
  }, [note]);

  async function apply(
    works: ChosenWorks,
    target: Target,
    edit: Omit<GroupSelectionEdit, "items">,
  ) {
    const client = clientFor(works.server);
    if (!(client instanceof HttpClient)) return;
    const { name, kind } = target;
    setOpen(undefined);
    const { server } = target;
    setNote({ server, state: "busy", text: "変更しています…" });
    try {
      const r = await client.editGroupSelection({ ...edit, items: works.items });
      const parts: string[] = [];
      const inIt = kind === "tag" ? "付いて" : "入って";
      if (edit.action === "remove") {
        parts.push(
          r.changed
            ? `「${name}」を ${volumes(r.changed)}から外しました。`
            : `「${name}」を外せる作品はありませんでした。何も変えていません。`,
        );
        if (r.held) parts.push(`役割を確認中の ${volumes(r.held)}には残しています。`);
      } else {
        if (edit.new && !r.created)
          parts.push(`同じ名前の${nouns[kind]}が既にあったので使いました。`);
        if (r.changed)
          parts.push(
            kind === "tag"
              ? `「${name}」を ${volumes(r.changed)}に付けました。`
              : `「${name}」に ${volumes(r.changed)}を入れました。`,
          );
        if (r.confirmed)
          parts.push(
            `自動で付いていた ${volumes(r.confirmed)}${r.changed ? "も" : "は"}、手で付けた扱いにしました。`,
          );
        if (r.unchanged)
          parts.push(
            r.unchanged === r.books
              ? `「${name}」は全部に${inIt}いるので、何も変えていません。`
              : `${volumes(r.unchanged)}には前から${inIt}いました。`,
          );
      }
      const id = r.undo;
      lost.current.delete(lostKey(target));
      setNote({
        server,
        state: "done",
        text: parts.join(""),
        undo: id ? () => void undo(target, id) : undefined,
      });
    } catch (e) {
      const nothing = lost.current.has(lostKey(target)) ? NOTHING_NOW : NOTHING;
      let text = refusal(e, name, !!edit.new, nothing);
      if (!text) {
        lost.current.add(lostKey(target));
        text = await lookAgain(client, works, target, edit.groupId || undefined);
      }
      setNote({ server, state: "failed", text });
    }
    groupsChanged();
  }

  async function undo(last: Target, id: string) {
    const { server } = last;
    const client = clientFor(server);
    if (!(client instanceof HttpClient) || !stays(server)) return;
    const again = () => void undo(last, id);
    // The button stays, so that it keeps the focus.
    setNote({ server, state: "busy", text: "元に戻しています…", undo: again });
    let next: Note;
    try {
      const r = await client.undoGroupSelection(id);
      const text = [
        r.changed
          ? `「${last.name}」の変更を元に戻しました（${volumes(r.changed)}）。`
          : `「${last.name}」の変更は元に戻しませんでした。`,
        r.unchanged &&
          `${volumes(r.unchanged)}は、後から変更されたか見つからないため、今のままにしました。`,
      ]
        .filter(Boolean)
        .join("");
      next = { server, state: "done", text };
      lost.current.delete(lostKey(last));
    } catch (e) {
      const status = e instanceof ApiError ? e.status : 0;
      const nothing = lost.current.has(lostKey(last)) ? NOTHING_NOW : NOTHING;
      // With 409 and 410 a lost undo was not done either: the server forgets one that was.
      const refused: Record<number, string> = {
        401: `元に戻すには管理者トークンが必要です。${nothing}`,
        403: `元に戻すには管理者トークンが必要です。${nothing}`,
        404: "この操作はもう戻せません。既に戻したか、その後の変更が20回を超えたか、サーバーが再起動しました。",
        409: `「${last.name}」の今の状態と合わないため、元に戻せません。${NOTHING}`,
        410: `後から変更されたかを確かめる記録が失われたため、元に戻せません。${NOTHING}`,
      };
      if (!refused[status]) lost.current.add(lostKey(last));
      const moved = !stays(server);
      next = {
        server,
        state: "failed",
        text:
          refused[status] ??
          (moved
            ? "接続先が変わったため、元に戻せたか分かりません。前の接続先で確かめてください。"
            : "元に戻せたか分かりません。通信状態を確認して、もう一度「元に戻す」を押してください。"),
        undo: refused[status] || moved ? undefined : again,
      };
    }
    keepFocus.current = !!line.current?.contains(document.activeElement) && CLOSE;
    setNote(next);
    groupsChanged();
  }
  function closeNote() {
    keepFocus.current = !!line.current?.contains(document.activeElement) && CLOSE;
    setNote(undefined);
  }

  return (
    <>
      <SelectionBar
        hidden={hidden}
        aside={aside}
        onCloseNote={note && !busy ? closeNote : undefined}
        note={
          <div ref={line} class={note && !hidden ? `selection-note ${note.state}` : undefined}>
            <span role="status" tabIndex={-1}>
              {!hidden && note?.text}
            </span>
            {!hidden && note?.undo && (
              <button
                type="button"
                aria-disabled={busy || undefined}
                onClick={() => !busy && note.undo?.()}
              >
                元に戻す
              </button>
            )}
            {!hidden && note && !busy && (
              <button type="button" class="close" aria-label="結果を閉じる" onClick={closeNote}>
                閉じる
              </button>
            )}
          </div>
        }
        noted={!!note}
      >
        {admins.length > 0 &&
          (["tag", "collection"] as const).map((kind) => (
            <button
              type="button"
              key={kind}
              aria-haspopup="dialog"
              aria-label={`選んだ作品の${nouns[kind]}`}
              aria-disabled={busy || undefined}
              onClick={(e) => {
                if (busy) return;
                // Safari does not focus a clicked button; the dialog gives the focus back.
                e.currentTarget.focus();
                setOpen(kind);
              }}
            >
              {nouns[kind]}
            </button>
          ))}
        {hide.button}
        {deletion.button}
      </SelectionBar>
      {hide.question}
      {deletion.question}
      {open && visible && (
        <BulkDialog
          key={open}
          kind={open}
          chosen={chosen}
          admins={admins}
          onClose={() => setOpen(undefined)}
          onApply={apply}
        />
      )}
    </>
  );
}

interface Plan {
  action: "add" | "remove";
  name: string;
  /** Absent for a new name. */
  groupId?: string;
  tagKind?: string;
  /** How the works carried the group when this was shown. */
  revision: string;
  attached: number;
  auto: number;
  held: number;
  chapters: number;
}

const none = { attached: 0, auto: 0, held: 0, chapters: 0, revision: "" };

/** True while the list behind the dialog can lose works through a change of tags. */
function listDepends() {
  const route = parseRoute(location.hash);
  const params = "params" in route ? (route.params ?? {}) : {};
  return (
    narrows(filterFromParams(params)) ||
    Object.keys(params).some((key) => /^(group|shelf)(\.|$)/.test(key) && params[key])
  );
}

function BulkDialog(props: {
  kind: Kind;
  chosen: ChosenWorks[];
  admins: ChosenWorks[];
  onClose: () => void;
  onApply: (works: ChosenWorks, target: Target, edit: Omit<GroupSelectionEdit, "items">) => void;
}) {
  const { kind, chosen, onClose } = props;
  const noun = nouns[kind];
  const works = chosen.length === 1 ? chosen[0] : undefined;
  const client = works && clientFor(works.server);
  const tooMany = (works?.items.length ?? 0) > MAX_ITEMS;
  const [attempt, retry] = useState(0);
  const { data, error, loading } = useAsync(async () => {
    if (!works || tooMany || !(client instanceof HttpClient)) return undefined;
    const [state, groups, kinds] = await Promise.all([
      client.groupSelection(works.items),
      client.listGroups(),
      client.tagKinds(),
    ]);
    return { state, groups: groups.filter((g) => g.kind === kind), kinds };
  }, [client, JSON.stringify(works?.items), attempt]);
  const [query, setQuery] = useState("");
  const [tagKind, setTagKind] = useState("content");
  const [limit, setLimit] = useState(30);
  const [plan, setPlan] = useState<Plan>();
  const [withHeld, setWithHeld] = useState(false);

  const dialog = useRef<HTMLDialogElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const step = useRef<HTMLParagraphElement>(null);
  const search = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => {
    const d = dialog.current;
    const opener = document.activeElement;
    if (d && typeof d.showModal === "function") d.showModal();
    else d?.setAttribute("open", "");
    title.current?.focus();
    return () => {
      // The page is inert until the dialog is closed, not only removed.
      if (d && typeof d.close === "function") d.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  useEffect(() => {
    // Ready to type, except where that would bring up a keyboard over the list.
    if (
      data &&
      document.activeElement === title.current &&
      !matchMedia?.("(pointer: coarse)").matches
    )
      search.current?.focus();
  }, [data]);
  const from = useRef("");
  useLayoutEffect(() => {
    if (plan) step.current?.focus();
    else if (from.current) {
      const back = [...(dialog.current?.querySelectorAll<HTMLElement>("[data-key]") ?? [])];
      (back.find((b) => b.dataset.key === from.current) ?? search.current)?.focus();
      from.current = "";
    }
  }, [plan]);
  function choose(next: Plan) {
    from.current = `${next.groupId ?? "new"}/${next.action}`;
    setWithHeld(false);
    setPlan(next);
  }
  const back = () => (plan ? setPlan(undefined) : onClose());

  const state = data?.state;
  const total = state?.books ?? 0;
  const series = works?.items.filter((i) => i.kind === "series").length ?? 0;
  const single = (works?.items.length ?? 0) - series;
  const counts = new Map(state?.groups.map((g) => [g.groupId, g]));
  const attached = (g: Group) => counts.get(g.id)?.attached ?? 0;
  const needle = plain(query);
  const alias = (g: Group) => g.aliases?.find((a) => plain(a).includes(needle));
  const exact = (g: Group) => [g.name, ...(g.aliases ?? [])].some((n) => plain(n) === needle);
  const found = (data?.groups ?? [])
    .filter((g) => !needle || plain(g.name).includes(needle) || alias(g))
    .sort(
      (a, b) =>
        (needle ? Number(exact(b)) - Number(exact(a)) : 0) ||
        attached(b) - attached(a) ||
        (counts.get(b.id)?.chapters ?? 0) - (counts.get(a.id)?.chapters ?? 0),
    );
  const label = (id?: string) => data?.kinds.find((k) => k.id === id)?.label ?? "タグ";
  const taken = data?.groups.some((g) => exact(g) && (kind !== "tag" || g.tagKind === tagKind));
  const target = plan && works && { server: works.server, kind, name: plan.name };

  return (
    <dialog
      ref={dialog}
      class="bulk"
      aria-labelledby="bulk-title"
      onCancel={(e) => {
        e.preventDefault();
        back();
      }}
      // Browsers may close it without asking when Esc is pressed again.
      onClose={(e) => e.currentTarget.isConnected && !e.currentTarget.open && onClose()}
    >
      <header>
        <h2 id="bulk-title" ref={title} tabIndex={-1}>
          選んだ作品の{noun}
        </h2>
        <button type="button" onClick={onClose}>
          閉じる
        </button>
      </header>
      {chosen.length > 1 && (
        <>
          <p>
            複数の接続先の作品を選んでいます。まとめて変えられるのは、1つの接続先の作品だけです。どれを残しますか？
          </p>
          <div class="bulk-choices">
            {props.admins.map((keep) => (
              <button
                type="button"
                key={keep.server.id}
                onClick={() => {
                  title.current?.focus();
                  for (const other of chosen) if (other !== keep) dropFromSelection(other);
                }}
              >
                「{keep.server.name}」の {keep.items.length.toLocaleString()} 件だけを残す
              </button>
            ))}
          </div>
        </>
      )}
      {works && tooMany && (
        <p role="alert">
          一度に選べるのは {MAX_ITEMS.toLocaleString()} 件までです（今は{" "}
          {works.items.length.toLocaleString()} 件）。選択を減らしてください。
        </p>
      )}
      {works && !tooMany && loading && <p class="muted">読み込み中…</p>}
      {error !== undefined && (
        <div role="alert">
          <p>
            {error instanceof ApiError && error.status === 404
              ? "このサーバーの版は、まとめての変更に対応していません。"
              : error instanceof ApiError && error.status === 400
                ? "選んだ作品が多すぎます。シリーズの中の巻も合わせて 5,000 冊までです。"
                : error instanceof ApiError && (error.status === 401 || error.status === 403)
                  ? "変更するには管理者トークンが必要です。"
                  : "読み込めませんでした。通信状態を確認してください。"}
          </p>
          <button type="button" onClick={() => retry((n) => n + 1)}>
            再試行
          </button>
        </div>
      )}
      {works && state && (
        <p class="bulk-scope">
          対象は <strong>{volumes(total)}</strong>（
          {[
            series > 0 &&
              `シリーズ ${series.toLocaleString()} 件の中の ${volumes(state.seriesBooks)}`,
            single > 0 && `巻 ${volumes(single)}`,
          ]
            .filter(Boolean)
            .join("と、")}
          {state.missing.length === 0 &&
            state.seriesBooks + single > total &&
            "。重なりは1冊と数えます"}
          ）
          {series > 0 && (
            <small>
              シリーズを選ぶと、今ある全部の巻が対象です。後から増えた巻には
              {kind === "tag" ? "付きません" : "入りません"}。
            </small>
          )}
        </p>
      )}
      {works && state && state.missing.length > 0 ? (
        <div role="alert">
          <p>
            選んだ作品のうち {state.missing.length.toLocaleString()}{" "}
            件は、削除されたか、今は見られません。選択から外すと続けられます。
          </p>
          <button
            type="button"
            onClick={() => {
              title.current?.focus();
              dropFromSelection({ server: works.server, items: state.missing });
            }}
          >
            その {state.missing.length.toLocaleString()} 件を選択から外す
          </button>
        </div>
      ) : (
        works &&
        state &&
        data &&
        (plan && target ? (
          <Confirm
            heading={step}
            kind={kind}
            plan={plan}
            total={total}
            withHeld={withHeld}
            onHeld={setWithHeld}
            onBack={() => setPlan(undefined)}
            onApply={() =>
              props.onApply(works, target, {
                revision: state.revision,
                action: plan.action,
                ...(plan.groupId
                  ? {
                      groupId: plan.groupId,
                      // The server refuses if this is not how things are any more.
                      seen: {
                        name: plan.name,
                        revision: plan.revision,
                        ...(plan.tagKind && { tagKind: plan.tagKind }),
                      },
                    }
                  : {
                      new: {
                        kind,
                        name: plan.name,
                        ...(plan.tagKind && { tagKind: plan.tagKind }),
                      },
                    }),
                includeHeld: withHeld,
              })
            }
          />
        ) : (
          <>
            <input
              ref={search}
              data-key="search"
              aria-label={`${noun}を検索、または新しい名前を入力`}
              placeholder={
                kind === "tag" ? "名前・別名で検索、新しい名前" : "名前で検索、新しい名前"
              }
              maxLength={200}
              value={query}
              onInput={(e) => {
                setQuery(e.currentTarget.value);
                setLimit(30);
              }}
            />
            {needle && (
              <div class="bulk-new">
                {kind === "tag" && (
                  <select
                    aria-label="新しいタグの種類"
                    value={tagKind}
                    onChange={(e) => setTagKind(e.currentTarget.value)}
                  >
                    {data.kinds.map((k) => (
                      <option key={k.id} value={k.id}>
                        {k.label}
                      </option>
                    ))}
                  </select>
                )}
                {taken ? (
                  <span class="muted">
                    同じ名前か別名の{noun}があります。下から選んでください。
                  </span>
                ) : (
                  <button
                    type="button"
                    data-key="new/add"
                    onClick={() =>
                      choose({
                        action: "add",
                        name: query.trim(),
                        tagKind: kind === "tag" ? tagKind : undefined,
                        ...none,
                      })
                    }
                  >
                    「{query.trim()}」を新しく作る…
                  </button>
                )}
              </div>
            )}
            <ul class="bulk-list" aria-label={`${noun}の一覧`}>
              {found.slice(0, limit).map((g) => {
                const c = counts.get(g.id) ?? none;
                const { attached, auto, held, chapters } = c;
                const row = { ...c, name: g.name, groupId: g.id, tagKind: g.tagKind };
                const byAlias = needle && !plain(g.name).includes(needle) && alias(g);
                const what = `${kind === "tag" ? `${label(g.tagKind)}のタグ` : noun}「${g.name}」`;
                return (
                  <li key={g.id}>
                    <div class="bulk-what">
                      <span class="bulk-name">
                        {kind === "tag" && <small>{label(g.tagKind)} </small>}
                        {g.name}
                        {byAlias && <small>（別名: {byAlias}）</small>}
                      </span>
                      <span class="bulk-count">
                        {attached === 0
                          ? "なし"
                          : attached === total
                            ? `全 ${volumes(total)}`
                            : `${volumes(total)}中 ${volumes(attached)}`}
                        {auto > 0 && <small>自動 {volumes(auto)}</small>}
                        {held > 0 && <small>うち役割を確認中 {volumes(held)}</small>}
                        {chapters > 0 && <small>話に付いている本 {volumes(chapters)}</small>}
                      </span>
                    </div>
                    <span class="bulk-buttons">
                      {(attached < total || auto > 0) && (
                        <button
                          type="button"
                          data-key={`${g.id}/add`}
                          aria-label={`${what}${kind === "tag" ? "を付ける" : "に入れる"}`}
                          onClick={() => choose({ action: "add", ...row })}
                        >
                          {kind === "tag" ? "付ける…" : "入れる…"}
                        </button>
                      )}
                      {attached > 0 && (
                        <button
                          type="button"
                          data-key={`${g.id}/remove`}
                          aria-label={`${what}${kind === "tag" ? "を外す" : "から外す"}`}
                          onClick={() => choose({ action: "remove", ...row })}
                        >
                          外す…
                        </button>
                      )}
                    </span>
                  </li>
                );
              })}
            </ul>
            {found.length === 0 && (
              <p class="muted">
                {needle
                  ? `合う${noun}はありません。`
                  : `${noun}はまだありません。名前を入れると作れます。`}
              </p>
            )}
            {found.length > limit && (
              <button type="button" onClick={() => setLimit(limit + 30)}>
                さらに表示（残り {(found.length - limit).toLocaleString()} 件）
              </button>
            )}
          </>
        ))
      )}
    </dialog>
  );
}

/** Says how many volumes a change is about, and what it leaves as it is. */
function Confirm(props: {
  heading: { current: HTMLParagraphElement | null };
  kind: Kind;
  plan: Plan;
  total: number;
  withHeld: boolean;
  onHeld: (value: boolean) => void;
  onBack: () => void;
  onApply: () => void;
}) {
  const { kind, plan, total, withHeld } = props;
  const { name, attached, auto, held, chapters } = plan;
  const tag = kind === "tag";
  const add = plan.action === "add";
  const count = add ? total - attached : attached - (withHeld ? 0 : held);
  const notes: string[] = [];
  if (add) {
    if (attached > 0 && count > 0)
      notes.push(`${volumes(attached)}には、もう${tag ? "付いて" : "入って"}います。`);
    if (auto > 0)
      notes.push(
        `自動で付いている ${volumes(auto)}${held ? `（役割を確認中の ${volumes(held)}を含む）` : ""}は、手で付けた扱いに変わります。作品情報を読み直しても消えなくなります。`,
      );
    if (!tag) notes.push("今ある作品の後ろに、選んだ順で入ります。シリーズの中は巻の順です。");
  } else {
    if (tag) notes.push("外した作品には、作品情報を読み直しても自動では付きません。");
    if (chapters > 0)
      notes.push(`話に付いたタグは外しません（${volumes(chapters)}）。作品の画面で外せます。`);
    if (!tag) notes.push("コレクションと作品はそのまま残ります。");
  }
  if (listDepends())
    notes.push("今の一覧の条件に合わなくなった作品は、一覧から消えます。選択は残ります。");
  return (
    <div class="bulk-confirm">
      <p class="bulk-ask" ref={props.heading} tabIndex={-1}>
        {!plan.groupId && `新しい${nouns[kind]}を作ります。`}
        {add
          ? count > 0
            ? tag
              ? `「${name}」を ${volumes(count)}に付けます。`
              : `「${name}」に ${volumes(count)}を入れます。`
            : `「${name}」は、全部に付いています。`
          : count > 0
            ? `「${name}」を ${volumes(count)}から外します。`
            : `「${name}」が付いているのは、役割を確認中の ${volumes(held)}だけです。`}
      </p>
      {notes.map((text) => (
        <p key={text}>{text}</p>
      ))}
      {!add && held > 0 && (
        <label class="bulk-held">
          <input
            type="checkbox"
            checked={withHeld}
            onChange={(e) => props.onHeld(e.currentTarget.checked)}
          />
          <span>
            役割を確認中の {volumes(held)}からも外す
            <small>
              作者名やサークル名かもしれず、まだ決まっていない自動のタグです。選ばなければ残ります。
            </small>
          </span>
        </label>
      )}
      <div class="bulk-choices">
        <button
          type="button"
          class="primary"
          disabled={!add && count === 0}
          onClick={props.onApply}
        >
          {add
            ? count > 0
              ? `${volumes(count)}に${tag ? "付ける" : "入れる"}`
              : "手で付けた扱いにする"
            : `${volumes(count)}から外す`}
        </button>
        <button type="button" onClick={props.onBack}>
          戻る
        </button>
      </div>
    </div>
  );
}
