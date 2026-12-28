import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type PairingOptions } from "../api/types";
import { leadsHere, moveTo, ownServer, publicOrigin } from "../pairing";
import { clientFor, type ServerConfig } from "../servers";

/** Seconds: the code is used on the very next screen. */
const LIFETIME = 60;

function failureText(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 401)
      return "この画面のトークンが使えなくなっています。下の「接続先」で保存し直してから、もう一度押してください。";
    return `準備できませんでした（HTTP ${error.status}）。今の画面は、このまま使えます。`;
  }
  return "サーバーと通信できませんでした。通信を確認して、もう一度押してください。";
}

/**
 * Connects this browser at the server's configured address too. Browsers keep what
 * they store per address, so the other one needs a connection of its own; it gets it
 * the way a phone does, with a one-time code.
 */
export function OpenByName({ servers }: { servers: ServerConfig[] }) {
  const own = ownServer(servers);
  if (!own) return null;
  return <Opener key={JSON.stringify([own.id, own.baseUrl, own.token])} server={own} />;
}

function Opener({ server }: { server: ServerConfig }) {
  const client = clientFor(server);
  const [options, setOptions] = useState<PairingOptions>();
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState("");
  const [astray, setAstray] = useState(false);
  const alive = useRef(true);
  const sent = useRef<string>(undefined);
  useEffect(() => {
    if (!(client instanceof HttpClient)) return;
    alive.current = true;
    client.pairingOptions().then(
      (next) => alive.current && setOptions(next),
      () => {},
    );
    // Back may show this page as it was left. The code goes nowhere any more.
    const shown = (event: PageTransitionEvent) => {
      if (!event.persisted) return;
      setBusy(false);
      if (sent.current) void client.cancelPairing(sent.current).catch(() => {});
      sent.current = undefined;
    };
    addEventListener("pageshow", shown);
    return () => {
      alive.current = false;
      removeEventListener("pageshow", shown);
    };
  }, [client]);
  const named = publicOrigin(options);
  if (!(client instanceof HttpClient) || !named || named === location.origin) return null;
  const open = async () => {
    setBusy(true);
    fail("");
    setAstray(false);
    try {
      // The check changes when the server restarts, so it is asked for again.
      const fresh = await client.pairingOptions();
      const origin = publicOrigin(fresh);
      const good = origin !== undefined && (await leadsHere(origin, fresh));
      if (!alive.current) return;
      setOptions(fresh);
      if (!good) {
        setAstray(true);
        setBusy(false);
        return;
      }
      const issued = await client.issuePairing(LIFETIME);
      if (!alive.current) {
        void client.cancelPairing(issued.id).catch(() => {});
        return;
      }
      // Unlike the QR code, leaving this page must not cancel the code.
      sent.current = issued.id;
      moveTo(origin, issued.code);
      // Still here after a while: the browser did not move, so allow another try.
      setTimeout(() => alive.current && setBusy(false), 10_000);
    } catch (error) {
      if (!alive.current) return;
      fail(failureText(error));
      setBusy(false);
    }
  };
  return (
    <section aria-labelledby="named-title">
      <h2 id="named-title">名前のアドレスで開く</h2>
      <div class="pair-server">
        <p>
          今は <strong>{location.host}</strong> で開いています。このブラウザーを{" "}
          <strong>{new URL(named).host}</strong>{" "}
          にもつなぎます。ボタンを押し、開いた画面で「つなぐ」を押してください。
        </p>
        <p class="muted">
          閲覧用でつながります。今の画面の接続はそのまま残るので、管理はここで続けられます。開いた画面にエラーが出たら、ブラウザーの「戻る」でここに戻れます。
        </p>
        {astray && (
          <div class="error" role="alert">
            <p>
              <strong>{named}</strong>{" "}
              から、このサーバーを開けませんでした。移動はしていません。今の画面は、このまま使えます。
            </p>
            <p>
              しばらくしてからやり直しても同じなら、サーバーの管理者に、名前の登録、証明書、MMV_PUBLIC_URL
              を確かめてもらってください。
            </p>
          </div>
        )}
        {failure && (
          <p class="error" role="alert">
            {failure}
          </p>
        )}
        <div class="actions">
          <button type="button" class="primary" disabled={busy} onClick={() => void open()}>
            {busy ? "確かめています…" : "名前のアドレスで開く"}
          </button>
        </div>
      </div>
    </section>
  );
}
