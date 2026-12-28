// Exchanging this device's connection: wherever it is cut short, one that works is left.
import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setConnected, setDevicesStopped } from "./deviceState";
import { RoutedViews } from "./main";
import { endEarlier, replaceConnection, resumeReplacing, SETTLE } from "./replaceConnection";
import { DEFAULT_SERVER, loadServers, saveServers } from "./servers";
import { Settings } from "./views/Settings";

vi.mock("./views/Dock", () => ({ Dock: () => null }));
const root = document.createElement("div");
const KEY = "mmv.replacing";
const OLD = "mmvd_old";
const NEW = "mmvd_new";
const own = (token: string) => ({ ...DEFAULT_SERVER, token });
const slot = (more: object = {}) =>
  JSON.stringify({ serverId: "self", baseUrl: "", token: NEW, before: [OLD], ...more });
/** As if the time had passed since the connection was stored. */
const pass = (ms = SETTLE) => {
  const now = JSON.parse(localStorage.getItem(KEY) ?? "null");
  if (now?.since) localStorage.setItem(KEY, JSON.stringify({ ...now, since: now.since - ms }));
};
const later = async () => {
  pass();
  return resumeReplacing();
};
const stored = () => JSON.parse(localStorage.getItem("mmv.servers") ?? "[{}]")[0].token;

