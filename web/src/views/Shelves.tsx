import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type ListFilter, type Shelf } from "../api/types";
import type { ServerConfig } from "../servers";
import { clientFor } from "../servers";
import { sameFilter, type shelfAt, shelfHref, shownFilter, toShelfFilter } from "../shelves";
import { focusKey, useShortcut } from "../shortcuts";
import { useAsync } from "./common";
import { conditions, fieldLabel, hasConditions, neutralName, sortLabel } from "./Search";
import "./shelves.css";

export const MAX_SHELVES = 100;

export interface ServerShelves {
  server: ServerConfig;
  client: HttpClient;
  shelves: Shelf[];
  admin: boolean;
  error?: unknown;
}

/** The shelves of every server; read again whenever another shelf is opened. */
export function useShelves(servers: ServerConfig[], openId: string | undefined, attempt: number) {
  const [version, setVersion] = useState(0);
  const clients = servers.map(clientFor);
  const state = useAsync(
    async () => {
      const list = await Promise.all(
        servers.map(async (server): Promise<ServerShelves[]> => {
          const client = clientFor(server);
          if (!(client instanceof HttpClient)) return [];
          try {
            const [shelves, status] = await Promise.all([
              client.listShelves(),
              client.getScanStatus(),
            ]);
            return [{ server, client, shelves, admin: status.admin === true }];
          } catch (error) {
            // A server from before shelves has none.
            const old = error instanceof ApiError && error.status === 404;
            return [{ server, client, shelves: [], admin: false, error: old ? undefined : error }];
          }
        }),
      );
      return { version, openId, list: list.flat() };
    },
    [version, openId, attempt, ...clients],
    true,
  );
  const { data } = state;
  return {
    list: data?.list ?? [],
    /** After a change here the old conditions must not be run once more. */
    stale: !data || data.version !== version,
    /** A shelf made on another device may be missing until this is false. */
    pending: state.loading || data?.openId !== openId,
    reload: () => setVersion((v) => v + 1),
  };
}

function failureText(error: unknown): string {
  const status = error instanceof ApiError ? error.status : 0;
  if (status === 409)
    return "同じ名前の棚があるか、ほかの端末で棚が変わりました。最新の一覧を確認してください。";
  if (status === 400)
    return "この名前か条件では保存できません。条件に使ったタグが削除されていないか確認してください。";
  if (status === 401 || status === 403) return "棚を変えるには管理者トークンが必要です。";
  if (status === 404) return "この棚はほかの端末で削除されました。";
  return "保存できませんでした。通信状態を確認して、もう一度お試しください。";
}

const summary = (filter: ListFilter, tagName?: string) =>
  [...conditions(filter, tagName).map((c) => c.label), sortLabel(filter)]
    .filter(Boolean)
    .join("、");

