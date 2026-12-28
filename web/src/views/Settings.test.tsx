import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clientFor, DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { Settings } from "./Settings";

const root = document.createElement("div");
const key = "mmv.servers";
const other = { ...DEFAULT_SERVER, id: "extra", name: "Example", token: crypto.randomUUID() };
const initial = [DEFAULT_SERVER, other];
const blocked = () => {
  throw new DOMException("disabled", "SecurityError");
};
const tick = () => new Promise((resolve) => setTimeout(resolve, 10));
function external() {
  localStorage.setItem(key, JSON.stringify([DEFAULT_SERVER]));
  dispatchEvent(new StorageEvent("storage", { key, newValue: JSON.stringify([DEFAULT_SERVER]) }));
}
function click(label: string) {
  const el = Array.from(root.querySelectorAll("button")).find((b) => b.textContent === label);
  if (!el) throw Error(label);
  el.click();
}
beforeEach(() => {
  localStorage.clear();
  saveServers(initial);
});
afterEach(() => {
  render(null, root);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
});
it("ignores aborted checks after a retry or a saved configuration change", async () => {
  vi.stubGlobal(
    "fetch",
    (_url: string, init: RequestInit) =>
      new Promise((_resolve, reject) => {
        init.signal?.addEventListener("abort", () => reject(new Error("obsolete")));
      }),
  );
  render(<Settings />, root);
  click("接続を確認");
  await tick();
  click("接続を確認");
  await tick();
  expect(root.textContent).toContain("確認中…");
  saveServers([{ ...DEFAULT_SERVER, baseUrl: "/new" }, other]);
  await tick();
  expect(root.textContent).not.toContain("確認中…");
  expect(root.textContent).not.toContain("obsolete");
});
it("blocks edits until reading the original list succeeds", async () => {
  const read = vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
  const write = vi.spyOn(Storage.prototype, "setItem");
  render(<Settings />, root);
  expect(root.querySelector('[role="alert"]')).toBeTruthy();
  expect(root.textContent).not.toContain("接続先を追加");
  saveServers([DEFAULT_SERVER]);
  expect(write).not.toHaveBeenCalled();
  expect(root.textContent).not.toContain("接続先を初期化");
  read.mockRestore();
  click("再読み込み");
  await tick();
  expect(root.querySelectorAll(".server")).toHaveLength(2);
  click("接続先を追加");
  await tick();
  expect(loadServers().slice(0, 2)).toEqual(initial);
});
it.each(["{", "[]"])("resets invalid settings only after confirmation: %s", async (raw) => {
  localStorage.setItem(key, raw);
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  render(<Settings />, root);
  expect(root.textContent).not.toContain("接続先を追加");
  click("接続先を初期化");
  await tick();
  expect(confirm).toHaveBeenCalledOnce();
  expect(localStorage.getItem(key)).toBe(raw);
  confirm.mockReturnValue(true);
  click("接続先を初期化");
  await tick();
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
  expect(root.querySelectorAll(".server")).toHaveLength(1);
});
it("does not reset data repaired while confirmation is open", async () => {
  localStorage.setItem(key, "{");
  vi.spyOn(window, "confirm").mockImplementation(() => {
    localStorage.setItem(key, JSON.stringify(initial));
    return true;
  });
  render(<Settings />, root);
  click("接続先を初期化");
  await tick();
  expect(loadServers()).toEqual(initial);
});
it("preserves other drafts on add, delete, save and external edits", async () => {
  render(<Settings />, root);
  const fields = () => root.querySelectorAll<HTMLInputElement>(".server-form input");
  const draft = crypto.randomUUID();
  for (const [i, text] of [
    [1, "/draft"],
    [2, draft],
  ] as const) {
    const field = fields()[i];
    if (!field) throw Error("field");
    field.value = text;
    field.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
  }
  function check() {
    expect(fields()[1]?.value).toBe("/draft");
    expect(fields()[2]?.value).toBe(draft);
  }
  click("接続先を追加");
  await tick();
  check();
  root.querySelectorAll<HTMLButtonElement>(".danger")[2]?.click();
  await tick();
  check();
  const second = fields()[3];
  if (!second) throw Error("missing form");
  second.value = "Changed";
  second.dispatchEvent(new Event("input", { bubbles: true }));
  await tick();
  root.querySelectorAll("form")[1]?.dispatchEvent(new Event("submit", { cancelable: true }));
  await tick();
  check();
  external();
  await tick();
  check();
  const updated = { ...DEFAULT_SERVER, token: crypto.randomUUID() };
  localStorage.setItem(key, JSON.stringify([updated]));
  dispatchEvent(new StorageEvent("storage", { key }));
  await tick();
  expect(fields()[2]?.value).toBe(updated.token);
});
it("warns on failed deletion, retries and persists across reload", async () => {
  render(<Settings />, root);
  const write = vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  root.querySelectorAll<HTMLButtonElement>(".danger")[1]?.click();
  await tick();
  expect(root.querySelector('[role="alert"]')?.textContent).toContain("再読み込み");
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
  expect(JSON.parse(localStorage.getItem(key) ?? "[]")).toEqual(initial);
  write.mockRestore();
  click("保存を再試行");
  await tick();
  expect(root.querySelector('[role="alert"]')).toBeNull();
  expect(JSON.parse(localStorage.getItem(key) ?? "[]")).toEqual([DEFAULT_SERVER]);
  render(null, root);
  render(<Settings />, root);
  expect(root.querySelectorAll(".server")).toHaveLength(1);
  expect(root.querySelector<HTMLInputElement>('input[type="password"]')?.value).toBe("");
});
it("offers retry if storage silently ignores a deletion", async () => {
  render(<Settings />, root);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {});
  root.querySelectorAll<HTMLButtonElement>(".danger")[1]?.click();
  await tick();
  expect(root.textContent).toContain("保存を再試行");
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
});
it("discards pending edits, old clients and forms on external deletion", async () => {
  render(<Settings />, root);
  const write = vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  saveServers([DEFAULT_SERVER, { ...other, name: "Session" }]);
  await tick();
  const stale = clientFor(other);
  write.mockRestore();
  external();
  await tick();
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
  expect(root.querySelectorAll(".server")).toHaveLength(1);
  expect(root.textContent).not.toContain("保存を再試行");
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  await expect(stale.listSeries()).rejects.toThrow();
  expect(fetch).not.toHaveBeenCalled();
});
it("does not retain credentials when only verification fails and another tab deletes", () => {
  const read = vi
    .spyOn(Storage.prototype, "getItem")
    .mockImplementationOnce(() => JSON.stringify(initial))
    .mockImplementationOnce(blocked);
  saveServers([{ ...other, name: "Edited" }]);
  read.mockRestore();
  external();
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
});
it("refreshes an edited token field and aborts in-flight requests after another tab clears storage", async () => {
  render(<Settings />, root);
  const active = clientFor(other);
  const request = vi.fn(
    (_url: string, init: RequestInit) =>
      new Promise<Response>((_, reject) => {
        init.signal?.addEventListener("abort", () => reject(new Error("revoked")), { once: true });
      }),
  );
  vi.stubGlobal("fetch", request);
  const inFlight = expect(active.listSeries()).rejects.toThrow("revoked");
  const signal = request.mock.calls[0]?.[1].signal;
  const field = root.querySelectorAll<HTMLInputElement>('input[type="password"]')[1];
  expect(field?.value).toBe(other.token);
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  await tick();
  await inFlight;
  expect(signal?.aborted).toBe(true);
  expect(root.contains(field ?? null)).toBe(false);
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
});
it("rejects a stale form even before its storage event arrives", async () => {
  render(<Settings />, root);
  localStorage.setItem(key, JSON.stringify([DEFAULT_SERVER]));
  click("接続先を追加");
  await tick();
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
  expect(root.querySelector('[role="alert"]')).toBeTruthy();
});

