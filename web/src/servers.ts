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
  status: "ready" | "unreadable" | "unsaved" | "conflict";
};
let pending: { base: string | null; servers: ServerConfig[] } | undefined;
function persisted() {
  try {
    const raw = globalThis.localStorage.getItem(STORAGE_KEY);
    if (raw === null) return { raw, servers: [DEFAULT_SERVER] };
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
      return;
    return { raw, servers };
  } catch {
    return;
  }
}
export function serverState(): ServerState {
  const stored = persisted();
  if (!stored) return { servers: [], status: "unreadable" };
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
  for (const client of clients.values()) if (client instanceof HttpClient) client.dispose();
  clients.clear();
  globalThis.dispatchEvent(new Event(serversChanged));
}
globalThis.addEventListener?.("storage", (event) => {
  if (event.key !== null && event.key !== STORAGE_KEY) return;
  pending = undefined;
  refreshServers();
});

export function saveServers(list: ServerConfig[], expected?: ServerConfig[]): ServerState {
  const before = persisted();
  if (!before) {
    refreshServers();
    return { servers: [], status: "unreadable" };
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
  const unsaved = (): ServerState => {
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
  if (!after) return { servers: [], status: "unreadable" };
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

const clients = new Map<string, ApiClient>();
const useMock = import.meta.env.MODE === "mock" || import.meta.env.VITE_MOCK === "1";

export function clientFor(server: ServerConfig): ApiClient {
  let c = clients.get(server.id);
  if (!c) {
    c = useMock ? new MockClient(150) : new HttpClient(server.baseUrl, server.token);
    clients.set(server.id, c);
  }
  return c;
}

export function findServer(id: string): ServerConfig | undefined {
  return loadServers().find((s) => s.id === id);
}
