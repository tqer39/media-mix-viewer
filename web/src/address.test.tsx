// Opening an address: which form it gets, what an address without a screen or a
// work shows, that connecting leads to the same address, and that a pairing code
// never leaves pairing.ts.
import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { settleAddress, settled } from "./address";
import { RoutedViews } from "./main";
import { forgetCode, receivedCode } from "./pairing";
import { DEFAULT_SERVER, loadServers, saveServers } from "./servers";

vi.mock("./views/Dock", () => ({ Dock: () => null }));

const root = document.createElement("div");
const TOKEN = "Bearer example";
const BOOK = {
  id: "b1",
  seriesId: "s1",
  seriesTitle: "Series",
  title: "Volume 1",
  pageCount: 2,
  progress: null,
  pages: [
    { width: 10, height: 15 },
    { width: 10, height: 15 },
  ],
  segments: [],
  settings: { shift: false, singlePages: [] },
};
const SERIES = { id: "s1", title: "Series", bookCount: 1, books: [BOOK] };
type Call = { url: string; method: string; auth: string | null; body: string };
let calls: Call[];
let answer: (call: Call) => Response;
const library = ({ url }: Call) => {
  if (url.endsWith("/books/b1")) return Response.json(BOOK);
  if (url.endsWith("/series/s1")) return Response.json(SERIES);
  if (url.endsWith("/links")) return Response.json({ works: [], admin: false });
  if (url.endsWith("/scan")) return Response.json({ running: false, admin: false });
  if (url.includes("/metadata"))
    return Response.json({ version: "v", missing: [], items: [], held: [] });
  if (url.includes("/suggestions")) return Response.json({ open: [], accepted: [], hidden: [] });
  return Response.json([]);
};
const guarded = (call: Call) =>
  call.auth === TOKEN ? library(call) : new Response(null, { status: 401 });

beforeEach(() => {
  document.body.append(root);
  calls = [];
  answer = library;
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const call = {
      url,
      method: init.method ?? "GET",
      auth: new Headers(init.headers).get("Authorization"),
      body: String(init.body ?? ""),
    };
    calls.push(call);
    return answer(call);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  forgetCode();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
  history.replaceState(null, "", "#/");
});

/** What loading the page at this address does, in the order main.tsx does it. */
function load(hash: string, state: unknown = null) {
  history.replaceState(state, "", hash);
  settleAddress();
  render(<RoutedViews />, root);
}
/** The screens listen for moves shortly after the first drawing: wait for that before one. */
async function loadAndListen(hash: string) {
  const listen = vi.spyOn(window, "addEventListener");
  load(hash);
  await vi.waitFor(() => expect(listen.mock.calls.map(([type]) => type)).toContain("hashchange"));
  listen.mockRestore();
}
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

