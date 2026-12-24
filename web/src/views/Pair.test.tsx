// 「スマホをつなぐ」 from both ends: the code shown on one device, taken by another.
import { render } from "preact";
import decodeQR from "qr/decode.js";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { RoutedViews } from "../main";
import {
  capturePairing,
  ownConnection,
  pairingTarget,
  parsePairingLink,
  receivedCode,
  saveOwnToken,
} from "../pairing";
import { DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { Connect } from "./Connect";
import { PairPhone, QrCode } from "./PairPhone";
import { Settings } from "./Settings";

vi.mock("./Dock", () => ({ Dock: () => null }));
const root = document.createElement("div");
const CODE = "ABCDEFGHIJKLMNOPQRSTUVWX23";
const REMOTE = { ...DEFAULT_SERVER, baseUrl: "https://viewer.example.test", token: "admin-value" };
type Call = { url: string; method: string; body: string; auth: string | null; redirect?: string };
let calls: Call[];
let answer: (call: Call) => Response;
const button = (label: string) =>
  Array.from(root.querySelectorAll("button")).find((b) => b.textContent === label);
async function press(label: string) {
  await vi.waitFor(() => expect(button(label)).toBeTruthy());
  button(label)?.click();
}
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const claims = () => calls.filter((c) => c.url.endsWith("/pairing/claim"));

beforeEach(() => {
  document.body.append(root); // focus needs an attached element
  calls = [];
  answer = () => Response.json([]);
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const call = {
      url,
      method: init.method ?? "GET",
      body: String(init.body ?? ""),
      auth: new Headers(init.headers).get("Authorization"),
      redirect: init.redirect,
    };
    calls.push(call);
    return answer(call);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

/** Reads the drawn picture back, as a camera would. */
function scan() {
  const size = Number(root.querySelector(".pair-qr")?.getAttribute("viewBox")?.split(" ")[2]);
  const path = root.querySelector(".pair-qr path")?.getAttribute("d") ?? "";
  const scale = 4;
  const width = size * scale;
  const data = new Uint8Array(width * width * 4).fill(255);
  for (const [, x, y] of path.matchAll(/M(\d+) (\d+)h1v1h-1z/g))
    for (let dy = 0; dy < scale; dy++) {
      const start = ((Number(y) * scale + dy) * width + Number(x) * scale) * 4;
      for (let dx = 0; dx < scale; dx++) data.fill(0, start + dx * 4, start + dx * 4 + 3);
    }
  return decodeQR({ width, height: width, data });
}

const issuing = (call: Call) =>
  call.method === "POST"
    ? Response.json({ id: "one", code: CODE, expiresIn: 300 })
    : call.method === "DELETE"
      ? new Response(null, { status: 204 })
      : Response.json({ status: "waiting" });

it("draws only the address and the one-time code, and ends the code on closing", async () => {
  answer = issuing;
  render(<PairPhone servers={[REMOTE]} />, root);
  await press("QR コードを出す");
  await vi.waitFor(() => expect(root.querySelector(".pair-qr")).toBeTruthy());
  expect(scan()).toBe(`https://viewer.example.test/#/pair/${CODE}`);
  expect(root.innerHTML).not.toContain("admin-value");
  expect(root.textContent).toContain("https://viewer.example.test");
  await press("閉じて無効にする");
  await vi.waitFor(() =>
    expect(calls.at(-1)).toMatchObject({
      url: "https://viewer.example.test/api/v1/pairing/one",
      method: "DELETE",
    }),
  );
  expect(root.querySelector(".pair-qr")).toBeNull();
});

it("says when the code was used and stops showing it", async () => {
  answer = (call) => (call.method === "GET" ? Response.json({ status: "used" }) : issuing(call));
  render(<PairPhone servers={[REMOTE]} />, root);
  await press("QR コードを出す");
  await vi.waitFor(() => expect(root.textContent).toContain("スマホがつながりました"), 4000);
  expect(root.querySelector(".pair-qr")).toBeNull();
  expect(calls.some((c) => c.method === "DELETE")).toBe(false);
});

it.each(["http://localhost:8080", "http://127.0.0.1", "http://[::1]:8080", "http://0.0.0.0"])(
  "explains instead of drawing a code a phone cannot open: %s",
  (baseUrl) => {
    render(<PairPhone servers={[{ ...REMOTE, baseUrl }]} />, root);
    expect(root.textContent).toContain("スマホからは開けません");
    expect(button("QR コードを出す")).toBeUndefined();
    expect(calls).toEqual([]);
  },
);

it("judges addresses", () => {
  expect(pairingTarget("https://a.example.test/")).toEqual({
    origin: "https://a.example.test",
    http: false,
    uncertain: false,
  });
  expect(pairingTarget("http://192.0.2.4:8080")).toMatchObject({ http: true, uncertain: false });
  for (const host of ["my-pc:8080", "my-pc.", "pc.local", "[fe80::1]", "169.254.1.2"])
    expect(pairingTarget(`http://${host}`), host).toMatchObject({ uncertain: true });
  for (const host of [
    "localhost.",
    "localhost.localdomain",
    "[::ffff:127.0.0.1]",
    "[::ffff:0.0.0.0]",
    "127.1",
  ])
    expect(pairingTarget(`http://${host}`), host).toMatchObject({ problem: "computer" });
  expect(pairingTarget("http://[::ffff:192.0.2.4]")).toMatchObject({ uncertain: false });
  expect(pairingTarget("https://a.example.test/viewer")).toMatchObject({ problem: "path" });
  expect(pairingTarget("https://")).toMatchObject({ problem: "address" });
  expect(parsePairingLink(`https://a.example.test/#/pair/${CODE}`)?.code).toBe(CODE);
  expect(parsePairingLink("some-token")).toBeUndefined();
});

it("says that there is no viewing token to hand over", async () => {
  answer = () => new Response(null, { status: 409 });
  render(<PairPhone servers={[REMOTE]} />, root);
  await press("QR コードを出す");
  await says("MMV_API_TOKEN");
  expect(root.querySelector(".pair-qr")).toBeNull();
});

function open(code = CODE) {
  location.hash = `#/pair/${code}`;
  capturePairing();
}

it("removes the code from the address, waits for a tap, then connects", async () => {
  open();
  expect(location.href).not.toContain(CODE);
  expect(location.hash).toBe("#/pair");
  // Fields added by a later server are ignored.
  answer = (call) =>
    Response.json(call.url.endsWith("/claim") ? { token: "viewing", device: { id: "x" } } : []);
  render(<RoutedViews />, root);
  await says("この端末をつなぐ");
  expect(root.textContent).toContain(location.host);
  await new Promise((r) => setTimeout(r, 100));
  expect(claims()).toEqual([]);
  await press("つなぐ");
  await says("つながりました");
  expect(claims()).toEqual([
    {
      url: "/api/v1/pairing/claim",
      method: "POST",
      body: JSON.stringify({ code: CODE }),
      auth: null,
      redirect: "error",
    },
  ]);
  expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "viewing" }]);
  expect(receivedCode()).toBeUndefined();
  expect(JSON.stringify({ ...localStorage })).not.toContain(CODE);
});

