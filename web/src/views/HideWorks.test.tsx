import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useBookChanges } from "../groupChanges";
import { closeMedia, openMedia } from "../media";
import { href, type Route } from "../router";
import { clearSelection, selectionKey, selectRange, toggleSelection } from "../selection";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { BulkGroups } from "./BulkGroups";
import { ShortcutHelp } from "./ShortcutHelp";

// All names are invented.
const root = document.createElement("div");
let admin: boolean;
let preview: {
  revision: string;
  books: number;
  series: number;
  missing: { kind: string; id: string }[];
  folderless: boolean;
  editing: number;
};
// biome-ignore lint/suspicious/noExplicitAny: request bodies of several shapes
let calls: { url: string; body?: any }[];
let onPreview: () => Response | Promise<Response>;
let onHide: () => Response | Promise<Response>;
let onRestore: () => Response;
let reloads: number;

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  admin = true;
  calls = [];
  preview = { revision: "rev", books: 12, series: 2, missing: [], folderless: false, editing: 0 };
  onPreview = () => Response.json(preview);
  onHide = () => Response.json({ batch: "b1", books: preview.books });
  onRestore = () => Response.json({ restored: preview.books });
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(String(init.body)) : undefined });
    if (url.endsWith("/scan")) return Response.json({ admin });
    if (url.endsWith("/hidden/preview")) return onPreview();
    if (url.endsWith("/hidden/restore")) return onRestore();
    if (url.endsWith("/hidden")) return onHide();
    return new Response(null, { status: 404 });
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  clearSelection();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});
function List() {
  reloads = useBookChanges();
  return <input type="search" />;
}
const show = (route: Route = { name: "home" }) =>
  render(
    <>
      <List />
      <button type="button">表紙</button>
      <BulkGroups route={route} hidden={route.name === "reader"} />
      <ShortcutHelp />
    </>,
    root,
  );
const choose = (kind: "series" | "book", id: string, server = DEFAULT_SERVER) =>
  toggleSelection(selectionKey(server, kind, id));
const named = (label: string) =>
  [...root.querySelectorAll<HTMLButtonElement>("button")].find(
    (e) => e.getAttribute("aria-label") === label || e.textContent?.trim() === label,
  );
const HIDE = "選んだ作品を隠す";
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label), label).toBeTruthy());
  named(label)?.click();
};
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const press = (init: KeyboardEventInit, target: EventTarget = document.body) => {
  const e = new KeyboardEvent("keydown", { key: "h", bubbles: true, cancelable: true, ...init });
  target.dispatchEvent(e);
  return e;
};
const wait = () => new Promise((resolve) => setTimeout(resolve, 40));
const asked = (end: string) => calls.filter((c) => c.url.endsWith(end));
const ready = async (route?: Route) => {
  show(route);
  choose("series", "s");
  choose("book", "b");
  await vi.waitFor(() => expect(named(HIDE)).toBeTruthy());
};

it("hides the choice, empties it, reloads the lists and takes it back", async () => {
  await ready();
  // The last of the actions.
  const actions = [...root.querySelectorAll(".selection-actions button")].map((b) => b.textContent);
  expect(actions).toEqual(["タグ", "コレクション", "隠す"]);
  named(HIDE)?.focus();
  await click(HIDE);
  await says("12 冊を隠しました。");
  const items = [
    { kind: "series", id: "s" },
    { kind: "book", id: "b" },
  ];
  expect(asked("/hidden/preview").map((c) => c.body)).toEqual([{ items }]);
  expect(asked("/hidden").map((c) => c.body)).toEqual([{ items, revision: "rev" }]);
  expect(root.textContent).not.toContain("件を選択中");
  expect(reloads).toBe(1);
  // The pressed button is gone; the keyboard goes on from the news.
  await vi.waitFor(() =>
    expect(root.querySelector(".selection-note")?.contains(document.activeElement)).toBe(true),
  );
  await click("元に戻す");
  await says("12 冊を戻しました。");
  expect(asked("/hidden/restore").map((c) => c.body)).toEqual([{ batch: "b1" }]);
  expect(named("元に戻す")).toBeUndefined();
  expect(reloads).toBe(2);
  await click("結果を閉じる");
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
});