describe("the form of an address", () => {
  it.each([
    ["#/?sort=nope&order=up&read=maybe&size=7&foo=1", "#/"],
    ["#/manga?size=48&sort=nope&q=a", "#/manga?size=48&q=a"],
    ["#/?missing=nope&missing.1=any&page.self=x&page.srv-1=03", "#/?missing=any&page.srv-1=3"],
    ["#/?browse=nope&browseQ=a&browsePage=2", "#/"],
    ["#/?browse=author&browseQ=a&browsePage=0", "#/?browse=author&browseQ=a"],
    ["#/?draft=1&constructor=1", "#/"],
    ["#/admin?server=self&focus=nope", "#/admin?server=self"],
    ["#/settings?x=1", "#/settings"],
    ["#/s/self/spreads/b1?page=x", "#/s/self/spreads/b1"],
    ["#/tags?server=self&x=1", "#/tags?server=self"],
    ["#/tags?find=&category=", "#/tags"],
    ["#/tags?kind=collection&find=a&category=content", "#/tags?kind=collection&find=a"],
    ["#/s/self/book/b1?at-page=x", "#/s/self/book/b1"],
    ["#/s/self/book/b1?at-page=0", "#/s/self/book/b1"],
    ["#/s/self/book/b1?at-page=1", "#/s/self/book/b1"],
    ["#/settings/keys?x=1", "#/settings/keys"],
    ["#/s/self/read/b1?page=0&in=c1&at=x1", "#/s/self/read/b1?p=1&in=c1&at=x1"],
    ["#/s/self/read/b1?page=4&media=list", "#/s/self/read/b1?p=5&media=list"],
    ["#/s/self/read/b1?p=3&page=9", "#/s/self/read/b1?p=3"],
    ["#/s/self/read/b1?p=0", "#/s/self/read/b1"],
    ["#/s/self/read/b1?p=-2", "#/s/self/read/b1"],
    ["#/s/self/read/b1?p=2.5", "#/s/self/read/b1"],
    ["#/s/self/read/b1?p=x", "#/s/self/read/b1"],
    ["#/s/self/read/b1?p=", "#/s/self/read/b1"],
    ["#/s/self/read/b1?p=99999999999999999999", "#/s/self/read/b1"],
    ["#/settings/nope", "#/unknown"],
    ["#/?media=nope", "#/"],
    ["#/more?media=", "#/more"],
    ["#/?media=~a", "#/"],
    ["#/?media-server=self", "#/"],
    ["#/?media=list&media-server=", "#/?media=list"],
    ["#/?media=self~w1&media-server=srv-1", "#/?media=self~w1"],
    ["#/?media-server=a&media=list&q=b", "#/?q=b&media=list&media-server=a"],
    ["#/pair?media=list&media-server=self", "#/pair"],
    ["#/nope?media=list&media-server=self", "#/unknown"],
    ["#/?media=self~", "#/"],
    ["#/?media=list&q=a", "#/?q=a&media=list"],
    ["#/?media=self%7Ew1", "#/?media=self~w1"],
    ["#/?media=list&media-sort=code&media-closed=1&media-q=&media-view=covers", "#/?media=list"],
    ["#/?media=list&media-sort=nope&media-by=x&media-name=y", "#/?media=list"],
    ["#/?media-closed=0&media-q=a&media=list", "#/?media=list&media-q=a&media-closed=0"],
    ["#/?media=self~w1&media-q=a&media-sort=title", "#/?media=self~w1"],
    ["#/?media-q=a&media-sort=title", "#/"],
    ["#/pair?media=list&media-q=a", "#/pair"],
    ["#/pair?media=list", "#/pair"],
    ["#/nope?media=list", "#/unknown"],
    ["#/nope?x=1", "#/unknown"],
    ["#/s/%zz/book/b1", "#/unknown"],
  ])("replaces %s with %s", (given, form) => {
    expect(settled(given)).toBe(form);
    expect(settled(form)).toBe(form);
  });
  it.each([
    "",
    "#/",
    "#/?size=96&page.self=3&group.srv-1=a+b",
    "#/manga?q=%E3%82%B4&target=title&tag=t1&read=unread&sort=author&order=desc",
    "#/?author=A&author.1=B&genre=C&missing=any&browse=circle&browseQ=x&browsePage=2",
    "#/?size=24&shelf.self=k1",
    "#/?draft=4&size=24&shelf.self=k1&q=a&group.self=g1",
    "#/tags?server=self&kind=collection&group=g1&page=2",
    "#/s/self/read/b1?p=1&in=c1&at=x1",
    "#/s/self/book/b1?edit=pages",
    "#/tags?server=self&kind=tag&category=content&find=%E3%82%B4",
    "#/s/self/book/b1?at-page=25",
    "#/s/self/book/b1?edit=pages&at-page=25",
    "#/settings/phone",
    "#/settings/playback",
    "#/settings/servers",
    "#/settings/keys",
    "#/?media=list",
    "#/manga?q=a&media=self~w1",
    "#/tags?server=self&kind=tag&media=list&media-server=srv-1",
    // Whatever a connection is called, a list is never taken for a work.
    "#/?media=list&media-server=list",
    "#/?media=list&media-server=a~b",
    "#/?media=list~w1",
    "#/?media=list&media-server=srv-1&media-q=a%20%26b%2B%3F%23~&media-sort=title&media-closed=0",
    "#/?q=x&media=list&media-q=%E6%B5%B7",
    "#/settings/keys?media=list",
    "#/s/self/read/b1?p=1&at=x1&media=srv-1~w1",
    // Ordinary addresses that look a little like a link for connecting.
    "#/?q=pair",
    "#/manga?q=pair%2FABCDEFGHIJKLMNOPQRSTUVWX23",
    "#/manga?q=ABCDEFGHIJKLMNOPQRSTUVWX23",
    "#/?author=pair&genre=%23%2Fpair%2F&browse=series&browseQ=pair",
    "#/?size=24&shelf.pair=pair",
    "#/tags?server=pair&kind=tag&group=pair",
    "#/s/pair/book/pair",
    "#/s/self/series/ABCDEFGHIJKLMNOPQRSTUVWX23",
    "#/s/self/read/pair?p=1&in=pair",
  ])("leaves %j alone", (hash) => {
    expect(settled(hash)).toBe(hash);
  });
  it("replaces the entry and keeps its state, also for moves inside the app", async () => {
    const before = history.length;
    load("#/more?x=1", { kept: 1 });
    expect(location.hash).toBe("#/more");
    expect(history.state).toMatchObject({ kept: 1 });
    expect(history.length).toBe(before);
    location.hash = "#/admin?focus=scan";
    await vi.waitFor(() => expect(location.hash).toBe("#/admin"));
    expect(history.length).toBe(before + 1);
  });
});

