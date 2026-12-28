import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import encodeQR from "qr";
import { HttpClient } from "../api/http";
import { ApiError, type PairingCode, type PairingOptions } from "../api/types";
import { leadsHere, pairingLink, pairingTarget, publicOrigin } from "../pairing";
import { clientFor, type ServerConfig } from "../servers";
import { ApproveNumber } from "./ApproveNumber";
import type { DeviceAccess } from "./Devices";
import { OpenByName } from "./OpenByName";
import "./pair.css";

const GUIDE =
  "https://github.com/tqer39/media-mix-viewer/blob/main/docs/connect-phone.md#証明書の警告が出るとき";

/** A page reached past a certificate warning looks like any other, so both ends say this up front. */
export function CertificateAdvice() {
  return (
    <p class="pair-advice">
      スマホに証明書の警告が出たら、無視して進まないでください。同じ LAN
      にいる人に、渡すトークンを読まれるおそれがあります。先に
      <a href={GUIDE} target="_blank" rel="noopener noreferrer">
        証明書を入れる手順
      </a>
      を済ませてから、QR コードを読み直してください。
    </p>
  );
}

/** Drawn on the device; the link never leaves this page. */
export function QrCode({ text }: { text: string }) {
  const { size, path } = useMemo(() => {
    const rows = encodeQR(text, "raw", { ecc: "medium", border: 4 });
    const path = rows
      .flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : "")))
      .join("");
    return { size: rows.length, path };
  }, [text]);
  return (
    <svg
      class="pair-qr"
      viewBox={`0 0 ${size} ${size}`}
      role="img"
      aria-label="スマホ接続用の QR コード"
    >
      <rect width={size} height={size} fill="#fff" />
      <path d={path} fill="#000" shape-rendering="crispEdges" />
    </svg>
  );
}

type Phase =
  | { name: "idle" | "busy" }
  /** `own`: that phone can be cut off alone. */
  | { name: "used"; own: boolean }
  | { name: "ended"; message: string }
  /** `origin` is where the link leads; it stays the one that was drawn. */
  | { name: "waiting"; issued: PairingCode; until: number; origin: string };

function issueError(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 401) return "先に、この端末のトークンを下の「接続先」で保存してください。";
    if (error.status === 404)
      return "このサーバーは「スマホをつなぐ」に対応していません。サーバーを更新してください。";
    if (error.status === 409)
      return "サーバーに閲覧用トークン（MMV_API_TOKEN）が設定されていないため、渡せるものがありません。閲覧だけなら、スマホで同じアドレスを開けばそのまま読めます。だれでも読める状態なので、閲覧用トークンの設定をおすすめします。管理用のトークンはスマホに渡しません。";
    if (error.status === 403)
      return "閲覧用の端末では QR コードを作れません。管理者の端末で作ってください。";
    if (error.status === 503)
      return "端末ごとの接続が止まっているため、QR コードを作れません。サーバーの管理者に伝えてください。";
    return `QR コードを作れませんでした（HTTP ${error.status}）。`;
  }
  return "QR コードを作れませんでした。サーバーとの通信を確認してください。";
}