it.each<[Route, boolean]>([
  [{ name: "home" }, true],
  [{ name: "home", params: { q: "a" } }, true],
  [{ name: "manga" }, true],
  [{ name: "series", serverId: "self", seriesId: "s" }, true],
  [{ name: "tags" }, false],
  [{ name: "settings" }, false],
  [{ name: "admin" }, false],
  [{ name: "more" }, false],
  [{ name: "book", serverId: "self", bookId: "b" }, false],
  [{ name: "reader", serverId: "self", bookId: "b" }, false],
])("can be done on %j: %s", async (route, can) => {
  show(route);
  choose("book", "b");
  await vi.waitFor(() => expect(asked("/scan").length).toBe(1));
  await wait();
  expect(!!named(HIDE)).toBe(can);
  expect(press({}).defaultPrevented).toBe(can);
  if (can) await says("隠しました");
  else {
    await wait();
    expect(calls.filter((c) => c.url.includes("/hidden"))).toEqual([]);
  }
});

it("is not offered to a viewer or without a choice", async () => {
  admin = false;
  show();
  expect(press({}).defaultPrevented).toBe(false);
  choose("book", "b");
  await vi.waitFor(() => expect(asked("/scan").length).toBe(1));
  await wait();
  expect(named(HIDE)).toBeUndefined();
  expect(press({}).defaultPrevented).toBe(false);
});

it("takes H only as a key of its own", async () => {
  await ready();
  const field = root.querySelector("input") as HTMLInputElement;
  press({}, field);
  press({ isComposing: true });
  press({ shiftKey: true });
  press({ ctrlKey: true });
  press({ altKey: true });
  press({ metaKey: true });
  press({ repeat: true });
  // Neither key of a deletion does anything to works.
  for (const key of ["Delete", "d", "D"]) expect(press({ key }).defaultPrevented).toBe(false);
  localStorage.setItem("mmv.characterKeys", "false");
  press({});
  localStorage.removeItem("mmv.characterKeys");
  const other = document.createElement("dialog");
  other.setAttribute("open", "");
  root.append(other);
  press({});
  other.remove();
  press({ key: "/", ctrlKey: true });
  await vi.waitFor(() => expect(root.querySelector(".shortcut-help")).toBeTruthy());
  press({});
  press({ key: "Escape" });
  await vi.waitFor(() => expect(root.querySelector(".shortcut-help")).toBeNull());
  await wait();
  expect(calls.filter((c) => c.url.includes("/hidden"))).toEqual([]);
  press({ key: "H" });
  await says("隠しました");
});

it("runs once however often it is pressed", async () => {
  await ready();
  let answer = (_: Response) => {};
  onHide = () => new Promise((resolve) => (answer = resolve));
  // Before the first is drawn.
  press({});
  press({});
  await vi.waitFor(() => expect(asked("/hidden").length).toBe(1));
  press({});
  await click(HIDE);
  await wait();
  expect(asked("/hidden/preview").length).toBe(1);
  answer(Response.json({ batch: "b1", books: 12 }));
  await says("12 冊を隠しました。");
});

it("hides a range chosen with Shift", async () => {
  show();
  const row = ["a", "b", "c"].map((id) => ({
    key: selectionKey(DEFAULT_SERVER, "book", id),
    place: id,
  }));
  toggleSelection(row[0]?.key ?? "", "a");
  selectRange(row, "c");
  await vi.waitFor(() => expect(named(HIDE)).toBeTruthy());
  press({});
  await says("隠しました");
  // biome-ignore lint/suspicious/noExplicitAny: a request body
  expect(asked("/hidden")[0]?.body.items.map((i: any) => i.id)).toEqual(["a", "b", "c"]);
});

it.each([
  [19, false, false],
  [20, false, true],
  [1, true, true],
])("asks first for %i volumes, without a folder %s: %s", async (books, folderless, asks) => {
  preview = { ...preview, books, folderless };
  await ready();
  press({});
  if (!asks) {
    await says(`${books} 冊を隠しました。`);
    return;
  }
  await says(`${books} 冊を隠しますか？`);
  expect(root.textContent?.includes("フォルダーに入っていない")).toBe(folderless);
  expect(document.activeElement?.textContent).toBe("やめる");
  expect(asked("/hidden").length).toBe(0);
  // Esc closes the question, not the choice.
  root.querySelector("dialog")?.dispatchEvent(new Event("cancel", { cancelable: true }));
  await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  await says("2 件を選択中");
  press({});
  await click("やめる");
  await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  press({});
  await click(`${books} 冊を隠す`);
  await says(`${books} 冊を隠しました。`);
  expect(asked("/hidden").length).toBe(1);
});

