import { render } from "preact";
import { afterAll, afterEach, beforeEach, expect, it, vi } from "vitest";
import { guardLeaving } from "../router";
import { clientFor, contentKey, DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { Dock } from "./Dock";
import { dockRequests, OpenPair, preferred, remember } from "./pairs";
import { readPreference, writePreference } from "./playback";

const root = document.createElement("div");
const work = {
  id: "mix",
  title: "Mix",
  tracks: [
    { id: "one", name: "1.mp4", mime: "video/mp4" },
    { id: "two", name: "2.wav", mime: "audio/wav" },
  ],
};
const reply = (value: unknown) => Response.json(value);
const requests: RequestInit[] = [];
let delay = "";
let release: () => void;
const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
  requests.push(init);
  if (delay && url.endsWith(delay))
    await new Promise<void>((resolve) => {
      release = resolve;
    });
  if (url.endsWith("ticket")) return reply({ url: "/stream" });
  if (url.endsWith("position"))
    return reply(
      init.body ? JSON.parse(String(init.body)) : { trackId: "one", seconds: 0, revision: "" },
    );
  return reply([work]);
});
const tick = () => new Promise((resolve) => setTimeout(resolve, 20));
function button(name: string) {
  const b = Array.from(root.querySelectorAll("button")).find(
    (b) => (b.getAttribute("aria-label") || b.textContent?.trim()) === name,
  );
  if (!b) throw Error(name);
  return b;
}
function video() {
  return root.querySelector("video") as HTMLVideoElement;
}
async function begin() {
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() => expect(root.textContent).toContain("Mix"));
  button("再生").click();
  await tick();
}
beforeEach(() => {
  requests.length = 0;
  delay = "";
  fetchMock.mockClear();
  vi.stubGlobal("fetch", (url: string, init: RequestInit) =>
    url.endsWith("/links")
      ? Promise.resolve(reply({ works: [], admin: false }))
      : fetchMock(url, init),
  );
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
  history.replaceState(null, "", "#/s/self/read/demo");
  localStorage.clear();
  saveServers([DEFAULT_SERVER]);
  render(<Dock />, root);
});
// Let Preact finish its pending after-paint callback while jsdom still owns rAF.
afterAll(async () => {
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
});
afterEach(() => {
  render(null, root);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  writePreference("continue", true);
  saveServers([DEFAULT_SERVER]);
  localStorage.clear();
});
it.each(
  [
    [{ ...DEFAULT_SERVER, id: "other" }],
    [{ ...DEFAULT_SERVER, baseUrl: "/other" }],
    [{ ...DEFAULT_SERVER, token: crypto.randomUUID() }],
  ].map((list) => ({ list })),
)("releases media on removal or credential change $list", async ({ list }) => {
  await begin();
  expect(video().getAttribute("src")).toBe("/stream");
  Object.defineProperty(video(), "readyState", { value: 2 });
  delay = "position";
  video().dispatchEvent(new Event("seeked"));
  await tick();
  const put = requests.at(-1);
  saveServers(list);
  await tick();
  expect(put?.signal?.aborted).toBe(true);
  expect(video().hasAttribute("src")).toBe(false);
  expect(root.textContent).not.toContain("1.mp4");
  const count = requests.length;
  video().dispatchEvent(new Event("ended"));
  video().dispatchEvent(new Event("seeked"));
  release();
  await tick();
  expect(requests).toHaveLength(count);
});
it.each(["position", "ticket"])("cancels delayed %s on reader exit", async (path) => {
  localStorage.setItem("mmv.continue", "false");
  delay = path;
  await begin();
  location.hash = "#/";
  await tick();
  release();
  await tick();
  expect(video().hasAttribute("src")).toBe(false);
  expect(video().play).not.toHaveBeenCalled();
});
it("ignores a ticket that arrives after the server was removed", async () => {
  delay = "ticket";
  await begin();
  const ticket = requests.at(-1);
  saveServers([{ ...DEFAULT_SERVER, id: "other" }]);
  expect(ticket?.signal?.aborted).toBe(true);
  release();
  await tick();
  expect(video().hasAttribute("src")).toBe(false);
});
it("renews an expired ticket before seeking past ten minutes", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "duration", { value: 720 });
  el.dispatchEvent(new Event("loadedmetadata"));
  await tick();
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 601000);
  const slider = root.querySelector(".seek") as HTMLInputElement;
  slider.value = "650";
  slider.dispatchEvent(new Event("input"));
  await tick();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(2);
  el.dispatchEvent(new Event("loadedmetadata"));
  expect(el.currentTime).toBe(650);
});
it("plays the pending seek target when Play is pressed during renewal", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "duration", { value: 720 });
  el.dispatchEvent(new Event("loadedmetadata"));
  await tick();
  el.currentTime = 37;
  vi.mocked(el.play).mockClear();
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 601000);
  delay = "ticket";
  const slider = root.querySelector(".seek") as HTMLInputElement;
  slider.value = "650";
  slider.dispatchEvent(new Event("input"));
  await tick();
  button("再生").click();
  await tick();
  release();
  await tick();
  el.dispatchEvent(new Event("loadedmetadata"));
  expect(el.currentTime).toBe(650);
  expect(el.play).toHaveBeenCalledOnce();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(2);
});
it("keeps a pause made while the seek ticket is pending", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "duration", { value: 720 });
  let paused = false;
  Object.defineProperty(el, "paused", { get: () => paused });
  vi.mocked(el.pause).mockImplementation(() => {
    paused = true;
    el.dispatchEvent(new Event("pause"));
  });
  el.dispatchEvent(new Event("loadedmetadata"));
  el.dispatchEvent(new Event("play"));
  await tick();
  vi.mocked(el.play).mockClear();
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 571000);
  delay = "ticket";
  const slider = root.querySelector(".seek") as HTMLInputElement;
  slider.value = "650";
  slider.dispatchEvent(new Event("input"));
  await tick();
  button("一時停止").click();
  expect(paused).toBe(true);
  release();
  await tick();
  el.dispatchEvent(new Event("loadedmetadata"));
  expect(el.currentTime).toBe(650);
  expect(el.play).not.toHaveBeenCalled();
});
it("syncs native volume and exposes floating controls to keyboard users", async () => {
  await begin();
  video().volume = 0.45;
  video().dispatchEvent(new Event("volumechange"));
  await tick();
  expect(localStorage.getItem("mmv.volume")).toBe("0.45");
  button("小窓").click();
  await tick();
  expect(video().tabIndex).toBe(0);
  vi.spyOn(video(), "matches").mockReturnValue(true);
  video().dispatchEvent(new FocusEvent("focus", { bubbles: true }));
  await tick();
  expect(root.querySelector(".dock.visible")).not.toBeNull();
});
it("only shows the small window's buttons on the first tap, and leaves the other views alone", async () => {
  await begin();
  const el = video();
  Object.assign(el, { setPointerCapture: () => {} });
  const point = (type: string) =>
    el.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX: 50, clientY: 50 }));
  // The browser follows a finger's touchend with a click at the same place, unless prevented.
  const lift = () => {
    const e = new Event("touchend", { bubbles: true, cancelable: true });
    el.dispatchEvent(e);
    return e.defaultPrevented;
  };
  const shown = () => !!root.querySelector(".dock.float.visible");
  expect(lift()).toBe(false);
  button("小窓").click();
  await tick();
  expect(shown()).toBe(false);
  point("pointerdown");
  point("pointerup");
  expect(lift()).toBe(true);
  await tick();
  expect(shown()).toBe(true);
  expect(root.querySelector(".catalog")).toBeNull();
  // The buttons themselves still take the next tap.
  const press = new Event("touchend", { bubbles: true, cancelable: true });
  button("再生リスト").dispatchEvent(press);
  expect(press.defaultPrevented).toBe(false);
  // Another tap on the picture hides them again.
  point("pointerdown");
  point("pointerup");
  expect(lift()).toBe(true);
  await tick();
  expect(shown()).toBe(false);
  // A mouse sends no touchend: its press works as before, and its click is not stopped.
  point("pointerdown");
  point("pointerup");
  const click = new MouseEvent("click", { bubbles: true, cancelable: true });
  el.dispatchEvent(click);
  await tick();
  expect(click.defaultPrevented).toBe(false);
  expect(shown()).toBe(true);
  // In full screen the browser's own controls need their taps.
  el.controls = true;
  expect(lift()).toBe(false);
});
it("tolerates blocked preference storage", () => {
  const blocked = () => {
    throw new Error("disabled");
  };
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  expect(readPreference("continue", true)).toBe(true);
  expect(() => writePreference("continue", false)).not.toThrow();
});
it.each([true, false])(
  "shares server and continuation settings when writes fail (blocked reads: %s)",
  async (blockReads) => {
    const blocked = () => {
      throw new DOMException("disabled", "QuotaExceededError");
    };
    localStorage.setItem("mmv.continue", "true");
    if (blockReads) {
      await begin();
      vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
      vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
      writePreference("continue", false);
      expect(readPreference("continue", true)).toBe(false);
      vi.mocked(video().pause).mockClear();
      location.hash = "#/";
      await vi.waitFor(() => expect(video().pause).toHaveBeenCalled());
      expect(saveServers([DEFAULT_SERVER]).status).toBe("unreadable");
      expect(loadServers()).toEqual([]);
      await tick();
      expect(video().hasAttribute("src")).toBe(false);
      return;
    }
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
    expect(loadServers()).toEqual([DEFAULT_SERVER]);
    const changed = { ...DEFAULT_SERVER, name: "Session", token: crypto.randomUUID() };
    saveServers([changed]);
    expect(loadServers()).toEqual([changed]);
    writePreference("continue", false);
    expect(readPreference("continue", true)).toBe(false);
    await tick();
    await begin();
    expect(new Headers(requests.at(-1)?.headers).get("Authorization")).toBe(
      `Bearer ${changed.token}`,
    );
    vi.mocked(video().pause).mockClear();
    location.hash = "#/";
    await vi.waitFor(() => expect(video().pause).toHaveBeenCalled());
  },
);
it("revokes a temporary server and its stream on external deletion", async () => {
  const blocked = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("quota");
  });
  saveServers([{ ...DEFAULT_SERVER, token: crypto.randomUUID() }]);
  await tick();
  await begin();
  expect(video().hasAttribute("src")).toBe(true);
  const ticket = requests.at(-1);
  blocked.mockRestore();
  localStorage.removeItem("mmv.servers");
  dispatchEvent(new StorageEvent("storage", { key: "mmv.servers", newValue: null }));
  await tick();
  expect(ticket?.signal?.aborted).toBe(true);
  expect(video().hasAttribute("src")).toBe(false);
  expect(loadServers()).toEqual([DEFAULT_SERVER]);
});
it("uses session values for read-only failures and clears them after recovery", () => {
  const reads = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  writePreference("continue", false);
  expect(readPreference("continue", true)).toBe(false);
  reads.mockRestore();
  writePreference("continue", true);
  localStorage.setItem("mmv.continue", "false");
  expect(readPreference("continue", true)).toBe(false);
});
it("cancels a delayed track change on pause", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "paused", { value: false });
  el.dispatchEvent(new Event("play"));
  await tick();
  delay = "ticket";
  button("次へ").click();
  await tick();
  button("一時停止").click();
  release();
  await tick();
  expect(root.querySelector(".trackName")?.textContent).toBe("1.mp4");
});
it("reopens a conflicted work on the authoritative track before saving again", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "readyState", { value: 2 });
  Object.defineProperty(el, "duration", { value: 120 });
  const remote = { trackId: "two", seconds: 99, revision: `${"a".repeat(32)}:000000000001` };
  fetchMock.mockResolvedValueOnce(reply(remote));
  el.currentTime = 17;
  el.dispatchEvent(new Event("seeked"));
  await tick();
  expect(root.querySelector('[role="alert"]')?.textContent).toContain("続きから再生");
  button("再生リスト").click();
  await tick();
  fetchMock.mockResolvedValueOnce(reply(remote));
  requests.length = 0;
  button("続きから再生").click();
  await tick();
  el.dispatchEvent(new Event("loadedmetadata"));
  expect(el.currentTime).toBe(99);
  expect(requests.some((r) => r.method === "PUT")).toBe(false);
  el.currentTime = 101;
  el.dispatchEvent(new Event("seeked"));
  await tick();
  expect(JSON.parse(String(requests.at(-1)?.body))).toMatchObject({
    trackId: "two",
    seconds: 101,
    base: remote.revision,
  });
});
it("continues the live track without fetching an older position", async () => {
  await begin();
  video().currentTime = 37;
  const n = requests.length;
  button("再生リスト").click();
  await tick();
  button("続きから再生").click();
  await tick();
  expect(requests).toHaveLength(n);
  expect(video().currentTime).toBe(37);
});
it("handles unknown duration, native mute, keyboard corners and missing fullscreen", async () => {
  await begin();
  const el = video();
  Object.defineProperty(el, "duration", { value: Infinity });
  el.dispatchEvent(new Event("loadedmetadata"));
  await tick();
  expect(root.querySelector<HTMLInputElement>(".seek")?.disabled).toBe(true);
  el.muted = true;
  const slider = root.querySelector<HTMLInputElement>(".volume");
  if (!slider) throw Error("volume");
  slider.value = "0.6";
  slider.dispatchEvent(new Event("input"));
  expect(el.muted).toBe(false);
  button("小窓").click();
  await tick();
  el.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
  await tick();
  expect(root.querySelector(".left-bottom")).toBeTruthy();
  button("全画面").click();
  await tick();
  expect(el.controls).toBe(false);
  expect(root.textContent).toContain("全画面にできません");
  const enter = vi.fn();
  Object.assign(el, { webkitEnterFullscreen: enter });
  button("全画面").click();
  await tick();
  expect(enter).toHaveBeenCalled();
  el.dispatchEvent(new Event("webkitendfullscreen"));
  expect(el.controls).toBe(false);
});
it("keeps the latest pagehide position across a reload while a PUT is pending", async () => {
  await begin();
  Object.defineProperty(video(), "readyState", { value: 2 });
  delay = "position";
  video().currentTime = 4;
  video().dispatchEvent(new Event("seeked"));
  await tick();
  const oldRelease = release;
  video().currentTime = 17;
  dispatchEvent(new Event("pagehide"));
  const prefix = `mmv.playback-recovery.v3.${contentKey(DEFAULT_SERVER, "mix")}.`;
  const key = Object.keys(localStorage).find((k) => k.startsWith(prefix));
  if (!key) throw Error("missing checkpoint");
  expect(JSON.parse(localStorage.getItem(key) ?? "null")).toMatchObject({
    trackId: "one",
    seconds: 17,
  });
  render(null, root);
  delay = "";
  oldRelease();
  fetchMock
    .mockResolvedValueOnce(reply([work]))
    .mockImplementationOnce(async (_url, init) => {
      requests.push(init);
      return reply(JSON.parse(String(init.body)));
    })
    .mockResolvedValueOnce(reply(JSON.parse(localStorage.getItem(key) ?? "null")));
  render(<Dock />, root);
  await begin();
  Object.defineProperty(video(), "duration", { value: 100 });
  video().dispatchEvent(new Event("loadedmetadata"));
  expect(video().currentTime).toBe(17);
  expect(
    requests.filter((r) => r.method === "PUT").map((r) => JSON.parse(String(r.body)).seconds),
  ).toEqual([4, 17]);
  expect(localStorage.getItem(key)).toBeNull();
});
it("serializes saves and keeps the last seek", async () => {
  await begin();
  delay = "position";
  Object.defineProperty(video(), "readyState", { value: 2 });
  for (const n of [2, 9, 4]) {
    video().currentTime = n;
    video().dispatchEvent(new Event("seeked"));
  }
  await tick();
  const saved = () =>
    requests.filter((r) => r.method === "PUT").map((r) => JSON.parse(String(r.body)).seconds);
  expect(saved()).toEqual([2]);
  delay = "";
  release();
  await tick();
  expect(saved()).toEqual([2, 4]);
});
it("measures a reversed vertical pane from the bottom", async () => {
  vi.stubGlobal("innerWidth", 400);
  vi.stubGlobal("innerHeight", 800);
  await begin();
  button("並べる").click();
  await tick();
  button("入れ替え").click();
  await tick();
  const divider = root.querySelector(".divider") as HTMLButtonElement;
  divider.hasPointerCapture = () => true;
  divider.dispatchEvent(new MouseEvent("pointermove", { clientY: 240 }));
  await tick();
  expect(localStorage.getItem("mmv.ratio")).toBe("70");
  divider.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown" }));
  await tick();
  expect(localStorage.getItem("mmv.ratio")).toBe("65");
  divider.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
  await tick();
  expect(localStorage.getItem("mmv.ratio")).toBe("50");
});