function PairServer({
  server,
  several,
  onUsed,
}: {
  server: ServerConfig;
  several: boolean;
  onUsed?: () => void;
}) {
  const [phase, setPhase] = useState<Phase>({ name: "idle" });
  const [left, setLeft] = useState(0);
  const [copied, setCopied] = useState("");
  const client = clientFor(server);
  const [options, setOptions] = useState<PairingOptions>();
  // The configured address did not lead to this server when a code was asked for.
  const [astray, setAstray] = useState<string>();
  const given = pairingTarget(server.baseUrl);
  const named = publicOrigin(options);
  const alive = useRef(true);
  const asked = useRef<Promise<PairingOptions | undefined>>(undefined);
  const issueButton = useRef<HTMLButtonElement>(null);
  const waiting = phase.name === "waiting" ? phase : undefined;
  // What is said about an address belongs to the picture as long as there is one.
  const target = waiting
    ? pairingTarget(waiting.origin)
    : named && named !== astray
      ? pairingTarget(named)
      : given;
  const id = waiting?.issued.id;
  const cancel = (pairing: string) => {
    if (client instanceof HttpClient) void client.cancelPairing(pairing).catch(() => {});
  };
  /** Asks once, for whichever comes first: the screen being ready or its button. */
  const firstOptions = (from: HttpClient) => {
    asked.current ??= from.pairingOptions().catch(() => undefined);
    return asked.current;
  };
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  useEffect(() => {
    if (!(client instanceof HttpClient)) return;
    // Without an answer everything stays as it is without the setting.
    void firstOptions(client).then((next) => next && alive.current && setOptions(next));
  }, [client]);
  // A code outlives neither its picture nor this screen. A layout effect, so that
  // there is no moment with the picture on screen and nobody listening for the exit.
  useLayoutEffect(() => {
    if (!waiting || !id || !(client instanceof HttpClient)) return;
    let over = false;
    let asking = false;
    const finish = (next: Phase) => {
      if (over) return;
      over = true;
      setPhase(next);
    };
    const timer = setInterval(() => {
      const seconds = Math.ceil((waiting.until - Date.now()) / 1000);
      setLeft(Math.max(0, seconds));
      if (seconds <= 0) {
        finish({ name: "ended", message: "期限が切れました。" });
        return;
      }
      if (asking || seconds % 2) return;
      asking = true;
      client
        .pairingStatus(id)
        .then((status) => {
          if (status === "used") {
            finish({ name: "used", own: waiting.issued.own === true });
            onUsed?.();
          }
          if (status === "ended")
            finish({
              name: "ended",
              message: "無効になりました。別の画面で作り直したか、サーバーが再起動しています。",
            });
        })
        // A dropped request says nothing about the code; ask again on the next tick.
        .catch(() => {})
        .finally(() => {
          asking = false;
        });
    }, 1000);
    // Closing the tab, reloading or following a link never unmounts this screen. The
    // request may be lost, but a page restored by Back must not show the old code.
    const leave = () => {
      if (over) return;
      cancel(id);
      finish({
        name: "ended",
        message: "画面を離れたため、QR コードを取り消しました。使うには作り直してください。",
      });
    };
    addEventListener("pagehide", leave);
    return () => {
      removeEventListener("pagehide", leave);
      clearInterval(timer);
      if (!over) cancel(id);
      over = true;
    };
  }, [id]);
  if (!(client instanceof HttpClient)) return null;
  const issue = async () => {
    setPhase({ name: "busy" });
    setCopied("");
    try {
      let origin = "origin" in given ? given.origin : undefined;
      const known = publicOrigin(options ?? (await firstOptions(client)));
      if (!alive.current) return;
      if (known && known !== origin) {
        // The check changes when the server restarts, so it is asked for again.
        const fresh = await client.pairingOptions();
        const now = publicOrigin(fresh);
        const good = now !== undefined && (await leadsHere(now, fresh));
        if (!alive.current) return;
        setOptions(fresh);
        setAstray(good ? undefined : now);
        if (good) origin = now;
      }
      if (!origin) {
        setPhase({ name: "idle" });
        return;
      }
      const issued = await client.issuePairing();
      if (!alive.current) {
        cancel(issued.id);
        return;
      }
      setLeft(issued.expiresIn);
      setPhase({
        name: "waiting",
        issued,
        until: Date.now() + issued.expiresIn * 1000,
        origin,
      });
    } catch (error) {
      if (alive.current) setPhase({ name: "ended", message: issueError(error) });
    }
  };
  const title = several ? <h3>{server.name}</h3> : null;
  const lost = astray && (
    <div class="notice" role="status">
      <p>
        名前のアドレス <strong>{astray}</strong> から、このサーバーを開けませんでした。
        {"origin" in given && "QR コードとリンクは、今つないでいるアドレスで作ります。"}
      </p>
      <p>
        しばらくしてからやり直しても同じなら、サーバーの管理者に、名前の登録、証明書、MMV_PUBLIC_URL
        を確かめてもらってください。
      </p>
      {/* The old code goes first: its picture never stays without what is said about it. */}
      <button type="button" disabled={phase.name === "busy"} onClick={() => void issue()}>
        名前のアドレスでやり直す
      </button>
    </div>
  );
  if ("problem" in target)
    return (
      <div class="pair-server">
        {title}
        {lost}
        <div class="notice">
          {target.problem === "computer" ? (
            <>
              <p>
                この画面は <strong>{target.address}</strong> につないでいます。これは「この PC
                自身」を指すアドレスなので、スマホからは開けません。QR コードは作っていません。
              </p>
              <p>
                {server.baseUrl
                  ? "下の「接続先」の URL を、スマホからも開けるサーバーのアドレス（https:// で始まるもの）に変えてください。"
                  : "PC のブラウザーで、スマホからも開けるサーバーのアドレス（https:// で始まるもの）を開き直してください。開き直した画面では、トークンをもう一度入力します。"}
              </p>
            </>
          ) : target.problem === "path" ? (
            <p>
              接続先の URL（{target.address}
              ）に途中のパスが付いているため、スマホで開くアドレスを決められません。サーバーをパスなしのアドレスで開けるようにして、そのアドレスを接続先にしてください。
            </p>
          ) : (
            <p>
              接続先のアドレスをスマホで開けません。http:// か https://
              で始まるアドレスを接続先にしてください。
            </p>
          )}
        </div>
      </div>
    );
  const link = waiting && pairingLink(waiting.origin, waiting.issued.code);
  return (
    <div class="pair-server">
      {title}
      {lost}
      <p role="status" class={phase.name === "idle" || phase.name === "busy" ? "muted" : undefined}>
        {phase.name === "idle" && `つなぐ先: ${target.origin}`}
        {phase.name === "busy" && "QR コードを作っています…"}
        {phase.name === "waiting" &&
          "スマホのカメラで読み取り、開いた画面で「つなぐ」を押してください。"}
        {phase.name === "used" &&
          `スマホがつながりました。自分のスマホでつながっていない場合は、だれかが先に使っています。${
            phase.own
              ? "下の「つないだ端末」で、その端末を取り消してください。"
              : "サーバーの閲覧用トークンを変えてください。"
          }`}
        {phase.name === "ended" && phase.message}
      </p>
      {link && (
        <>
          <QrCode text={link} />
          <p class="pair-facts">
            つなぐ先: <strong>{waiting.origin}</strong>
            <br />
            渡す権限: 閲覧用だけ（1台・1回だけ）
            <br />
            残り {Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")}
          </p>
          {waiting.issued.own === false && (
            <p class="notice">
              この QR
              コードでつなぐ端末は、1台ずつ取り消せません。名前のアドレスの管理者の画面で作ると、取り消せます。
            </p>
          )}
          {target.http && (
            <p class="notice">
              このアドレスは http
              です。渡すトークンが暗号化されずに流れるため、信頼できる家庭内のネットワークだけで使ってください。
            </p>
          )}
          {target.uncertain && (
            <p class="notice">
              このアドレスは、スマホからは開けないことがあります。開けないときは、IP
              アドレスか正式な名前のアドレスで PC の画面を開き直してください。
            </p>
          )}
          <details>
            <summary>カメラを使えないとき・ホーム画面のアプリをつなぐとき</summary>
            <p>
              次のリンクを、つなぐ端末のブラウザーで開くか、接続画面の入力欄に貼り付けてください。リンクを知っている人は1回だけ接続できます。ほかの人には送らないでください。
            </p>
            <input
              readOnly
              aria-label="接続用リンク"
              value={link}
              onFocus={(e) => e.currentTarget.select()}
            />
            {navigator.clipboard && (
              <button
                type="button"
                onClick={() =>
                  navigator.clipboard.writeText(link).then(
                    () => setCopied("コピーしました"),
                    () => setCopied("コピーできませんでした。リンクを選択してコピーしてください"),
                  )
                }
              >
                リンクをコピー
              </button>
            )}{" "}
            <span role="status">{copied}</span>
          </details>
        </>
      )}
      <div class="actions">
        <button
          type="button"
          ref={issueButton}
          class={waiting ? undefined : "primary"}
          disabled={phase.name === "busy"}
          onClick={() => void issue()}
        >
          {phase.name === "idle" || phase.name === "busy"
            ? "QR コードを出す"
            : "QR コードを作り直す"}
        </button>
        {waiting && (
          <button
            type="button"
            onClick={() => {
              setPhase({ name: "idle" });
              issueButton.current?.focus();
            }}
          >
            閉じて無効にする
          </button>
        )}
      </div>
    </div>
  );
}

/** The part of the settings that hands a connection to a phone. */
export function PairPhone({
  servers,
  access,
}: {
  servers: ServerConfig[];
  /** Given to an administrator where devices have tokens of their own. */
  access?: DeviceAccess;
}) {
  if (!servers.length) return null;
  return (
    <>
      <section class="pair" aria-labelledby="pair-title">
        <h2 id="pair-title">{access ? "端末をつなぐ" : "スマホをつなぐ"}</h2>
        {access && !access.list.stopped && (
          <ApproveNumber client={access.client} onConnected={access.reload} />
        )}
        <p class="muted">
          QR
          コードをスマホの標準カメラで読み取ると、トークンを入力せずにつながります。スマホに渡すのは閲覧用の権限だけです。
        </p>
        <CertificateAdvice />
        {servers.map((s) => (
          <PairServer
            key={JSON.stringify([s.id, s.baseUrl, s.token])}
            server={s}
            several={servers.length > 1}
            onUsed={access?.server.id === s.id ? access.reload : undefined}
          />
        ))}
      </section>
      <OpenByName servers={servers} />
    </>
  );
}