/** The server's side: who may still come in, and what goes wrong. */
let valid: Set<string>;
let trouble: ((method: string, token: string) => Response | "lost" | undefined) | undefined;
let extra: (path: string, method: string) => Response | undefined;
let calls: string[];
beforeEach(() => {
  document.body.append(root);
  valid = new Set([OLD, NEW, "shared"]);
  trouble = undefined;
  extra = () => undefined;
  calls = [];
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, "http://localhost").pathname.replace("/api/v1", "");
    const method = init.method ?? "GET";
    const token = new Headers(init.headers).get("Authorization")?.slice(7) ?? "";
    calls.push(`${method} ${path} ${token}`);
    const wrong = path === "/devices/self" ? trouble?.(method, token) : undefined;
    if (wrong && wrong !== "lost") return wrong;
    const more = extra(path, method);
    if (more) return more;
    if (!valid.has(token)) return new Response(null, { status: 401 });
    if (path === "/devices/self" && method === "DELETE") valid.delete(token);
    if (wrong === "lost") throw new TypeError("the reply was lost");
    return Response.json(path === "/devices/self" ? { role: "admin", id: "n", name: "PC" } : []);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  setConnected(undefined);
  setDevicesStopped(false);
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

const offline = () => {
  throw new TypeError("offline");
};
const status = (code: number) => () => new Response("{}", { status: code });

it("confirms the new one, stores it and only then ends the old one", async () => {
  saveServers([own(OLD)]);
  const at: string[] = [];
  trouble = (method, token) => {
    at.push(`${method} ${token} with ${stored()}`);
    return undefined;
  };
  vi.useFakeTimers();
  expect(await replaceConnection(own(OLD), NEW)).toMatchObject({ result: "done" });
  // Not yet: what was stored may still be lost in a crash.
  expect(at).toEqual([`GET ${NEW} with ${OLD}`]);
  await vi.advanceTimersByTimeAsync(SETTLE - 1000);
  expect(valid.has(OLD)).toBe(true);
  await vi.advanceTimersByTimeAsync(2000);
  expect(at).toEqual([`GET ${NEW} with ${OLD}`, `DELETE ${OLD} with ${NEW}`]);
  expect(localStorage.getItem(KEY)).toBeNull();
  expect(loadServers()[0]?.token).toBe(NEW);
});

it("leaves the entries of a shared token alone", async () => {
  saveServers([own("shared")]);
  expect(await replaceConnection(own("shared"), NEW)).toMatchObject({ result: "done" });
  expect(await later()).toEqual({ result: "ended" });
  expect(calls.filter((c) => c.startsWith("DELETE"))).toEqual([]);
  expect(stored()).toBe(NEW);
});

describe("cut short", () => {
  // What is stored at the moment the tab is closed, and what the server had done by then.
  it.each([
    ["before the first use", OLD, []],
    ["after the first use, before storing", OLD, []],
    ["after storing", NEW, []],
    ["after ending the old one", NEW, [OLD]],
  ])("goes on the next time: %s", async (_name, now, gone) => {
    saveServers([own(now as string)]);
    localStorage.setItem(KEY, slot());
    for (const token of gone as string[]) valid.delete(token);
    if (now === OLD) expect(await resumeReplacing()).toMatchObject({ result: "done" });
    expect(await resumeReplacing()).toBeUndefined(); // too early, and the time starts now
    expect(await later()).toEqual({ result: "ended" });
    expect(stored()).toBe(NEW);
    expect([...valid]).toEqual([NEW, "shared"]);
    expect(localStorage.getItem(KEY)).toBeNull();
    expect(await resumeReplacing()).toBeUndefined();
  });

  it.each([
    ["offline", offline],
    ["stopped", status(503)],
  ])("keeps both and the old one in use: %s", async (_name, wrong) => {
    saveServers([own(OLD)]);
    trouble = wrong;
    expect(await replaceConnection(own(OLD), NEW)).toEqual({ result: "later" });
    expect(stored()).toBe(OLD);
    trouble = undefined;
    expect(await resumeReplacing()).toMatchObject({ result: "done" });
    expect(stored()).toBe(NEW);
  });

  it("survives a lost reply to either request", async () => {
    for (const lost of ["GET", "DELETE"]) {
      valid = new Set([OLD, NEW]);
      saveServers([own(OLD)]);
      trouble = (method) => (method === lost ? "lost" : undefined);
      await replaceConnection(own(OLD), NEW);
      await later();
      expect(valid.has(stored())).toBe(true);
      trouble = undefined;
      for (let n = 0; n < 3; n++) await later();
      expect([...valid]).toEqual([NEW]);
      expect(localStorage.getItem(KEY)).toBeNull();
    }
  });

  it("stays with the old one when the new one ran out", async () => {
    saveServers([own(OLD)]);
    localStorage.setItem(KEY, slot());
    valid.delete(NEW);
    expect(await resumeReplacing()).toEqual({ result: "refused" });
    expect([stored(), localStorage.getItem(KEY)]).toEqual([OLD, null]);
  });

  it.each(["", "typed-by-hand"])("yields to what another tab stored: %j", async (other) => {
    saveServers([own(other)]);
    localStorage.setItem(KEY, slot());
    expect(await resumeReplacing()).toEqual({ result: "changed" });
    expect(stored()).toBe(other);
    expect(valid.has(NEW)).toBe(false); // nobody holds it any more
    expect(valid.has(OLD)).toBe(true);
  });
});

describe("while the earlier one is kept", () => {
  it("goes back to the new one when the browser lost what was stored last", async () => {
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    pass(SETTLE / 2);
    saveServers([own(OLD)]); // after a crash
    expect(await resumeReplacing()).toMatchObject({ result: "done" });
    pass(SETTLE / 2 + 1000);
    expect(await resumeReplacing()).toBeUndefined(); // counted from the second storing
    expect([stored(), valid.has(OLD)]).toEqual([NEW, true]);
  });

  it("does not trust a time that is still to come", async () => {
    saveServers([own(NEW)]);
    localStorage.setItem(KEY, slot({ since: Date.now() + 9e9 }));
    expect(await resumeReplacing()).toBeUndefined();
    expect(await later()).toEqual({ result: "ended" });
    expect(valid.has(OLD)).toBe(false);
  });

  it("ends all of them after a second exchange", async () => {
    const THIRD = "mmvd_third";
    valid.add(THIRD);
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    expect(await replaceConnection(own(NEW), THIRD)).toMatchObject({ result: "done" });
    expect([...valid]).toEqual([OLD, NEW, "shared", THIRD]);
    // Even the first may be what is left after a crash.
    saveServers([own(OLD)]);
    expect(await resumeReplacing()).toMatchObject({ result: "done" });
    expect(await later()).toEqual({ result: "ended" });
    expect([...valid]).toEqual(["shared", THIRD]);
    expect([stored(), localStorage.getItem(KEY)]).toEqual([THIRD, null]);
  });

  it("still ends the first when the second exchange is refused", async () => {
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    expect(await replaceConnection(own(NEW), "mmvd_ran-out")).toEqual({ result: "refused" });
    expect(stored()).toBe(NEW);
    expect(await later()).toEqual({ result: "ended" });
    expect([...valid]).toEqual([NEW, "shared"]);
  });

  it("ends an entry left by a new QR code, after an exchange as well", async () => {
    valid.add("mmvd_qr");
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    saveServers([own("mmvd_qr")]);
    endEarlier(own("mmvd_qr"), NEW);
    expect(await resumeReplacing()).toBeUndefined();
    expect(await later()).toEqual({ result: "ended" });
    expect([...valid]).toEqual(["shared", "mmvd_qr"]);
  });

  it("knows the address of the connection however it is written", async () => {
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    saveServers([{ ...own(NEW), baseUrl: `${location.origin}/` }]);
    expect(await resumeReplacing()).toBeUndefined();
    expect(await later()).toEqual({ result: "ended" });
    expect([...valid]).toEqual([NEW, "shared"]);
  });

  it("ends every one at their own address when the connection moves elsewhere", async () => {
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    saveServers([{ ...own("another"), baseUrl: "https://other.example.com" }]);
    calls = [];
    expect(await resumeReplacing()).toEqual({ result: "ended" });
    expect([...valid]).toEqual(["shared"]);
    expect(calls).toEqual([`DELETE /devices/self ${NEW}`, `DELETE /devices/self ${OLD}`]);
  });

  it("ends every one when this device is disconnected", async () => {
    saveServers([own(OLD)]);
    await replaceConnection(own(OLD), NEW);
    saveServers([own("")]);
    expect(await resumeReplacing()).toEqual({ result: "ended" });
    expect([...valid]).toEqual(["shared"]);
    expect(stored()).toBe("");
  });
});

it("changes nothing where the browser stores nothing", async () => {
  saveServers([own(OLD)]);
  const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  expect(await replaceConnection(own(OLD), NEW)).toEqual({ result: "refused" });
  expect(valid.has(NEW)).toBe(false);
  set.mockRestore();
  // Room for the slot, but not for the connection.
  const real = Storage.prototype.setItem;
  valid.add(NEW);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(function (this: Storage, k, v) {
    if (k !== KEY) throw new DOMException("full", "QuotaExceededError");
    real.call(this, k, v);
  });
  expect(await replaceConnection(own(OLD), NEW)).toEqual({ result: "later" });
  expect(stored()).toBe(OLD);
  expect(loadServers()[0]?.token).toBe(OLD);
  expect(valid.has(OLD)).toBe(true);
});

it("ignores a damaged slot", async () => {
  saveServers([own(OLD)]);
  for (const raw of ["{", "null", "[]", '{"token":1}', slot({ before: OLD })]) {
    localStorage.setItem(KEY, raw);
    expect(await resumeReplacing()).toBeUndefined();
  }
  expect(calls).toEqual([]);
});

describe("in the settings", () => {
  const button = (label: string) =>
    Array.from(root.querySelectorAll("button")).find((b) => b.textContent === label);
  async function press(label: string) {
    await vi.waitFor(() => expect(button(label)?.disabled, label).toBe(false));
    button(label)?.click();
  }
  const says = (text: string) =>
    vi.waitFor(() => expect(root.textContent).toContain(text), { timeout: 3000 });
  /** `self`: what the present token is. `granted`: what the administrator allows. */
  const lab = (self: object, granted: "viewer" | "admin", access?: object) => {
    extra = (path, method) => {
      if (path === "/admin/devices")
        return access ? Response.json(access) : new Response("{}", { status: 403 });
      if (path === "/pairing/options") return Response.json({});
      if (path === "/pairing/requests")
        return Response.json(
          method === "GET"
            ? { available: true }
            : { number: "012345", secret: NEW, expiresIn: 300 },
        );
      if (path === "/pairing/requests/status")
        return Response.json({ status: "approved", role: granted });
      if (
        path === "/devices/self" &&
        method === "GET" &&
        stored() !== NEW &&
        !calls.at(-1)?.endsWith(NEW)
      )
        return Response.json(self);
      return undefined;
    };
  };

  it("makes an administrator of a viewer after asking", async () => {
    saveServers([own(OLD)]);
    lab({ role: "viewer", id: "o", name: "居間" }, "admin");
    history.replaceState(null, "", "#/settings/phone");
    render(<RoutedViews />, root);
    await says("「居間」（閲覧用）として登録されています。");
    await press("番号を出して替える");
    await says("この端末を管理者用に替えます");
    expect(stored()).toBe(OLD);
    await press("替える");
    await says("この端末の接続を替えました（管理者用）。");
    expect(stored()).toBe(NEW);
  });

  it("tells above every screen that the earlier one stayed", async () => {
    saveServers([own(OLD)]);
    lab({ role: "viewer", id: "o", name: "居間" }, "admin");
    history.replaceState(null, "", "#/settings/phone");
    render(<RoutedViews />, root);
    await press("番号を出して替える");
    await says("この端末を管理者用に替えます");
    valid.delete(NEW);
    await press("替える");
    await says("この端末の接続は替わっていません。許可が切れたか");
    expect(root.querySelector(".storage-notice")?.textContent).toContain("前の接続のまま使えます");
    expect(stored()).toBe(OLD);
  });

  it("keeps the present one when asked to", async () => {
    saveServers([own("shared")]);
    lab({ role: "viewer" }, "viewer");
    render(<Settings />, root);
    await says("この端末だけを取り消すことはできません。");
    await press("番号を出して替える");
    await says("この端末を閲覧用に替えます");
    await press("今のまま使う");
    await says("今の接続のまま使います。");
    await vi.waitFor(() => expect(valid.has(NEW)).toBe(false));
    expect(stored()).toBe("shared");
  });

  it("drops one that gives nothing new", async () => {
    saveServers([own(OLD)]);
    lab({ role: "viewer", id: "o", name: "居間" }, "viewer");
    render(<Settings />, root);
    await press("番号を出して替える");
    await says("閲覧用のままです。");
    await vi.waitFor(() => expect(valid.has(NEW)).toBe(false));
    expect(stored()).toBe(OLD);
  });

  it("warns an administrator who would become a viewer", async () => {
    saveServers([own("shared")]);
    lab({ role: "admin" }, "viewer", { devices: [] });
    render(<Settings />, root);
    await press("番号を出して替える");
    await says("この端末では管理ができなくなります");
  });

  it("does not offer it to an administrator with a token of its own", async () => {
    saveServers([own(OLD)]);
    const me = { id: "o", name: "書斎", role: "admin", created: 1 };
    lab({}, "admin", { devices: [me], self: "o" });
    render(<Settings />, root);
    await says("「書斎」（管理者用）として登録されています。");
    expect(button("番号を出して替える")).toBeUndefined();
  });
});