it.each(["position", "ticket"])("preserves the previous pair on failed %s", async (failure) => {
  remember(DEFAULT_SERVER, "demo", "old");
  remember(DEFAULT_SERVER, "previous", work.id);
  fetchMock.mockResolvedValueOnce(reply(work));
  if (failure === "ticket")
    fetchMock.mockResolvedValueOnce(reply({ trackId: "one", seconds: 0, revision: "" }));
  fetchMock.mockRejectedValueOnce(new Error("unavailable"));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await vi.waitFor(() => expect(root.querySelector('[role="alert"]')).toBeTruthy());
  expect(preferred(DEFAULT_SERVER, "demo", [work.id, "old"])).toBe("old");
  expect(preferred(DEFAULT_SERVER, work.id, ["demo", "previous"])).toBe("previous");
});

it("remembers only after playback starts or is already playing", async () => {
  remember(DEFAULT_SERVER, "demo", "old");
  fetchMock.mockResolvedValueOnce(reply(work));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await vi.waitFor(() => expect(video().getAttribute("src")).toBe("/stream"));
  expect(preferred(DEFAULT_SERVER, "demo", [work.id, "old"])).toBe("old");
  Object.defineProperty(video(), "paused", { value: false });
  Object.defineProperty(video(), "readyState", { value: 4 });
  video().dispatchEvent(new Event("playing"));
  expect(preferred(DEFAULT_SERVER, "demo", ["old", work.id])).toBe(work.id);
  expect(preferred(DEFAULT_SERVER, work.id, ["old", "demo"])).toBe("demo");
  fetchMock.mockResolvedValueOnce(reply(work));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "next"));
  await vi.waitFor(() => expect(preferred(DEFAULT_SERVER, work.id, ["demo", "next"])).toBe("next"));
});

