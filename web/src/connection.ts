// Shared by the first-visit form and the settings: how a pasted token is read
// and how a failed check is explained.
import { ApiError } from "./api/types";
import { isOwnToken } from "./deviceState";

/** The token from a pasted value, also when the whole `.env` line was copied. */
export function tokenValue(raw: string) {
  return raw
    .trim()
    .replace(/^MMV_(?:API|ADMIN)_TOKEN\s*=\s*/, "")
    .replace(/^(["'])(.*)\1$/, "$2")
    .trim();
}

export function connectionError(error: unknown, token: string) {
  if (error instanceof ApiError) {
    if (error.status === 401)
      return token ? "トークンが違います。値を確認してください。" : "トークンを入力してください。";
    if (error.status === 426)
      return "このトークンは、HTTPS の接続先でだけ使えます。名前のアドレスで開いてください。";
    if (error.status === 503 && isOwnToken(token))
      return "端末ごとの接続が止まっています。サーバーの管理者に伝えてください。";
    return `接続できません（HTTP ${error.status}）。接続先の URL を確認してください。`;
  }
  return "サーバーに接続できません。URL と通信状態を確認してください。";
}

function loopback(url: URL) {
  return (
    ["localhost", "[::1]"].includes(url.hostname) || /^127(?:\.\d{1,3}){3}$/.test(url.hostname)
  );
}
const safe = (url: URL) => url.protocol === "https:" || (url.protocol === "http:" && loopback(url));

/**
 * True when this page and the API both use HTTPS (or stay on this computer), so
 * an administrator token may be suggested. Stricter than the client's admin
 * request check, which looks at the API endpoint only: a token typed into a
 * plain-HTTP page can be read on the way, even if the API itself is HTTPS.
 */
export function secureConnection(baseUrl: string) {
  try {
    return safe(new URL(location.href)) && safe(new URL(baseUrl || "/", document.baseURI));
  } catch {
    return false;
  }
}

export function isUnauthorized(error: unknown) {
  return error instanceof ApiError && error.status === 401;
}
