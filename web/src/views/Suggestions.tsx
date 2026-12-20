import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { components } from "../api/schema.gen";
import type { Group, TagKind } from "../api/types";
import { ErrorNote, useAsync } from "./common";

type Candidate = components["schemas"]["Suggestion"];
type Decision = components["schemas"]["SuggestionDecision"];

export function Suggestions({
  client,
  workId,
  segmentId,
  groups,
  kinds,
  run,
}: {
  client: HttpClient;
  workId: string;
  segmentId: string;
  groups: Group[];
  kinds: TagKind[];
  run: (fn: () => Promise<void>) => Promise<void>;
}) {
  const result = useAsync(() => client.suggestions(workId, segmentId), [client, workId, segmentId]);
  const [into, setInto] = useState<Record<string, string>>({});
  const [selected, setSelected] = useState<string[]>([]);
  if (result.error !== undefined) return <ErrorNote error={result.error} />;
  const data = result.data;
  if (!data) return <p>おすすめのタグを確認中…</p>;
  function decide(action: Decision["action"], candidates: Candidate[]) {
    const items = candidates.map((c) => ({
      key: c.key,
      segmentId,
      ...(c.new ? { name: c.name, tagKind: c.tagKind } : {}),
      ...(action === "accept" && into[c.key] ? { into: into[c.key] } : {}),
    }));
    return run(() => client.decideSuggestions(workId, { action, items }));
  }
  const label = (kind: string) => kinds.find((k) => k.id === kind)?.label ?? kind;
  function list(items: Candidate[], action: "accept" | "undo" | "show") {
    return (
      <ul class="tag-suggestions">
        {items.map((c) => (
          <li key={c.key}>
            {action === "accept" && (
              <input
                type="checkbox"
                aria-label={`${c.name}を選択`}
                checked={selected.includes(c.key)}
                onChange={(e) =>
                  setSelected(
                    e.currentTarget.checked
                      ? [...selected, c.key]
                      : selected.filter((k) => k !== c.key),
                  )
                }
              />
            )}
            <strong>{c.name}</strong>（{label(c.tagKind)}）
            {action === "accept" && (
              <>
                <small>{c.reasons.map((r) => r.text).join("、")}</small>
                {c.new && (
                  <select
                    aria-label={`${c.name}の登録先`}
                    value={into[c.key] ?? ""}
                    onChange={(e) => setInto({ ...into, [c.key]: e.currentTarget.value })}
                  >
                    <option value="">新しいタグを作成</option>
                    {groups
                      .filter((g) => g.kind === "tag" && g.tagKind === c.tagKind)
                      .map((g) => (
                        <option key={g.id} value={g.id}>
                          {g.name} の別名にする
                        </option>
                      ))}
                  </select>
                )}
              </>
            )}
            {action === "accept" ? (
              <>
                <button
                  type="button"
                  aria-label={`${c.name}を採用`}
                  onClick={() => decide("accept", [c])}
                >
                  採用
                </button>
                <button type="button" onClick={() => decide("hide", [c])}>
                  今後出さない
                </button>
              </>
            ) : (
              <button type="button" onClick={() => decide(action, [c])}>
                {action === "undo" ? "採用を取り消す" : "再表示"}
              </button>
            )}
          </li>
        ))}
      </ul>
    );
  }
  const open = data.open.filter((c) => c.reasons.some((r) => r.text.trim()));
  const fresh = open.filter((c) => c.new);
  return (
    <section>
      <h3>おすすめのタグ</h3>
      {open.length > 0 && (
        <p class="muted">
          理由を確認して採用できます。「今後出さない」は選択中の対象にだけ適用されます。
        </p>
      )}
      {!open.length && <p>候補はありません。</p>}
      {list(
        open.filter((c) => !c.new),
        "accept",
      )}
      {fresh.length > 0 && (
        <>
          <h4>新規の候補</h4>
          {list(fresh, "accept")}
        </>
      )}
      {open.length > 1 && (
        <button
          type="button"
          disabled={!selected.length}
          onClick={() =>
            decide(
              "accept",
              open.filter((c) => selected.includes(c.key)),
            )
          }
        >
          選択したタグを採用（{selected.length}）
        </button>
      )}
      {data.accepted.length > 0 && (
        <details open>
          <summary>採用済み（{data.accepted.length}）</summary>
          {list(data.accepted, "undo")}
        </details>
      )}
      {data.hidden.length > 0 && (
        <details>
          <summary>非表示（{data.hidden.length}）</summary>
          {list(data.hidden, "show")}
        </details>
      )}
    </section>
  );
}
