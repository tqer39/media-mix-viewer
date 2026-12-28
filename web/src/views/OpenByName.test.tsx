// MMV_PUBLIC_URL in the UI: the button that moves this browser to the named address,
// and the links and QR codes that lead there.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RoutedViews } from "../main";
import { cameFromAddress, capturePairing, publicOrigin, receivedCode } from "../pairing";
import { DEFAULT_SERVER, loadServers, type ServerConfig, saveServers } from "../servers";
import { PairPhone } from "./PairPhone";

vi.mock("./Dock", () => ({ Dock: () => null }));
const NAMED = "https://viewer.example.com";
const CODE = "ABCDEFGHIJKLMNOPQRSTUVWX23";
const OPTIONS = { publicUrl: NAMED, check: "CHECKVALUE" };
const OWN = { ...DEFAULT_SERVER, token: "administrator" };
const root = document.createElement("div");
type Call = { url: string; method: string; body: string; init: RequestInit };
let calls: Call[];
let options: unknown;
let check: () => Response | Promise<Response>;
let moved: HTMLAnchorElement[];

const button = (label: string) =>
  Array.from(root.querySelectorAll("button")).find((b) => b.textContent === label);
async function press(label: string) {
  await vi.waitFor(() => expect(button(label)?.disabled).toBe(false));
  button(label)?.click();
}
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const sent = (method: string) => calls.filter((c) => c.method === method);
const settled = () => new Promise((r) => setTimeout(r, 60));
const show = (servers: ServerConfig[] = [OWN]) => render(<PairPhone servers={servers} />, root);
const link = () => root.querySelector<HTMLInputElement>("[aria-label=接続用リンク]")?.value;
/** Same-tab navigation: jsdom has none, so the click is caught on its way. */
const click = HTMLAnchorElement.prototype.click;

beforeEach(() => {
  document.body.append(root);
  calls = [];
  moved = [];
  options = OPTIONS;
  check = () => new Response(null, { status: 204 });
  HTMLAnchorElement.prototype.click = function () {
    moved.push(this);
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const call = { url, method: init.method ?? "GET", body: String(init.body ?? ""), init };
    calls.push(call);
    if (url.includes("/pairing/check/")) return check();
    if (url.endsWith("/pairing/options")) return Response.json(options);
    if (url.endsWith("/pairing/claim")) return new Response(null, { status: 403 });
    if (call.method === "POST") {
      const { expiresIn = 300 } = call.body ? JSON.parse(call.body) : {};
      return Response.json({ id: "one", code: CODE, expiresIn });
    }
    if (call.method === "DELETE") return new Response(null, { status: 204 });
    return Response.json(url.includes("/pairing/") ? { status: "waiting" } : []);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  HTMLAnchorElement.prototype.click = click;
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

it("moves this tab to the named address with a short-lived code that stays valid", async () => {
  show();
  await press("名前のアドレスで開く");
  await vi.waitFor(() => expect(moved).toHaveLength(1));
  expect(moved[0]?.href).toBe(`${NAMED}/#/pair/${CODE}?from=address`);
  expect(moved[0]?.target).toBe("");
  expect(moved[0]?.referrerPolicy).toBe("no-referrer");
  expect(moved[0]?.href).not.toContain(location.host);
  expect(sent("POST").map((c) => c.body)).toEqual([JSON.stringify({ expiresIn: 60 })]);
  // The address is checked first, without credentials.
  const asked = calls.findIndex((c) => c.url === `${NAMED}/api/v1/pairing/check/CHECKVALUE`);
  expect(asked).toBeGreaterThan(-1);
  expect(asked).toBeLessThan(calls.findIndex((c) => c.method === "POST"));
  expect(calls[asked]?.init).toMatchObject({
    credentials: "omit",
    redirect: "error",
    referrerPolicy: "no-referrer",
  });
  expect(new Headers(calls[asked]?.init.headers).get("Authorization")).toBeNull();
  dispatchEvent(new Event("pagehide"));
  render(null, root);
  await settled();
  expect(sent("DELETE")).toEqual([]);
  expect(loadServers()).toEqual([DEFAULT_SERVER]); // nothing was stored or changed here
});

it("lets go of the code and can be pressed again when Back shows the page as it was", async () => {
  show();
  await press("名前のアドレスで開く");
  await vi.waitFor(() => expect(moved).toHaveLength(1));
  dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }));
  await vi.waitFor(() => expect(sent("DELETE")).toHaveLength(1));
  await press("名前のアドレスで開く");
  await vi.waitFor(() => expect(moved).toHaveLength(2));
});

it.each([
  ["another server", () => new Response(null, { status: 404 })],
  ["no answer", () => Promise.reject(new TypeError("Failed to fetch"))],
])("stays and says so when the name leads to %s", async (_, answer) => {
  check = answer;
  show();
  await press("名前のアドレスで開く");
  await says("移動はしていません");
  expect(root.querySelector("[role=alert]")?.textContent).toContain(NAMED);
  expect(moved).toEqual([]);
  expect(sent("POST")).toEqual([]);
  check = () => new Response(null, { status: 204 });
  await press("名前のアドレスで開く");
  await vi.waitFor(() => expect(moved).toHaveLength(1));
});

