// Deleting works and putting them back. The server goes on after its first answer and after
// the browser is gone, so the end is asked for, also when an answer was lost on the way.
import type { HttpClient } from "./api/http";
import { ApiError, type TrashOperation } from "./api/types";

/**
 * How often the server is asked how far it is, and how long to wait after a failure. `settle`
 * is how long the question whether to delete is there before it takes a yes.
 */
export const pace = { poll: 700, again: 1500, tries: 5, settle: 800 };
const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const volumes = (n: number) => `${n.toLocaleString()} 冊`;

/** The answer tells for sure that the server did not do it. */
const refusal = (e: unknown): e is ApiError => e instanceof ApiError && e.status < 500;

/** Asks until the server answers. Undefined: it knows nothing of the operation. */
async function look(client: HttpClient, batch: string, alive: () => boolean) {
  for (let n = 1; ; n++) {
    try {
      return await client.trashOperation(batch);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) return undefined;
      if (refusal(e) || n >= pace.tries || !alive()) throw e;
      await pause(pace.again);
    }
  }
}

/**
 * Begins an operation and follows it to its end. `batch` is its name, if that is known
 * before. Throws what the server said if it refused, and anything else if the end is not known.
 */
export async function carryOut(
  client: HttpClient,
  begin: () => Promise<TrashOperation>,
  tell: (text: string) => void,
  alive: () => boolean,
  batch?: string,
): Promise<TrashOperation> {
  let op: TrashOperation | undefined;
  try {
    op = await begin();
  } catch (e) {
    if (refusal(e) || !batch || !alive()) throw e;
    await pause(pace.again);
    op = await look(client, batch, alive);
    // It may still have been on its way.
    if (!op) {
      await pause(pace.again);
      op = await look(client, batch, alive);
    }
    // The server never heard of it, or has forgotten it. It may even be held up on the way.
    if (!op)
      return { batch, restore: false, running: false, total: 0, done: 0, failed: [], stopped: "" };
  }
  while (op.running) {
    const at = op.done + op.failed.length;
    const doing = op.restore ? "元の場所へ戻しています" : "ゴミ箱へ移しています";
    tell(`${doing}… ${at.toLocaleString()} / ${volumes(op.total)}`);
    await pause(pace.poll);
    if (!alive()) throw new Error("another connection");
    const { batch: name } = op;
    op = await look(client, name, alive);
    if (!op) throw new Error("the server lost it");
  }
  return op;
}

/** What became of an operation. */
export function outcome(op: TrashOperation): string {
  const { done, failed, restore, stopped, total } = op;
  const did = restore ? "戻しました" : "ゴミ箱へ移しました";
  const could = restore ? "戻せませんでした" : "移せませんでした";
  const left = total - done;
  // Started anew since: only what is in the trash is known.
  if (total === 0)
    return done > 0
      ? `${stopped ? `${stopped}。` : ""}今、${volumes(done)}がゴミ箱にあります。`
      : "移していないようです。後から移ることがあるので、一覧から消えたら、管理の「ゴミ箱」を見てください。";
  if (left <= 0) return `${volumes(done)}を${did}。`;
  const why = failed.filter((f) => f.reason !== stopped);
  const some = why.slice(0, 3).map((f) => `「${f.title}」: ${f.reason}。`);
  const more = why.length > 3 ? `ほか ${volumes(why.length - 3)}。` : "";
  const count = done > 0 ? `${volumes(total)}中 ${volumes(done)}を${did}。残り ` : "";
  return `${count}${volumes(left)}は${could}。${stopped ? `${stopped}。` : ""}${some.join("")}${more}`;
}

/** Why an administrator's request was turned down, or undefined if the answer does not tell. */
export function turnedDown(error: unknown): string | undefined {
  if (!(error instanceof ApiError) || error.status >= 500) return undefined;
  const why: Record<number, string> = {
    400: "作品が多すぎます。数を減らしてください。",
    401: "管理者トークンが必要です。",
    403: "管理者トークンが必要です。",
    404: "このサーバーには、ゴミ箱がつながっていません。",
    426: "作品を削除する・戻すには、接続先の HTTPS が必要です。",
  };
  if (error.status === 409 && error.code) return `${error.message}。`;
  return why[error.status] ?? `サーバーが断りました（HTTP ${error.status}）。`;
}

export function fileSize(bytes: number): string {
  const units = ["バイト", "KB", "MB", "GB", "TB"];
  let n = bytes;
  let unit = 0;
  while (n >= 1000 && unit < units.length - 1) {
    n /= 1000;
    unit++;
  }
  return `${n.toLocaleString(undefined, { maximumFractionDigits: n < 10 && unit > 0 ? 1 : 0 })} ${units[unit]}`;
}