it("keeps a page-specific reader route when playing its partner", async () => {
  const hash = "#/s/self/read/demo?page=4";
  history.replaceState(null, "", hash);
  fetchMock.mockResolvedValueOnce(reply(work));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await vi.waitFor(() => expect(video().getAttribute("src")).toBe("/stream"));
  expect(location.hash).toBe(hash);
});

it("plays the partner although the reader's page in the address moves meanwhile", async () => {
  history.replaceState(null, "", "#/s/self/read/demo?p=5&at=x");
  fetchMock.mockImplementationOnce(async () => {
    history.replaceState(null, "", "#/s/self/read/demo?p=6&at=x");
    return reply(work);
  });
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await vi.waitFor(() => expect(video().getAttribute("src")).toBe("/stream"));
  expect(location.hash).toBe("#/s/self/read/demo?p=6&at=x");
});

it("names the linked-work marker in the catalog", async () => {
  fetchMock.mockResolvedValueOnce(reply([{ ...work, linked: true }]));
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() =>
    expect(root.querySelector('.entry [role="img"]')?.getAttribute("aria-label")).toBe(
      "紐付いた作品あり",
    ),
  );
});

it("names each unlink action and the picker dialog", async () => {
  vi.stubGlobal("fetch", async (url: string) =>
    url.endsWith("/links")
      ? reply({
          admin: true,
          works: ["A", "B"].map((title) => ({ id: title, title, kind: "audio" })),
        })
      : reply([work]),
  );
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    value: vi.fn(),
    configurable: true,
  });
  try {
    button("音声・動画を選ぶ").click();
    await vi.waitFor(() => expect(root.textContent).toContain("Mix"));
    button("Mix2ファイル").click();
    await vi.waitFor(() => expect(root.textContent).toContain("＋ 紐付ける"));
    const labels = Array.from(root.querySelectorAll(".workLinks button"))
      .filter((b) => b.textContent?.trim() === "解除")
      .map((b) => b.getAttribute("aria-label"));
    expect.soft(labels).toEqual(["音声 · A の紐付けを解除", "音声 · B の紐付けを解除"]);
    button("＋ 紐付ける").click();
    await vi.waitFor(() =>
      expect(root.querySelector("dialog")?.getAttribute("aria-label")).toBe("紐付ける作品を探す"),
    );
  } finally {
    Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  }
});

