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

function storage(): Storage | null {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

export function loadServers(): ServerConfig[] {
  const raw = storage()?.getItem(STORAGE_KEY);
  if (!raw) return [DEFAULT_SERVER];
  try {
    const list = JSON.parse(raw) as ServerConfig[];
    return Array.isArray(list) && list.length > 0 ? list : [DEFAULT_SERVER];
  } catch {
    return [DEFAULT_SERVER];
  }
}

export const serversChanged = "mmv:servers-changed";

export function saveServers(list: ServerConfig[]): void {
  storage()?.setItem(STORAGE_KEY, JSON.stringify(list));
  clients.clear();
  globalThis.dispatchEvent(new Event(serversChanged));
}

export function newServerId(): string {
  return `srv-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

/** Key for device-side state of one book on one server. */
export function contentKey(serverId: string, bookId: string): string {
  return `${serverId}/${bookId}`;
}

const clients = new Map<string, ApiClient>();
const useMock = import.meta.env.VITE_MOCK === "1";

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
