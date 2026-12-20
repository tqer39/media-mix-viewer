import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { Segment } from "../api/types";
import { href } from "../router";
import { findServer } from "../servers";
import { ErrorNote, LinkMark, useAsync } from "./common";
import { dockRequests, OpenPair, useLinkData, useLinkRevision } from "./pairs";
import { TagAdmin } from "./TagAdmin";

export function Groups({
  client,
  serverId,
  bookId,
  segments,
  onFilter,
}: {
  client: HttpClient;
  serverId: string;
  bookId?: string;
  segments?: Segment[];
  onFilter?: (active: boolean) => void;
}) {
  const [version, refresh] = useState(0);
  const [id, setId] = useState("");
  const [name, setName] = useState("");
  const [tagKind, setTagKind] = useState("content");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [confirm, setConfirm] = useState(false);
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
  const books = useLinkData(
    () => (id && !bookId ? client.groupBooks(id) : Promise.resolve([])),
    [client, id, bookId],
    version,
    linkRevision,
  );
  // Audio and video works with the chosen tag, listed after the books.
  const playback = useLinkData(
    () =>
      id && !bookId && data.data?.groups.find((g) => g.id === id)?.kind === "tag"
        ? client.groupPlayback(id)
        : Promise.resolve([]),
    [client, id, bookId, data.data],
    version,
  );
  const kindLabel = (k?: string) => data.data?.kinds.find((x) => x.id === k)?.label ?? "タグ";
  const group = data.data?.groups.find((g) => g.id === id);
  const admin = data.data?.admin;
  function choose(value: string) {
    setId(value);
    setConfirm(false);
    setError(undefined);
    setName("");
    onFilter?.(!!value);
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
                {segment?.title ?? "コレクション"} · {m.auto && "自動 ・ "}
                {g.name}
              </button>
            );
          })}
        </p>
      )}
      <fieldset disabled={busy}>
        <legend>タグ・コレクション</legend>
        <select
          aria-label="タグ・コレクション"
          value={id}
          onChange={(e) => choose(e.currentTarget.value)}
        >
          <option value="">{bookId ? "選択してください" : "すべての作品"}</option>
          {data.data?.groups.map((g) => (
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
            {(["tag", "collection"] as const).map((kind) => (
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
                      : setConfirm(true)
                  }
                >
                  {confirm ? "全作品から削除する" : "削除"}
                </button>
                {confirm && (
                  <button type="button" onClick={() => setConfirm(false)}>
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
      {failure !== undefined && <ErrorNote error={failure} />}
      {id && !bookId && (
        <>
          {books.data?.length === 0 && playback.data?.length === 0 && (
            <p>作品はありません。作品詳細から追加できます。</p>
          )}
          <ol>
            {books.data?.map((b, i) => {
              const route = { serverId, bookId: b.id };
              return (
                <li key={b.id}>
                  <a href={href({ ...route, name: "book" })}>
                    {b.seriesTitle} · {b.meta?.title ?? b.title}
                    {b.linked && <LinkMark />}
                  </a>{" "}
                  <a href={href({ ...route, name: "reader" })}>読む</a>
                  {admin &&
                    group?.kind === "collection" &&
                    (["up", "down", "remove"] as const).map((action, j) => (
                      <button
                        type="button"
                        key={action}
                        disabled={
                          busy ||
                          (j === 0 && i === 0) ||
                          (j === 1 && i === (books.data?.length ?? 0) - 1)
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
