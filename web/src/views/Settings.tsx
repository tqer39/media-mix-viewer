import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { connectionError, isUnauthorized, tokenValue } from "../connection";
import { isOwnToken } from "../deviceState";
import { closeMedia, replaceHere } from "../media";
import { resumeReplacing } from "../replaceConnection";
import { href, SETTINGS_SECTIONS, type SettingsSection } from "../router";
import {
  newServerId,
  refreshServers,
  resetInvalidServers,
  type ServerConfig,
  sameEndpoint,
  saveServers,
  serverState,
  serversChanged,
} from "../servers";
import { CHARACTER_KEYS, characterKeys, openShortcutHelp, useShortcut } from "../shortcuts";
import { DIRECT_KEY } from "../volumes";
import { useAdminHidden } from "./adminMenu";
import { Devices, useDevices } from "./Devices";
import { PairPhone } from "./PairPhone";
import { readPreference, writePreference } from "./playback";
import { ShortcutSummary } from "./ShortcutHelp";
import { ThisDevice } from "./ThisDevice";

function ServerForm(props: { initial: ServerConfig; onSave: (s: ServerConfig) => void }) {
  const [s, setS] = useState(props.initial);
  // What was put into the token field, and whether that was at the stored endpoint.
  const [typed, setTyped] = useState<{ value: string; here: boolean }>();
  const [status, setStatus] = useState("");
  const [failure, fail] = useState("");
  const testing = useRef<HttpClient | undefined>(undefined);
  // Only reset drafts whose own stored configuration changed.
  useLayoutEffect(() => {
    setS(props.initial);
    setTyped(undefined);
    fail("");
    setStatus("");
    return () => {
      testing.current?.dispose();
      testing.current = undefined;
    };
  }, [props.initial.name, props.initial.baseUrl, props.initial.token]);
  // A token belongs to the endpoint it was stored for and is never sent to another one, not
  // even to try it. What is typed in after the change of the URL is meant for the new one.
  const here = sameEndpoint(s.baseUrl, props.initial.baseUrl);
  const stored = props.initial.token;
  const token = typed && (here || !typed.here || !stored) ? typed.value : here ? stored : "";
  const cancel = () => {
    testing.current?.dispose();
    testing.current = undefined;
    setStatus("");
    fail("");
  };
  const test = async (save: boolean) => {
    fail("");
    const next = { ...s, token: tokenValue(token) };
    testing.current?.dispose();
    const client = new HttpClient(next.baseUrl, next.token);
    testing.current = client;
    setStatus("確認中…");
    try {
      // One item is enough to prove the URL and token; the list itself is not needed.
      const series = await client.listSeries({ offset: 0, limit: 1 });
      if (!Array.isArray(series.items)) throw new Error();
      if (testing.current !== client) return;
      setStatus(save ? "" : "接続できました");
      if (save) {
        setS(next);
        setTyped({ value: next.token, here });
        props.onSave(next);
      }
    } catch (err) {
      if (testing.current !== client) return;
      setStatus("");
      fail(connectionError(err, next.token));
    } finally {
      if (testing.current === client) testing.current = undefined;
      client.dispose();
    }
  };
  return (
    <form
      class="server-form"
      data-dirty={
        s.name !== props.initial.name || s.baseUrl !== props.initial.baseUrl || token !== stored
          ? "yes"
          : undefined
      }
      onInput={cancel}
      onSubmit={(e) => {
        e.preventDefault();
        void test(true);
      }}
    >
      <label>
        名前
        <input value={s.name} onInput={(e) => setS({ ...s, name: e.currentTarget.value })} />
      </label>
      <label>
        URL（空欄ならこの画面を配信したサーバー）
        <input
          value={s.baseUrl}
          placeholder="https://viewer.example.test"
          inputMode="url"
          onInput={(e) => setS({ ...s, baseUrl: e.currentTarget.value.trim() })}
        />
      </label>
      <label>
        トークン
        <small>
          閲覧には .env の MMV_API_TOKEN を使います。管理者用の MMV_ADMIN_TOKEN
          は画面と接続先がともに HTTPS の場合だけ使ってください。
        </small>
        <input
          type="password"
          value={token}
          autoComplete="off"
          onInput={(e) => setTyped({ value: e.currentTarget.value.trim(), here })}
        />
      </label>
      {stored && !here && !token && (
        <p class="notice" role="status">
          接続先が変わるため、保存済みのトークンは使いません。この接続先のトークンを入れ直してください。
        </p>
      )}
      <div class="actions">
        <button type="submit">保存</button>
        <button type="button" onClick={() => test(false)}>
          接続を確認
        </button>
        <span role="status" class="muted">
          {status}
        </span>
        {failure && (
          <span class="error" role="alert">
            {failure}
          </span>
        )}
      </div>
    </form>
  );
}

