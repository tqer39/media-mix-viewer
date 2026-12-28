// Connecting another device with a one-time code (「スマホをつなぐ」).
//
// The link is the server's own UI address with the code in the fragment, which
// browsers send neither to the server nor in Referer. It names no other server,
// so a link can only ever connect a device to the address it opens.
import { ApiError, type PairingOptions } from "./api/types";
import {
  newServerId,
  type ServerConfig,
  type ServerState,
  saveServers,
  serverState,
} from "./servers";

const LINK = /^#\/pair\/([^/?]*)/;
const CODE = /^[A-Z2-7]{20,64}$/;

export const pairingArrived = "mmv:pairing-arrived";
let received: string | undefined;
// Marks the history entry of a code that came from 「名前のアドレスで開く」, so that the
// screen can lead back to where it was pressed, also after a reload.
const FROM = "pairedFrom";
const FROM_QUERY = "?from=address";

/**
 * Moves a code from the address bar into memory. Runs before anything is drawn,
 * so the address (and its history entry) holds the code only while loading.
 * Nothing is claimed here: previews that run the page must not spend the code.
 */
export function capturePairing() {
  const match = LINK.exec(location.hash);
  if (!match) return;
  const state = location.hash.endsWith(FROM_QUERY)
    ? { ...history.state, [FROM]: true }
    : history.state;
  history.replaceState(state, "", `${location.pathname}${location.search}#/pair`);
  received = CODE.test(match[1] ?? "") ? match[1] : undefined;
  dispatchEvent(new Event(pairingArrived));
}
export const receivedCode = () => received;
/** Whether one step back is the screen 「名前のアドレスで開く」 was pressed on. */
export const cameFromAddress = () => history.state?.[FROM] === true && history.length > 1;
export function forgetCode() {
  received = undefined;
}
/** Forgets the code and tells an open connection screen. */
export function dropPairing() {
  received = undefined;
  dispatchEvent(new Event(pairingArrived));
}
capturePairing();
addEventListener("hashchange", capturePairing);

export function pairingLink(origin: string, code: string) {
  return `${origin}/#/pair/${code}`;
}

