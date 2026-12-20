import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { Group, Segment } from "../api/types";
import { href } from "../router";
import { clientFor, type ServerConfig } from "../servers";
import { ErrorNote, useAsync } from "./common";
import "./tags.css";

const sameName = (g: Group, name: string) =>
  [g.name, ...(g.aliases ?? [])].some((n) => n.toLowerCase() === name.toLowerCase());

/**
 * Tags of one work (a book and its segments, or an audio or video work),
 * grouped by kind. Administrators add and remove tags here; removing an
 * automatic tag keeps it off on later rescans. Adding a character offers its
 * original works.
 */
export function WorkTags(props: {
  client: HttpClient;
  workId: string;
  segments?: Segment[];
  /** False where a surrounding control already says "タグ". */
  heading?: boolean;
}) {
  const { client, workId, segments = [] } = props;
  const [version, refresh] = useState(0);
  const [target, setTarget] = useState("");
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const data = useAsync(async () => {
    const [kinds, groups, members, status] = await Promise.all([
      client.tagKinds(),
      client.listGroups(),
      client.workMemberships(workId),
      client.getScanStatus(),
    ]);
    return { kinds, groups, members, admin: status.admin };
  }, [client, workId, version]);
  const d = data.data;
  if (!d) return data.error !== undefined ? <ErrorNote error={data.error} /> : null;
  const byId = new Map(d.groups.map((g) => [g.id, g]));
  const attached = d.members
    .filter((m) => m.segmentId === target)
    .map((m) => ({ member: m, group: byId.get(m.groupId) }))
    .filter(
      (x): x is { member: (typeof d.members)[number]; group: Group } => x.group?.kind === "tag",
    );
  const attachedIds = new Set(attached.map((x) => x.group.id));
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
  const edit = (groupId: string, action: "add" | "remove") =>
    client.editMember(groupId, { action, bookId: workId, segmentId: target });
  async function add(kind: string, name: string) {
    const clean = name.trim();
    if (!clean || !d) return;
    // Existing tags and their aliases first, so spellings do not multiply.
    const found = d.groups.find(
      (g) => g.kind === "tag" && g.tagKind === kind && sameName(g, clean),
    );
    const id = found?.id ?? (await client.saveGroup({ kind: "tag", tagKind: kind, name: clean }));
    await edit(id, "add");
    setDrafts((x) => ({ ...x, [kind]: "" }));
  }
  if (!d.admin && attached.length === 0) return null;
  return (
    <section class="work-tags">
      {props.heading !== false && <h2>タグ</h2>}
      {d.admin && segments.length > 0 && (
        <label>
          対象{" "}
          <select value={target} onChange={(e) => setTarget(e.currentTarget.value)}>
            <option value="">作品全体</option>
            {segments.map((s) => (
              <option key={s.id} value={s.id}>
                {s.title}
              </option>
            ))}
          </select>
        </label>
      )}
      <fieldset disabled={busy}>
        {d.kinds.map((k) => {
          const mine = attached.filter((x) => x.group.tagKind === k.id);
          if (!d.admin && mine.length === 0) return null;
          // Originals of attached characters that are not attached yet.
          const offered =
            k.id === "original"
              ? [
                  ...new Set(
                    attached
                      .filter((x) => x.group.tagKind === "character")
                      .flatMap((x) => x.group.originals ?? []),
                  ),
                ]
                  .filter((id) => !attachedIds.has(id))
                  .map((id) => byId.get(id))
                  .filter((g): g is Group => !!g)
              : [];
          const options = d.groups.filter(
            (g) => g.kind === "tag" && g.tagKind === k.id && !attachedIds.has(g.id),
          );
          return (
            <div class={`tag-kind tag-kind-${k.id}`} key={k.id}>
              <h3>{k.label}</h3>
              <p class="chips">
                {mine.map(({ member, group }) =>
                  d.admin ? (
                    <button
                      type="button"
                      class="chip"
                      key={group.id}
                      aria-label={`${group.name} を外す`}
                      onClick={() => run(() => edit(group.id, "remove"))}
                    >
                      {member.auto && "自動 ・ "}
                      {group.name} ×
                    </button>
                  ) : (
                    <a
                      class="chip"
                      key={group.id}
                      href={href({ name: "home", filter: { tag: group.id } })}
                    >
                      {member.auto && "自動 ・ "}
                      {group.name}
                    </a>
                  ),
                )}
                {d.admin &&
                  offered.map((g) => (
                    <button
                      type="button"
                      class="chip suggest"
                      key={g.id}
                      title="キャラクターの原作"
                      onClick={() => run(() => edit(g.id, "add"))}
                    >
                      ＋ {g.name}
                    </button>
                  ))}
              </p>
              {d.admin && (
                <p class="chips">
                  <input
                    aria-label={`${k.label}を追加`}
                    placeholder={`${k.label}の名前`}
                    list={`tag-options-${k.id}`}
                    value={drafts[k.id] ?? ""}
                    onInput={(e) => {
                      const value = e.currentTarget.value;
                      setDrafts((x) => ({ ...x, [k.id]: value }));
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !e.isComposing && e.keyCode !== 229) {
                        e.preventDefault();
                        run(() => add(k.id, drafts[k.id] ?? ""));
                      }
                    }}
                  />
                  <datalist id={`tag-options-${k.id}`}>
                    {options.flatMap((g) =>
                      [g.name, ...(g.aliases ?? [])].map((n) => (
                        <option key={`${g.id}/${n}`} value={n} />
                      )),
                    )}
                  </datalist>
                  <button
                    type="button"
                    disabled={!drafts[k.id]?.trim()}
                    onClick={() => run(() => add(k.id, drafts[k.id] ?? ""))}
                  >
                    ＋ 追加
                  </button>
                </p>
              )}
            </div>
          );
        })}
      </fieldset>
      {error !== undefined && <ErrorNote error={error} />}
    </section>
  );
}

/**
 * Tags of an audio or video work in the playback dock. They load when opened,
 * so the dock makes no extra requests while playing.
 */
export function DockTags(props: { server: ServerConfig; workId: string }) {
  const [open, setOpen] = useState(false);
  const client = clientFor(props.server);
  if (!(client instanceof HttpClient)) return null;
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>タグ</summary>
      {open && (
        <WorkTags
          key={JSON.stringify([props.server.id, props.server.baseUrl, props.workId])}
          client={client}
          workId={props.workId}
          heading={false}
        />
      )}
    </details>
  );
}
