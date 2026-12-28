// Exchanging the connection of this device for another one without ever being left with
// none. The new token waits in a place of its own, so a tab that is closed at any moment
// finds out from what is stored how far it came.
import { HttpClient } from "./api/http";
import { ApiError, type OwnDevice } from "./api/types";
import { isOwnToken } from "./deviceState";
import { sameEndpoint, saveServers, serverState } from "./servers";

const KEY = "mmv.replacing";
/**
 * Browsers write to the disk later, Chrome up to about a minute. After a crash the earlier
 * connection may be all that is left, so it is ended only when the new one is surely there.
 */
export const SETTLE = 10 * 60_000;
/**
 * `before` has every earlier token that is still to be ended, as a second exchange can
 * follow at once. `since` is when `token` was stored as the connection.
 */
type Replacing = {
  serverId: string;
  baseUrl: string;
  token: string;
  before: string[];
  since?: number;
};

/**
 * done: the new connection is in use. refused: the new one is not valid (any more), the
 * earlier one stays. changed: another tab stored something else meanwhile, which stays.
 * later: nothing could be learned or stored now; both are kept for the next time.
 * ended: the new one was in use already, and now the earlier ones are gone from the server.
 */
export type Replaced =
  | { result: "done"; device: OwnDevice | undefined }
  | { result: "refused" | "changed" | "later" | "ended" };

function read(): Replacing | undefined {
  try {
    const got = JSON.parse(localStorage.getItem(KEY) ?? "null");
    return ["serverId", "baseUrl", "token"].every((k) => typeof got?.[k] === "string") &&
      Array.isArray(got.before) &&
      got.before.every((t: unknown) => typeof t === "string")
      ? got
      : undefined;
  } catch {
    return undefined;
  }
}
const write = (slot: Replacing) => localStorage.setItem(KEY, JSON.stringify(slot));
let timer: ReturnType<typeof setTimeout> | undefined;
function again(wait: number) {
  clearTimeout(timer);
  timer = setTimeout(() => void resumeReplacing().catch(() => {}), wait);
}
/** Only the one that was dealt with: another tab may have begun anew. */
function forget(slot: Replacing) {
  try {
    if (read()?.token === slot.token) localStorage.removeItem(KEY);
  } catch {
    // It is looked at again the next time, and finds nothing left to do.
  }
}

/** Runs one request with a token that is not the stored one. False if it is not valid. */
async function using<T>(slot: Replacing, token: string, ask: (client: HttpClient) => Promise<T>) {
  const client = new HttpClient(slot.baseUrl, token);
  try {
    return { answer: await ask(client) };
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return false;
    throw error;
  } finally {
    client.dispose();
  }
}
/** Ends the entries on the server. Those of a shared token are not this device's to end. */
async function leave(slot: Replacing, tokens: string[]) {
  for (const token of tokens)
    if (isOwnToken(token)) await using(slot, token, (c) => c.leaveDevice());
}

/** `hurry`: the slot is needed for another server, so the wait is cut short. */
async function finish(hurry = false): Promise<Replaced | undefined> {
  for (;;) {
    const slot = read();
    if (!slot) return;
    const state = serverState();
    if (state.status !== "ready") return { result: "later" };
    const server = state.servers.find((s) => s.id === slot.serverId);
    const now = server && sameEndpoint(server.baseUrl, slot.baseUrl) ? server.token : undefined;
    try {
      if (server && now !== undefined && slot.before.includes(now)) {
        const got = await using(slot, slot.token, (c) => c.ownDevice());
        if (!got) {
          // Those before the one that stays are still to be ended.
          const before = slot.before.filter((t) => t !== now && isOwnToken(t));
          if (before.length) {
            write({ ...slot, token: now, before, since: Date.now() });
            again(SETTLE);
          } else forget(slot);
          return { result: "refused" };
        }
        const saved = saveServers(
          state.servers.map((s) => (s === server ? { ...s, token: slot.token } : s)),
          state.servers,
        );
        // On a conflict what the other tab stored decides, see above.
        if (saved.status !== "ready" && saved.status !== "conflict") {
          // Kept for this tab alone it would be lost on closing, with the other one gone.
          if (saved.status === "unsaved") saveServers(state.servers, saved.servers);
          return { result: "later" };
        }
        if (saved.status === "ready") {
          try {
            write({ ...slot, since: Date.now() });
          } catch {
            // The time starts at the next look.
          }
          again(SETTLE);
          return { result: "done", device: got.answer };
        }
      } else if (now === slot.token) {
        const age = Date.now() - (slot.since ?? Number.NaN);
        if (!hurry && !(age >= SETTLE)) {
          // Without a time, or with one from a clock that was wrong, it starts over.
          if (!(age >= 0)) write({ ...slot, since: Date.now() });
          again(age >= 0 ? SETTLE - age : SETTLE);
          return;
        }
        await leave(slot, slot.before);
        forget(slot);
        return { result: "ended" };
      } else {
        // Once exchanged, the connection was ended or changed by hand: nobody holds any of them.
        await leave(slot, slot.since ? [slot.token, ...slot.before] : [slot.token]);
        forget(slot);
        return { result: slot.since ? "ended" : "changed" };
      }
    } catch {
      return { result: "later" };
    }
  }
}

/** Goes on with what an earlier visit began. Undefined when there was nothing to do yet. */
export async function resumeReplacing(hurry = false): Promise<Replaced | undefined> {
  // Two tabs would only repeat each other's steps; without locks that is harmless.
  return navigator.locks ? await navigator.locks.request(KEY, () => finish(hurry)) : finish(hurry);
}

type Server = { id: string; baseUrl: string; token: string };
/** All that `token` takes the place of, with what an exchange a moment ago still had to end. */
function begin(server: Server, token: string, now: string): Replacing {
  const last = read();
  const same = last?.serverId === server.id && sameEndpoint(last.baseUrl, server.baseUrl);
  const before = new Set(same ? [...last.before, last.token, now] : [now]);
  before.delete(token);
  return { serverId: server.id, baseUrl: server.baseUrl, token, before: [...before] };
}

/** Ends the entry of an earlier connection on the server, once the one stored now is safe. */
export function endEarlier(server: Server, before: string) {
  const slot = begin(server, server.token, before);
  if (!slot.before.some(isOwnToken)) return;
  try {
    write({ ...slot, since: Date.now() });
    again(SETTLE);
  } catch {
    // It stays in the list, where an administrator can end it.
  }
}

/** Begins with a token the server has just approved for this device. */
export async function replaceConnection(server: Server, token: string): Promise<Replaced> {
  // There is one slot. What another server's exchange left is dealt with first.
  const last = read();
  if (last) await resumeReplacing(last.serverId !== server.id);
  // Going on with an earlier one may just have changed it.
  const now = serverState().servers.find((s) => s.id === server.id)?.token ?? server.token;
  const slot = begin(server, token, now);
  try {
    write(slot);
  } catch {
    // Told below.
  }
  if (read()?.token !== token) {
    await leave(slot, [token]).catch(() => {});
    return { result: "refused" };
  }
  return (await resumeReplacing()) ?? { result: "later" };
}
