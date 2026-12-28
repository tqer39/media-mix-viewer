import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { isOwnToken, setConnected } from "../deviceState";
import {
  cameFromAddress,
  forgetCode,
  ownConnection,
  ownServer,
  pairingArrived,
  pairingError,
  receivedCode,
  retryable,
  saveOwnToken,
} from "../pairing";
import { href } from "../router";
import { loadServers, serverState, serversChanged } from "../servers";
import { CertificateAdvice } from "./PairPhone";
import { clearConflict } from "./StorageNotice";
import "./pair.css";

/** Ends the entry of the connection that was just replaced. Its token is kept nowhere. */
function endEarlier(baseUrl: string, token: string) {
  new HttpClient(baseUrl, token).leaveDevice().catch(() =>
    setConnected({
      note: "前の接続が一覧に残っている可能性があります。管理者の画面の「設定」→「つないだ端末」で確かめ、残っていれば「取り消す」を押してください。理由を尋ねられたら「使わなくなった端末」を選びます。",
    }),
  );
}

/**
 * Opened from the QR code. It shows where the device is about to connect and waits
 * for a tap: opening the page alone (link previews may even run it) spends nothing.
 */
export function PairClaim() {
  const [code, setCode] = useState(receivedCode);
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState("");
  const [done, setDone] = useState(false);
  const [, redraw] = useState(0);
  const pending = useRef<HttpClient>(undefined);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    // A second code opened in this same tab starts over.
    const arrived = () => {
      pending.current?.dispose();
      pending.current = undefined;
      setBusy(false);
      fail("");
      setDone(false);
      setCode(receivedCode());
    };
    // Another tab may save a connection while this screen waits for the tap.
    const changed = () => redraw((n) => n + 1);
    addEventListener(pairingArrived, arrived);
    addEventListener(serversChanged, changed);
    return () => {
      removeEventListener(pairingArrived, arrived);
      removeEventListener(serversChanged, changed);
      pending.current?.dispose();
    };
  }, []);
  useEffect(() => {
    if (done) heading.current?.focus();
  }, [done]);
  const from = cameFromAddress();
  const { servers, status } = serverState();
  const blocked = status === "unreadable" || status === "invalid";
  const own = ownServer(servers);
  const shown = ownConnection(servers);
  const others = servers.filter((s) => s !== own && (s.token || s.baseUrl));
  const home = (label: string, primary = false) => (
    <a
      class={`button${primary ? " primary" : ""}`}
      href={href({ name: "home" })}
      onClick={(e) => {
        // Going back must not return to this spent screen.
        e.preventDefault();
        forgetCode();
        location.replace(href({ name: "home" }));
      }}
    >
      {label}
    </a>
  );
  const claim = async () => {
    if (!code || pending.current) return;
    if (ownConnection(loadServers()) !== shown) {
      // The code is still unspent: show what would be replaced, and ask again.
      redraw((n) => n + 1);
      fail("ほかのタブで接続が変わりました。表示を確かめてから、もう一度押してください。");
      return;
    }
    const client = new HttpClient("", "");
    pending.current = client;
    setBusy(true);
    fail("");
    try {
      const token = await client.claimPairing(code);
      if (pending.current !== client) return;
      forgetCode();
      const saved = saveOwnToken(token, shown);
      const kept = saved.status === "unsaved" && !!own?.token;
      if (!kept && (saved.status === "ready" || saved.status === "unsaved")) {
        clearConflict();
        setDone(true);
        if (own && isOwnToken(own.token)) endEarlier(own.baseUrl, own.token);
      } else {
        setCode(undefined);
        // Nobody holds the new one any more. Unless this arrives, it ends unused by itself.
        if (isOwnToken(token) && !loadServers().some((s) => s.token === token))
          new HttpClient("", token).leaveDevice().catch(() => {});
        fail(
          kept
            ? "この端末に保存できませんでした。前の接続のままです。空きを確かめて、QR コードを作り直してください。"
            : saved.status === "changed"
              ? "つないでいる間に、ほかのタブで接続が変わりました。その接続は置き換えずに残しています。つなぎ直すには、PC で QR コードを作り直してください。"
              : "接続先をこの端末に保存できませんでした。PC で QR コードを作り直してください。",
        );
      }
    } catch (error) {
      if (pending.current !== client) return;
      fail(pairingError(error, from));
      if (!retryable(error)) {
        forgetCode();
        setCode(undefined);
      }
    } finally {
      if (pending.current === client) {
        pending.current = undefined;
        setBusy(false);
      }
      client.dispose();
    }
  };
  return (
    <main class="connect-screen">
      <p class="connect-brand">media-mix-viewer</p>
      <section class="connect" aria-labelledby="claim-title">
        <h2 id="claim-title" ref={heading} tabIndex={-1}>
          {done ? "つながりました" : "この端末をつなぐ"}
        </h2>
        {done ? (
          <>
            <p>
              <strong>{location.host}</strong> に、閲覧用の権限でつながりました。
            </p>
            <details>
              <summary>つながりを保つには</summary>
              <ul>
                <li>
                  接続は、いま開いているブラウザーに保存しています。サイトのデータ（Cookie
                  など）を消すと、つなぎ直しが必要です。シークレットやプライベートの画面では、閉じると消えます。
                </li>
                <li>iPhone の Safari は、7日間使わないと保存した接続を消すことがあります。</li>
                <li>
                  iPhone でホーム画面に追加するときは「Web
                  アプリとして開く」をオフにすると、この接続をそのまま使えます。オンのまま追加すると保存場所が別になるので、開いた画面の入力欄に接続用リンクを貼り付けてつなぎます。
                </li>
              </ul>
            </details>
            <div class="actions">{home("ライブラリを開く", true)}</div>
          </>
        ) : (
          <>
            {code && (
              <>
                <p>
                  つなぐ先: <strong class="pair-host">{location.host}</strong>
                </p>
                <p>
                  自分のサーバーのアドレスなら「つなぐ」を押してください。心当たりがなければ、この画面を閉じてください。
                </p>
                {location.protocol === "https:" && !from && <CertificateAdvice />}
                {location.protocol === "http:" && (
                  <p class="notice">
                    このアドレスは http です。信頼できる家庭内のネットワークだけで使ってください。
                  </p>
                )}
                {own?.token && (
                  <p class="notice">
                    この端末は、すでにこのサーバーのトークンを保存しています。つなぐと、閲覧用のものに置き換わります。管理用で使っている端末では「今のまま使う」を選んでください。
                    {isOwnToken(own.token) && "今の接続は、つながった後に取り消します。"}
                  </p>
                )}
                {others.length > 0 && (
                  <p class="muted">
                    ほかの接続先（{others.map((s) => s.name).join("、")}）は、そのまま残ります。
                  </p>
                )}
              </>
            )}
            {!code && !failure && from && (
              <p>
                接続用のコードは、画面を読み込み直すと消えます。元の画面に戻り、「名前のアドレスで開く」をもう一度押してください。
              </p>
            )}
            {!code && !failure && !from && (
              <p>
                接続用のコードがありません。PC の「設定」→「スマホをつなぐ」で QR
                コードを出し、カメラで読み取ってください。
              </p>
            )}
            {blocked && (
              <p class="error" role="alert">
                この端末に保存した接続先を読み込めないため、つなげません。ブラウザーでサイトのデータの保存を許可するか、「設定」で接続先を直してから、もう一度
                QR コードを読み取ってください。
              </p>
            )}
            {failure && (
              <p class="error" role="alert">
                {failure}
              </p>
            )}
            <div class="actions">
              {code && !blocked && (
                <button type="button" class="primary" disabled={busy} onClick={() => void claim()}>
                  {busy ? "つないでいます…" : own?.token ? "置き換えてつなぐ" : "つなぐ"}
                </button>
              )}
              {from && (
                <button type="button" onClick={() => history.back()}>
                  元の画面に戻る
                </button>
              )}
              {(own?.token || others.length > 0 || !code) &&
                home(own?.token || others.length > 0 ? "今のまま使う" : "接続画面へ")}
            </div>
          </>
        )}
      </section>
    </main>
  );
}