it("distinguishes same-title playback works in the full picker", async () => {
  fetchMock.mockResolvedValueOnce(
    reply([
      work,
      ...["aaaaaa1", "aaaaaa2"].map((id) => ({ ...work, id, tracks: work.tracks.slice(1) })),
    ]),
  );
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() => expect(root.querySelectorAll(".entry")).toHaveLength(3));
  const names = Array.from(
    root.querySelectorAll(".entry button:first-child"),
    (el) => el.textContent,
  );
  expect(new Set(names).size).toBe(3);
  expect(names[0]).toContain("動画");
  expect(names[1]).toContain("音声");
});

it("keeps a pending pair during automatic stream renewal", async () => {
  await begin();
  remember(DEFAULT_SERVER, "demo", "old");
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 550000);
  fetchMock.mockResolvedValueOnce(reply(work));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await tick();
  const el = video();
  el.dispatchEvent(new Event("play"));
  await tick();
  const loads = vi.mocked(el.load).mock.calls.length;
  el.dispatchEvent(new Event("error"));
  await vi.waitFor(() => expect(el.load).toHaveBeenCalledTimes(loads + 1));
  expect(preferred(DEFAULT_SERVER, "demo", [work.id, "old"])).toBe("old");
  el.dispatchEvent(new Event("playing"));
  expect(preferred(DEFAULT_SERVER, "demo", ["old", work.id])).toBe(work.id);
});

