import type { components } from "../api/schema.gen";
import type { ServerConfig } from "../servers";

export type Work = components["schemas"]["PlaybackWork"];
export type Track = components["schemas"]["PlaybackTrack"];
export type Position = components["schemas"]["PlaybackPosition"];
export type Item = { server: ServerConfig; work: Work; track: Track };
export const originOf = (server: ServerConfig) => server.baseUrl.replace(/\/$/, "");
export async function media<T>(
  server: ServerConfig,
  path = "",
  method = "GET",
  body?: Position,
): Promise<T> {
  const headers = new Headers();
  if (server.token) headers.set("Authorization", `Bearer ${server.token}`);
  if (body) headers.set("Content-Type", "application/json");
  const response = await fetch(`${originOf(server)}/api/v1/playback${path}`, {
    method,
    headers,
    body: JSON.stringify(body),
    keepalive: !!body,
  });
  if (!response.ok) throw new Error(String(response.status));
  return response.json();
}
export function clock(seconds: number) {
  const n = Number.isFinite(seconds) ? Math.floor(seconds) : 0;
  return `${Math.floor(n / 60)}:${String(n % 60).padStart(2, "0")}`;
}
export function snap(x: number, y: number, width: number, height: number) {
  return `${x < width / 2 ? "left" : "right"}-${y < height / 2 ? "top" : "bottom"}`;
}
export function splitPercent(value: number) {
  return Math.max(25, Math.min(75, value));
}
export type Mode = "bar" | "split" | "float";
export function displayMode(mode: Mode, video: boolean, reader: boolean) {
  return !video || (!reader && mode === "split") ? "bar" : mode;
}