describe("an address without a screen", () => {
  it.each(["#/secret-looking-value", "#/s/%zz/book/b1", "#/%E3%81"])(
    "says so for %s, without repeating it",
    async (hash) => {
      load(hash);
      await says("この URL の画面はありません");
      expect(location.hash).toBe("#/unknown");
      expect(root.innerHTML).not.toContain(hash.slice(2));
      expect(root.querySelector('main a[href="#/"]')?.textContent).toContain("ホーム");
      expect(root.querySelector(".app-nav")).toBeTruthy();
      expect(calls).toEqual([]);
    },
  );
  it("can be left for home and come back to", async () => {
    await loadAndListen("#/nope");
    await says("この URL の画面はありません");
    root.querySelector<HTMLAnchorElement>("main a.button")?.click();
    await vi.waitFor(() => expect(root.querySelector(".list-page")).toBeTruthy());
    history.back();
    await says("この URL の画面はありません");
  });
});

const WORKS = ["#/s/self/book/b1", "#/s/self/series/s1", "#/s/self/spreads/b1", "#/s/self/read/b1"];

describe("the address of a work", () => {
  it.each(WORKS)("does not say whether %s is hidden or gone", async (hash) => {
    answer = () => new Response(null, { status: 404 });
    load(hash);
    await says("見つかりません。隠されたか、削除された可能性があります。");
    expect(root.textContent).not.toMatch(/api|404|b1|s1/);
    expect(location.hash).toBe(hash);
  });
  it.each(WORKS)("never opens %s on another connection", async (hash) => {
    saveServers([{ ...DEFAULT_SERVER, token: "example" }]);
    load(hash.replace("self", "srv-gone"));
    await says("接続先が見つかりません");
    expect(root.querySelector('main a[href="#/settings"]')?.textContent).toBe("設定を開く");
    expect(calls).toEqual([]);
  });
  it.each(WORKS)("asks for the token in place and then opens %s", async (hash) => {
    answer = guarded;
    load(hash);
    await vi.waitFor(() => expect(root.querySelector(".connect input")).toBeTruthy());
    expect(root.querySelectorAll(".connect")).toHaveLength(1);
    expect(root.textContent).not.toContain("ホームでトークンを入力");
    // Nothing is sent before the user asks for it.
    await wait(30);
    expect(calls.every((c) => c.auth === null)).toBe(true);
    const length = history.length;
    await connect("example");
    await vi.waitFor(() => expect(root.querySelector(".connect")).toBeNull());
    await vi.waitFor(() =>
      expect(root.querySelector(".reader") ?? root.textContent).toSatisfy(
        (shown) => shown instanceof Element || String(shown).includes("Volume 1"),
      ),
    );
    // The reader then adds its page.
    expect(location.hash.replace(/\?p=1&at=.*/, "")).toBe(hash);
    expect(history.length).toBe(length);
    expect(loadServers()[0]?.token).toBe("example");
  });
  it("opens after the same token is entered again", async () => {
    saveServers([{ ...DEFAULT_SERVER, token: "example" }]);
    let up = false;
    answer = (call) => (up ? guarded(call) : new Response(null, { status: 401 }));
    load("#/s/self/book/b1");
    await says("保存されているトークンでは接続できません");
    up = true;
    await connect("example");
    await says("Volume 1");
  });
  it.each(WORKS)("connects %s after another tab changed another connection", async (hash) => {
    const other = {
      ...DEFAULT_SERVER,
      id: "other",
      token: "old",
      baseUrl: "https://b.example.test",
    };
    saveServers([DEFAULT_SERVER, other]);
    answer = guarded;
    load(hash);
    await vi.waitFor(() => expect(root.querySelector(".connect input")).toBeTruthy());
    const now = [DEFAULT_SERVER, { ...other, token: "new" }];
    localStorage.setItem("mmv.servers", JSON.stringify(now));
    dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
    await connect("example");
    await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("example"));
    await vi.waitFor(() => expect(root.querySelector(".connect")).toBeNull());
    expect(loadServers()[1]).toEqual(now[1]); // what the other tab saved is kept
    expect(root.querySelector(".storage-notice")).toBeNull();
  });
  it("asks once more when the other tab's change was not known yet", async () => {
    const other = { ...DEFAULT_SERVER, id: "other", baseUrl: "https://b.example.test" };
    saveServers([DEFAULT_SERVER, other]);
    answer = guarded;
    load("#/s/self/book/b1");
    await vi.waitFor(() => expect(root.querySelector(".connect input")).toBeTruthy());
    const now = [DEFAULT_SERVER, { ...other, name: "Renamed" }];
    localStorage.setItem("mmv.servers", JSON.stringify(now));
    await connect("example");
    await says("ほかのタブで変更された");
    expect(loadServers()).toEqual(now);
    await connect("example");
    await says("Volume 1");
    expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "example" }, now[1]]);
  });
  it("keeps a rejected token out and stays", async () => {
    answer = guarded;
    load("#/s/self/book/b1");
    await vi.waitFor(() => expect(root.querySelector(".connect input")).toBeTruthy());
    await connect("wrong");
    await says("トークンが違います");
    expect(loadServers()[0]?.token).toBe("");
    expect(location.hash).toBe("#/s/self/book/b1");
  });
  it("offers another try when the server does not answer", async () => {
    answer = () => {
      throw new TypeError("offline");
    };
    load("#/s/self/series/s1");
    await says("サーバーに接続できません");
    answer = library;
    Array.from(root.querySelectorAll("button"))
      .find((b) => b.textContent === "再試行")
      ?.click();
    await says("Volume 1");
  });
});
async function connect(value: string) {
  const input = root.querySelector<HTMLInputElement>(".connect input");
  if (!input) throw new Error("no form");
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() =>
    expect(root.querySelector(".connect button[type=submit]")).toHaveProperty("disabled", false),
  );
  root.querySelector(".connect")?.dispatchEvent(new Event("submit", { cancelable: true }));
}