it("keeps connections to other servers and says so", async () => {
  const other = { ...REMOTE, id: "self", name: "Other" };
  saveServers([other]);
  open();
  answer = () => Response.json({ token: "viewing" });
  render(<RoutedViews />, root);
  await says("Other");
  await press("つなぐ");
  await says("つながりました");
  expect(loadServers()[0]).toEqual(other);
  expect(loadServers()[1]).toMatchObject({ name: location.host, baseUrl: "", token: "viewing" });
});

it("asks before replacing this server's own token", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "administrator" }]);
  open();
  answer = () => Response.json({ token: "viewing" });
  render(<RoutedViews />, root);
  await says("閲覧用のものに置き換わります");
  expect(root.textContent).toContain("今のまま使う");
  expect(loadServers()[0]?.token).toBe("administrator");
  await press("置き換えてつなぐ");
  await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("viewing"));
});

it("explains a refused code and lets a lost connection be retried", async () => {
  open();
  answer = () => {
    throw new TypeError("offline");
  };
  render(<RoutedViews />, root);
  await press("つなぐ");
  await says("サーバーに接続できません");
  answer = () => new Response(null, { status: 403 });
  await press("つなぐ");
  await says("このコードは使えません");
  expect(button("つなぐ")).toBeUndefined();
  expect(root.textContent).not.toContain(CODE);
  // A new code opened in the same tab starts over.
  open(`${CODE}AA`);
  await vi.waitFor(() => expect(button("つなぐ")).toBeTruthy());
  expect(root.textContent).not.toContain("このコードは使えません");
});

async function paste(value: string) {
  render(<Connect server={DEFAULT_SERVER} servers={[DEFAULT_SERVER]} alone />, root);
  const input = root.querySelector("input") as HTMLInputElement;
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(button("保存して開く")).toHaveProperty("disabled", false));
  root.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
}
it("accepts a pasted link for this server only", async () => {
  await paste(`https://other.example.test/#/pair/${CODE}`);
  await says("https://other.example.test 用です");
  expect(calls).toEqual([]);
  render(null, root);
  answer = (call) => Response.json(call.url.endsWith("/claim") ? { token: "viewing" } : []);
  await paste(`${location.origin}/#/pair/${CODE}`);
  await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("viewing"));
});