it("refuses works of several connections without asking a server", async () => {
  const other = {
    ...DEFAULT_SERVER,
    id: "other",
    name: "別の棚",
    baseUrl: "https://other.example",
  };
  saveServers([DEFAULT_SERVER, other]);
  show();
  choose("book", "a");
  choose("book", "x", other);
  await click(HIDE);
  await says("接続先を1つに絞ってください");
  expect(calls.filter((c) => c.url.includes("/hidden"))).toEqual([]);
  await says("2 件を選択中");
});

it("does not hide volumes with an unfinished page edit", async () => {
  preview.editing = 2;
  await ready();
  press({});
  await says("ページの編集が終わっていない本が 2 冊あります。隠せません。");
  expect(asked("/hidden").length).toBe(0);
  // One that began after the preview.
  preview.editing = 0;
  onHide = () => Response.json({ error: "x", code: "editing" }, { status: 409 });
  press({});
  await says("ページの編集が終わっていない本があります。隠せません。");
  await says("2 件を選択中");
});

it("starts over when the works changed meanwhile", async () => {
  onHide = () => Response.json({ error: "changed" }, { status: 409 });
  await ready();
  press({});
  await says("一覧が変わりました。もう一度選んでください。");
  expect(root.textContent).not.toContain("件を選択中");
  expect(reloads).toBe(1);
});

it("takes works that are gone out of the choice", async () => {
  preview.missing = [{ kind: "book", id: "b" }];
  await ready();
  press({});
  await says("選んだ作品のうち 1 件は、もう一覧にないため選択から外しました。");
  await says("1 件を選択中");
  expect(asked("/hidden").length).toBe(0);
  expect(reloads).toBe(1);
});

it.each([
  [400, "多すぎます"],
  [403, "管理者トークンが必要です"],
  [404, "対応していません"],
  [500, "何も隠していません"],
])("says why nothing was hidden (%i)", async (status, text) => {
  onPreview = () => new Response(null, { status });
  await ready();
  press({});
  await says(text);
  await says("2 件を選択中");
});

it("does not claim to know the result when the answer is lost", async () => {
  onHide = () => {
    throw new TypeError("network");
  };
  await ready();
  press({});
  await says("隠せたか分かりません");
  expect(reloads).toBe(1);
  await says("2 件を選択中");
});

it("keeps the button to undo while undoing may still work", async () => {
  await ready();
  press({});
  onRestore = () => new Response(null, { status: 503 });
  await click("元に戻す");
  await says("元に戻せたか分かりません");
  onRestore = () => Response.json({ restored: 0 });
  await click("元に戻す");
  await says("もう戻っています。");
  expect(named("元に戻す")).toBeUndefined();
});

it("puts the news away when the next choice begins", async () => {
  await ready();
  press({});
  await says("12 冊を隠しました。");
  choose("book", "c");
  await says("1 件を選択中");
  await vi.waitFor(() => expect(root.textContent).not.toContain("隠しました"));
  expect(named("元に戻す")).toBeUndefined();
});

/** Holds the answer to the preview back until the test gives it. */
function slowPreview() {
  let answer = () => {};
  onPreview = () =>
    new Promise((resolve) => {
      answer = () => resolve(Response.json(preview));
    });
  return async (meanwhile: () => void) => {
    press({});
    await vi.waitFor(() => expect(asked("/hidden/preview").length).toBe(1));
    meanwhile();
    await wait();
    answer();
    await wait();
  };
}
const esc = () => press({ key: "Escape" });
const without = () => choose("book", "b");
const more = () => choose("book", "c");
const go = (route: Route) => () => {
  history.replaceState(null, "", href(route));
  show(route);
};
it.each<[string, number, () => void, string]>([
  ["the choice was emptied", 4, esc, "選択が変わった"],
  ["a work was taken out", 4, without, "選択が変わった"],
  ["a work was added", 4, more, "選択が変わった"],
  ["the reader was opened", 25, go({ name: "reader", serverId: "self", bookId: "b" }), ""],
  ["the reader was opened", 4, go({ name: "reader", serverId: "self", bookId: "b" }), ""],
  ["settings were opened", 25, go({ name: "settings" }), "画面が変わった"],
  ["the choice was emptied", 25, esc, "選択が変わった"],
])("hides nothing if, before the answer, %s (%i volumes)", async (_, books, meanwhile, text) => {
  preview.books = books;
  await ready();
  await slowPreview()(meanwhile);
  expect(asked("/hidden").length).toBe(0);
  expect(root.querySelector("dialog")).toBeNull();
  expect(root.textContent).not.toContain("確かめています");
  if (text) await says(`${text}ため、今回は何も隠していません。`);
});

