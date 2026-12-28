// Devices with tokens of their own: asking with a number, approving it, cutting off.
import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import type { Device } from "../api/types";
import { setConnected, setDevicesStopped } from "../deviceState";
import { RoutedViews } from "../main";
import { capturePairing, pairingError, retryable } from "../pairing";
import { DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { digits } from "./ApproveNumber";
import { below, day } from "./Devices";
import { Settings } from "./Settings";

vi.mock("./Dock", () => ({ Dock: () => null }));
const root = document.createElement("div");
const SECRET = "mmvd_example-secret";
type Call = { path: string; method: string; body: Record<string, string>; auth: string | null };
let calls: Call[];
let answers: Record<string, (call: Call) => Response | Promise<Response>>;
const button = (label: string) =>
  Array.from(root.querySelectorAll("button")).find((b) => b.textContent === label);
async function press(label: string) {
  await vi.waitFor(() => expect(button(label)?.disabled, label).toBe(false));
  button(label)?.click();
}
const says = (text: string, timeout = 1000) =>
  vi.waitFor(() => expect(root.textContent).toContain(text), timeout);
const sent = (path: string, method = "POST") =>
  calls.filter((c) => c.path === path && c.method === method);
const status = (code: number, error = "") => Response.json({ error }, { status: code });
function pick(label: string) {
  const found = Array.from(root.querySelectorAll("label")).find((l) =>
    l.textContent?.startsWith(label),
  );
  found?.querySelector("input")?.click();
}
const checked = () =>
  Array.from(root.querySelectorAll<HTMLInputElement>(".pick input"))
    .find((i) => i.checked)
    ?.closest("label")?.textContent;

const now = Math.floor(Date.now() / 1000);
const device = (id: string, parent?: string, more: Partial<Device> = {}): Device => ({
  id,
  name: `端末${id}`,
  role: "viewer",
  created: now - 30 * 86400,
  firstUsed: now,
  lastUsed: now,
  ...(parent ? { parent } : {}),
  ...more,
});

beforeEach(() => {
  document.body.append(root);
  calls = [];
  answers = {};
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const { pathname } = new URL(url, "http://localhost");
    const call = {
      path: pathname.replace("/api/v1", ""),
      method: init.method ?? "GET",
      body: init.body ? JSON.parse(String(init.body)) : {},
      auth: new Headers(init.headers).get("Authorization"),
    };
    calls.push(call);
    const answer = answers[`${call.method} ${call.path}`];
    if (answer) return answer(call);
    return call.auth ? Response.json([]) : status(401);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  setConnected(undefined);
  setDevicesStopped(false);
  vi.useRealTimers();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

describe("the new device", () => {
  let state: Record<string, string>;
  beforeEach(() => {
    state = { status: "waiting" };
    answers = {
      "GET /pairing/requests": () => Response.json({ available: true }),
      "POST /pairing/requests": () =>
        Response.json({ number: "012345", secret: SECRET, expiresIn: 300 }),
      "POST /pairing/requests/status": () => Response.json(state),
      "POST /pairing/requests/cancel": () => new Response(null, { status: 204 }),
      "GET /devices/self": () => Response.json({ role: "admin", id: "a", name: "書斎の PC" }),
    };
  });

  it("shows a number only when asked to, and connects once it is approved", async () => {
    render(<RoutedViews />, root);
    await vi.waitFor(() => expect(button("番号を出してつなぐ")).toBeTruthy());
    expect(sent("/pairing/requests")).toHaveLength(0);
    await press("番号を出してつなぐ");
    await says("012 345");
    expect(root.innerHTML + location.href + JSON.stringify(localStorage)).not.toContain(SECRET);
    await vi.waitFor(() => expect(sent("/pairing/requests/status")).not.toHaveLength(0), 3000);
    expect(loadServers()[0]?.token).toBe("");
    state = { status: "approved", role: "admin" };
    await says("つながりました（管理者用）。この端末は「書斎の PC」として登録されています。", 4000);
    expect(loadServers()[0]?.token).toBe(SECRET);
    expect(sent("/devices/self", "GET")[0]?.auth).toBe(`Bearer ${SECRET}`);
    expect(sent("/pairing/requests/cancel")).toHaveLength(0);
    await press("閉じる");
    await vi.waitFor(() => expect(root.textContent).not.toContain("つながりました"));
  });

  it("offers another number when this one ended, without a reason", async () => {
    state = { status: "ended" };
    render(<RoutedViews />, root);
    await press("番号を出してつなぐ");
    await says("番号が使えなくなりました。", 3000);
    expect(root.textContent).not.toContain("012 345");
    await press("番号を出し直す");
    await says("012 345");
    await press("やめる");
    await vi.waitFor(() =>
      expect(sent("/pairing/requests/cancel")[0]?.body).toEqual({ secret: SECRET }),
    );
  });

  it("withdraws the number when the page is left", async () => {
    render(<RoutedViews />, root);
    await press("番号を出してつなぐ");
    await says("012 345");
    dispatchEvent(new Event("pagehide"));
    await vi.waitFor(() => expect(sent("/pairing/requests/cancel")).toHaveLength(1));
    expect(root.textContent).not.toContain("012 345");
  });

  it("keeps waiting when a status request fails", async () => {
    let failed = 0;
    answers["POST /pairing/requests/status"] = () => {
      if (failed++ < 1) throw new TypeError("offline");
      return Response.json({ status: "approved", role: "viewer" });
    };
    render(<RoutedViews />, root);
    await press("番号を出してつなぐ");
    await vi.waitFor(() => expect(loadServers()[0]?.token).toBe(SECRET), 6000);
  });

  it.each([
    [429, "待っている端末が多すぎます"],
    [503, "端末ごとの接続が止まっています"],
  ])("explains why there is no number (%i)", async (code, text) => {
    answers["POST /pairing/requests"] = () => status(code);
    render(<RoutedViews />, root);
    await press("番号を出してつなぐ");
    await says(text);
  });

  it.each([
    [{ available: false }, "番号でつなぐには、名前のアドレスで開いてください。"],
    [{ available: false, stopped: true }, "番号ではつなげません"],
  ])("says where numbers work: %o", async (answer, text) => {
    answers["GET /pairing/requests"] = () => Response.json(answer);
    render(<RoutedViews />, root);
    await says(text);
    expect(button("番号を出してつなぐ")).toBeUndefined();
    expect(root.querySelector("details.connect-other")).toBeNull();
  });

  it("changes nothing on a server without the setting", async () => {
    for (const answer of [() => status(401), () => Response.json({ status: "ended" })]) {
      answers["GET /pairing/requests"] = answer;
      render(<RoutedViews />, root);
      await vi.waitFor(() => expect(root.querySelector("form.connect")).toBeTruthy());
      await vi.waitFor(() => expect(sent("/pairing/requests", "GET")).not.toHaveLength(0));
      await new Promise((r) => setTimeout(r, 20));
      expect(root.textContent).not.toContain("番号");
      render(null, root);
      calls = [];
    }
  });
});

describe("the administrator", () => {
  let list: { devices: Device[]; self?: string; stopped?: string };
  beforeEach(() => {
    saveServers([{ ...DEFAULT_SERVER, token: "mmvd_admin" }]);
    list = { devices: [device("自分", undefined, { role: "admin" })], self: "自分" };
    answers = {
      "GET /admin/devices": () => Response.json(list),
      "GET /pairing/options": () => Response.json({}),
      "POST /admin/pairing/lookup": (c) =>
        c.body.number === "012345"
          ? Response.json({ id: "r1", name: "Chrome", age: 75 })
          : status(404),
      "POST /admin/pairing/requests/r1/approve": (c) =>
        Response.json(device("b", "自分", { name: c.body.name, role: c.body.role as "viewer" })),
      "POST /admin/pairing/requests/r1/deny": () => new Response(null, { status: 204 }),
    };
  });
  async function type(number: string) {
    await vi.waitFor(() => expect(root.querySelector("input.number")).toBeTruthy());
    const input = root.querySelector("input.number") as HTMLInputElement;
    input.value = number;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await press("確かめる");
  }
  const approvals = () => sent("/admin/pairing/requests/r1/approve");

  it("allows a viewer after asking about the number", async () => {
    render(<Settings section="phone" />, root);
    await type("０１２ ３４５");
    await says("この端末をつなぎますか");
    expect(root.textContent).toContain("1分前");
    expect(checked()).toBe("閲覧用");
    const name = root.querySelector(".number-approve input") as HTMLInputElement;
    name.value = "居間のタブレット";
    name.dispatchEvent(new Event("input", { bubbles: true }));
    await press("許可する");
    await says("「居間のタブレット」を許可しました（閲覧用）");
    expect(approvals()[0]?.body).toEqual({
      number: "012345",
      name: "居間のタブレット",
      role: "viewer",
    });
    await vi.waitFor(() => expect(sent("/admin/devices", "GET")).toHaveLength(2));
  });

  it("asks once more for an administrator, and forgets that choice on the way back", async () => {
    render(<Settings section="phone" />, root);
    await type("012345");
    await says("この端末をつなぎますか");
    pick("管理者用");
    await press("次へ");
    await says("管理者としてつなぎますか");
    expect(root.querySelector(".number-approve")?.textContent).toContain("012 345");
    expect(approvals()).toHaveLength(0);
    await press("戻る");
    await says("この端末をつなぎますか");
    expect(checked()).toBe("閲覧用");
    pick("管理者用");
    await press("番号を打ち直す");
    await type("012345");
    await says("この端末をつなぎますか");
    expect(checked()).toBe("閲覧用");
    pick("管理者用");
    await press("次へ");
    await press("管理者としてつなぐ");
    await says("を許可しました（管理者用）");
    expect(approvals().map((c) => c.body.role)).toEqual(["admin"]);
  });

  it("explains a number that is unknown, or gone meanwhile, and can refuse", async () => {
    render(<Settings section="phone" />, root);
    await type("12");
    await says("番号は6桁です。2桁入っています。");
    await type("012 3456");
    await says("番号は6桁です。7桁入っています。");
    expect(sent("/admin/pairing/lookup")).toHaveLength(0);
    await type("999999");
    await says("この番号の端末は見つかりません");
    await type("012345");
    await says("この端末をつなぎますか");
    await press("断る");
    await says("断りました。");
    expect(approvals()).toHaveLength(0);
    answers["POST /admin/pairing/requests/r1/approve"] = () => status(409);
    await type("012345");
    await press("許可する");
    await says("この番号は使えなくなりました");
    expect(root.querySelector("input.number")).toBeTruthy();
  });

  const family = () => {
    list = {
      self: "新",
      devices: [
        device("前", undefined, { role: "admin" }),
        device("新", "前", { role: "admin", created: now }),
        device("子", "新"),
        device("孫の古", "新", { retired: now, role: "admin" }),
        device("孫", "孫の古"),
        device("別", undefined, { role: "admin", created: now }),
      ],
    };
    answers[`POST /admin/devices/${encodeURIComponent("前")}/revoke`] = (c) => {
      const cut = c.body.reason === "lost" ? list.devices.slice(0, 3) : list.devices.slice(0, 1);
      return Response.json({ cut, kept: [] });
    };
  };
  const listed = () => Array.from(root.querySelectorAll(".revoke li")).map((l) => l.textContent);
  const chooseDevice = async (label: string) => {
    await vi.waitFor(() => expect(root.querySelector(`[aria-label="${label}"]`)).toBeTruthy());
    (root.querySelector(`[aria-label="${label}"]`) as HTMLElement).click();
    await vi.waitFor(() => expect(root.querySelector(".revoke")).toBeTruthy());
  };

  it("shows who is cut off by either choice, and warns about this device", async () => {
    family();
    history.replaceState(null, "", "#/settings/devices");
    render(<RoutedViews />, root);
    await says("足した人: 端末孫の古（使わなくなった端末）");
    expect(root.textContent?.match(/新しい管理者/g)).toHaveLength(1);
    await chooseDevice("端末前 を取り消す");
    expect(checked()).toContain("なくした端末");
    expect(listed()).toHaveLength(4); // the retired one is cut off already
    expect(root.textContent).toContain("今使っているこの端末も切れます。");
    pick("使わなくなった端末");
    await vi.waitFor(() => expect(root.textContent).toContain("残る端末（3台）"));
    expect(root.textContent).not.toContain("今使っているこの端末も切れます。");
    await press("やめる");
    await chooseDevice("端末前 を取り消す");
    expect(checked()).toContain("なくした端末");
    answers["GET /admin/devices"] = () => status(401);
    await press("4台を取り消す");
    // Outside the list, which goes away now.
    await vi.waitFor(() => expect(root.querySelector("#devices-title")).toBeNull());
    const notice = root.querySelector(".storage-notice");
    expect(notice?.textContent).toContain("3台を取り消しました"); // what the server did
    expect(notice?.textContent).toContain("この端末の接続も切れました。");
    expect(notice?.contains(document.activeElement)).toBe(true);
    location.hash = "#/settings/servers";
    await vi.waitFor(() => expect(root.querySelector(".storage-notice")).toBeTruthy());
    saveServers([{ ...DEFAULT_SERVER, token: "mmvd_again" }]);
    await vi.waitFor(() => expect(root.querySelector(".storage-notice")).toBeNull());
    expect(calls.filter((c) => c.path.endsWith("/revoke")).map((c) => c.body)).toEqual([
      { reason: "lost" },
    ]);
  });

  it("cuts off what a retired device let in, and says when it could not", async () => {
    family();
    answers[`POST /admin/devices/${encodeURIComponent("孫の古")}/revoke`] = () =>
      status(503, "the list of devices cannot be written");
    render(<Settings section="devices" />, root);
    await chooseDevice("端末孫の古 が足した端末も切る");
    expect(root.querySelector(".revoke fieldset")).toBeNull();
    expect(listed()).toEqual(["端末孫 閲覧用"]);
    await press("1台を取り消す");
    await says("取り消せませんでした。");
  });

  it("asks without a choice when the device let nobody in", async () => {
    family();
    render(<Settings section="devices" />, root);
    await chooseDevice("端末別 を取り消す");
    expect(root.querySelector(".revoke fieldset")).toBeNull();
    expect(button("1台を取り消す")).toBeTruthy();
  });

  it("tells why the list is stopped, and keeps the shared way open", async () => {
    saveServers([{ ...DEFAULT_SERVER, token: "shared-admin" }]);
    list = { devices: [], stopped: "端末の一覧が壊れています" };
    render(<Settings />, root);
    await says("理由: 端末の一覧が壊れています");
    expect(root.querySelector("input.number")).toBeNull();
    expect(loadServers()[0]?.token).toBe("shared-admin");
  });

  it("changes nothing for viewers and on servers without the setting", async () => {
    for (const code of [403, 404]) {
      answers["GET /admin/devices"] = () => status(code);
      render(<Settings />, root);
      await vi.waitFor(() => expect(sent("/admin/devices", "GET")).toHaveLength(1));
      await new Promise((r) => setTimeout(r, 20));
      expect(root.textContent).toContain("スマホをつなぐ");
      expect(root.textContent).not.toContain("つないだ端末");
      expect(root.querySelector("input.number")).toBeNull();
      render(null, root);
      calls = [];
    }
  });

  it("says that a phone connected with this code cannot be cut off alone", async () => {
    answers["POST /pairing"] = () =>
      Response.json({ id: "p", code: "ABCDEFGHIJKLMNOPQRSTUVWX23", expiresIn: 300, own: false });
    answers["GET /pairing/p"] = () => Response.json({ status: "waiting" });
    saveServers([
      { ...DEFAULT_SERVER, baseUrl: "https://viewer.example.test", token: "shared-admin" },
    ]);
    render(<Settings />, root);
    await press("QR コードを出す");
    await says("1台ずつ取り消せません");
  });
});

describe("a device's own token", () => {
  it("goes over HTTPS or to this computer only, and follows no redirect", async () => {
    const seen: RequestInit[] = [];
    vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
      seen.push(init);
      return Response.json([]);
    });
    for (const at of ["http://viewer.example.test", "http://192.0.2.4:8080", "http://localhost.x"])
      await expect(new HttpClient(at, SECRET).listSeries(), at).rejects.toMatchObject({
        status: 426,
      });
    expect(seen).toEqual([]);
    for (const at of ["https://viewer.example.test", "http://localhost:8080", "http://127.0.0.1"])
      await new HttpClient(at, SECRET).listSeries();
    expect(seen.map((i) => i.redirect)).toEqual(["error", "error", "error"]);
    await new HttpClient("http://192.0.2.4:8080", "shared").listSeries();
    expect(seen.at(-1)?.redirect).toBeUndefined();
  });

  it("stays stored while the server cannot use its list", async () => {
    saveServers([{ ...DEFAULT_SERVER, token: SECRET }]);
    vi.stubGlobal("fetch", async () => status(503, "device connections are stopped"));
    render(<RoutedViews />, root);
    await says("端末ごとの接続が止まっています。");
    expect(loadServers()[0]?.token).toBe(SECRET);
    vi.stubGlobal("fetch", async () => Response.json([]));
    await new HttpClient("", SECRET).listSeries();
    await vi.waitFor(() => expect(root.textContent).not.toContain("止まっています"));
  });

  it("is not confused by another 503, or by one for a shared token", async () => {
    render(<RoutedViews />, root);
    vi.stubGlobal("fetch", async () => status(503, "mount unavailable"));
    await new HttpClient("", SECRET).listSeries().catch(() => {});
    vi.stubGlobal("fetch", async () => status(503, "device connections are stopped"));
    await new HttpClient("", "shared").listSeries().catch(() => {});
    expect(root.textContent).not.toContain("止まっています");
  });

  const leave = async (token: string, answer?: () => Response) => {
    saveServers([{ ...DEFAULT_SERVER, token }]);
    answers["GET /admin/devices"] ??= () => status(403);
    if (answer) answers["DELETE /devices/self"] = answer;
    render(<Settings />, root);
    await press("この端末の接続をやめる");
    await says("キャンセル");
    expect(sent("/devices/self", "DELETE")).toHaveLength(0);
  };

  it("ends on the server first when this device leaves", async () => {
    await leave(SECRET, () => {
      expect(loadServers()[0]?.token).toBe(SECRET);
      return Response.json({});
    });
    await press("接続をやめる");
    await says("この端末の接続をやめました。トークンは消しました。");
    expect(sent("/devices/self", "DELETE").map((c) => c.auth)).toEqual([`Bearer ${SECRET}`]);
    expect(loadServers()[0]?.token).toBe("");
    expect(root.textContent).not.toContain("確かめられませんでした");
    expect(root.querySelector("[role=status] a")?.getAttribute("href")).toBe("#/");
  });

  it("stays connected when the server was not reached, and can try again", async () => {
    await leave(SECRET, () => status(503));
    for (const next of [
      () => {
        throw new TypeError("offline");
      },
      () => Response.json({}),
    ]) {
      await press("接続をやめる");
      await says("取り消せたか確認できません。もう一度試すか、管理者に取り消してもらってください");
      expect(loadServers()[0]?.token).toBe(SECRET);
      answers["DELETE /devices/self"] = next;
    }
    await press("接続をやめる");
    await says("トークンは消しました。");
    expect(loadServers()[0]?.token).toBe("");
  });

  it("does not claim that a refused token has ended", async () => {
    await leave(SECRET, () => status(401));
    await press("接続をやめる");
    await says("サーバーで取り消せたかは確かめられませんでした。");
    expect(loadServers()[0]?.token).toBe("");
  });

  it("only removes a shared token, and says that it still works elsewhere", async () => {
    await leave("shared");
    await press("接続をやめる");
    await says("共用のトークンは、ほかの端末で使えます。");
    expect(sent("/devices/self", "DELETE")).toHaveLength(0);
    expect(loadServers()[0]?.token).toBe("");
  });

  it("keeps what another tab changed while the server answered", async () => {
    const extra = { ...DEFAULT_SERVER, id: "extra", token: "other" };
    await leave(SECRET, () => {
      localStorage.setItem(
        "mmv.servers",
        JSON.stringify([{ ...DEFAULT_SERVER, token: SECRET }, extra]),
      );
      return Response.json({});
    });
    await press("接続をやめる");
    await says("トークンは消しました。");
    expect(loadServers()).toEqual([DEFAULT_SERVER, extra]);
  });

  it.each([
    ["the last administrator", "a", [device("a", undefined, { role: "admin" })], true],
    ["a shared administrator without others", undefined, [device("v")], true],
    [
      "one of two",
      "a",
      [device("a", undefined, { role: "admin" }), device("b", "a", { role: "admin" })],
      false,
    ],
    [
      "one of two, the other never used",
      "a",
      [
        device("a", undefined, { role: "admin" }),
        device("b", "a", { role: "admin", firstUsed: undefined }),
      ],
      true,
    ],
    [
      "the other one retired",
      "a",
      [
        device("a", undefined, { role: "admin" }),
        device("b", "a", { role: "admin", retired: now }),
      ],
      true,
    ],
  ])("warns %s before leaving", async (_name, self, devices, warned) => {
    answers["GET /admin/devices"] = () => Response.json({ devices, self });
    await leave(self ? SECRET : "shared-admin");
    await says("つないだ端末");
    await vi.waitFor(() =>
      expect(root.textContent?.includes("共用の管理者トークン（MMV_ADMIN_TOKEN）が要ります")).toBe(
        warned,
      ),
    );
  });

  it.each([
    ["no answer yet", () => new Promise<Response>(() => {}), true],
    ["the network failed", () => Promise.reject(new TypeError("offline")), true],
    ["the list is stopped", () => status(503, "device connections are stopped"), true],
    ["not an administrator", () => status(403), false],
    ["without the setting", () => status(404), false],
  ])("tells what it takes to come back when others are unknown: %s", async (_n, answer, warned) => {
    answers["GET /admin/devices"] = answer;
    await leave(SECRET);
    await vi.waitFor(() =>
      expect(root.textContent?.includes("ほかの管理者の端末があるかを、確認できていません。")).toBe(
        warned,
      ),
    );
    expect(root.textContent?.includes("MMV_ADMIN_TOKEN）が要ります")).toBe(warned);
  });

  describe("replaced through a QR code", () => {
    const CODE = "A".repeat(26);
    const claim = async (before: string, answer: () => Response) => {
      saveServers([{ ...DEFAULT_SERVER, token: before }]);
      answers["POST /pairing/claim"] = () => Response.json({ token: SECRET });
      answers["DELETE /devices/self"] = answer;
      history.replaceState(null, "", `#/pair/${CODE}`);
      capturePairing();
      render(<RoutedViews />, root);
      await says("閲覧用のものに置き換わります。");
      expect(root.textContent?.includes("今の接続は、つながった後に取り消します。")).toBe(
        before.startsWith("mmvd_"),
      );
      await press("置き換えてつなぐ");
      await says("つながりました");
      expect(loadServers()[0]?.token).toBe(SECRET);
    };

    it("ends the earlier connection at once", async () => {
      await claim("mmvd_earlier", () => {
        expect(loadServers()[0]?.token).toBe(SECRET);
        return Response.json({});
      });
      await vi.waitFor(() =>
        expect(sent("/devices/self", "DELETE").map((c) => c.auth)).toEqual(["Bearer mmvd_earlier"]),
      );
      await new Promise((r) => setTimeout(r, 20));
      expect(root.textContent).not.toContain("一覧に残って");
      expect(JSON.stringify(localStorage)).not.toContain("mmvd_earlier");
    });

    it.each([503, 401])("says so when it could not (%i), and keeps no token", async (code) => {
      const text = "前の接続が一覧に残っている可能性があります。";
      await claim("mmvd_earlier", () => status(code));
      await says(text);
      expect(JSON.stringify(localStorage)).not.toContain("mmvd_earlier");
      location.hash = "#/settings";
      await new Promise((r) => setTimeout(r, 20));
      expect(root.textContent).toContain(text);
      expect(root.textContent).toContain("「使わなくなった端末」を選びます。");
    });

    // The browser refuses to store, or silently does not.
    it.each([true, false])("stays as it was when it cannot be stored (%s)", async (throws) => {
      const NEW = "mmvd_second";
      const real = Storage.prototype.setItem;
      saveServers([{ ...DEFAULT_SERVER, token: "mmvd_earlier" }]);
      let token = SECRET;
      answers["POST /pairing/claim"] = () => Response.json({ token });
      answers["DELETE /devices/self"] = () => Response.json({});
      const scan = () => {
        history.replaceState(null, "", `#/pair/${CODE}`);
        capturePairing();
      };
      scan();
      render(<RoutedViews />, root);
      vi.spyOn(Storage.prototype, "setItem").mockImplementation(function (
        this: Storage,
        key,
        value,
      ) {
        if (key !== "mmv.servers") return real.call(this, key, value);
        if (throws) throw new DOMException("full", "QuotaExceededError");
      });
      await press("置き換えてつなぐ");
      await says("この端末に保存できませんでした。前の接続のままです。");
      const left = () => sent("/devices/self", "DELETE").map((c) => c.auth);
      await vi.waitFor(() => expect(left()).toEqual([`Bearer ${SECRET}`]));
      expect(root.textContent).not.toContain("つながりました");
      expect(button("保存を再試行")).toBeUndefined();
      expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "mmvd_earlier" }]);
      expect(JSON.stringify(localStorage)).not.toContain(SECRET);
      // Nothing else was asked with the new one.
      expect(calls.filter((c) => c.auth === `Bearer ${SECRET}`)).toHaveLength(1);
      vi.restoreAllMocks();
      expect(loadServers()[0]?.token).toBe("mmvd_earlier");
      token = NEW;
      scan();
      await press("置き換えてつなぐ");
      await says("つながりました");
      expect(loadServers()[0]?.token).toBe(NEW);
      await vi.waitFor(() => expect(left()).toEqual([`Bearer ${SECRET}`, "Bearer mmvd_earlier"]));
    });

    it("still connects a new device for this tab alone, and stores it on a retry", async () => {
      answers["POST /pairing/claim"] = () => Response.json({ token: SECRET });
      history.replaceState(null, "", `#/pair/${CODE}`);
      capturePairing();
      render(<RoutedViews />, root);
      const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
        throw new DOMException("full", "QuotaExceededError");
      });
      await press("つなぐ");
      await says("つながりました");
      full.mockRestore();
      await press("保存を再試行");
      await vi.waitFor(() => expect(JSON.stringify(localStorage)).toContain(SECRET));
      expect(sent("/devices/self", "DELETE")).toHaveLength(0);
    });

    it("has nothing to end for a shared token", async () => {
      await claim("shared", () => status(500));
      await new Promise((r) => setTimeout(r, 20));
      expect(sent("/devices/self", "DELETE")).toHaveLength(0);
    });
  });
});

it("explains a code that needs the server's own address, and lets it be used there", async () => {
  vi.stubGlobal("fetch", async () => status(409));
  const error = await new HttpClient("", "").claimPairing("x").catch((e: unknown) => e);
  expect(pairingError(error)).toContain("名前のアドレスで開いて、もう一度つないでください");
  expect(retryable(error)).toBe(true);
});

it("reads numbers and dates as people write them", () => {
  expect([digits("012 345"), digits("０１２-３４５"), digits("0123456")]).toEqual([
    "012345",
    "012345",
    "0123456",
  ]);
  const at = (text: string) => new Date(text).getTime() / 1000;
  const today = new Date("2026-03-01T01:00:00");
  expect(day(at("2026-03-01T00:00:00"), today)).toBe("今日");
  expect(day(at("2026-02-28T23:59:00"), today)).toBe("昨日");
  expect(day(at("2026-02-27T23:59:00"), today)).toBe("2月27日");
  expect(day(at("2025-12-31T12:00:00"), today)).toBe("2025年12月31日");
  // Damaged data must not hang the screen.
  expect(below([device("a", "b"), device("b", "a")], "x")).toEqual([]);
});