/** One line of links above the list; it takes no room until a shelf exists. */
export function ShelfStrip(props: {
  list: ServerShelves[];
  current: ReturnType<typeof shelfAt>;
  editing: boolean;
  onEdit: () => void;
}) {
  const { list, current } = props;
  const open = useRef<HTMLAnchorElement>(null);
  useLayoutEffect(() => {
    // Bring the open shelf into the strip without scrolling the page.
    const link = open.current;
    const row = link?.closest("ul");
    if (!link || !row) return;
    const a = link.getBoundingClientRect();
    const b = row.getBoundingClientRect();
    if (a.left < b.left || a.right > b.right) row.scrollLeft += a.left - b.left - 8;
  }, [current?.id, list]);
  if (!list.some((s) => s.shelves.length > 0)) return null;
  const several = list.filter((s) => s.shelves.length > 0).length > 1;
  return (
    <nav class="shelf-strip" aria-label="棚（条件に合う作品を自動で表示）">
      <span class="shelf-label" aria-hidden="true" title="条件に合う作品を自動で表示します">
        棚
      </span>
      <button
        type="button"
        class="shelf-skip"
        onClick={(e) => {
          const list = e.currentTarget
            .closest("main")
            ?.querySelector<HTMLElement>(":scope > section h2, :scope > .notice");
          if (!list) return;
          list.tabIndex = -1;
          list.focus();
        }}
      >
        棚を飛ばして一覧へ
      </button>
      <ul>
        <li>
          <a href={shelfHref()} aria-current={current ? undefined : "true"}>
            すべて
          </a>
        </li>
        {list.flatMap(({ server, shelves }) =>
          shelves.map((shelf) => {
            const here = current?.serverId === server.id && current.id === shelf.id;
            return (
              <li key={`${server.id}/${shelf.id}`}>
                <a
                  ref={here ? open : undefined}
                  href={shelfHref(server.id, shelf.id)}
                  aria-current={here ? "true" : undefined}
                  data-focus={here ? shelf.id : undefined}
                  title={
                    shelf.filter
                      ? `${shelf.name}（条件: ${summary(shelf.filter, shelf.tagName)}）`
                      : shelf.name
                  }
                >
                  <span class="shelf-name">{shelf.name}</span>
                  {several && <small> {server.name}</small>}
                  {shelf.problems.length > 0 && (
                    <span role="img" aria-label="使えない条件あり">
                      {" "}
                      ⚠
                    </span>
                  )}
                </a>
              </li>
            );
          }),
        )}
      </ul>
      {list.some((s) => s.admin) && (
        <button
          type="button"
          data-focus="edit"
          aria-expanded={props.editing}
          onClick={props.onEdit}
        >
          棚を編集
        </button>
      )}
    </nav>
  );
}

/** Why an open shelf lists nothing, instead of listing with fewer conditions. */
export function ShelfNotice({ shelf, problems }: { shelf?: Shelf; problems: Shelf["problems"] }) {
  if (!shelf)
    return (
      <div class="notice" role="alert">
        <p>この棚は見つかりません。ほかの端末で削除された可能性があります。</p>
        <a href={shelfHref()}>すべての作品を表示</a>
      </div>
    );
  const text = ({ field, value, reason }: Shelf["problems"][number]) => {
    const what = fieldLabel(field);
    switch (reason) {
      case "deleted":
        return `${what}「${value}」は削除されました。`;
      case "no_match":
        return `${what}「${value}」の付いた作品が今はありません。名前が変わったか、作品や置き場が外れている可能性があります。`;
      case "unavailable":
        return `条件に使っている${what}が、今見られる作品にはありません。`;
      default:
        return "このサーバーの版では読めない条件が含まれています。サーバーを更新すると使えます。";
    }
  };
  return (
    <div class="notice" role="alert">
      <p>
        棚「{shelf.name}
        」の条件に使えないものがあるため、作品を表示していません。条件を外した一覧に置き換えることはしません。
      </p>
      <ul>
        {problems.map((p) => (
          <li key={`${p.field}/${p.value}`}>{text(p)}</li>
        ))}
      </ul>
      <p>
        {shelf.filter
          ? "上の条件を「×」で外すか選び直すと表示できます。棚に残すには「棚の条件を更新」を押します。作品は消えていません。"
          : "棚の条件は管理者が直せます。作品は消えていません。"}
      </p>
    </div>
  );
}