/** Removes the token from this device only; the server and other devices are untouched. */
function Disconnect(props: { name: string; onConfirm: () => void }) {
  const [asking, setAsking] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const question = useRef<HTMLFieldSetElement>(null);
  const opened = useRef(false);
  // The control just used disappears, so move the focus to what replaced it.
  useLayoutEffect(() => {
    if (asking) question.current?.focus();
    else if (opened.current) button.current?.focus();
    opened.current = asking;
  }, [asking]);
  if (!asking)
    return (
      <button type="button" ref={button} onClick={() => setAsking(true)}>
        この端末の接続をやめる
      </button>
    );
  return (
    <fieldset class="notice" ref={question} tabIndex={-1} aria-label="接続をやめる確認">
      <p>
        {props.name}
        のトークンをこの端末から消します。もう一度使うには、つなぎ直しが必要です。サーバーの作品と読書の記録、ほかの端末の接続はそのまま残ります。
      </p>
      <div class="actions">
        <button type="button" onClick={props.onConfirm}>
          接続をやめる
        </button>
        <button type="button" onClick={() => setAsking(false)}>
          キャンセル
        </button>
      </div>
    </fieldset>
  );
}

/** Takes the focus when it appears: the button that led here is gone. */
function Disconnected({ unsaved, listed }: { unsaved: boolean; listed: boolean }) {
  const text = useRef<HTMLParagraphElement>(null);
  useLayoutEffect(() => text.current?.focus(), []);
  return (
    <p role="status" ref={text} tabIndex={-1}>
      {unsaved
        ? "このタブの接続をやめました。端末に保存したトークンは消せていません。上の「保存を再試行」を押してください。"
        : "この端末の接続をやめました。トークンは消しました。"}
      {listed &&
        "サーバーに届かなかったため、サーバーの「つないだ端末」には残っています。管理者の画面で取り消してください。"}
    </p>
  );
}

const SECTION_NAMES: Record<SettingsSection, string> = {
  phone: "スマホをつなぐ",
  devices: "つないだ端末",
  playback: "再生",
  servers: "接続先",
  keys: "キー",
};

