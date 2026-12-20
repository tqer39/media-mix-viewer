import type { components } from "../api/schema.gen";
import { ApiError } from "../api/types";
import { deviceKeys, discardDevice, readDevice, writeDevice } from "../deviceStorage";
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
  // A revision includes the writer ID and operation number. Removing this
  // immutable key acknowledges only that operation, even across concurrent tabs.
  private key(id: string, revision: string) {
    const key = contentKey(this.server, id);
    return key && `mmv.playback-recovery.v3.${key}.${revision}`;
  }
  checkpoint() {
    for (const [id, pos] of this.pending) {
      const key = this.key(id, pos.revision);
      if (key) writeDevice(key, JSON.stringify(pos));
    }
  }
  private async send(id: string, update: Update) {
    const stored = await clientFor(this.server).putPlaybackPosition(id, update, this.signal);
    const key = this.key(id, update.revision);
    if (key && !this.signal.aborted && readDevice(key) !== null) discardDevice(key);
    return stored;
  }
  private checkpoints(id: string) {
    const prefix = this.key(id, "");
    if (!prefix) return [];
    const valid = /^[0-9a-f]{32}:[0-9]{12}$/;
    const legacy = `mmv.playback-recovery.v2.${contentKey(this.server, id)}`;
    const entries: { key: string; update: Update }[] = [];
    for (const key of [...deviceKeys(prefix), legacy]) {
      const raw = readDevice(key);
      if (!raw) continue;
      let update: Update;
      try {
        update = JSON.parse(raw);
      } catch {
        continue;
      }
      if (
        !update ||
        typeof update.revision !== "string" ||
        !valid.test(update.revision) ||
        typeof update.base !== "string" ||
        (update.base !== "" && !valid.test(update.base)) ||
        typeof update.trackId !== "string" ||
        !Number.isFinite(update.seconds) ||
        update.seconds < 0 ||
        update.seconds > 1e9
      )
        continue;
      if (key === legacy) {
        if (readDevice(`${key}.ack`) === JSON.stringify(update.revision)) continue;
      } else if (key !== prefix + update.revision) continue;
      entries.push({ key, update });
    }
    return entries;
  }
  async resume(id: string, isCurrent = () => true): Promise<Position> {
    const request = Symbol();
    this.latestResume.set(id, request);
    const pending = this.pending.get(id);
    if (pending) return pending;
    discardDevice(`mmv.playback-recovery.${this.server.id}/${id}`);
    const client = clientFor(this.server);
    const confirmed: { key: string; revision: string }[] = [];
    let failure: unknown;
    for (const { key, update } of this.checkpoints(id)) {
      this.signal.throwIfAborted();
      try {
        await client.putPlaybackPosition(id, update, this.signal);
      } catch (error) {
        // A removed track is terminal if the work itself can still be read.
        if (!(error instanceof ApiError && error.status === 404)) {
          failure = error;
          continue;
        }
      }
      confirmed.push({ key, revision: update.revision });
    }
    const stored = await client.playbackPosition(id, this.signal);
    for (const { key, revision } of confirmed) {
      // Old clients share one mutable slot. Never delete a concurrent replacement.
      if (key.startsWith("mmv.playback-recovery.v2.")) {
        if (readPreference<Update | null>(key.slice(4), null)?.revision === revision)
          writeDevice(`${key}.ack`, JSON.stringify(revision));
      } else discardDevice(key);
    }
    // Do not start a new writer over a partially recovered position.
    if (failure) throw failure;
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