function submitToken(value: string) {
  const input = root.querySelector("input[type=password]") as HTMLInputElement;
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
}
it.each([" MMV_API_TOKEN= 'example' ", 'MMV_ADMIN_TOKEN="example"', "  example\n", " 'example' "])(
  "checks and saves only the value from %s",
  async (value) => {
    const fetch = vi.fn(async (_url: string, _init: RequestInit) => Response.json([]));
    vi.stubGlobal("fetch", fetch);
    render(<Settings />, root);
    submitToken(value);
    await tick();
    root
      .querySelector("form")
      ?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(root.textContent).toContain("保存しました"));
    // Other parts of the screen ask the server too, with the token stored before.
    const checked = fetch.mock.calls.find(([url]) => url.includes("/series"));
    expect(new Headers(checked?.[1].headers).get("Authorization")).toBe("Bearer example");
    expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "example" }, other]);
  },
);
it.each([401, 0])("keeps failed checks out of storage (%i)", async (status) => {
  vi.stubGlobal("fetch", async () => {
    if (!status) throw new TypeError();
    return new Response(null, { status });
  });
  render(<Settings />, root);
  submitToken("incorrect");
  await tick();
  root
    .querySelector("form")
    ?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await vi.waitFor(() =>
    expect(root.textContent).toContain(status ? "トークンが違います" : "サーバーに接続できません"),
  );
  expect(root.querySelectorAll('[role="alert"]')).toHaveLength(1);
  expect(loadServers()).toEqual(initial);
});
it("does not announce success when storage denies a checked edit", async () => {
  vi.stubGlobal("fetch", async () => Response.json([]));
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  render(<Settings />, root);
  submitToken("example");
  await tick();
  root
    .querySelector("form")
    ?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await vi.waitFor(() => expect(root.textContent).toContain("保存を再試行"));
  expect(root.textContent).not.toContain("保存しました");
});