// Without a page the reader goes on from the saved position and keeps it, as before.
it.each([
  "#/s/self/read/b1?p=2",
  "#/",
  "#/manga?q=a&browse=author",
  "#/tags?server=self&kind=tag",
  "#/admin?server=self&focus=scan",
  "#/admin?server=self&focus=upload",
  "#/admin?server=self&focus=hidden&find=a&page=2",
  "#/more",
  "#/settings",
  "#/settings/phone",
  "#/settings/servers",
  "#/tags?server=self&kind=tag&find=a",
  "#/s/self/book/b1?at-page=2",
  "#/pair",
  "#/nope",
  "#/s/self/book/b1",
  "#/s/self/book/b1?edit=pages",
  "#/s/self/series/s1",
  "#/s/self/spreads/b1?page=1",
])("only reads when %s is opened", async (hash) => {
  saveServers([{ ...DEFAULT_SERVER, token: "example" }]);
  const play = vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
  load(hash);
  await wait(80);
  expect(calls.filter((c) => c.method !== "GET")).toEqual([]);
  expect(play).not.toHaveBeenCalled();
  expect(loadServers()).toEqual([{ ...DEFAULT_SERVER, token: "example" }]);
});

describe("a pairing code", () => {
  const CODE = "ABCDEFGHIJKLMNOPQRSTUVWX23";
  /** Everything a code could end up in. Collects while the screens run. */
  function watch() {
    const seen: string[] = [];
    const note = (...values: unknown[]) => {
      for (const v of values) seen.push(typeof v === "string" ? v : (JSON.stringify(v) ?? ""));
    };
    for (const method of ["pushState", "replaceState"] as const) {
      const real = history[method].bind(history);
      vi.spyOn(history, method).mockImplementation((state, title, url) => {
        note(state, title, String(url));
        real(state, title, url);
      });
    }
    for (const method of ["log", "info", "warn", "error", "debug"] as const)
      vi.spyOn(console, method).mockImplementation(note);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(note);
    const changes = new MutationObserver(() => note(document.documentElement.outerHTML));
    changes.observe(document, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
    });
    return () => {
      changes.disconnect();
      note(document.documentElement.outerHTML, document.title, location.href, history.state);
      note(...calls);
      return seen.join("\n");
    };
  }
  const LINKS = [
    `#/pair/${CODE}`,
    `#/pair/${CODE}?x=1`,
    `#/pair/${CODE}/more`,
    `#/pair/%zz${CODE}`,
    `#/pair/%E3%81${CODE}`,
    `#/pair/${CODE.toLowerCase()}`,
    `#pair/${CODE}`,
    `#//pair/${CODE}`,
    `#/pair?code=${CODE}`,
  ];
  // Damaged on the way. Not a list of what is handled: nothing but known addresses stays.
  const DAMAGED = [
    `##/pair/${CODE}`,
    `#/#/pair/${CODE}`,
    `#%2Fpair%2F${CODE}`,
    `#%23%2Fpair%2F${CODE}`,
    `#/pair%2F${CODE}`,
    `#/pair%252F${CODE}`,
    `#/Pair/${CODE}`,
    `#/%70air/${CODE}`,
    `#%20/pair/${CODE}`,
    `#/ pair/${CODE}`,
    `#!/pair/${CODE}`,
    `#./pair/${CODE}`,
    `#/./pair/${CODE}`,
    `#\\pair\\${CODE}`,
    `#/pair${CODE}`,
    `#/pair-${CODE}`,
    `#/pair_${CODE}`,
    `#/pai/${CODE}`,
    `#/${CODE}`,
    `#${CODE}`,
    `#/s/self/pair/${CODE}`,
    `#/s/self/book/b1/pair/${CODE}`,
    `#/s/self/book/b1#/pair/${CODE}`,
    `#/manga/pair/${CODE}`,
    `#/manga#/pair/${CODE}`,
    `#/settings/${CODE}`,
    `#/settings/phone/${CODE}`,
    `#/%zz/pair/${CODE}`,
  ];
  // Known screens: the address stays, without what the screen does not know.
  const TRAILING = [
    [`#/?/pair/${CODE}`, "#/"],
    [`#/?size=48#/pair/${CODE}`, "#/"],
    [`#/tags?/pair/${CODE}`, "#/tags"],
    [`#/more?media=/pair/${CODE}`, "#/more"],
    [`#/more?media=${CODE}`, "#/more"],
    [`#/settings/keys?/pair/${CODE}`, "#/settings/keys"],
    [`#/more?pair=${CODE}`, "#/more"],
    [`#/s/self/book/b1?/pair/${CODE}`, "#/s/self/book/b1"],
  ] as const;
  it.each(DAMAGED)("shows up nowhere when the damaged %s is loaded", async (hash) => {
    history.replaceState(null, "", hash);
    const seen = watch();
    settleAddress();
    expect(location.hash).toBe("#/unknown");
    render(<RoutedViews />, root);
    await says("この URL の画面はありません");
    await wait(20);
    expect(seen().toUpperCase()).not.toContain(CODE);
    expect(calls).toEqual([]);
  });
  it.each(DAMAGED)("shows up nowhere when the damaged %s is opened inside", async (hash) => {
    await loadAndListen("#/more");
    calls = []; // The menu there asked its own server what this device may do.
    history.pushState(null, ""); // drops what an earlier test left to go forward to
    const seen = watch();
    const length = history.length;
    location.hash = hash;
    await says("この URL の画面はありません");
    await wait(20);
    expect(location.hash).toBe("#/unknown");
    expect(history.length).toBe(length + 1);
    expect(seen().toUpperCase()).not.toContain(CODE);
    expect(calls).toEqual([]);
  });
  it.each(TRAILING)("is cut off from %s", (hash, form) => {
    expect(settled(hash)).toBe(form);
  });
  it.each(["#/pair?code=x", "#/pair%2Fx"])("is not offered again after %s", async (hash) => {
    await loadAndListen(`#/pair/${CODE}`);
    await vi.waitFor(() => expect(root.querySelector(".connect button.primary")).toBeTruthy());
    location.hash = hash;
    await vi.waitFor(() => expect(root.querySelector(".connect button.primary")).toBeNull());
    expect(receivedCode()).toBeUndefined();
  });
  it.each(LINKS)("shows up nowhere when %s is loaded", async (hash) => {
    history.replaceState(null, "", hash);
    const seen = watch();
    settleAddress();
    expect(location.hash).toBe("#/pair");
    render(<RoutedViews />, root);
    await says("この端末をつなぐ");
    await wait(20);
    expect(seen().toUpperCase()).not.toContain(CODE);
    expect(calls).toEqual([]);
  });
  it.each(LINKS)("shows up nowhere when %s is opened from another screen", async (hash) => {
    await loadAndListen("#/more");
    calls = []; // The menu there asked its own server what this device may do.
    const seen = watch();
    location.hash = hash;
    await says("この端末をつなぐ");
    await wait(20);
    expect(location.hash).toBe("#/pair");
    expect(seen().toUpperCase()).not.toContain(CODE);
    expect(calls).toEqual([]);
  });
  it("is already gone when the address is corrected", () => {
    history.replaceState({ kept: 1 }, "", `#/pair/${CODE}`);
    const real = history.replaceState.bind(history);
    const spy = vi.spyOn(history, "replaceState").mockImplementation(real);
    settleAddress();
    // One write, by pairing.ts; the correction finds nothing left to do.
    expect(spy.mock.calls.map((c) => String(c[2]))).toEqual([expect.stringMatching(/#\/pair$/)]);
    expect(receivedCode()).toBe(CODE);
    expect(history.state).toEqual({ kept: 1 });
  });
  it("is not used by opening the address", async () => {
    load(`#/pair/${CODE}`);
    await says("この端末をつなぐ");
    await wait(80);
    expect(calls).toEqual([]);
    expect(loadServers()).toEqual([DEFAULT_SERVER]);
  });
});
