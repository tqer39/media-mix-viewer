import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { Group, TagKind } from "../api/types";
import { ErrorNote } from "./common";
import "./tags.css";

const splitNames = (s: string) =>
  s
    .split(/[\n,、，]/)
    .map((v) => v.trim())
    .filter(Boolean);

/**
 * Administrator settings of one tag: its kind, other spellings (aliases),
 * the original works of a character, and merging it into another tag. The
 * merged tag's name becomes an alias, so nothing recreates it.
 */
export function TagAdmin(props: {
  client: HttpClient;
  group: Group;
  groups: Group[];
  kinds: TagKind[];
  /** Called after a change; with an ID when the selection should move. */
  onChange: (select?: string) => void;
}) {
  const { client, group, groups, kinds } = props;
  const [kind, setKind] = useState(group.tagKind ?? "content");
  const [aliases, setAliases] = useState((group.aliases ?? []).join("、"));
  const [originals, setOriginals] = useState<string[]>(group.originals ?? []);
  const [into, setInto] = useState("");
  // Merging deletes this tag: confirm with both sides spelled out first.
  const [confirmMerge, setConfirmMerge] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const tags = groups.filter((g) => g.kind === "tag" && g.id !== group.id);
  const target = tags.find((g) => g.id === into);
  async function run(fn: () => Promise<void>, select?: string) {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
      props.onChange(select);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  const label = (g: Group) =>
    `${kinds.find((k) => k.id === g.tagKind)?.label ?? "タグ"} · ${g.name}`;
  return (
    <fieldset class="tag-admin" disabled={busy}>
      <legend>タグの設定 · {group.name}</legend>
      <label>
        種類
        <span class="chips">
          <select value={kind} onChange={(e) => setKind(e.currentTarget.value)}>
            {kinds.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
          <button
            type="button"
            disabled={kind === group.tagKind}
            onClick={() =>
              run(() =>
                client
                  .saveGroup({ kind: "tag", name: group.name, tagKind: kind }, group.id)
                  .then(() => {}),
              )
            }
          >
            種類を変える
          </button>
        </span>
      </label>
      <label>
        別名（略称・かな・英語名など。読点区切り）
        <span class="chips">
          <input value={aliases} onInput={(e) => setAliases(e.currentTarget.value)} />
          <button
            type="button"
            onClick={() => run(() => client.setAliases(group.id, splitNames(aliases)))}
          >
            別名を保存
          </button>
        </span>
      </label>
      {group.tagKind === "character" && (
        <label>
          原作
          <span class="chips">
            <select
              multiple
              onChange={(e) =>
                setOriginals([...e.currentTarget.selectedOptions].map((o) => o.value))
              }
            >
              {tags
                .filter((g) => g.tagKind === "original")
                .map((g) => (
                  <option key={g.id} value={g.id} selected={originals.includes(g.id)}>
                    {g.name}
                  </option>
                ))}
            </select>
            <button
              type="button"
              onClick={() => run(() => client.setOriginals(group.id, originals))}
            >
              原作を保存
            </button>
          </span>
        </label>
      )}
      <label>
        別のタグにまとめる（このタグの名前は別名として残ります）
        <span class="chips">
          <select
            value={into}
            onChange={(e) => {
              setInto(e.currentTarget.value);
              setConfirmMerge(false);
            }}
          >
            <option value="">まとめ先を選ぶ</option>
            {tags.map((g) => (
              <option key={g.id} value={g.id}>
                {label(g)}
              </option>
            ))}
          </select>
          <button
            type="button"
            disabled={!into || confirmMerge}
            onClick={() => setConfirmMerge(true)}
          >
            まとめる
          </button>
        </span>
      </label>
      {confirmMerge && target && (
        <p role="alert">
          {label(group)}（{group.count} 件）を {label(target)}（{target.count}{" "}
          件）にまとめます。まとめた側のタグは消え、元に戻せません。
          <button
            type="button"
            class="danger"
            onClick={() => run(() => client.mergeTags(group.id, into), into)}
          >
            まとめて消す
          </button>
          <button type="button" onClick={() => setConfirmMerge(false)}>
            キャンセル
          </button>
        </p>
      )}
      {error !== undefined && <ErrorNote error={error} />}
    </fieldset>
  );
}
