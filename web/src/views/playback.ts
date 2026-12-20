import type { components } from "../api/schema.gen";
import { ApiError } from "../api/types";
import { discardDevice, readDevice, writeDevice } from "../deviceStorage";
import { clientFor, contentKey, type ServerConfig } from "../servers";

export type Work = components["schemas"]["PlaybackWork"];
export type Track = components["schemas"]["PlaybackTrack"];
type Update = components["schemas"]["PlaybackUpdate"];
type Position = Pick<Update, "trackId" | "seconds">;
export type Item = { server: ServerConfig; work: Work; track: Track };
// Keep one in-flight PUT per work. A later seek supersedes all pending values.
export class PositionWriter {
  private pending = new Map<string, Update>();
  private conflicts = new Set<string>();
  hasConflict(id: string) {
    return this.conflicts.has(id);
  }
  private latestResume = new Map<string, symbol>();
  private sessions = new Map<string, { base: string; writer: string; sequence: number }>();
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
      if (key) writePreference(key, pos);
    }
  }
  private async send(id: string, update: Update) {
    const stored = await clientFor(this.server).putPlaybackPosition(id, update, this.signal);
    const key = this.key(id);
    if (
      key &&
      !this.signal.aborted &&
      readPreference<Update | null>(key, null)?.revision === update.revision
    )
      writePreference(`${key}.ack`, update.revision);
    return stored;
  }
  async resume(id: string, isCurrent = () => true): Promise<Position> {
    const request = Symbol();
    this.latestResume.set(id, request);
    const pending = this.pending.get(id);
    if (pending) return pending;
    discardDevice(`mmv.playback-recovery.${this.server.id}/${id}`);
    const key = this.key(id);
    const recovery = key ? readPreference<Update | null>(key, null) : null;
    const valid = /^[0-9a-f]{32}:[0-9]{12}$/;
    // Never assign fresh ordering information to a pre-versioning checkpoint.
    const replay =
      key &&
      recovery &&
      valid.test(recovery.revision) &&
      (recovery.base === "" || valid.test(recovery.base)) &&
      recovery.revision !== readPreference(`${key}.ack`, null) &&
      typeof recovery.trackId === "string" &&
      Number.isFinite(recovery.seconds) &&
      recovery.seconds >= 0 &&
      recovery.seconds <= 1e9;
    const stored = replay
      ? await this.send(id, recovery).catch(async (error: unknown) => {
          // The saved track may have disappeared during a rescan.
          if (!(error instanceof ApiError && error.status === 404)) throw error;
          const current = await clientFor(this.server).playbackPosition(id, this.signal);
          if (readPreference<Update | null>(key, null)?.revision === recovery.revision)
            writePreference(`${key}.ack`, recovery.revision);
          return current;
        })
      : await clientFor(this.server).playbackPosition(id, this.signal);
    // A superseded read must never lend its revision to the active track.
    if (this.signal.aborted || this.latestResume.get(id) !== request || !isCurrent())
      return { trackId: stored.trackId, seconds: stored.seconds };
    const writer = Array.from(crypto.getRandomValues(new Uint8Array(16)), (n) =>
      n.toString(16).padStart(2, "0"),
    ).join("");
    this.conflicts.delete(id);
    this.sessions.set(id, { base: stored.revision, writer, sequence: 0 });
    return { trackId: stored.trackId, seconds: stored.seconds };
  }
  async save(id: string, value: Position) {
    if (this.hasConflict(id)) throw Error("Playback position changed elsewhere");
    const session = this.sessions.get(id);
    if (!session) throw Error("Position not loaded");
    const revision = `${session.writer}:${String(++session.sequence).padStart(12, "0")}`;
    const busy = this.pending.has(id);
    this.pending.set(id, { ...value, base: session.base, revision });
    if (busy) return;
    try {
      while (!this.signal.aborted) {
        const next = this.pending.get(id);
        if (!next) return;
        try {
          const stored = await this.send(id, next);
          if (stored.revision !== next.revision) {
            this.conflicts.add(id);
            throw Error("Playback position changed elsewhere");
          }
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