/** The configured address of a server, or undefined: also for a server that knows no such setting. */
export function publicOrigin(options: PairingOptions | undefined) {
  try {
    const url = new URL(options?.publicUrl ?? "");
    return url.protocol === "https:" ? url.origin : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Asks whether `origin` leads to the server that gave these options, before a code
 * goes there. The reply must hold the answer, which only that server knows: another
 * site may well accept every path. A name that is not found, a bad certificate and
 * another site all fail alike: browsers do not tell a page which it was.
 */
export async function leadsHere(origin: string, options: PairingOptions) {
  if (!options.check || !options.answer) return false;
  try {
    const response = await fetch(
      `${origin}/api/v1/pairing/check/${encodeURIComponent(options.check)}`,
      {
        credentials: "omit",
        redirect: "error",
        referrerPolicy: "no-referrer",
        signal: AbortSignal.timeout(8000),
      },
    );
    return response.ok && (await response.json())?.answer === options.answer;
  } catch {
    return false;
  }
}

/** Opens the link in this tab, without telling it the address of this page. */
export function moveTo(origin: string, code: string) {
  const link = document.createElement("a");
  link.href = pairingLink(origin, code) + FROM_QUERY;
  link.referrerPolicy = "no-referrer";
  link.click();
}

/** The address and code of a pasted link, or undefined for anything else. */
export function parsePairingLink(text: string) {
  try {
    const url = new URL(text.trim());
    const code = LINK.exec(url.hash)?.[1];
    return code && CODE.test(code) ? { origin: url.origin, code } : undefined;
  } catch {
    return undefined;
  }
}

export type PairingTarget =
  | { origin: string; http: boolean; uncertain: boolean }
  | { problem: "computer" | "path" | "address"; address: string };

/** Where a phone would open this server, or why it could not. */
export function pairingTarget(baseUrl: string): PairingTarget {
  let url: URL;
  try {
    url = new URL(baseUrl || "/", document.baseURI);
  } catch {
    return { problem: "address", address: baseUrl };
  }
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password)
    return { problem: "address", address: url.protocol };
  const host = url.hostname.replace(/\.$/, "");
  if (
    /(^|\.)localhost(\.localdomain)?$/.test(host) ||
    /^127\./.test(host) ||
    // URL writes ::ffff:127.0.0.1 as [::ffff:7f00:1].
    /^\[::ffff:(7f[0-9a-f]{2}:[0-9a-f]+|0:0)\]$/.test(host) ||
    ["0.0.0.0", "[::1]", "[::]"].includes(host)
  )
    return { problem: "computer", address: url.host };
  // The phone opens the UI at the root of the server; under a path it would load
  // whatever else lives at the root of that host.
  if (url.pathname !== "/") return { problem: "path", address: url.host + url.pathname };
  return {
    origin: url.origin,
    http: url.protocol === "http:",
    // Names only some networks resolve, and link-local addresses.
    uncertain:
      !/[.:]/.test(host) || host.endsWith(".local") || /^(169\.254\.|\[fe[89ab])/.test(host),
  };
}

/** The saved connection to the server that delivered this page. */
export function ownServer(servers: ServerConfig[]) {
  return servers.find((s) => {
    const target = pairingTarget(s.baseUrl);
    if ("origin" in target) return target.origin === location.origin;
    return (
      target.problem === "computer" &&
      new URL(s.baseUrl || "/", document.baseURI).href === `${location.origin}/`
    );
  });
}

/** Identifies what a screen showed as this server's connection. */
export function ownConnection(servers: ServerConfig[]) {
  const own = ownServer(servers);
  return own ? JSON.stringify([own.id, own.baseUrl, own.token]) : "";
}

/**
 * Stores the token for this page's own server and leaves every other connection alone.
 * `shown` is the ownConnection() the user agreed to replace: if it is another one by
 * now (say an administrator token saved in another tab), nothing is stored. An earlier
 * token also stays in use when the new one cannot be stored ("unsaved").
 */
export function saveOwnToken(token: string, shown: string): ServerState | { status: "changed" } {
  const save = () => {
    const state = serverState();
    if (state.status === "invalid" || state.status === "unreadable") return state;
    const { servers } = state;
    if (ownConnection(servers) !== shown) return { status: "changed" as const };
    const own = ownServer(servers);
    const added = {
      id: servers.some((s) => s.id === "self") ? newServerId() : "self",
      name: location.host,
      baseUrl: "",
      token,
    };
    return saveServers(
      own ? servers.map((s) => (s === own ? { ...s, token } : s)) : [...servers, added],
      servers,
      !!own?.token,
    );
  };
  const first = save();
  // Another tab changed the list in between: apply the token to the list as it is now.
  return first.status === "conflict" ? save() : first;
}

export function pairingError(error: unknown, fromAddress = false) {
  if (error instanceof ApiError) {
    if (fromAddress && (error.status === 403 || error.status === 400))
      return "時間が切れたか、使用済みのため、つなげませんでした。元の画面に戻り、「名前のアドレスで開く」をもう一度押してください。";
    if (error.status === 403 || error.status === 400)
      return "このコードは使えません。期限が切れたか、使用済みか、新しいコードに作り直されています。PC で QR コードを作り直して、もう一度読み取ってください。";
    if (error.status === 409)
      return "このコードは、サーバーの名前のアドレスで開いた画面でだけ使えます。名前のアドレスで開いて、もう一度つないでください。コードは、まだ使えます。";
    if (error.status === 429)
      return "つなげる端末がいっぱいです。管理者の画面の「つないだ端末」で、使わない端末を取り消してください。";
    if (error.status === 503)
      return "端末ごとの接続が止まっています。サーバーの管理者に伝えてください。";
    if (error.status === 404 || error.status === 401)
      return "このサーバーは「スマホをつなぐ」に対応していません。サーバーを更新してください。";
    return `接続できません（HTTP ${error.status}）。`;
  }
  return "サーバーに接続できません。通信状態を確認して、もう一度押してください。";
}
/** The same code may still work, unless the server answered about the code itself. */
export function retryable(error: unknown) {
  return !(error instanceof ApiError && [400, 401, 403, 404].includes(error.status));
}