/** All parts stay on the page, so moving between them never loses what was typed. */
export function Settings({ section }: { section?: SettingsSection }) {
  const [{ servers, status }, setState] = useState(serverState);
  const page = useRef<HTMLElement>(null);
  const [saved, setSaved] = useState<string>();
  const [left, setLeft] = useState<{ id: string; listed: boolean }>();
  const reveal = (part: SettingsSection | undefined) => {
    const heading = page.current?.querySelector<HTMLElement>(`[data-section="${part}"] h2`);
    if (!heading) return;
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
    heading.scrollIntoView?.({ block: "start" });
  };
  const { access, self } = useDevices(servers);
  useEffect(() => reveal(section), [section]);
  // This part arrives later than the others.
  const managed = access !== undefined;
  useEffect(() => {
    if (managed && section === "devices") reveal(section);
  }, [managed]);
  // Backspace: like "← 戻る". Text fields (URL, token) keep Backspace for editing.
  useShortcut("up", () => {
    location.hash = href({ name: "home" });
  });
  useLayoutEffect(() => {
    if (!saved) return;
    const timer = setTimeout(() => {
      if (page.current?.querySelector("[data-dirty], .upload input[type=file]:disabled")) return;
      location.hash = href({ name: "home" });
    }, 900);
    return () => clearTimeout(timer);
  }, [saved]);
  const canPair = servers.length > 0 && (status === "ready" || status === "unsaved");
  const update = (list: ServerConfig[], checked?: string) => {
    const result = saveServers(list, servers);
    setState(result);
    setSaved(result.status === "ready" ? checked : undefined);
    return result.status;
  };
  useLayoutEffect(() => {
    const refresh = () => {
      setSaved(undefined);
      setState(serverState());
    };
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, []);
  return (
    <main
      class="page"
      ref={page}
      onInput={() => setSaved(undefined)}
      onSubmit={() => setSaved(undefined)}
    >
      <header class="bar">
        <h1>設定</h1>
        <button type="button" onClick={openShortcutHelp}>
          ？ 操作ガイド
        </button>
      </header>
      <nav class="section-links" aria-label="設定の区分">
        {SETTINGS_SECTIONS.filter((part) =>
          part === "phone" ? canPair : part !== "devices" || managed,
        ).map((part) => (
          <a
            key={part}
            href={href({ name: "settings", section: part })}
            aria-current={section === part ? "page" : undefined}
            onClick={(e) => {
              if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              // In place, so that one step back leaves settings however many parts were seen.
              const moved = section !== part && replaceHere({ name: "settings", section: part });
              if (!moved) reveal(part);
              closeMedia();
            }}
          >
            {part === "phone" && managed ? "端末をつなぐ" : SECTION_NAMES[part]}
          </a>
        ))}
      </nav>
      <p class="muted" hidden={useAdminHidden()}>
        置き場の登録・走査・漫画の取り込みは<a href={href({ name: "admin" })}>管理</a>
        にあります。
      </p>
      {canPair && (
        <div data-section="phone">
          <PairPhone servers={servers} access={access} />
          {self && <ThisDevice server={self.server} self={self.device} />}
        </div>
      )}
      {access && (
        <div data-section="devices">
          <Devices access={access} />
        </div>
      )}
      <div data-section="playback">
        <h2>再生</h2>
      </div>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={readPreference("continue", true)}
          onChange={(e) => writePreference("continue", e.currentTarget.checked)}
        />{" "}
        リーダーを閉じても再生を続ける
      </label>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={characterKeys()}
          onChange={(e) => writePreference(CHARACTER_KEYS, e.currentTarget.checked)}
        />{" "}
        1文字のショートカット（K で再生／一時停止、F で全画面、V で見開きと1ページの切り替え、S
        で見開きを1ページずらす）を使う
      </label>
      <label>
        <input
          style={{ width: "auto" }}
          type="checkbox"
          defaultChecked={readPreference(DIRECT_KEY, false)}
          onChange={(e) => writePreference(DIRECT_KEY, e.currentTarget.checked)}
        />{" "}
        巻の最後で案内を出さずに次の巻を開く
      </label>
      <div data-section="servers">
        <h2>接続先</h2>
      </div>
      <p class="muted">
        トークンはこの端末にだけ保存されます。サーバーごとに別のトークンを設定できます。
      </p>
      {status === "invalid" && (
        <p role="alert">
          保存済みの接続先の形式が正しくありません。初期化するとこの端末の接続先とトークンが削除されます。
          <button type="button" onClick={refreshServers}>
            再読み込み
          </button>
          <button
            type="button"
            onClick={() =>
              resetInvalidServers(() =>
                window.confirm(
                  "この端末に保存した接続先とトークンをすべて削除し、初期設定に戻しますか？",
                ),
              )
            }
          >
            接続先を初期化
          </button>
        </p>
      )}
      {status === "unreadable" && (
        <p role="alert">
          接続先を読み込めません。保存済みの接続先を保護するため編集を停止しています。
          <button type="button" onClick={refreshServers}>
            再読み込み
          </button>
        </p>
      )}
      {status === "conflict" && (
        <p role="alert">接続先が変更されたため保存しませんでした。最新の一覧を確認してください。</p>
      )}
      {status === "unsaved" && (
        <p role="alert">
          接続先を端末に保存できませんでした。変更はこのタブだけで有効です。再読み込みすると削除前の接続先やトークンが復元される場合があります。
          <button type="button" onClick={() => update(servers)}>
            保存を再試行
          </button>
        </p>
      )}
      {servers.map((s) => (
        <section key={s.id} class="server">
          <ServerForm
            initial={s}
            onSave={(next) =>
              update(
                servers.map((x) => (x.id === s.id ? next : x)),
                s.id,
              )
            }
          />
          {saved === s.id && (
            <p role="status">
              接続を確認し、保存しました。<a href={href({ name: "home" })}>ホームへ</a>
            </p>
          )}
          {s.token && (
            <Disconnect
              name={s.name}
              onConfirm={() => {
                const result = update(
                  servers.map((x) => (x.id === s.id ? { ...x, token: "" } : x)),
                );
                const gone = result === "ready" || result === "unsaved";
                setLeft(gone ? { id: s.id, listed: false } : undefined);
                if (gone) void resumeReplacing().catch(() => {}); // ends an earlier one too
                if (!gone || !isOwnToken(s.token)) return;
                // Its entry on the server ends as well. Without an answer it stays there.
                const client = new HttpClient(s.baseUrl, s.token);
                client.leaveDevice().catch((error: unknown) => {
                  if (!isUnauthorized(error)) setLeft({ id: s.id, listed: true });
                });
              }}
            />
          )}
          {left?.id === s.id && !s.token && (
            <Disconnected unsaved={status === "unsaved"} listed={left.listed} />
          )}
          {servers.length > 1 && (
            <button
              type="button"
              class="danger"
              onClick={() => update(servers.filter((x) => x.id !== s.id))}
            >
              この接続先を削除
            </button>
          )}
        </section>
      ))}
      {status !== "unreadable" && status !== "invalid" && (
        <button
          type="button"
          onClick={() =>
            update([
              ...servers,
              { id: newServerId(), name: "新しい接続先", baseUrl: "", token: "" },
            ])
          }
        >
          接続先を追加
        </button>
      )}
      <div data-section="keys">
        <ShortcutSummary />
      </div>
    </main>
  );
}
