import type { components } from "../api/schema.gen";
import { discardDevice, readDevice, writeDevice } from "../deviceStorage";
import { clientFor, contentKey, type ServerConfig } from "../servers";

export type Work = components["schemas"]["PlaybackWork"];
export type Track = components["schemas"]["PlaybackTrack"];
export type Position = components["schemas"]["PlaybackPosition"];
export type Item = { server: ServerConfig; work: Work; track: Track };
// Keep one in-flight PUT per work. A later seek supersedes all pending values.
export class PositionWriter {
  private pending = new Map<string, { position: Position; revision: string }>();
  constructor(
    private server: ServerConfig,
    private signal: AbortSignal,
  ) {}
  private key(id: string) {
    const key = contentKey(this.server, id);
    return key === null ? null : `playback-recovery.v2.${key}`;
  }
  // A keepalive request may finish after the page is gone, when the next
  // queued PUT can no longer start. Only persist the last unacknowledged seek.
  checkpoint() {
    for (const [id, pos] of this.pending) {
      const key = this.key(id);
      if (key) writePreference(key, { ...pos.position, revision: pos.revision });
    }
  }
  async resume(id: string) {
    const pending = this.pending.get(id);
    if (pending) return pending.position;
    discardDevice(`mmv.playback-recovery.${this.server.id}/${id}`);
    const key = this.key(id);
    const recovery = key
      ? readPreference<(Position & { revision?: string }) | null>(key, null)
      : null;
    if (
      recovery &&
      key &&
      (recovery.revision ?? "legacy") !== readPreference(`${key}.ack`, null) &&
      typeof recovery.trackId === "string" &&
      Number.isFinite(recovery.seconds) &&
      recovery.seconds >= 0
    ) {
      const position = { trackId: recovery.trackId, seconds: recovery.seconds };
      void this.save(id, position, recovery.revision ?? "legacy").catch(() => {
        /* Keep the checkpoint for the next retry. */
      });
      return position;
    }
    const stored = await clientFor(this.server).playbackPosition(id, this.signal);
    return this.pending.get(id)?.position ?? stored;
  }
  async save(
    id: string,
    value: Position,
    revision: string = crypto.getRandomValues(new Uint32Array(4)).join("-"),
  ) {
    const busy = this.pending.has(id);
    this.pending.set(id, { position: value, revision });
    if (busy) return;
    try {
      while (!this.signal.aborted) {
        const next = this.pending.get(id);
        if (!next) return;
        try {
          await clientFor(this.server).putPlaybackPosition(id, next.position, this.signal);
          const key = this.key(id);
          if (
            key &&
            !this.signal.aborted &&
            (readPreference<{ revision?: string } | null>(key, null)?.revision ?? "legacy") ===
              next.revision
          )
            // A different tab can replace the checkpoint even between a read and a write.
            writePreference(`${key}.ack`, next.revision);
        } catch (err) {
          if (this.pending.get(id) === next && !this.signal.aborted) throw err;
        }
        if (this.pending.get(id) === next) return;
      }
    } finally {
      this.pending.delete(id);
    }
  }
}
export function readPreference<T>(key: string, fallback: T): T {
  try {
    return JSON.parse(readDevice(`mmv.${key}`) ?? "null") ?? fallback;
  } catch {
    return fallback;
  }
}
export function writePreference<T>(key: string, value: T) {
  writeDevice(`mmv.${key}`, JSON.stringify(value));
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
