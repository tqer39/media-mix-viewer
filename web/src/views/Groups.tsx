import type { JSX } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type ListFilter, type Segment } from "../api/types";
import { pageCount } from "../listing";
import { href } from "../router";
import { findServer } from "../servers";
import { ErrorNote, LinkMark, useAsync } from "./common";
import { Pager } from "./Pager";
import { dockRequests, OpenPair, useLinkData, useLinkRevision } from "./pairs";
import { narrows } from "./Search";
import { TagAdmin } from "./TagAdmin";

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
  prompt,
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
    onLoaded: (total: number) => void;
  };
  /** No list sits below, so the empty choice asks for one instead of meaning "all". */
  prompt?: boolean;
  /** The token was refused while loading: the owner shows the token form instead. */
  onUnauthorized?: () => void;
}) {
  const [version, refresh] = useState(0);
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
    if (loaded || books.error !== undefined) list?.onLoaded(total);
  }, [loaded, books.error, id, page, size, filterKey]);
  useEffect(() => {
    // A page past the end (books were removed): show the last page instead.
    if (list && id && !bookId && books.data && page > pageCount(total, size))
      list.onPage(pageCount(total, size), true);
  }, [books.data]);
  const group = data.data?.groups.find((g) => g.id === id);
  // Audio and video works with the chosen tag, listed after the books.
  const playback = useLinkData(
    () => (id && !bookId && group?.kind === "tag" ? client.groupPlayback(id) : Promise.resolve([])),
    [client, id, bookId, group?.kind],
    version,
  );
  // On a book page this panel handles collections; tags have their own
  // section (WorkTags), so the two never show different states of a tag.
  const [find, setFind] = useState("");
  const needle = find.trim().toLowerCase();
  const shownGroups = (data.data?.groups ?? []).filter(
    (g) =>
      g.id === id ||
      (bookId
        ? g.kind === "collection"
        : !needle || [g.name, ...(g.aliases ?? [])].some((n) => n.toLowerCase().includes(needle))),
  );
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
  const failure = error ?? data.error ?? books.error;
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
              <button type="button" key={JSON.stringify(m)} onClick={() => choose(g.id)}>
                {segment?.title ?? "コレクション"} · {g.name}
              </button>
            );
          })}
        </p>
      )}
      <fieldset disabled={busy}>
        <legend>タグ・コレクション</legend>
        {!bookId && (
          <input
            type="search"
            aria-label="タグを検索"
            placeholder="タグを検索"
            value={find}
            onInput={(e) => setFind(e.currentTarget.value)}
          />
        )}
        <select
          aria-label="タグ・コレクション"
          value={id}
          onChange={(e) => choose(e.currentTarget.value)}
        >
          <option value="">{bookId || prompt ? "選択してください" : "すべての作品"}</option>
          {shownGroups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.kind === "tag" ? kindLabel(g.tagKind) : "コレクション"} · {g.name}（{g.count}）
            </option>
          ))}
        </select>
        {admin && (
          <>
            <input
              aria-label="名前"
              value={name}
              placeholder="名前"
              onInput={(e) => setName(e.currentTarget.value)}
            />
            {!bookId && (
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
            {(bookId ? (["collection"] as const) : (["tag", "collection"] as const)).map((kind) => (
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
                          choose("");
                        })
                      : setConfirm(id)
                  }
                >
                  {confirm ? "全作品から削除する" : "削除"}
                </button>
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
      {admin && !bookId && group?.kind === "tag" && data.data && (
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
      {id && !bookId && (
        <>
          {group?.kind === "collection" && (filter?.sort || filter?.order) && (
            <p class="muted">コレクションは登録順で表示します（並び替えは使いません）。</p>
          )}
          {admin && group?.kind === "collection" && narrowed && (
            <p class="muted">
              検索や作者・サークル・タグで絞り込んでいる間は順番を入れ替えられません。絞り込みを解除してから並べ替えてください。
            </p>
          )}
          {books.data && total === 0 && playback.data?.length === 0 && (
            <p>作品はありません。作品詳細から追加できます。</p>
          )}
          {list && total > 0 && (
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
                  {admin &&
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
          {(playback.data?.length ?? 0) > 0 && (
            <ul>
              {playback.data?.map((w) => {
                const server = findServer(serverId);
                return (
                  <li key={w.id}>
                    {w.meta?.title ?? w.title}{" "}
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