it("goes on when the same works were chosen again, in another order", async () => {
  await ready();
  await slowPreview()(() => {
    esc();
    choose("book", "b");
    choose("series", "s");
  });
  await says("隠しました");
});

it("does not claim that nothing was hidden after a lost answer", async () => {
  onHide = () => {
    preview.missing = [
      { kind: "series", id: "s" },
      { kind: "book", id: "b" },
    ];
    throw new TypeError("network");
  };
  await ready();
  press({});
  await says("隠せたか分かりません");
  press({});
  await says("選んだ作品のうち 2 件は、もう一覧にないため選択から外しました。");
  await says(
    "前の操作で隠れたのなら、管理の「隠した作品」から戻せます。今回は何も隠していません。",
  );
  expect(root.textContent).not.toContain("まだ何も");
});

it("never sends an undo to a connection that has changed", async () => {
  await ready();
  press({});
  await says("12 冊を隠しました。");
  onRestore = () => {
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "https://moved.example" }]);
    return new Response(null, { status: 503 });
  };
  await click("元に戻す");
  await says("接続先が変わったため、元に戻せたか分かりません。");
  expect(named("元に戻す")).toBeUndefined();
  expect(asked("/hidden/restore").length).toBe(1);
  expect(calls.filter((c) => c.url.includes("moved.example/api/v1/admin"))).toEqual([]);
});

it("offers no undo for works hidden on a connection that has changed", async () => {
  await ready();
  onHide = () => {
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "https://moved.example" }]);
    return Response.json({ batch: "b1", books: 12 });
  };
  press({});
  await vi.waitFor(() => expect(asked("/hidden").length).toBe(1));
  await wait();
  expect(named("元に戻す")).toBeUndefined();
});

it("leaves H alone while the list of audio and video is open", async () => {
  await ready();
  openMedia("list");
  expect(press({}).defaultPrevented).toBe(false);
  await wait();
  expect(asked("/hidden/preview").length).toBe(0);
  closeMedia();
  await vi.waitFor(() => expect(location.hash).not.toContain("media"));
  press({});
  await says("隠しました");
});

it("puts the focus on the news, where another Enter does nothing", async () => {
  await ready();
  named(HIDE)?.focus();
  await click(HIDE);
  await says("12 冊を隠しました。");
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("12 冊を隠しました。"));
});

it("tells that nothing was hidden when the connection changed while checking", async () => {
  await ready();
  onPreview = () => {
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "https://moved.example" }]);
    return Response.json(preview);
  };
  press({});
  await says("接続先が変わったため、今回は何も隠していません。");
  expect(asked("/hidden")).toEqual([]);
});

it("names the connection to look at when it changed before hiding was answered", async () => {
  await ready();
  onHide = () => {
    saveServers([{ ...DEFAULT_SERVER, baseUrl: "https://moved.example" }]);
    throw new TypeError("network");
  };
  press({});
  await says(
    "接続先が変わったため、隠せたか分かりません。前の接続先の「隠した作品」で確かめてください。",
  );
  expect(root.textContent).not.toContain("一覧から消えていれば");
});

it("closes the question when the browser goes back, and does not ask again by itself", async () => {
  preview.books = 25;
  await ready({ name: "manga" });
  press({});
  await click("やめる");
  press({});
  await says("25 冊を隠しますか？");
  // Both screens list works, so the bar and its button stay.
  show({ name: "home" });
  dispatchEvent(new PopStateEvent("popstate"));
  await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  await says("2 件を選択中");
  show({ name: "manga" });
  dispatchEvent(new PopStateEvent("popstate"));
  await wait();
  expect(root.querySelector("dialog")).toBeNull();
  expect(asked("/hidden")).toEqual([]);
  // It can be asked for again.
  press({});
  await click("25 冊を隠す");
  await says("25 冊を隠しました。");
});