it("disconnects this device after asking", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "viewing" }]);
  render(<Settings />, root);
  await press("この端末の接続をやめる");
  await says("この端末から消します");
  expect(loadServers()[0]?.token).toBe("viewing");
  await press("接続をやめる");
  await vi.waitFor(() => expect(loadServers()).toEqual([DEFAULT_SERVER]));
  // The button is gone; the outcome takes the focus so it is also read out.
  await vi.waitFor(() => expect(document.activeElement?.getAttribute("role")).toBe("status"));
  expect(document.activeElement?.textContent).toContain("接続をやめました");
});

it("keeps the focus while asking about and cancelling a disconnection", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "viewing" }]);
  render(<Settings />, root);
  await press("この端末の接続をやめる");
  await vi.waitFor(() => expect(document.activeElement?.tagName).toBe("FIELDSET"));
  await press("キャンセル");
  await vi.waitFor(() =>
    expect(document.activeElement?.textContent).toBe("この端末の接続をやめる"),
  );
});

it("cancels the code and drops its picture when the page is left", async () => {
  answer = issuing;
  render(<PairPhone servers={[REMOTE]} />, root);
  await press("QR コードを出す");
  await vi.waitFor(() => expect(root.querySelector(".pair-qr")).toBeTruthy());
  await new Promise((r) => setTimeout(r, 50)); // the listener is added after drawing
  dispatchEvent(new Event("pagehide"));
  // A page kept for Back is frozen right after this, so the picture must go at once.
  await Promise.resolve();
  expect(root.querySelector(".pair-qr")).toBeNull();
  expect(root.textContent).toContain("取り消しました");
  render(null, root);
  expect(calls.filter((c) => c.method === "DELETE")).toHaveLength(1);
});

it("never follows a redirect with a code or a token", async () => {
  answer = issuing;
  const client = new HttpClient("https://viewer.example.test", "viewing");
  await client.issuePairing();
  await client.pairingStatus("one");
  await client.cancelPairing("one");
  await client.claimPairing(CODE);
  expect(calls.map((c) => c.redirect)).toEqual(["error", "error", "error", "error"]);
});

const ADMIN = { ...DEFAULT_SERVER, token: "administrator" };
/** What another tab does: it writes the storage, and the event arrives later or not yet. */
const elsewhere = (list: unknown, notify: boolean) => {
  localStorage.setItem("mmv.servers", JSON.stringify(list));
  if (notify) dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
};

it("shows a connection saved by another tab before the tap", async () => {
  open();
  render(<RoutedViews />, root);
  await vi.waitFor(() => expect(button("つなぐ")).toBeTruthy());
  await new Promise((r) => setTimeout(r, 50));
  elsewhere([ADMIN], true);
  await vi.waitFor(() => expect(button("置き換えてつなぐ")).toBeTruthy());
});

it("asks again instead of replacing a connection it has not shown", async () => {
  open();
  answer = () => Response.json({ token: "viewing" });
  render(<RoutedViews />, root);
  await vi.waitFor(() => expect(button("つなぐ")).toBeTruthy());
  elsewhere([ADMIN], false);
  await press("つなぐ");
  await says("ほかのタブで接続が変わりました");
  expect(claims()).toEqual([]);
  expect(loadServers()).toEqual([ADMIN]);
  await press("置き換えてつなぐ");
  await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("viewing"));
});

it("leaves a connection alone that another tab saved during the exchange", async () => {
  open();
  answer = () => {
    elsewhere([ADMIN], false);
    return Response.json({ token: "viewing" });
  };
  render(<RoutedViews />, root);
  await press("つなぐ");
  await says("置き換えずに残しています");
  expect(loadServers()).toEqual([ADMIN]);
});

it("saves onto the latest list when another tab changes it at that moment", () => {
  const added = { ...REMOTE, id: "extra", name: "Extra" };
  const shown = ownConnection(loadServers());
  const race = (list: unknown) => {
    const read = Storage.prototype.getItem;
    let reads = 0;
    // The first read picks the list to edit; the other tab writes before the second.
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(function (this: Storage, key) {
      if (++reads === 2) elsewhere(list, false);
      return read.call(this, key);
    });
  };
  race([DEFAULT_SERVER, added]);
  expect(saveOwnToken("viewing", shown).status).toBe("ready");
  vi.restoreAllMocks();
  expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "viewing" }, added]);
  // The retry checks again what it would replace.
  saveServers([DEFAULT_SERVER]);
  race([ADMIN]);
  expect(saveOwnToken("viewing", shown).status).toBe("changed");
  vi.restoreAllMocks();
  expect(loadServers()).toEqual([ADMIN]);
});

it("labels the picture", () => {
  render(<QrCode text="https://viewer.example.test/#/pair/X" />, root);
  expect(root.querySelector("svg")?.getAttribute("aria-label")).toContain("QR");
});