it("clears an unsupported work error when reusing live playback", async () => {
  await begin();
  Object.defineProperty(video(), "paused", { value: false });
  Object.defineProperty(video(), "readyState", { value: 4 });
  fetchMock.mockResolvedValueOnce(reply({ ...work, id: "other", tracks: [] }));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, "other", "demo"));
  await vi.waitFor(() => expect(root.querySelector('[role="alert"]')).toBeTruthy());
  fetchMock.mockResolvedValueOnce(reply(work));
  dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
  await vi.waitFor(() => expect(root.querySelector('[role="alert"]')).toBeNull());
});

it("preserves the catalog and playback error on link refresh but resets on server change", async () => {
  document.body.append(root);
  try {
    saveServers([DEFAULT_SERVER, { ...DEFAULT_SERVER, id: "other", baseUrl: "/other" }]);
    button("音声・動画を選ぶ").click();
    await vi.waitFor(() => expect(root.querySelector(".entry")).toBeTruthy());
    fetchMock.mockResolvedValueOnce(reply({ ...work, tracks: [] }));
    dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "demo"));
    const message = "再生できるファイルがありません";
    await vi.waitFor(() => expect(root.textContent).toContain(message));
    const catalog = root.querySelector(".catalog") as HTMLElement;
    const focused = button("再生");
    focused.focus();
    catalog.scrollTop = 123;
    delay = "/playback";
    const calls = requests.length;
    dockRequests.dispatchEvent(
      new CustomEvent("linksChanged", { detail: clientFor(DEFAULT_SERVER) }),
    );
    await vi.waitFor(() => expect(requests.length).toBeGreaterThan(calls));
    const retained = () => {
      expect(root.querySelector(".entry")).toBeTruthy();
      expect(document.activeElement).toBe(focused);
      expect(catalog.scrollTop).toBe(123);
      expect(root.textContent).toContain(message);
    };
    retained();
    release();
    await tick();
    retained();
    const select = root.querySelector(".catalog select") as HTMLSelectElement;
    select.value = "other";
    select.dispatchEvent(new Event("change"));
    await vi.waitFor(() => expect(requests.length).toBeGreaterThan(calls + 1));
    expect(root.querySelector(".entry")).toBeNull();
    expect(root.textContent).not.toContain(message);
    expect(document.activeElement).not.toBe(focused);
    expect(root.querySelector(".catalog")?.scrollTop).toBe(0);
    release();
    await tick();
  } finally {
    root.remove();
  }
});

it("moves focus into the list opened from the menu", async () => {
  document.body.append(root);
  try {
    render(<Dock />, root);
    dockRequests.dispatchEvent(new Event("openCatalog"));
    await vi.waitFor(() => expect(document.activeElement?.id).toBe("media-list"));
    expect(document.activeElement?.getAttribute("aria-label")).toBe("音声・動画の一覧");
  } finally {
    root.remove();
  }
});

it("tells an empty catalog apart from loading and failure", async () => {
  fetchMock.mockImplementationOnce(async () => reply([]));
  render(<Dock />, root);
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() => expect(root.textContent).toContain("音声・動画がありません"));
  expect(root.querySelector(".catalog a")?.getAttribute("href")).toBe("#/admin");
  expect(root.querySelector('[role="alert"]')).toBeNull();
  button("閉じる").click();
  await tick();
  fetchMock.mockImplementationOnce(async () => new Response(null, { status: 500 }));
  saveServers([{ ...DEFAULT_SERVER, baseUrl: "/changed" }]);
  await tick();
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() => expect(root.textContent).toContain("再生物を取得できません"));
  expect(root.textContent).not.toContain("音声・動画がありません");
});

