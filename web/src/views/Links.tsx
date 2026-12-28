import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { components } from "../api/schema.gen";
import { ApiError } from "../api/types";
import { href } from "../router";
import { clientFor, type ServerConfig } from "../servers";
import { ErrorNote, Thumb } from "./common";
import { dockRequests, OpenPair, preferred, useLinkData, useLinkRevision } from "./pairs";
import { labels, workLabels } from "./workLabels";
import "./links.css";

type Work = components["schemas"]["LinkedWork"];

type Props = {
  server: ServerConfig;
  id: string;
  media?: boolean;
  reader?: boolean;
  playing?: string;
};

export function Links(props: Props) {
  const client = clientFor(props.server);
  return client instanceof HttpClient ? <Section {...props} client={client} /> : null;
}

function Section({ server, id, media, reader, playing, client }: Props & { client: HttpClient }) {
  const version = useLinkRevision(client);
  const [choice, choose] = useState<string>();
  const [editing, edit] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, fail] = useState<unknown>();
  const state = useLinkData(() => client.links(id), [client, id], version);
  if (state.error instanceof ApiError && state.error.status === 404)
    return <p class="muted">作品または置き場を確認できないため、紐付けを表示できません。</p>;
  if (state.error) return <ErrorNote error={state.error} />;
  if (!state.data) return null;
  const { works, admin } = state.data;
  const names = workLabels(works);
  const pairs = works.filter((w) => (media ? w.kind === "manga" : w.kind !== "manga"));
  const last = preferred(
    server,
    id,
    pairs.map((w) => w.id),
  );
  const primary = pairs.find((w) => w.id === choice) ?? pairs.find((w) => w.id === last);
  function open(w: Work) {
    if (!media && w.kind === "manga") {
      location.hash = href({ name: "book", serverId: server.id, bookId: w.id });
      return;
    }
    const book = media ? (w.kind === "manga" ? w.id : undefined) : id;
    dockRequests.dispatchEvent(new OpenPair(server, w.kind === "manga" ? id : w.id, book));
  }
  async function change(ids: string[], add: boolean) {
    setBusy(true);
    fail(undefined);
    try {
      const results = await Promise.allSettled(
        ids.map((target) => client.editLink(id, target, add)),
      );
      const rejected = results.find((r) => r.status === "rejected");
      if (rejected) throw rejected.reason;
      edit(false);
    } catch (e) {
      fail(e);
      edit(false);
    } finally {
      setBusy(false);
      dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail: client }));
    }
  }
  return (
    <section class="workLinks">
      <h2>紐付いた作品</h2>
      {error && <ErrorNote error={error} />}
      {!reader && primary && (
        <div class="linkRow">
          <button
            type="button"
            aria-label={`${names.get(primary.id)} と一緒に開く`}
            onClick={() => open(primary)}
          >
            一緒に開く
          </button>
          {pairs.length > 1 ? (
            <select
              aria-label="一緒に開く作品を選び直す"
              value={primary.id}
              onChange={(e) => choose(e.currentTarget.value)}
            >
              {pairs.map((w) => (
                <option key={w.id} value={w.id}>
                  {names.get(w.id)}
                </option>
              ))}
            </select>
          ) : (
            names.get(primary.id)
          )}
        </div>
      )}
      {(reader ? pairs : works).map((w) => (
        <div class="linkRow" key={w.id}>
          {w.kind === "manga" && (
            <span class="linkCover">
              <Thumb client={client} serverId={server.id} bookId={w.id} alt="" />
            </span>
          )}
          <span>{names.get(w.id)}</span>
          <button
            type="button"
            aria-label={`${names.get(w.id)}${reader ? " を再生" : (w.kind === "manga") === !!media ? " と一緒に開く" : " を開く"}`}
            onClick={() => open(w)}
          >
            {reader ? "再生" : (w.kind === "manga") === !!media ? "一緒に開く" : "開く"}
          </button>
          {admin && !reader && (
            <button
              type="button"
              aria-label={`${names.get(w.id)} の紐付けを解除`}
              disabled={busy}
              onClick={() => change([w.id], false)}
            >
              解除
            </button>
          )}
        </div>
      ))}
      {!(reader ? pairs : works).length && <p class="muted">まだありません</p>}
      {admin && reader && playing && !works.some((w) => w.id === playing) && (
        <button type="button" disabled={busy} onClick={() => change([playing], true)}>
          この漫画に紐付ける
        </button>
      )}
      {admin && !reader && (
        <button type="button" disabled={busy} onClick={() => edit(true)}>
          ＋ 紐付ける
        </button>
      )}
      {admin && editing && (
        <Picker
          client={client}
          id={id}
          close={() => edit(false)}
          busy={busy}
          save={(ids) => change(ids, true)}
        />
      )}
      {!reader && state.data.sources && (
        <Sources client={client} workId={id} sources={state.data.sources} admin={admin} />
      )}
    </section>
  );
}

