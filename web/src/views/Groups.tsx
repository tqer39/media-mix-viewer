import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type Group, type ListFilter, type Segment } from "../api/types";
import { useGroupChanges } from "../groupChanges";
import { pageCount } from "../listing";
import { href } from "../router";
import { endpointTagOf, findServer } from "../servers";
import { ErrorNote, LinkMark, useAsync } from "./common";
import { ReadingCount, useFrequency } from "./Frequency";
import { Pager } from "./Pager";
import { dockRequests, OpenPair, useLinkData, useLinkRevision } from "./pairs";
import { narrows } from "./Search";
import { TagAdmin } from "./TagAdmin";
import { workLabels } from "./workLabels";

/** Volumes in the trash, which only administrators are told of: `count` is without them. */
const inTrash = (g: Group) => (g.trashCount ? `、ゴミ箱に ${g.trashCount.toLocaleString()}` : "");

export function Groups({
  client,
  serverId,
  bookId,
  segments,
  selected,
  onSelect,
  tools,
  filter,
  list,
  browse,
  names,
  onUnauthorized,
}: {
  client: HttpClient;
  serverId: string;
  bookId?: string;
  segments?: Segment[];
  /** On the home screen the chosen filter lives in the URL. */
  selected?: string;
  /** `replace` corrects the URL (a filter that no longer exists) without a history entry. */
  onSelect?: (id: string, replace?: boolean) => void;
  /** Display options of the home list, shown below the filter. */
  tools?: JSX.Element;
  /** Search and sort of the home list, applied to the chosen group's books. */
  filter?: ListFilter;
  list?: {
    page: number;
    size: number;
    /** `replace` corrects the URL without adding a history entry. */
    onPage: (page: number, replace?: boolean) => void;
    /** Called with the group size when the page the props ask for is on screen. */
    onLoaded?: (total: number) => void;
  };
  browse?: "tag" | "collection";
  /** Where tags and collections are browsed, the search for a name and the category live in the URL. */
  names?: {
    find: string;
    category: string;
    /** False when the URL could not be changed; the text then stays here. */
    onFind: (find: string) => boolean;
    onCategory: (category: string, replace?: boolean) => void;
  };
  /** The token was refused while loading: the owner shows the token form instead. */
  onUnauthorized?: () => void;
}) {
  const [edits, refresh] = useState(0);
  const version = edits + useGroupChanges();
  const filterKey = JSON.stringify(filter ?? {});
  // Up and down swap neighbours in the whole collection, so they only make
  // sense while every book of it is listed.
  const narrowed = narrows(filter);
  const [ownId, setId] = useState("");
  const id = onSelect ? (selected ?? "") : ownId;
  const page = list?.page ?? 1;
  const size = list?.size ?? 500;
  const [name, setName] = useState("");
  const [tagKind, setTagKind] = useState("content");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  // The pending deletion names its group: the selection can also change through
  // the URL (browser back), and a confirmation must never carry over to another group.
  const [confirmFor, setConfirm] = useState("");
  const confirm = confirmFor !== "" && confirmFor === id;
  useEffect(() => {
    setConfirm("");
    setError(undefined);
    setName("");
  }, [id]);
  const data = useAsync(async () => {
    const [groups, status, members, kinds] = await Promise.all([
      client.listGroups(),
      client.getScanStatus(),
      bookId ? client.memberships(bookId) : [],
      client.tagKinds(),
    ]);
    return { groups, admin: status.admin, members, kinds };
  }, [client, version, bookId]);
  const linkRevision = useLinkRevision(client);
  // The error a list keeps showing may belong to the previous group; remember
  // which group's request failed so a 404 is only acted on for that group.
  const failedFor = useRef("");
  const books = useLinkData(
    () =>
      id && !bookId
        ? client
            .groupBooks(id, { offset: (page - 1) * size, limit: size }, filter)
            .catch((e: unknown) => {
              failedFor.current = id;
              throw e;
            })
        : Promise.resolve({ items: [], total: 0 }),
    [client, id, bookId, page, size, filterKey],
    version,
    linkRevision,
  );
  const total = books.data?.total ?? 0;
  const loaded = !books.loading && books.data !== undefined;
  useEffect(() => {
    if (loaded || books.error !== undefined) list?.onLoaded?.(total);
  }, [loaded, books.error, id, page, size, filterKey]);
  useEffect(() => {
    // A page past the end (books were removed): show the last page instead.
    if (list && id && !bookId && books.data && page > pageCount(total, size))
      list.onPage(pageCount(total, size), true);
  }, [books.data]);
  const group = data.data?.groups.find((g) => g.id === id && (!browse || g.kind === browse));
  // Audio and video works with the chosen tag, listed after the books.
  const playback = useLinkData(
    () => (id && !bookId && group?.kind === "tag" ? client.groupPlayback(id) : Promise.resolve([])),
    [client, id, bookId, group?.kind],
    version,
  );
  const mediaNames = workLabels(playback.data ?? []);
  // On a book page this panel handles collections; tags have their own
  // section (WorkTags), so the two never show different states of a tag.
  const [editing, setEditing] = useState(false);
  const [ownCategory, setCategory] = useState("");
  const category = names?.category ?? ownCategory;
  const [limit, setLimit] = useState(24);
  // Typed text the URL does not have: without `names`, or when the browser refused it.
  const [typed, setTyped] = useState<{ over: string; text: string }>();
  const inUrl = names?.find ?? "";
  const find = typed?.over === inUrl ? typed.text : inUrl;
  function setFind(text: string) {
    setTyped(names?.onFind(text) ? undefined : { over: inUrl, text });
  }
  const needle = find.trim().toLowerCase();
  const allGroups = data.data?.groups ?? [];
  const named = (g: (typeof allGroups)[number]) =>
    !needle || [g.name, ...(g.aliases ?? [])].some((n) => n.toLowerCase().includes(needle));
  const shownGroups = browse
    ? []
    : allGroups.filter((g) => g.id === id || (bookId ? g.kind === "collection" : named(g)));
  const matches = !browse
    ? []
    : allGroups.filter(
        (g) => g.kind === browse && (!category || g.tagKind === category) && named(g),
      );
  useEffect(() => {
    if (category && data.data && !data.data.kinds.some((k) => k.id === category))
      names?.onCategory("", true);
  }, [data.data, category]);
  const frequency = useFrequency([client], () => refresh((v) => v + 1));
  if (browse === "tag") matches.sort((a, b) => frequency.compare(a.frequency, b.frequency));
  const kindLabel = (k?: string) => data.data?.kinds.find((x) => x.id === k)?.label ?? "タグ";
  useEffect(() => {
    // A filter from history or a link may name a group that was deleted: drop it
    // from the URL instead of leaving an error the selector cannot clear.
    // A group chosen here (just created) may be missing only from the list
    // loaded before it existed.
    if (onSelect && id && data.data && !group && (id !== chosen.current || missing.current === id))
      onSelect("", true);
  }, [data.data, id]);
  // The group list may be older than the selection (deleted in another tab, then
  // browser back): a 404 for its books reloads the list once, which drops it above.
  const missing = useRef("");
  useEffect(() => {
    if (
      onSelect &&
      id &&
      books.error instanceof ApiError &&
      books.error.status === 404 &&
      failedFor.current === id &&
      missing.current !== id
    ) {
      missing.current = id;
      refresh((v) => v + 1);
    }
  }, [books.error, id]);
  const admin = data.data?.admin;
  const edit = admin && editing;
  const noun =
    bookId || browse === "collection" ? "コレクション" : browse ? "タグ" : "タグ・コレクション";
  const chosen = useRef("");
  function choose(value: string) {
    chosen.current = value;
    if (onSelect) onSelect(value);
    else setId(value);
    setConfirm("");
    setError(undefined);
    setName("");
  }
  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
      refresh((v) => v + 1);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  const failure = error ?? data.error ?? books.error ?? playback.error;
  const denied =
    (data.error instanceof ApiError && data.error.status === 401) ||
    (books.error instanceof ApiError && books.error.status === 401);
  useEffect(() => {
    if (denied) onUnauthorized?.();
  }, [denied]);
  return (
    <section class="groups">
      {bookId && (
        <p>
          {data.data?.members.map((m) => {
            const g = data.data?.groups.find((g) => g.id === m.groupId);
            const segment = segments?.find((s) => s.id === m.segmentId);
            // Tags are shown by kind in the tag section of the page.
            if (!g || g.kind === "tag" || (m.segmentId && !segment)) return null;
            return (
              <a
                key={JSON.stringify(m)}
                href={href({
                  name: "tags",
                  params: { server: serverId, kind: "collection", group: g.id },
                })}
              >
                {segment?.title ?? "コレクション"} · {g.name}
              </a>
            );
          })}
        </p>
      )}
      <fieldset disabled={busy}>
        <legend>{noun}</legend>
        {!bookId && (
          <input
            type="search"
            aria-label={`${noun}を検索`}
            placeholder={browse === "collection" ? "名前で検索" : "名前・別名で検索"}
            value={find}
            onInput={(e) => {
              setFind(e.currentTarget.value);
              setLimit(24);
            }}
          />
        )}
        {browse ? (
          <>
            {browse === "tag" && (
              <select
                aria-label="種類で絞り込み"
                value={category}
                onChange={(e) => {
                  (names?.onCategory ?? setCategory)(e.currentTarget.value);
                  setLimit(24);
                }}
              >
                <option value="">すべての種類</option>
                {data.data?.kinds.map((k) => (
                  <option value={k.id} key={k.id}>
                    {k.label}
                  </option>
                ))}
              </select>
            )}
            {browse === "tag" && frequency.controls}
            <div class="group-options">
              {matches.slice(0, limit).map((g) => (
                <button
                  type="button"
                  key={g.id}
                  style={{ fontSize: frequency.size(g.frequency) }}
                  aria-pressed={id === g.id}
                  disabled={browse === "tag" && frequency.forgetting && !g.frequency}
                  onClick={() =>
                    browse === "tag" && frequency.forgetting
                      ? frequency.forget(client, "tag", g.id, g.name)
                      : choose(id === g.id ? "" : g.id)
                  }
                >
                  {g.kind === "tag" && <small>{kindLabel(g.tagKind)} </small>}
                  {browse === "tag" && frequency.forgetting && g.frequency ? "消去：" : ""}
                  {g.name} <strong>{g.count}</strong>
                  {!!g.trashCount && <small>（ゴミ箱に {g.trashCount.toLocaleString()}）</small>}
                  <ReadingCount value={g.frequency} />
                </button>
              ))}
              {matches.length > limit && (
                <button type="button" onClick={() => setLimit(limit + 24)}>
                  さらに表示（残り{matches.length - limit}件）
                </button>
              )}
              {data.data && !matches.length && (
                <p>
                  {needle || category
                    ? "条件に合う項目はありません。"
                    : `${noun}はまだありません。`}
                </p>
              )}
            </div>
            {group && (
              <button type="button" onClick={() => choose("")}>
                {group.name} の選択を解除
              </button>
            )}
          </>
        ) : (
          <select aria-label={noun} value={id} onChange={(e) => choose(e.currentTarget.value)}>
            <option value="">{bookId ? "選択してください" : "すべての作品"}</option>
            {shownGroups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.kind === "tag" ? kindLabel(g.tagKind) : "コレクション"} · {g.name}（{g.count}
                {inTrash(g)}）
              </option>
            ))}
          </select>
        )}
        {admin && (
          <button
            type="button"
            class="edit-groups"
            aria-expanded={editing}
            onClick={() => {
              setEditing(!editing);
              setConfirm("");
              setName("");
              setError(undefined);
            }}
          >
            {editing ? "編集を終える" : `${noun}を編集`}
          </button>
        )}
        {edit && (
          <>
            <input
              aria-label="名前"
              value={name}
              placeholder="名前"
              onInput={(e) => setName(e.currentTarget.value)}
            />
            {!bookId && browse !== "collection" && (
              <select
                aria-label="タグの種類"
                value={tagKind}
                onChange={(e) => setTagKind(e.currentTarget.value)}
              >
                {data.data?.kinds.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.label}
                  </option>
                ))}
              </select>
            )}
            {(bookId
              ? (["collection"] as const)
              : browse
                ? [browse]
                : (["tag", "collection"] as const)
            ).map((kind) => (
              <button
                type="button"
                key={kind}
                disabled={!name.trim()}
                onClick={() =>
                  run(async () =>
                    choose(
                      await client.saveGroup(
                        kind === "tag" ? { kind, name, tagKind } : { kind, name },
                      ),
                    ),
                  )
                }
              >
                {kind === "tag" ? `${kindLabel(tagKind)}のタグ` : "コレクション"}を作成
              </button>
            ))}
            {group && (
              <>
                <button
                  type="button"
                  disabled={!name.trim()}
                  onClick={() =>
                    run(async () => choose(await client.saveGroup({ ...group, name }, id)))
                  }
                >
                  名前変更
                </button>
                <button
                  type="button"
                  class="danger"
                  onClick={() =>
                    confirm
                      ? run(async () => {
                          await client.deleteGroup(id);
                          // As for one that turns out to be gone: no way back to it.
                          chosen.current = "";
                          if (onSelect) onSelect("", true);
                          else setId("");
                        })
                      : setConfirm(id)
                  }
                >
                  {confirm ? "全作品から削除する" : "削除"}
                </button>
                {confirm && (
                  <p role="alert">
                    「{group.name}」を全作品から削除します。作品と読書記録は残ります。
                    {!!group.hiddenCount &&
                      `隠した本に ${group.hiddenCount.toLocaleString()} 件付いています。消すと、戻しても付きません。`}
                    {!!group.trashCount &&
                      `ゴミ箱の本に ${group.trashCount.toLocaleString()} 件付いています。消すと、戻しても付きません。`}
                  </p>
                )}
                {confirm && (
                  <button type="button" onClick={() => setConfirm("")}>
                    キャンセル
                  </button>
                )}
                {bookId &&
                  [
                    { id: "", title: "作品" },
                    ...(group.kind === "tag" ? (segments ?? []) : []),
                  ].map((s) => {
                    const attached = data.data?.members.some(
                      (m) => m.groupId === id && m.segmentId === s.id,
                    );
                    return (
                      <button
                        type="button"
                        key={s.id}
                        onClick={() =>
                          run(() =>
                            client.editMember(id, {
                              action: attached ? "remove" : "add",
                              bookId,
                              segmentId: s.id,
                            }),
                          )
                        }
                      >
                        {s.title}
                        {attached ? "から外す" : "に追加"}
                      </button>
                    );
                  })}
              </>
            )}
          </>
        )}
      </fieldset>
      {edit && !bookId && group?.kind === "tag" && data.data && (
        <TagAdmin
          key={group.id}
          client={client}
          group={group}
          groups={data.data.groups}
          kinds={data.data.kinds}
          onChange={(next) => {
            refresh((v) => v + 1);
            if (next !== undefined) choose(next);
          }}
        />
      )}
      {!bookId && tools}
      {failure !== undefined && <ErrorNote error={failure} />}
      {id && !bookId && (!browse || group) && (
        <>
          {browse && group && (
            <h2>
              {group.name}{" "}
              <small>
                （{group.count}件{group.trashCount ? `${inTrash(group)}件` : ""}）
              </small>
            </h2>
          )}
          {group?.kind === "collection" && (filter?.sort || filter?.order) && (
            <p class="muted">コレクションは登録順で表示します（並び替えは使いません）。</p>
          )}
          {edit && group?.kind === "collection" && narrowed && (
            <p class="muted">
              検索や作者・サークル・タグで絞り込んでいる間は順番を入れ替えられません。絞り込みを解除してから並べ替えてください。
            </p>
          )}
          {books.data && total === 0 && playback.data?.length === 0 && (
            <p>作品はありません。作品詳細から追加できます。</p>
          )}
          {list && total > (browse ? size : 0) && (
            <Pager
              label="ページ（上）"
              page={page}
              size={size}
              total={total}
              onPage={(n) => list.onPage(n)}
            />
          )}
          <ol start={(page - 1) * size + 1}>
            {books.data?.items.map((b, i) => {
              const index = (page - 1) * size + i;
              const route = { serverId, bookId: b.id };
              return (
                <li key={b.id}>
                  <a href={href({ ...route, name: "book" })}>
                    {b.seriesTitle} · {b.meta?.title ?? b.title}
                    {b.linked && <LinkMark />}
                  </a>{" "}
                  <a
                    href={href({
                      ...route,
                      name: "reader",
                      // An ordered collection is read in its own order, book after book.
                      ...(group?.kind === "collection" ? { list: id } : {}),
                    })}
                  >
                    読む
                  </a>
                  {group?.kind === "tag" && !!b.matchedSegments?.length && (
                    <div class="chapter-matches">
                      <span class="muted">該当する話</span>
                      {b.matchedSegments.map((segment) => (
                        <a
                          key={segment.id}
                          href={href({
                            ...route,
                            name: "reader",
                            page: segment.startPage,
                            at: endpointTagOf(serverId),
                          })}
                        >
                          {segment.title}（p.{segment.startPage + 1}）から読む
                        </a>
                      ))}
                    </div>
                  )}
                  {edit &&
                    group?.kind === "collection" &&
                    (["up", "down", "remove"] as const).map((action, j) => (
                      <button
                        type="button"
                        key={action}
                        disabled={
                          busy ||
                          (j < 2 && narrowed) ||
                          (j === 0 && index === 0) ||
                          (j === 1 && index === total - 1)
                        }
                        onClick={() => run(() => client.editMember(id, { bookId: b.id, action }))}
                      >
                        {["上へ", "下へ", "外す"][j]}
                      </button>
                    ))}
                </li>
              );
            })}
          </ol>
          {list && total > size && (
            <Pager
              label="ページ（下）"
              page={page}
              size={size}
              total={total}
              onPage={(n) => list.onPage(n)}
              jump
            />
          )}
          {narrowed && (playback.data?.length ?? 0) > 0 && (
            <p class="muted">
              音声・動画は、ほかの条件に関係なくこのタグのものをすべて表示します。
            </p>
          )}
          {(playback.data?.length ?? 0) > 0 && (
            <ul>
              {playback.data?.map((w) => {
                const server = findServer(serverId);
                return (
                  <li key={w.id}>
                    {mediaNames.get(w.id)}{" "}
                    {server && w.tracks.some((t) => t.mime) && (
                      <button
                        type="button"
                        onClick={() => dockRequests.dispatchEvent(new OpenPair(server, w.id))}
                      >
                        再生
                      </button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}
    </section>
  );
}