it("opens home even when a pasted assignment matches the stored value", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "example" }, other]);
  vi.stubGlobal("fetch", async () => Response.json([]));
  history.replaceState(null, "", "#/settings");
  render(<Settings />, root);
  submitToken("MMV_API_TOKEN=example");
  await tick();
  root
    .querySelector("form")
    ?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await vi.waitFor(() => expect(location.hash).toBe("#/"), { timeout: 2500 });
});

describe.each(["mmvd_own-token", "shared-token"])("a changed URL and the stored %s", (stored) => {
  let seen: { url: string; auth: string | null }[];
  const input = (index: number) => root.querySelectorAll<HTMLInputElement>("form input")[index];
  async function put(index: number, value: string) {
    const field = input(index);
    if (!field) throw Error("field");
    field.value = value;
    field.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
  }
  const save = () =>
    root
      .querySelector("form")
      ?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  const full = (url: string) => new URL(url, location.href).href;
  const asked = (url: string) =>
    seen.filter((c) => full(c.url).startsWith(full(`${url}/api/v1/series`)));
  const NOTE = "前の接続先のトークンは使いません";
  beforeEach(() => {
    seen = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
      seen.push({ url, auth: new Headers(init.headers).get("Authorization") });
      return Response.json([]);
    });
    saveServers([{ ...DEFAULT_SERVER, token: stored }]);
    render(<Settings />, root);
  });

  it.each([
    "https://other.example.com",
    `${location.origin}/another`,
    `${location.protocol}//${location.hostname}:59999`,
  ])("does not send it to %s, neither to check nor to save", async (url) => {
    await tick();
    seen = [];
    await put(1, url);
    expect(input(2)?.value).toBe("");
    expect(root.textContent).toContain(NOTE);
    click("接続を確認");
    await vi.waitFor(() => expect(root.textContent).toContain("接続できました"));
    save();
    await vi.waitFor(() => expect(loadServers()[0]).toMatchObject({ baseUrl: url, token: "" }));
    await tick();
    expect(asked(url).length).toBeGreaterThanOrEqual(2);
    expect(seen.filter((c) => c.url.startsWith(url) && c.auth)).toEqual([]);
  });

  it("sends what was typed in for the new one, even the same value", async () => {
    await put(1, "https://other.example.com");
    await put(2, stored);
    expect(root.textContent).not.toContain(NOTE);
    save();
    await vi.waitFor(() => expect(loadServers()[0]?.token).toBe(stored));
    expect(asked("https://other.example.com")[0]?.auth).toBe(`Bearer ${stored}`);
  });

  it("does not carry over an edit made before the URL changed", async () => {
    await put(2, `${stored}x`);
    await put(1, "https://other.example.com");
    expect(input(2)?.value).toBe("");
    await put(1, "");
    expect(input(2)?.value).toBe(`${stored}x`);
  });

  it("keeps a token typed in for one place away from every other", async () => {
    const [a, b, c] = ["", "https://b.example.com", "https://c.example.com"];
    for (const saved of [stored, ""]) {
      saveServers([{ ...DEFAULT_SERVER, token: saved }]);
      await tick();
      // Typed in for B, then back to A and on to C.
      await put(1, b);
      await put(2, "for-b");
      await put(1, a);
      expect(input(2)?.value).toBe(saved);
      await put(1, c);
      expect(input(2)?.value).toBe("");
      expect(root.textContent).toContain(NOTE);
      seen = [];
      click("接続を確認");
      await vi.waitFor(() => expect(root.textContent).toContain("接続できました"));
      expect(asked(c)[0]?.auth).toBeNull();
      await put(1, a);
      seen = [];
      click("接続を確認");
      await vi.waitFor(() => expect(root.textContent).toContain("接続できました"));
      expect(asked(a).map((x) => x.auth)).toEqual([saved ? `Bearer ${saved}` : null]);
      await put(1, c);
      seen = [];
      save();
      await vi.waitFor(() => expect(loadServers()[0]).toMatchObject({ baseUrl: c, token: "" }));
      expect(asked(c).filter((x) => x.auth)).toEqual([]);
      expect(JSON.stringify(seen)).not.toContain("for-b");
      saveServers([{ ...DEFAULT_SERVER, token: saved }]);
      await tick();
    }
    // The first token of a new connection, typed in before its URL was corrected.
    saveServers([{ ...DEFAULT_SERVER, baseUrl: b, token: "" }]);
    await tick();
    await put(2, "for-b");
    await put(1, c);
    seen = [];
    click("接続を確認");
    await vi.waitFor(() => expect(root.textContent).toContain("接続できました"));
    expect(asked(c)[0]?.auth).toBeNull();
    await put(1, `${b}/`);
    expect(input(2)?.value).toBe("for-b");
  });

  it("follows no redirect while trying a token", async () => {
    const redirects: unknown[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
      if (url.includes("/series")) redirects.push(init.redirect);
      return Response.json([]);
    });
    click("接続を確認");
    await vi.waitFor(() => expect(root.textContent).toContain("接続できました"));
    save();
    await vi.waitFor(() => expect(redirects).toEqual(["error", "error"]));
  });

  it("keeps it for the same place written in another way", async () => {
    for (const url of [location.origin, `${location.origin}/`, location.origin.toUpperCase()]) {
      await put(1, url);
      expect(input(2)?.value).toBe(stored);
    }
    expect(root.textContent).not.toContain(NOTE);
    await put(1, location.origin);
    save();
    await vi.waitFor(() =>
      expect(loadServers()[0]).toMatchObject({ baseUrl: location.origin, token: stored }),
    );
    expect(asked(location.origin)[0]?.auth).toBe(`Bearer ${stored}`);
  });

  it("comes back with the old URL", async () => {
    await put(1, "https://other.example.com");
    await put(1, "");
    expect(input(2)?.value).toBe(stored);
    expect(root.querySelector("[data-dirty]")).toBeNull();
  });
});