function Picker({
  client,
  id,
  close,
  busy,
  save,
}: {
  client: HttpClient;
  id: string;
  close: () => void;
  busy: boolean;
  save: (ids: string[]) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [q, query] = useState("");
  const [kind, filter] = useState("");
  const [selected, select] = useState<string[]>([]);
  const [items, list] = useState<Work[]>();
  const names = workLabels(items ?? []);
  const [error, fail] = useState<unknown>();
  useEffect(() => {
    dialog.current?.showModal();
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    list(undefined);
    fail(undefined);
    const timer = setTimeout(
      () =>
        client.candidates(id, q, kind, controller.signal).then(
          (data) => {
            if (!controller.signal.aborted) list(data);
          },
          (e) => {
            if (!controller.signal.aborted) fail(e);
          },
        ),
      150,
    );
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [client, id, q, kind]);
  return (
    <dialog aria-label="紐付ける作品を探す" ref={dialog} class="linkPicker" onCancel={close}>
      <h2>紐付ける作品を探す</h2>
      <div class="linkRow">
        <input
          type="search"
          placeholder="題名・品番・タグ"
          aria-label="名前・タグ"
          value={q}
          onInput={(e) => query(e.currentTarget.value)}
        />
        <select aria-label="種類" onChange={(e) => filter(e.currentTarget.value)}>
          <option value="">すべて</option>
          {Object.entries(labels).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
      </div>
      {error && <ErrorNote error={error} />}
      <div class="linkChoices">
        {!error && !items && <p>検索中…</p>}
        {items?.length === 50 && (
          <p>上位50件を表示しています。題名・品番・タグや種類で絞り込めます。</p>
        )}
        {items?.length === 0 && <p>候補がありません</p>}
        {items?.map((w) => (
          <label class="linkRow" key={w.id}>
            <input
              type="checkbox"
              checked={selected.includes(w.id)}
              onChange={(e) =>
                select(
                  e.currentTarget.checked
                    ? [...selected, w.id]
                    : selected.filter((i) => i !== w.id),
                )
              }
            />
            {names.get(w.id)}
          </label>
        ))}
      </div>
      <div class="linkRow">
        <button type="button" disabled={busy} onClick={close}>
          閉じる
        </button>
        <button type="button" disabled={busy || !selected.length} onClick={() => save(selected)}>
          {selected.length} 件を紐付ける
        </button>
      </div>
    </dialog>
  );
}

function safeSource(raw: string) {
  try {
    const u = new URL(raw);
    return (
      /^https?:\/\//i.test(raw) &&
      !u.username &&
      !u.password &&
      !/^https?:\/\/[^/?#]*@/i.test(raw) &&
      !/[\s\\]/.test(raw)
    );
  } catch {
    return false;
  }
}

function Sources({
  client,
  workId,
  sources,
  admin,
}: {
  client: HttpClient;
  workId: string;
  sources: components["schemas"]["Source"][];
  admin: boolean;
}) {
  const [editing, setEditing] = useState("");
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  function reset(id = "", url = "") {
    setEditing(id);
    setValue(url);
    setMessage("");
  }
  async function save(id: string, url?: string) {
    if (url !== undefined && !safeSource(url)) {
      setMessage("認証情報を含まない HTTP または HTTPS の URL を入力してください。");
      return;
    }
    setBusy(true);
    try {
      await client.editSource(workId, id, url);
      reset();
      dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail: client }));
    } catch (e) {
      setMessage(
        e instanceof ApiError && e.status === 400
          ? "URL の形式、長さ、重複を確認してください。"
          : e instanceof ApiError && e.status === 426
            ? e.message
            : e instanceof ApiError && e.status === 404
              ? "作品または出典が見つかりません。詳細を開き直してください。"
              : "出典を更新できませんでした。",
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <section>
      <h2>出典 URL</h2>
      {sources.length === 0 && <p class="muted">登録されていません</p>}
      {sources
        .filter((s) => admin || safeSource(s.url))
        .map((s) => (
          <div class="linkRow" key={s.id}>
            <span>
              {safeSource(s.url) ? (
                <a
                  href={s.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  referrerPolicy="no-referrer"
                >
                  {s.url}
                </a>
              ) : (
                "無効な出典 URL"
              )}
            </span>
            {admin && (
              <>
                <button
                  type="button"
                  aria-label={`${s.url} を編集`}
                  disabled={busy}
                  onClick={() => reset(s.id, s.url)}
                >
                  編集
                </button>
                <button
                  type="button"
                  disabled={busy}
                  aria-label={`${s.url} を削除`}
                  onClick={() => {
                    if (confirm(`この出典を削除しますか？\n${s.url}`)) void save(s.id);
                  }}
                >
                  削除
                </button>
              </>
            )}
          </div>
        ))}
      {admin && (
        <form
          class="linkRow"
          onSubmit={(e) => {
            e.preventDefault();
            void save(editing, value);
          }}
        >
          <input
            type="url"
            aria-label="出典 URL"
            placeholder="https://example.org/"
            required
            maxLength={2048}
            disabled={busy}
            value={value}
            onInput={(e) => setValue(e.currentTarget.value)}
          />
          <button disabled={busy} type="submit">
            {editing ? "保存" : "追加"}
          </button>
          {editing && (
            <button type="button" disabled={busy} onClick={() => reset()}>
              キャンセル
            </button>
          )}
        </form>
      )}
      {message && <p role="alert">{message}</p>}
    </section>
  );
}