it("shows loading, not an empty result, while a reopened list reloads", async () => {
  const original = fetchMock.getMockImplementation();
  let gate: Promise<void> | undefined;
  let open = () => {};
  fetchMock.mockImplementation(async (url: string, init: RequestInit) => {
    if (!url.endsWith("/playback")) return original?.(url, init) ?? reply([]);
    await gate;
    return reply([]);
  });
  try {
    render(<Dock />, root);
    button("音声・動画を選ぶ").click();
    await vi.waitFor(() => expect(root.textContent).toContain("音声・動画がありません"));
    button("閉じる").click();
    await vi.waitFor(() => expect(root.querySelector(".catalog")).toBeNull());
    gate = new Promise((resolve) => {
      open = resolve;
    });
    button("音声・動画を選ぶ").click();
    await vi.waitFor(() => expect(root.textContent).toContain("読み込み中"));
    expect(root.textContent).not.toContain("音声・動画がありません");
    open();
    await vi.waitFor(() => expect(root.textContent).toContain("音声・動画がありません"));
  } finally {
    open();
    if (original) fetchMock.mockImplementation(original);
  }
});

it("names the picker and the track list in words", async () => {
  render(<Dock />, root);
  expect(button("音声・動画を選ぶ").textContent).toBe("＋ 音声・動画を選ぶ");
  await begin();
  expect(button("音声・動画を選ぶ").textContent).toBe("＋ 選ぶ");
  button("再生リスト").click();
  await vi.waitFor(() => expect(root.querySelector(".catalog h3:last-of-type")).toBeTruthy());
  const files = Array.from(root.querySelectorAll(".catalog button.entry"), (b) => b.textContent);
  // Both kinds are in this work, so each file says which it is.
  expect(files).toEqual(["1.mp4 · 動画", "2.wav · 音声"]);
});

it("keeps the current screen and skips playback when leaving is declined", async () => {
  const guard = vi.fn(() => false);
  const release = guardLeaving(guard);
  try {
    fetchMock.mockResolvedValueOnce(reply(work));
    dockRequests.dispatchEvent(new OpenPair(DEFAULT_SERVER, work.id, "next"));
    await vi.waitFor(() => expect(guard).toHaveBeenCalledOnce());
    expect(location.hash).toBe("#/s/self/read/demo");
    expect(HTMLMediaElement.prototype.play).not.toHaveBeenCalled();
  } finally {
    release();
  }
});

it("plays with K anywhere, leaves Space to the reader menu unless the dock has focus, and closes the catalog with Esc", async () => {
  document.body.append(root);
  try {
    await begin();
    const play = vi.mocked(HTMLMediaElement.prototype.play);
    const press = (init: KeyboardEventInit, target: EventTarget = window) => {
      const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
      target.dispatchEvent(e);
      return e;
    };
    play.mockClear();
    expect(press({ key: "k" }).defaultPrevented).toBe(true);
    expect(play).toHaveBeenCalledTimes(1);
    // In the reader, Space belongs to the reader menu.
    expect(press({ key: " " }).defaultPrevented).toBe(false);
    expect(play).toHaveBeenCalledTimes(1);
    // Focus on a dock control that Space does not press: play/pause.
    expect(press({ key: " " }, root.querySelector(".dock .seek") as Element).defaultPrevented).toBe(
      true,
    );
    expect(play).toHaveBeenCalledTimes(2);
    // A focused dock button keeps its own Space press.
    expect(press({ key: " " }, button("次へ")).defaultPrevented).toBe(false);
    expect(play).toHaveBeenCalledTimes(2);
    // Outside the reader, Space plays and pauses.
    location.hash = "#/";
    await tick();
    expect(press({ key: " " }).defaultPrevented).toBe(true);
    expect(play).toHaveBeenCalledTimes(3);
    button("再生リスト").click();
    await tick();
    expect(root.querySelector(".catalog")).not.toBeNull();
    expect(press({ key: "Escape" }).defaultPrevented).toBe(true);
    await tick();
    expect(root.querySelector(".catalog")).toBeNull();
    expect(press({ key: "Escape" }).defaultPrevented).toBe(false);
  } finally {
    root.remove();
  }
});
it("leaves Alt + arrows and IME keys alone on the split divider and the small window", async () => {
  await begin();
  const key = (target: Element, init: KeyboardEventInit) => {
    const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
    target.dispatchEvent(e);
    return e;
  };
  button("並べる").click();
  await tick();
  const divider = root.querySelector(".divider") as HTMLElement;
  const ratio = () => document.documentElement.style.getPropertyValue("--video-width");
  const before = ratio();
  const horizontal = innerHeight < innerWidth;
  const arrow = horizontal ? "ArrowLeft" : "ArrowUp";
  expect(key(divider, { key: arrow, altKey: true }).defaultPrevented).toBe(false);
  expect(key(divider, { key: arrow, isComposing: true }).defaultPrevented).toBe(false);
  expect(key(divider, { key: " ", keyCode: 229 }).defaultPrevented).toBe(false);
  await tick();
  expect(ratio()).toBe(before);
  expect(key(divider, { key: arrow }).defaultPrevented).toBe(true);
  await vi.waitFor(() => expect(ratio()).not.toBe(before));
  button("小窓").click();
  await tick();
  const el = video();
  expect(key(el, { key: "ArrowLeft", altKey: true }).defaultPrevented).toBe(false);
  expect(key(el, { key: "ArrowLeft", isComposing: true }).defaultPrevented).toBe(false);
  await tick();
  expect(root.querySelector(".right-bottom")).toBeTruthy();
  expect(key(el, { key: "ArrowLeft" }).defaultPrevented).toBe(true);
  await tick();
  expect(root.querySelector(".left-bottom")).toBeTruthy();
});
it("F shows only the video from the dock or outside the reader, and leaves the reader to the page", async () => {
  document.body.append(root);
  try {
    await begin();
    const request = vi.fn(async () => {});
    Object.defineProperty(video(), "requestFullscreen", { configurable: true, value: request });
    const press = (target: EventTarget = window) => {
      const e = new KeyboardEvent("keydown", { key: "f", bubbles: true, cancelable: true });
      target.dispatchEvent(e);
      return e;
    };
    // In the reader the page handler (main.tsx) takes F; the dock passes it on.
    expect(press().defaultPrevented).toBe(false);
    expect(request).not.toHaveBeenCalled();
    // From a dock control it is the video, with its native controls.
    expect(press(root.querySelector(".dock .seek") as Element).defaultPrevented).toBe(true);
    expect(request).toHaveBeenCalledTimes(1);
    expect(video().controls).toBe(true);
    // Playback only (no reader): the video too.
    location.hash = "#/";
    await tick();
    press();
    expect(request).toHaveBeenCalledTimes(2);
  } finally {
    root.remove();
  }
});