/** Buttons beside the conditions: keep them as a shelf, or change the open one. */
export function ShelfActions(props: {
  list: ServerShelves[];
  params: Record<string, string>;
  open?: { entry: ServerShelves; shelf: Shelf };
  saving: boolean;
  onSave: () => void;
  /** The shelf with this ID was changed, here or elsewhere. */
  onChanged: (id: string) => void;
  onRevert: (id: string) => void;
}) {
  const { open, params } = props;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const savable = props.list.some(
    (s) => s.admin && hasConditions(shownFilter(params, s.server.id)),
  );
  const filter = open && shownFilter(params, open.entry.server.id);
  const changed = !!open?.shelf.filter && !!filter && !sameFilter(filter, open.shelf.filter);
  if (open ? !changed : !savable) return null;
  // The draft started from conditions that another device has replaced since.
  const conflict = !!open?.shelf.revision && params.draft !== open.shelf.revision;
  return (
    <>
      {open?.shelf.filter && conflict && (
        <p class="notice" role="alert">
          ほかの端末でこの棚の条件が変わったため、まだ更新していません。棚の今の条件:{" "}
          {summary(open.shelf.filter, open.shelf.tagName)}
        </p>
      )}
      {open && filter && (
        <>
          {open.entry.admin && hasConditions(filter) && (
            <button
              type="button"
              disabled={busy}
              onClick={async () => {
                setBusy(true);
                setError(undefined);
                try {
                  await open.entry.client.saveShelf(
                    { filter: toShelfFilter(filter), revision: open.shelf.revision },
                    open.shelf.id,
                  );
                  location.hash = shelfHref(open.entry.server.id, open.shelf.id);
                  props.onChanged(open.shelf.id);
                } catch (e) {
                  // Show what the shelf holds now; the choice above stays in the URL.
                  if (e instanceof ApiError && (e.status === 409 || e.status === 404))
                    props.onChanged(open.shelf.id);
                  else setError(e);
                } finally {
                  setBusy(false);
                }
              }}
            >
              {conflict ? "この条件で上書き" : "棚の条件を更新"}
            </button>
          )}
          <a
            href={shelfHref(open.entry.server.id, open.shelf.id)}
            onClick={() => props.onRevert(open.shelf.id)}
          >
            棚の条件に戻す
          </a>
        </>
      )}
      {savable && (
        <button type="button" data-focus="save" aria-expanded={props.saving} onClick={props.onSave}>
          {open ? "新しい棚に保存" : "棚に保存"}
        </button>
      )}
      {error !== undefined && (
        <span class="error" role="alert">
          {failureText(error)}
        </span>
      )}
    </>
  );
}

/**
 * Closes a panel with Esc, wherever the focus is, unless the key ends a conversion of typed
 * text. Asks before dropping an unsaved name. While the name is being saved Esc does nothing: the
 * panel closes itself, or shows why it could not. Returns the handler for the panel itself, whose
 * text fields keep their keys from the shared shortcuts.
 */
function useEscape(close: () => void, unsaved: boolean, busy: boolean, enabled = true) {
  const leave = () => {
    if (busy) return;
    if (!unsaved || window.confirm("書きかけの棚の名前を捨てて閉じますか？")) close();
  };
  useShortcut("back", leave, { enabled, priority: 4 });
  return (e: KeyboardEvent) => {
    if (!focusKey("back", e)) return;
    e.preventDefault();
    if (!e.repeat) leave();
  };
}

