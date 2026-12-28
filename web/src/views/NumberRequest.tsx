import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError } from "../api/types";
import "./devices.css";

/** Two groups are easier to read out and to compare. */
export const spaced = (number: string) => `${number.slice(0, 3)} ${number.slice(3)}`;
export const clock = (seconds: number) =>
  `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;

function requestError(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 429)
      return "番号を待っている端末が多すぎます。少し待ってやり直すか、つながっている管理者の画面で QR コードを出してもらってください。";
    if (error.status === 503)
      return "端末ごとの接続が止まっています。サーバーの管理者に伝えてください。";
    if (error.status === 403)
      return "この画面のアドレスでは番号を出せません。名前のアドレスで開き直してください。";
    return `番号を出せませんでした（HTTP ${error.status}）。`;
  }
  return "番号を出せませんでした。サーバーとの通信を確認してください。";
}

/**
 * Shows a number that an administrator types on another screen. The secret stays in
 * memory until the server says that it has become this device's token.
 */
export function NumberRequest(props: {
  /** Set for the button that starts it, e.g. 「番号を出してつなぐ」. */
  label: string;
  onApproved: (token: string, role: "viewer" | "admin") => void;
}) {
  const [request, setRequest] = useState<{ number: string; secret: string; until: number }>();
  const [left, setLeft] = useState(0);
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState("");
  const [over, setOver] = useState(false);
  const alive = useRef(true);
  const heading = useRef<HTMLHeadingElement>(null);
  const approved = useRef(props.onApproved);
  approved.current = props.onApproved;
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const secret = request?.secret;
  useLayoutEffect(() => {
    if (!request || !secret) return;
    heading.current?.focus();
    const client = new HttpClient("", "");
    let done = false;
    let asking = false;
    let tick = 0;
    const finish = () => {
      done = true;
      setRequest(undefined);
    };
    const timer = setInterval(() => {
      const seconds = Math.ceil((request.until - Date.now()) / 1000);
      setLeft(Math.max(0, seconds));
      if (asking || tick++ % 2) return;
      asking = true;
      client
        .numberStatus(secret)
        .then(({ status, role }) => {
          if (done) return;
          if (status === "approved") {
            finish();
            approved.current(secret, role ?? "viewer");
          } else if (status === "ended") {
            finish();
            setOver(true);
          }
        })
        // A dropped request says nothing about the number. Without any answer it ends
        // a little after the server's own limit.
        .catch(() => {
          if (done || seconds > -10) return;
          finish();
          setOver(true);
        })
        .finally(() => {
          asking = false;
        });
    }, 1000);
    const cancel = () => {
      if (done) return;
      done = true;
      void new HttpClient("", "").cancelNumber(secret).catch(() => {});
    };
    // Leaving the page loses the secret, so nobody should approve the number any more.
    const leave = () => {
      cancel();
      setRequest(undefined);
    };
    addEventListener("pagehide", leave);
    return () => {
      removeEventListener("pagehide", leave);
      clearInterval(timer);
      cancel();
      client.dispose();
    };
  }, [secret]);
  const start = async () => {
    setBusy(true);
    setOver(false);
    fail("");
    const client = new HttpClient("", "");
    try {
      const got = await client.requestNumber();
      if (!alive.current) {
        void new HttpClient("", "").cancelNumber(got.secret).catch(() => {});
        return;
      }
      setLeft(got.expiresIn);
      setRequest({ ...got, until: Date.now() + got.expiresIn * 1000 });
    } catch (error) {
      if (alive.current) fail(requestError(error));
    } finally {
      if (alive.current) setBusy(false);
    }
  };
  if (request)
    return (
      <div class="number-request">
        <h3 ref={heading} tabIndex={-1}>
          この番号を、管理者の画面に入れてください
        </h3>
        <p class="number">{spaced(request.number)}</p>
        <p>残り {clock(left)}</p>
        <p>
          つながっている管理者の画面で「設定」→「端末をつなぐ」を開きます。許可されると、この画面が自動で替わります。
        </p>
        <div class="actions">
          <button type="button" onClick={() => setRequest(undefined)}>
            やめる
          </button>
        </div>
      </div>
    );
  return (
    <div class="number-request">
      {over && <p role="status">番号が使えなくなりました。</p>}
      {failure && (
        <p class="error" role="alert">
          {failure}
        </p>
      )}
      <div class="actions">
        <button type="button" class="primary" disabled={busy} onClick={() => void start()}>
          {over ? "番号を出し直す" : props.label}
        </button>
      </div>
    </div>
  );
}