const clip = (id: string, more: object = {}) => ({
  id,
  title: id.toUpperCase(),
  tracks: [{ id: `${id}-1`, name: `${id}.mp4`, mime: "video/mp4" }],
  ...more,
});
const rows = () => Array.from(root.querySelectorAll(".entryName"), (b) => b.textContent);
/** Opens the list with these works. Everything else answers as `other` says. */
async function openWith(works: object[], other: (url: string, init?: RequestInit) => unknown) {
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) =>
    url.endsWith("/playback") ? reply(works) : reply(other(url, init) ?? []),
  );
  button("音声・動画を選ぶ").click();
  await vi.waitFor(() => expect(root.querySelector(".entryName")).toBeTruthy());
}
const none = (url: string) => (url.endsWith("/links") ? { works: [], admin: false } : undefined);

it("shows titles, numbers and parts, and neither a kind nor a count that says nothing", async () => {
  await openWith(
    [
      clip("a", { displayTitle: "架空の海", code: "ABC-123" }),
      clip("b", { displayTitle: "DEF-456", code: "DEF-456", parts: { state: "split", count: 2 } }),
      clip("c", { displayTitle: "架空の全集", title: "架空の全集" }),
      clip("d", { code: "GHI-789", displayTitle: "架空の山", parts: { state: "gap", count: 2 } }),
    ],
    none,
  );
  expect(rows()).toEqual([
    "架空の海ABC-123",
    "DEF-4562本に分割",
    "架空の山GHI-789 · 分割の一部（抜けがあるかもしれません）",
    "架空の全集",
  ]);
  const text = root.querySelector(".catalog")?.textContent;
  expect(text).not.toContain("動画 ·");
  expect(text).not.toContain("1 件");
});

it("offers the videos with a tag of the open book, but not those linked to it", async () => {
  const tag = (id: string) => ({ id, name: `札${id}` });
  await openWith(
    [
      clip("a", { tags: [tag("t1")] }),
      clip("b", { tags: [tag("t1"), tag("t2")] }),
      clip("c", { tags: [tag("t3")] }),
      clip("d", { tags: [tag("t2")] }),
      clip("e", {
        tags: [tag("t1")],
        tracks: [{ id: "e-1", name: "e.mp3", mime: "audio/mpeg" }],
      }),
    ],
    (url) => {
      if (url.endsWith("/works/demo/links"))
        return { works: [{ id: "d", title: "D", kind: "video" }], admin: false };
      if (url.endsWith("/works/demo/groups"))
        return ["t1", "t2"].map((groupId) => ({ groupId, segmentId: "" }));
      return undefined;
    },
  );
  await vi.waitFor(() => expect(root.textContent).toContain("同じタグの動画"));
  const titles = () => Array.from(root.querySelectorAll(".entryName b"), (b) => b.textContent);
  expect(titles()).toEqual(["B", "A", "A", "B", "C", "D", "E"]);
  // Searching goes through all of them, by tag as well.
  const input = root.querySelector(".catalogTools input") as HTMLInputElement;
  input.value = "札t2";
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(titles()).toEqual(["B", "D"]));
  expect(root.textContent).not.toContain("同じタグの動画");
});

it("keeps formats no browser opens closed at the end, and still finds them", async () => {
  const closed = clip("pqr321", { tracks: [{ id: "x", name: "pqr321.MKV", mime: "" }] });
  await openWith([closed, clip("a")], none);
  expect(rows()).toEqual(["A"]);
  const toggle = button("再生できない形式（1本）");
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  toggle.click();
  await vi.waitFor(() => expect(rows()).toEqual(["A", "PQR321mkv"]));
  expect(root.textContent).toContain("ファイルは無事です");
  button("再生できない形式（1本）").click();
  await vi.waitFor(() => expect(rows()).toEqual(["A"]));
  const input = root.querySelector(".catalogTools input") as HTMLInputElement;
  input.value = "PQR-321";
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() => expect(rows()).toEqual(["PQR321mkv"]));
  button("PQR321mkv").click();
  await vi.waitFor(() => expect(root.textContent).toContain("pqr321.MKV · 開けない形式"));
  expect((button("続きから再生") as HTMLButtonElement).disabled).toBe(true);
});