/** Names the conditions on screen and stores them on one server. */
export function SaveShelf(props: {
  list: ServerShelves[];
  params: Record<string, string>;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const targets = props.list.filter(
    (s) => s.admin && hasConditions(shownFilter(props.params, s.server.id)),
  );
  const [chosen, setChosen] = useState("");
  const target = targets.find((s) => s.server.id === chosen) ?? targets[0];
  const filter = target ? shownFilter(props.params, target.server.id) : {};
  const [name, setName] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  const tag = useAsync(
    async () =>
      filter.tag && target
        ? (await target.client.listGroups()).find((g) => g.id === filter.tag)?.name
        : undefined,
    [target?.client, filter.tag],
  );
  const value = name ?? neutralName(filter);
  const onKeyDown = useEscape(
    props.onClose,
    !!value.trim() && value !== neutralName(filter),
    busy,
    !!target,
  );
  if (!target) return null;
  const full = target.shelves.length >= MAX_SHELVES;
  return (
    <form
      class="shelf-panel"
      aria-label="条件を棚に保存"
      onKeyDown={onKeyDown}
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy || full || !value.trim()) return;
        setBusy(true);
        setError(undefined);
        try {
          const shelf = await target.client.saveShelf({
            name: value.trim(),
            filter: toShelfFilter(filter),
          });
          location.hash = shelfHref(target.server.id, shelf.id);
          props.onSaved(shelf.id);
        } catch (e) {
          setError(e);
          setBusy(false);
        }
      }}
    >
      <p>条件: {summary(filter, tag.data)}</p>
      <div class="shelf-row">
        <input
          ref={input}
          aria-label="棚の名前"
          placeholder="棚の名前"
          maxLength={80}
          value={value}
          onInput={(e) => setName(e.currentTarget.value)}
        />
        {targets.length > 1 && (
          <select
            aria-label="保存する接続先"
            value={target.server.id}
            onChange={(e) => setChosen(e.currentTarget.value)}
          >
            {targets.map(({ server }) => (
              <option key={server.id} value={server.id}>
                {server.name}
              </option>
            ))}
          </select>
        )}
        <button type="submit" disabled={busy || full || !value.trim()}>
          保存
        </button>
        <button type="button" onClick={props.onClose}>
          キャンセル
        </button>
      </div>
      <p class="muted">
        棚が覚えるのは条件だけです。開くたびに、今の条件に合う作品を表示します。棚の名前と検索語は、この接続先を見る全員に見えます。あとで作品を隠しても残るので、作者名やタグ名は入れないでください。
      </p>
      {full && <p role="alert">棚は{MAX_SHELVES}個までです。使わない棚を削除してください。</p>}
      {error !== undefined && (
        <p class="error" role="alert">
          {failureText(error)}
        </p>
      )}
    </form>
  );
}

