// What this device knows of its own connection, for screens that are rebuilt whenever
// a connection changes. Without imports, so that the HTTP client can use it as well.

/** Tokens that belong to one device begin with this. All others are shared. */
export const isOwnToken = (token: string) => token.startsWith("mmvd_");

export const deviceStateChanged = "mmv:device-state";
export type Connected = { name?: string; role: "viewer" | "admin" };
let stopped = false;
let connected: Connected | undefined;
export const deviceState = () => ({ stopped, connected });
const tell = () => globalThis.dispatchEvent?.(new Event(deviceStateChanged));

/** The server knows device tokens but cannot use its list. The token stays as it is. */
export function setDevicesStopped(next: boolean) {
  if (stopped === next) return;
  stopped = next;
  tell();
}
/** Shown once above whatever opens after connecting. */
export function setConnected(next: Connected | undefined) {
  connected = next;
  tell();
}
export const roleName = (role: "viewer" | "admin") => (role === "admin" ? "管理者用" : "閲覧用");