it("corrects the title of a video where it is shown, from the title shown", async () => {
  const meta = { title: "ABC123", titleSource: "path", authors: [], circles: [], overrides: [] };
  let manual = "";
  const now = () =>
    manual ? { ...meta, title: manual, titleSource: "manual", overrides: ["title"] } : meta;
  const work = () =>
    clip("abc123", {
      code: "ABC-123",
      displayTitle: manual || "架空の海",
      displaySource: manual ? "manual" : "filename",
      meta: now(),
    });
  const sent: unknown[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      sent.push(body);
      manual = body.title ?? "";
      return reply(now());
    }
    if (url.endsWith("/scan")) return reply({ running: false, admin: true });
    if (url.endsWith("/playback/abc123")) return reply(work());
    if (url.endsWith("/playback")) return reply([work()]);
    return reply(none(url) ?? []);
  });
  // A form outside the document is never sent.
  document.body.append(root);
  try {
    button("音声・動画を選ぶ").click();
    await vi.waitFor(() => button("架空の海ABC-123").click());
    await vi.waitFor(() => button("管理者用・作品情報を編集").click());
    await vi.waitFor(() => expect(root.querySelector(".meta-form")).toBeTruthy());
    const input = root.querySelector(".meta-form label input") as HTMLInputElement;
    expect(input.value).toBe("架空の海");
    expect(root.querySelector(".meta-form label")?.textContent).toContain("ファイル名");
    // Saving without a change must not turn the title into one written by hand.
    button("変更を保存").click();
    await vi.waitFor(() => expect(root.querySelector(".meta-form")).toBeNull());
    expect(sent).toEqual([]);
    button("管理者用・作品情報を編集").click();
    await vi.waitFor(() => expect(root.querySelector(".meta-form")).toBeTruthy());
    const again = root.querySelector(".meta-form label input") as HTMLInputElement;
    again.value = "架空の浜";
    again.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
    button("変更を保存").click();
    await vi.waitFor(() => expect(root.querySelector(".catalog h2")?.textContent).toBe("架空の浜"));
    expect(root.textContent).toContain("フォルダー: ABC123");
    button("管理者用・作品情報を編集").click();
    await vi.waitFor(() => button("自動に戻す").click());
    await vi.waitFor(() => expect(root.querySelector(".catalog h2")?.textContent).toBe("架空の海"));
    expect(sent).toEqual([{ title: "架空の浜" }, { title: null }]);
  } finally {
    root.remove();
  }
});

it("shows the files of a folder with several numbers under each number", async () => {
  const track = (name: string, code?: string) => ({ id: name, name, mime: "video/mp4", code });
  await openWith(
    [
      clip("all", {
        tracks: [track("ABC-123.mp4", "ABC-123"), track("DEF-456.mp4", "DEF-456"), track("x.mp4")],
      }),
    ],
    none,
  );
  button("ALL3ファイル").click();
  await vi.waitFor(() =>
    expect(Array.from(root.querySelectorAll(".catalog h4"), (h) => h.textContent)).toEqual([
      "ABC-123",
      "DEF-456",
      "品番を決められないファイル",
    ]),
  );
});

const file = (id: string, mime = "video/mp4", code?: string) => ({ id, name: id, mime, code });
const split = { state: "split", count: 2 };
it.each<[string, object, string | undefined]>([
  ["the next part", { tracks: [file("1"), file("2")], parts: split }, "2"],
  [
    "another number",
    { tracks: [file("1", "video/mp4", "ABC-123"), file("2", "video/mp4", "XYZ-456")] },
    undefined,
  ],
  [
    "another edition",
    { tracks: [file("1"), file("2")], parts: { state: "editions", count: 2 } },
    undefined,
  ],
  [
    "parts with a gap",
    { tracks: [file("1"), file("2")], parts: { state: "gap", count: 2 } },
    undefined,
  ],
  [
    "a part that does not play",
    { tracks: [file("1"), file("x", ""), file("2")], parts: { state: "split", count: 3 } },
    undefined,
  ],
  ["an older server", { tracks: [file("1"), file("2")] }, undefined],
  ["sound", { tracks: [file("1", "audio/mpeg"), file("2", "audio/mpeg")] }, "2"],
])("at the end of a file: %s", async (_, more, next) => {
  const asked: string[] = [];
  await openWith([clip("w", more)], (url) => {
    const ticket = /\/([^/]+)\/ticket$/.exec(url)?.[1];
    if (ticket) asked.push(ticket);
    if (url.endsWith("ticket")) return { url: "/stream" };
    if (url.endsWith("position")) return { trackId: "1", seconds: 0, revision: "" };
    return none(url);
  });
  button("再生").click();
  await vi.waitFor(() => expect(asked).toEqual(["1"]));
  await tick();
  video().dispatchEvent(new Event("play"));
  video().dispatchEvent(new Event("ended"));
  await tick();
  expect(asked).toEqual(next ? ["1", next] : ["1"]);
  if (next) return;
  // Going on by hand works as before.
  button("次へ").click();
  await vi.waitFor(() => expect(asked).toEqual(["1", "2"]));
});