/** Rename, reorder and delete. Conditions are changed on the open shelf itself. */
export function EditShelves(props: {
  list: ServerShelves[];
  current: ReturnType<typeof shelfAt>;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [names, setNames] = useState<Record<string, { from: string; to: string }>>({});
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const panel = useRef<HTMLElement>(null);
  // Moving a row or disabling its button drops the focus: give it back.
  const last = useRef<string[]>([]);
  useLayoutEffect(() => {
    if (busy) return;
    const buttons = [...(panel.current?.querySelectorAll<HTMLElement>("[data-key]") ?? [])];
    for (const key of last.current) {
      const target = buttons.find((b) => b.dataset.key === key && !b.matches(":disabled"));
      if (!target) continue;
      target.focus();
      break;
    }
    last.current = [];
  }, [busy, props.list, confirm]);
  async function run(focus: string[], action: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await action();
      setConfirm("");
    } catch (e) {
      setError(e);
    }
    last.current = focus;
    props.onChanged();
  }
  // Stay busy until the new order is on screen, so that the next press acts on it.
  useLayoutEffect(() => setBusy(false), [props.list]);
  const admins = props.list.filter((s) => s.admin);
  const unsaved = admins.some(({ server, shelves }) =>
    shelves.some((shelf) => {
      const name = names[`${server.id}/${shelf.id}`];
      return name?.from === shelf.name && !!name.to.trim() && name.to !== shelf.name;
    }),
  );
  const onKeyDown = useEscape(
    () => {
      if (!confirm) return props.onClose();
      last.current = [`${confirm}/delete`];
      setConfirm("");
    },
    unsaved && !confirm,
    busy,
  );
  return (
    <section class="shelf-panel" aria-label="棚を編集" ref={panel} onKeyDown={onKeyDown}>
      <div class="shelf-row">
        <p>
          棚は条件で作品を自動で集めます。自分で選んだ作品を好きな順に並べるにはコレクションを使います。条件を変えるには、棚を開いて条件を選び直し「棚の条件を更新」を押します。
        </p>
        <button type="button" data-key="close" onClick={props.onClose}>
          編集を終える
        </button>
      </div>
      {error !== undefined && (
        <p class="error" role="alert">
          {failureText(error)}
        </p>
      )}
      {admins.map(({ server, client, shelves }) => (
        <div key={server.id}>
          {props.list.length > 1 && shelves.length > 0 && <h3>{server.name}</h3>}
          <ul>
            {shelves.map((shelf, i) => {
              const key = `${server.id}/${shelf.id}`;
              // Typed over a name that another device has changed since: show the new one.
              const name = names[key]?.from === shelf.name ? names[key].to : shelf.name;
              const move = (by: 1 | -1) => {
                const ids = shelves.map((s) => s.id);
                ids.splice(i, 1);
                ids.splice(i + by, 0, shelf.id);
                const order = by < 0 ? ["up", "down"] : ["down", "up"];
                return run(
                  order.map((d) => `${key}/${d}`),
                  () =>
                    client.orderShelves(
                      shelves.map((s) => s.id),
                      ids,
                    ),
                );
              };
              return (
                <li key={shelf.id}>
                  <form
                    class="shelf-row"
                    onSubmit={(e) => {
                      e.preventDefault();
                      if (busy || !name.trim() || name.trim() === shelf.name) return;
                      void run([`${key}/name`], async () => {
                        await client.saveShelf({ name: name.trim(), from: shelf.name }, shelf.id);
                        setNames(({ [key]: _, ...rest }) => rest);
                      });
                    }}
                  >
                    <input
                      data-key={`${key}/name`}
                      aria-label={`棚「${shelf.name}」の名前`}
                      maxLength={80}
                      value={name}
                      onInput={(e) =>
                        setNames({
                          ...names,
                          [key]: { from: shelf.name, to: e.currentTarget.value },
                        })
                      }
                    />
                    <button
                      type="submit"
                      disabled={busy || !name.trim() || name.trim() === shelf.name}
                    >
                      名前を変更
                    </button>
                    <button
                      type="button"
                      data-key={`${key}/up`}
                      aria-label={`棚「${shelf.name}」を前へ`}
                      disabled={busy || i === 0}
                      onClick={() => void move(-1)}
                    >
                      ↑
                    </button>
                    <button
                      type="button"
                      data-key={`${key}/down`}
                      aria-label={`棚「${shelf.name}」を後ろへ`}
                      disabled={busy || i === shelves.length - 1}
                      onClick={() => void move(1)}
                    >
                      ↓
                    </button>
                    <button
                      type="button"
                      class="danger"
                      data-key={`${key}/delete`}
                      aria-label={`棚「${shelf.name}」を削除`}
                      aria-expanded={confirm === key}
                      disabled={busy}
                      onClick={() => {
                        last.current = confirm === key ? [] : [`${key}/keep`];
                        setConfirm(confirm === key ? "" : key);
                      }}
                    >
                      削除
                    </button>
                  </form>
                  {confirm === key && (
                    <div class="shelf-row" role="alert">
                      <p>
                        棚「{shelf.name}
                        」を削除しますか？
                        消えるのは保存した名前と条件だけです。作品、読書記録、タグ、コレクションはそのまま残ります。
                      </p>
                      <button
                        type="button"
                        class="danger"
                        disabled={busy}
                        onClick={() =>
                          void run(["close"], async () => {
                            await client.deleteShelf(shelf.id, shelf.revision);
                            if (
                              props.current?.serverId === server.id &&
                              props.current.id === shelf.id
                            )
                              location.hash = shelfHref();
                          })
                        }
                      >
                        棚だけを削除
                      </button>
                      <button
                        type="button"
                        data-key={`${key}/keep`}
                        disabled={busy}
                        onClick={() => {
                          last.current = [`${key}/delete`];
                          setConfirm("");
                        }}
                      >
                        キャンセル
                      </button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </section>
  );
}
