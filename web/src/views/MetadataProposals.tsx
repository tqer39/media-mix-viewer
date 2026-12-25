import { useEffect, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { components } from "../api/schema.gen";
import { ApiError } from "../api/types";
import { href } from "../router";
import { ErrorNote, useAsync } from "./common";

type Field = components["schemas"]["MetadataField"];
// Only parse URLs approved by the server. Browser parse errors must not block rejection.
function evidenceLink(raw: string): URL | undefined {
  try {
    const url = new URL(raw);
    return url.protocol === "https:" || url.protocol === "http:" ? url : undefined;
  } catch {
    return;
  }
}
const labels: Record<Field, string> = {
  author: "作者",
  circle: "サークル",
  publisher: "出版社",
  genre: "ジャンル",
  character: "キャラクター",
  series: "シリーズ",
  content: "内容タグ",
  fanza: "FANZA 商品番号",
};

function CollectionTargets({ client, serverId }: { client: HttpClient; serverId: string }) {
  const [offset, setOffset] = useState(0);
  const limit = 25;
  const page = useAsync(() => client.metadataTargets(offset, limit), [client, offset], true);
  return (
    <section>
      <p>FANZA 商品番号が1件の巻を先に表示します。巻を開いて調べる欄を選んでください。</p>
      {page.loading && <p>読み込み中…</p>}
      {page.error !== undefined && <ErrorNote error={page.error} />}
      {page.data?.items.length === 0 && <p>このページに収集対象はありません。</p>}
      <ul>
        {page.data?.items.map((v) => (
          <li key={v.workId}>
            <a href={href({ name: "book", serverId, bookId: v.workId })}>{v.title || v.workId}</a>{" "}
            {v.singleNumber && <strong>商品番号1件 </strong>}
            {v.missing.map((f) => labels[f]).join("、")}
          </li>
        ))}
      </ul>
      <div class="actions">
        <button
          type="button"
          disabled={page.loading || offset === 0}
          onClick={() => setOffset(offset - limit)}
        >
          前へ
        </button>
        <span>{1 + offset / limit} ページ</span>
        <button
          type="button"
          disabled={page.loading || !page.data?.more}
          onClick={() => setOffset(offset + limit)}
        >
          次へ
        </button>
      </div>
    </section>
  );
}

export function MetadataProposals({
  serverId,
  client,
  workId,
  revision = 0,
  onAccepted,
}: {
  serverId: string;
  client: HttpClient;
  workId: string;
  /** A new number reads the proposals and held tags again. */
  revision?: number;
  onAccepted: () => void | Promise<void>;
}) {
  const [showTargets, setShowTargets] = useState(false);
  const [reload, setReload] = useState(0);
  const review = useAsync(
    async () => ((await client.getScanStatus()).admin ? client.reviewMetadata(workId) : null),
    [client, workId, reload, revision],
    true,
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [terms, setTerms] = useState("");
  const [fields, setFields] = useState<Field[]>([]);
  const [token, setToken] = useState("");
  const [selected, setSelected] = useState<Record<string, string>>({});
  useEffect(() => {
    if (!token) return;
    const timer = setTimeout(() => setToken(""), 15 * 60 * 1000);
    return () => clearTimeout(timer);
  }, [token]);
  const data = review.data;
  if (!data) return review.error ? <ErrorNote error={review.error} /> : null;
  const { version, missing, items, held } = data;
  const chosen = fields.filter((f) => missing.includes(f));
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
    } catch (e) {
      setError(e);
      if (e instanceof ApiError && e.status === 409) {
        setSelected({});
        setReload((n) => n + 1);
      }
    } finally {
      setBusy(false);
    }
  };
  const refresh = () => {
    setSelected({});
    setReload((n) => n + 1);
  };
  return (
    <details class="proposal-panel">
      <summary>
        作品情報の候補（{items.length}件{held.length > 0 && `・保留中のタグ ${held.length}件`}）
      </summary>
      <fieldset disabled={busy || review.loading}>
        <div class="actions">
          <button
            type="button"
            onClick={() => {
              setError(undefined);
              refresh();
            }}
          >
            候補を更新
          </button>
          <button
            type="button"
            aria-expanded={showTargets}
            onClick={() => setShowTargets(!showTargets)}
          >
            {showTargets ? "収集対象を閉じる" : "収集対象を表示"}
          </button>
          <small class="muted">公式連携は無効です</small>
        </div>
        {showTargets && <CollectionTargets key={reload} client={client} serverId={serverId} />}
        <p class="muted">
          出典 URL は ASCII ホストのみです。国際化ドメイン名は Unicode・Punycode ともに使えません。
        </p>
        {review.error !== undefined && <ErrorNote error={review.error} />}
        {error !== undefined &&
          (error instanceof ApiError && error.status === 409 ? (
            <p role="alert">作品情報が変わりました。最新の候補を確認してください。</p>
          ) : (
            <ErrorNote error={error} />
          ))}
        {held.length > 0 && (
          <p>
            保留中の内容タグ: {held.map((h) => `「${h.name}」`).join("")}
            。同じ名前の候補があれば、採用と一緒に解除できます。候補がなければ「タグ」の「タグを編集」で外せます。
          </p>
        )}
        {items.map((p) => {
          const evidence = p.evidenceValid === true ? evidenceLink(p.url) : undefined;
          const link = held.find(
            (h) => h.name === p.value && p.field !== "content" && p.field !== "fanza",
          );
          const groupId = link && selected[p.id] === link.id ? link.id : undefined;
          const decide = (accept: boolean) =>
            run(async () => {
              if (
                accept &&
                groupId &&
                !confirm(`候補を採用し、この作品の保留タグ「${p.value}」を解除しますか？`)
              )
                return;
              await client.decideMetadata(workId, p.id, accept, {
                version,
                groupId: accept ? groupId : undefined,
              });
              refresh();
              if (accept) await onAccepted();
            });
          return (
            <article key={p.id}>
              <strong>
                {labels[p.field]}　未入力 → {p.value}
              </strong>
              <p>{p.reason}</p>
              <p class="muted">
                エージェント調査 ·{" "}
                {evidence ? (
                  <a target="_blank" rel="noreferrer noopener" href={evidence.href}>
                    {evidence.hostname} ↗
                  </a>
                ) : (
                  "出典リンクを表示できません"
                )}{" "}
                · {new Date(p.observedAt).toLocaleString()}
              </p>
              {evidence && link && (
                <label>
                  <input
                    type="checkbox"
                    checked={!!groupId}
                    onChange={(e) =>
                      setSelected({ ...selected, [p.id]: e.currentTarget.checked ? link.id : "" })
                    }
                  />
                  保留中の内容タグ「{link.name}」も解除する
                </label>
              )}
              <div class="actions">
                <button
                  type="button"
                  class="primary"
                  disabled={!evidence}
                  onClick={() => decide(true)}
                >
                  採用
                </button>
                <button type="button" onClick={() => decide(false)}>
                  却下
                </button>
              </div>
            </article>
          );
        })}
        {missing.length > 0 && (
          <>
            <h3>空欄をエージェントに調べてもらう</h3>
            <p>
              選んだ項目と入力した検索語だけを共有します。検索語は外部の検索サービスに送られます。パスや秘密は入力しないでください。
            </p>
            <div class="actions">
              {missing.map((f) => (
                <label key={f}>
                  <input
                    type="checkbox"
                    value={f}
                    checked={chosen.includes(f)}
                    onChange={(e) =>
                      setFields(
                        e.currentTarget.checked ? [...chosen, f] : chosen.filter((x) => x !== f),
                      )
                    }
                  />
                  {labels[f]}
                </label>
              ))}
            </div>
            <label>
              検索語
              <input
                type="text"
                autoComplete="off"
                maxLength={120}
                value={terms}
                onInput={(e) => setTerms(e.currentTarget.value)}
              />
            </label>
            <button
              type="button"
              disabled={!terms.trim() || !chosen.length}
              onClick={() =>
                run(async () => {
                  const grant = await client.grantMetadata(workId, {
                    terms: [terms.trim()],
                    fields: chosen,
                    version,
                  });
                  setToken(grant.token);
                })
              }
            >
              一時トークンを発行
            </button>
          </>
        )}
        {token && (
          <div role="status">
            <p>
              15分間有効です。作品 ID <code>{workId}</code> と接続先を指定し、metadata-proposals
              スキルに秘密として渡してください。チャットには貼らないでください。
            </p>
            <input
              aria-label="一時トークン"
              type="password"
              autoComplete="off"
              readOnly
              value={token}
              onFocus={(e) => e.currentTarget.select()}
            />
            <button
              type="button"
              onClick={() =>
                run(async () => {
                  await navigator.clipboard.writeText(token);
                  setToken("");
                })
              }
            >
              コピーして表示を閉じる
            </button>
            <button type="button" onClick={() => setToken("")}>
              表示を閉じる
            </button>
          </div>
        )}
        <button
          type="button"
          onClick={() =>
            run(async () => {
              await client.revokeMetadata(workId);
              setToken("");
            })
          }
        >
          この作品のトークンを失効
        </button>
      </fieldset>
    </details>
  );
}
