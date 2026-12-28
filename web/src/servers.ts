// Servers the UI can talk to. Kept on the device (localStorage), editable at run
// time. The default entry is the server that served this page, so a fresh install
// works with no setup. Content from different servers is told apart by
// (serverId, bookId) everywhere, including device-side state.

import { HttpClient } from "./api/http";
import { MockClient } from "./api/mock";
import type { ApiClient } from "./api/types";

export interface ServerConfig {
  id: string;
  name: string;
  /** Base URL of the API, without /api/v1. "" means the origin that served the UI. */
  baseUrl: string;
  token: string;
}

const STORAGE_KEY = "mmv.servers";
export const DEFAULT_SERVER: ServerConfig = {
  id: "self",
  name: "このサーバー",
  baseUrl: "",
  token: "",
};

// Credentials must never use the generic device fallback. A missing key is
// a fresh install, whereas an unreadable list cannot safely be replaced.
export type ServerState = {
  servers: ServerConfig[];
  status: "ready" | "invalid" | "unreadable" | "unsaved" | "conflict";
};
let pending: { base: string | null; servers: ServerConfig[] } | undefined;
function persisted() {
  let raw: string | null;
  try {
    raw = globalThis.localStorage.getItem(STORAGE_KEY);
  } catch {
    return;
  }
  if (raw === null) return { raw, servers: [DEFAULT_SERVER] };
  try {
    const servers: ServerConfig[] = JSON.parse(raw);
    if (
      !Array.isArray(servers) ||
      !servers.length ||
      !servers.every(
        (s) =>
          s &&
          typeof s.id === "string" &&
          typeof s.name === "string" &&
          typeof s.baseUrl === "string" &&
          typeof s.token === "string",
      )
    )
      return { raw, servers: null };
    return { raw, servers };
  } catch {
    return { raw, servers: null };
  }
}
export function serverState(): ServerState {
  const stored = persisted();
  if (!stored?.servers) return { servers: [], status: stored ? "invalid" : "unreadable" };
  if (pending && pending.base === stored.raw)
    return { servers: pending.servers, status: "unsaved" };
  pending = undefined;
  return { servers: stored.servers, status: "ready" };
}
export function loadServers() {
  return serverState().servers;
}

export const serversChanged = "mmv:servers-changed";
export function refreshServers() {
  const next = loadServers();
  for (const [id, { client, server }] of clients) {
    if (next.some((s) => s.id === id && s.baseUrl === server.baseUrl && s.token === server.token))
      continue;
    if (client instanceof HttpClient) client.dispose();
    clients.delete(id);
  }
  globalThis.dispatchEvent(new Event(serversChanged));
}
globalThis.addEventListener?.("storage", (event) => {
  if (event.key !== null && event.key !== STORAGE_KEY) return;
  pending = undefined;
  refreshServers();
});

// Never remove a valid list, including one repaired while the prompt was open.
export function resetInvalidServers(confirmReset: () => boolean) {
  const before = persisted();
  if (before?.servers === null && confirmReset() && persisted()?.raw === before.raw) {
    try {
      globalThis.localStorage.removeItem(STORAGE_KEY);
      pending = undefined;
    } catch {
      // Re-read below. The reset remains available if removal was denied.
    }
  }
  refreshServers();
}

/**
 * What cannot be stored is used in this tab until it is, unless `orNothing` is set: then
 * nothing changes, and "unsaved" comes with the list as it was.
 */
export function saveServers(
  list: ServerConfig[],
  expected?: ServerConfig[],
  orNothing = false,
): ServerState {
  const before = persisted();
  if (!before?.servers) {
    refreshServers();
    return { servers: [], status: before ? "invalid" : "unreadable" };
  }
  // A storage event may still be queued. Check the snapshot the form edited
  // before applying the whole list, including retries of failed deletions.
  if (
    (pending && pending.base !== before.raw) ||
    (expected && JSON.stringify(expected) !== JSON.stringify(pending?.servers ?? before.servers))
  ) {
    pending = undefined;
    refreshServers();
    return { servers: before.servers, status: "conflict" };
  }
  const value = JSON.stringify(list);
  const earlier = pending;
  const unsaved = (): ServerState => {
    if (orNothing) {
      pending = earlier;
      return { servers: earlier?.servers ?? before.servers, status: "unsaved" };
    }
    pending = { base: before.raw, servers: list };
    refreshServers();
    return { servers: list, status: "unsaved" };
  };
  try {
    globalThis.localStorage.setItem(STORAGE_KEY, value);
  } catch {
    return unsaved();
  }
  pending = undefined;
  const after = persisted();
  if (after && after.raw === before.raw && after.raw !== value) return unsaved();
  refreshServers();
  if (!after?.servers) return { servers: [], status: after ? "invalid" : "unreadable" };
  return { servers: after.servers, status: after.raw === value ? "ready" : "conflict" };
}

export function newServerId(): string {
  return `srv-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

// A connection ID survives URL edits. Match the actual API prefix (including
// reverse-proxy paths), using the endpoint captured when the item was opened.
export type Endpoint = Pick<ServerConfig, "id" | "baseUrl">;
export function contentKey(server: Endpoint, id: string): string | null {
  try {
    const url = new URL(`${server.baseUrl.replace(/\/$/, "")}/api/v1/`, document.baseURI);
    if (url.username || url.password || url.search || url.hash) return null;
    return JSON.stringify([server.id, url.href, id]);
  } catch {
    return null;
  }
}

/** Whether two base URLs lead to the same API, however they are written. */
export function sameEndpoint(a: string, b: string) {
  const key = (baseUrl: string) => contentKey({ id: "", baseUrl }, "");
  return a === b || (key(a) !== null && key(a) === key(b));
}

const clients = new Map<string, { client: ApiClient; server: ServerConfig }>();
const useMock = import.meta.env.MODE === "mock" || import.meta.env.VITE_MOCK === "1";

export function clientFor(server: ServerConfig): ApiClient {
  let c = clients.get(server.id)?.client;
  if (!c) {
    c = useMock ? new MockClient(150) : new HttpClient(server.baseUrl, server.token);
    clients.set(server.id, { client: c, server });
  }
  return c;
}

/** A client of its own, which does not change what the one of the screens knows of a book. */
export function freshClient(server: ServerConfig): ApiClient {
  return useMock ? clientFor(server) : new HttpClient(server.baseUrl, server.token);
}

/**
 * A short tag for the endpoint (server ID and API URL, not the token). A reader URL with a
 * page carries it, so the page is not applied to the same book ID on another endpoint
 * (an old URL in the history after the endpoint changed).
 */
export function endpointTag(server: Endpoint): string {
  return hashed(endpointOf(server));
}

/**
 * The tag of a page the reader itself puts into its address. It also names the edition of
 * the pages: after some were deleted or restored the same number is another page. That is
 * so for a book never edited as well, as its first edit comes later.
 */
export function pageTag(server: Endpoint, pageRevision = ""): string {
  return hashed(`${endpointOf(server)}\npages ${pageRevision}`);
}

const endpointOf = (server: Endpoint) =>
  contentKey(server, "") ?? `${server.id}\n${server.baseUrl}`;

function hashed(key: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < key.length; i++) h = Math.imul(h ^ key.charCodeAt(i), 0x01000193);
  return (h >>> 0).toString(36);
}

/** endpointTag() of the server with this ID as it is configured now. */
export function endpointTagOf(id: string): string | undefined {
  const server = findServer(id);
  return server && endpointTag(server);
}

export function findServer(id: string): ServerConfig | undefined {
  return loadServers().find((s) => s.id === id);
}