it.each([
  ["not configured", {}],
  // An earlier server takes "options" for the ID of a code.
  ["an earlier server", { status: "ended" }],
  ["not https", { publicUrl: "http://viewer.example.com", check: "x" }],
])("changes nothing: %s", async (_, given) => {
  options = given;
  const server = { ...OWN, baseUrl: "https://192.0.2.10" };
  show([server]);
  await settled();
  expect(button("名前のアドレスで開く")).toBeUndefined();
  await press("QR コードを出す");
  await vi.waitFor(() => expect(link()).toBe(`https://192.0.2.10/#/pair/${CODE}`));
  expect(sent("POST").map((c) => c.body)).toEqual([""]);
  expect(calls.some((c) => c.url.includes("/check/"))).toBe(false);
});

it("has no button on the named address itself", async () => {
  options = { publicUrl: location.origin.replace("http:", "https:"), check: "x" };
  expect(publicOrigin({ publicUrl: "https://viewer.example.com/" })).toBe(NAMED);
  vi.stubGlobal("location", { ...location, origin: `https://${location.host}` });
  show([{ ...OWN, baseUrl: `https://${location.host}` }]);
  await settled();
  expect(button("名前のアドレスで開く")).toBeUndefined();
});

it("draws the QR code for the name, also on localhost", async () => {
  show();
  await says(`つなぐ先: ${NAMED}`);
  await press("QR コードを出す");
  await vi.waitFor(() => expect(link()).toBe(`${NAMED}/#/pair/${CODE}`));
  expect(root.textContent).not.toContain("スマホからは開けません");
  // Leaving the picture still ends its code.
  dispatchEvent(new Event("pagehide"));
  await vi.waitFor(() => expect(sent("DELETE")).toHaveLength(1));
});

it("falls back to the present address when the name does not lead here", async () => {
  check = () => new Response(null, { status: 404 });
  show([{ ...OWN, baseUrl: "https://192.0.2.10" }]);
  await says(`つなぐ先: ${NAMED}`);
  await press("QR コードを出す");
  await vi.waitFor(() => expect(link()).toBe(`https://192.0.2.10/#/pair/${CODE}`));
  expect(root.textContent).toContain("今つないでいるアドレスで作ります");
  expect(root.querySelector(".pair-facts")?.textContent).toContain("https://192.0.2.10");
  check = () => new Response(null, { status: 204 });
  await press("名前のアドレスでやり直す");
  await press("QR コードを作り直す");
  await vi.waitFor(() => expect(link()).toBe(`${NAMED}/#/pair/${CODE}`));
});

it("issues nothing on localhost when the name does not lead here", async () => {
  check = () => new Response(null, { status: 404 });
  show();
  await says(`つなぐ先: ${NAMED}`);
  await press("QR コードを出す");
  await says("スマホからは開けません");
  expect(root.textContent).toContain("このサーバーを開けませんでした");
  expect(sent("POST")).toEqual([]);
});

it("keeps two connections apart", async () => {
  const other = { ...OWN, id: "srv-b", name: "Other", baseUrl: "https://b.example.net" };
  const both = vi.fn(async (url: string, init: RequestInit = {}) => {
    calls.push({ url, method: init.method ?? "GET", body: String(init.body ?? ""), init });
    if (url.includes("/check/")) return new Response(null, { status: 204 });
    if (url.endsWith("/options"))
      return Response.json(
        url.startsWith("https://b.") ? { publicUrl: "https://b2.example.net", check: "B" } : {},
      );
    return Response.json(
      init.method === "POST" ? { id: "b", code: CODE, expiresIn: 300 } : { status: "waiting" },
    );
  });
  vi.stubGlobal("fetch", both);
  show([OWN, other]);
  await says("つなぐ先: https://b2.example.net");
  // The other server's name is for its QR code only: this page is not served by it.
  expect(button("名前のアドレスで開く")).toBeUndefined();
  await press("QR コードを出す");
  await vi.waitFor(() => expect(link()).toBe(`https://b2.example.net/#/pair/${CODE}`));
  expect(sent("POST").map((c) => c.url)).toEqual(["https://b.example.net/api/v1/pairing"]);
});

it("leads back from the named address when the code has run out", async () => {
  history.pushState(null, "", "#/settings");
  history.pushState({ kept: 1 }, "", `#/pair/${CODE}?from=address`);
  capturePairing();
  expect(location.hash).toBe("#/pair");
  expect(history.state).toMatchObject({ kept: 1 });
  expect(JSON.stringify(history.state)).not.toContain(CODE);
  expect(receivedCode()).toBe(CODE);
  expect(cameFromAddress()).toBe(true);
  saveServers([DEFAULT_SERVER]);
  render(<RoutedViews />, root);
  await press("つなぐ");
  await says("「名前のアドレスで開く」をもう一度押してください");
  const back = vi.spyOn(history, "back").mockImplementation(() => {});
  await press("元の画面に戻る");
  expect(back).toHaveBeenCalledOnce();
  back.mockRestore();
});

it("does not offer the way back to a phone that read the QR code", async () => {
  history.pushState(null, "", `#/pair/${CODE}`);
  capturePairing();
  expect(cameFromAddress()).toBe(false);
  render(<RoutedViews />, root);
  await vi.waitFor(() => expect(button("つなぐ")).toBeTruthy());
  expect(button("元の画面に戻る")).toBeUndefined();
});
