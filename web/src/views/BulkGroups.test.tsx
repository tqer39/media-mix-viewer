import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clearSelection, selectionKey, toggleSelection } from "../selection";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { BulkGroups } from "./BulkGroups";

// All names are invented.
const root = document.createElement("div");
interface Count {
  groupId: string;
  attached: number;
  auto: number;
  held: number;
  chapters: number;
  revision: string;
}
let admin: boolean;
let state: {
  books: number;
  seriesBooks: number;
  revision: string;
  groups: Count[];
  missing: { kind: string; id: string }[];
};
// biome-ignore lint/suspicious/noExplicitAny: request bodies of several shapes
let calls: { url: string; body?: any }[];
let onEdit: () => Response | Promise<Response>;
let onUndo: () => Response;
const result = {
  books: 16,
  changed: 11,
  confirmed: 2,
  unchanged: 3,
  held: 0,
  created: false,
  groupId: "g",
  undo: "u1",
};
const all = [
  { id: "z", kind: "tag", name: "海", tagKind: "content", aliases: [] },
  { id: "g", kind: "tag", name: "旅", tagKind: "content", aliases: ["Trip"] },
  { id: "c", kind: "collection", name: "あとで読む" },
];
beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  admin = true;
  calls = [];
  state = {
    books: 16,
    seriesBooks: 14,
    revision: "rev",
    groups: [{ groupId: "g", attached: 5, auto: 2, held: 1, chapters: 0, revision: "seen" }],
    missing: [],
  };
  onEdit = () => Response.json(result);
  onUndo = () => Response.json({ books: 13, changed: 13, unchanged: 0 });
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(String(init.body)) : undefined });
    if (url.endsWith("/scan")) return Response.json({ admin });
    if (url.endsWith("/groups")) return Response.json(all);
    if (url.endsWith("/tag-kinds"))
      return Response.json([
        { id: "content", label: "内容" },
        { id: "character", label: "キャラクター" },
      ]);
    if (url.endsWith("/group-selection")) return Response.json(state);
    if (url.endsWith("/group-selection/edit")) return onEdit();
    if (url.endsWith("/group-selection/undo")) return onUndo();
    return new Response(null, { status: 404 });
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  clearSelection();
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});
const choose = (kind: "series" | "book", id: string, server = DEFAULT_SERVER) =>
  toggleSelection(selectionKey(server, kind, id));
const named = (label: string) =>
  [...root.querySelectorAll<HTMLButtonElement>("button, input, select")].find(
    (e) => e.getAttribute("aria-label") === label || e.textContent?.trim() === label,
  );
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label), label).toBeTruthy());
  named(label)?.click();
};
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const dialog = () => root.querySelector("dialog");
const search = (text: string) => {
  const input = dialog()?.querySelector("input") as HTMLInputElement;
  input.value = text;
  input.dispatchEvent(new Event("input", { bubbles: true }));
};
const open = async (kind = "タグ") => {
  render(<BulkGroups />, root);
  choose("series", "s");
  choose("book", "b1");
  choose("book", "b2");
  await click(`選んだ作品の${kind}`);
  await says("対象は 16 冊");
};
const edits = () => calls.filter((c) => c.url.endsWith("/edit")).map((c) => c.body);

it("shows a viewer the count but no actions", async () => {
  admin = false;
  render(<BulkGroups />, root);
  choose("book", "b1");
  await says("1 件を選択中");
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/scan"))).toBe(true));
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(named("選んだ作品のタグ")).toBeUndefined();
  expect(named("選んだ作品のコレクション")).toBeUndefined();
});

it("says what will change, then what did, and takes it back", async () => {
  await open();
  // A volume that is also inside a chosen series is one volume.
  expect(dialog()?.textContent).toContain("シリーズ 1 件の中の 14 冊と、巻 2 冊");
  expect(dialog()?.textContent).toContain("16 冊中 5 冊");
  // What is attached to some of the works comes first.
  expect(dialog()?.querySelector(".bulk-name")?.textContent).toContain("旅");
  await click("内容のタグ「旅」を付ける");
  await says("「旅」を 11 冊に付けます。");
  await says("自動で付いている 2 冊（役割を確認中の 1 冊を含む）は、手で付けた扱いに変わります");
  // Enter pressed once more does not make the change.
  expect(document.activeElement?.tagName).toBe("P");
  expect(edits()).toEqual([]);
  await click("11 冊に付ける");
  await says("「旅」を 11 冊に付けました。自動で付いていた 2 冊も、手で付けた扱いにしました。");
  expect(dialog()).toBeNull();
  expect(document.activeElement).toBe(named("選んだ作品のタグ"));
  expect(edits()).toEqual([
    {
      items: [
        { kind: "series", id: "s" },
        { kind: "book", id: "b1" },
        { kind: "book", id: "b2" },
      ],
      revision: "rev",
      action: "add",
      groupId: "g",
      seen: { name: "旅", tagKind: "content", revision: "seen" },
      includeHeld: false,
    },
  ]);
  named("元に戻す")?.focus();
  await click("元に戻す");
  await says("「旅」の変更を元に戻しました（13 冊）。");
  expect(calls.at(-1)?.body ?? calls.find((c) => c.url.endsWith("/undo"))?.body).toEqual({
    undo: "u1",
  });
  expect(named("元に戻す")).toBeUndefined();
  expect(document.activeElement).toBe(named("結果を閉じる"));
  await says("3 件を選択中");
});

it("removes held tags only when asked to", async () => {
  await open();
  await click("内容のタグ「旅」を外す");
  await says("「旅」を 4 冊から外します。");
  const held = dialog()?.querySelector("input[type=checkbox]") as HTMLInputElement;
  expect(held.checked).toBe(false);
  held.click();
  await says("「旅」を 5 冊から外します。");
  // Going back forgets the answer.
  await click("戻る");
  await vi.waitFor(() => expect(document.activeElement).toBe(named("内容のタグ「旅」を外す")));
  await click("内容のタグ「旅」を外す");
  onEdit = () => Response.json({ ...result, changed: 4, confirmed: 0, unchanged: 11, held: 1 });
  await click("4 冊から外す");
  await says("「旅」を 4 冊から外しました。役割を確認中の 1 冊には残しています。");
  expect(edits()[0]).toMatchObject({ action: "remove", includeHeld: false });
});

it("does not remove anything while only held tags are attached", async () => {
  state.groups = [{ groupId: "g", attached: 2, auto: 2, held: 2, chapters: 0, revision: "seen" }];
  await open();
  await click("内容のタグ「旅」を外す");
  await says("役割を確認中の 2 冊だけです");
  expect(named("0 冊から外す")?.disabled).toBe(true);
  dialog()?.querySelector<HTMLInputElement>("input[type=checkbox]")?.click();
  await vi.waitFor(() => expect(named("2 冊から外す")?.disabled).toBe(false));
});

it("finds by alias and offers a new tag only when the name is free", async () => {
  await open();
  search("ＴＲＩＰ");
  await says("別名: Trip");
  expect(dialog()?.querySelectorAll("li").length).toBe(1);
  expect(dialog()?.textContent).toContain("同じ名前か別名のタグがあります");
  search("森");
  await click("「森」を新しく作る…");
  await says("新しいタグを作ります。「森」を 16 冊に付けます。");
  onEdit = () =>
    Response.json({ ...result, changed: 16, confirmed: 0, unchanged: 0, created: true });
  await click("16 冊に付ける");
  await says("「森」を 16 冊に付けました。");
  expect(edits()[0].new).toEqual({ kind: "tag", name: "森", tagKind: "content" });
});

it("puts works into a collection", async () => {
  await open("コレクション");
  await click("コレクション「あとで読む」に入れる");
  await says("選んだ順で入ります");
  await click("16 冊に入れる");
  await says("「あとで読む」に 11 冊を入れました。");
  // Nothing had it, and that is what is confirmed.
  expect(edits()[0].seen).toEqual({ name: "あとで読む", revision: "" });
});

it("says that nothing changed when the works changed meanwhile", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  onEdit = () => new Response(null, { status: 409 });
  await click("11 冊に付ける");
  await says("「旅」の付き方・名前・種類が変わりました。何も変えていません。");
  expect(named("元に戻す")).toBeUndefined();
  await says("3 件を選択中");
});

it("looks up how far it got when the answer is lost", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  onEdit = () => {
    state.groups = [
      { groupId: "g", attached: 16, auto: 0, held: 0, chapters: 0, revision: "seen" },
    ];
    throw new TypeError("network");
  };
  await click("11 冊に付ける");
  await says(
    "全部か、全くなしのどちらかです。今は、対象 16 冊のうち 16 冊に「旅」が付いています。",
  );
});

it("keeps the button to undo only while undoing may still work", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => new Response(null, { status: 503 });
  await click("元に戻す");
  await says("元に戻せたか分かりません");
  expect(named("元に戻す")).toBeTruthy();
  onUndo = () => new Response(null, { status: 409 });
  await click("元に戻す");
  await says("今の状態と合わないため、元に戻せません。何も変えていません。");
  expect(named("元に戻す")).toBeUndefined();
});

it("tells how many volumes an undo left alone", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => Response.json({ books: 13, changed: 12, unchanged: 1 });
  await click("元に戻す");
  await says(
    "元に戻しました（12 冊）。1 冊は、後から変更されたか見つからないため、今のままにしました。",
  );
  expect(named("元に戻す")).toBeUndefined();
  // Not one of them.
  await click("選んだ作品のタグ");
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => Response.json({ books: 13, changed: 0, unchanged: 13 });
  await click("元に戻す");
  await says("「旅」の変更は元に戻しませんでした。13 冊は、後から変更された");
});

it("does not blame a later change when the record of changes is lost", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => new Response(null, { status: 410 });
  await click("元に戻す");
  await says("確かめる記録が失われたため、元に戻せません。何も変えていません。");
  expect(root.textContent).not.toContain("後から変更されたか見つからない");
  expect(named("元に戻す")).toBeUndefined();
});

it("does not claim that nothing changed after a failure in the server", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  onEdit = () => new Response(null, { status: 502 });
  await click("11 冊に付ける");
  await says("結果を受け取れませんでした");
  await says("16 冊のうち 5 冊に「旅」");
  expect(root.textContent).not.toContain("何も変えていません");
});

it("says that a name is in use by now", async () => {
  await open();
  search("森");
  await click("「森」を新しく作る…");
  onEdit = () => new Response(null, { status: 409 });
  await click("16 冊に付ける");
  await says("「森」が名前か別名として既に使われているか");
});

it("knows a name in use however it is spaced", async () => {
  await open();
  search(" Ｔｒｉｐ\u3000");
  await says("同じ名前か別名のタグがあります");
});

it("takes works that are gone out of the choice", async () => {
  state.missing = [{ kind: "book", id: "b2" }];
  await open();
  expect(named("内容のタグ「旅」を付ける")).toBeUndefined();
  state = { ...state, missing: [] };
  await click("その 1 件を選択から外す");
  await says("2 件を選択中");
  await vi.waitFor(() => expect(named("内容のタグ「旅」を付ける")).toBeTruthy());
});

it("changes one server at a time", async () => {
  const other = { ...DEFAULT_SERVER, id: "other", name: "別の棚", baseUrl: "http://other.example" };
  saveServers([DEFAULT_SERVER, other]);
  render(<BulkGroups />, root);
  choose("book", "b1");
  choose("book", "x", other);
  choose("book", "y", other);
  await click("選んだ作品のタグ");
  await click("「別の棚」の 2 件だけを残す");
  await says("2 件を選択中");
  await says("対象は 16 冊");
  expect(calls.find((c) => c.url.endsWith("/group-selection"))?.url).toContain("other.example");
});

it("does not ask for more works than the server takes", async () => {
  render(<BulkGroups />, root);
  for (let i = 0; i < 1001; i++) choose("book", `b${i}`);
  await click("選んだ作品のタグ");
  await says("一度に選べるのは 1,000 件までです（今は 1,001 件）");
  expect(calls.some((c) => c.url.endsWith("/group-selection"))).toBe(false);
});

it("steps back with Esc: question, dialog, choice, result", async () => {
  await open();
  const cancel = () => dialog()?.dispatchEvent(new Event("cancel", { cancelable: true }));
  await click("内容のタグ「旅」を付ける");
  await says("「旅」を 11 冊に付けます。");
  cancel();
  await vi.waitFor(() => expect(document.activeElement).toBe(named("内容のタグ「旅」を付ける")));
  cancel();
  await vi.waitFor(() => expect(dialog()).toBeNull());
  expect(document.activeElement).toBe(named("選んだ作品のタグ"));
  await click("選んだ作品のタグ");
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  await says("付けました");
  const esc = () =>
    document.body.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
    );
  esc();
  await vi.waitFor(() => expect(root.textContent).not.toContain("件を選択中"));
  // The result and its way back are still there.
  expect(named("元に戻す")).toBeTruthy();
  esc();
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
});

it("forgets the result when the server's access changes", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  await says("付けました");
  saveServers([{ ...DEFAULT_SERVER, token: "changed" }]);
  await vi.waitFor(() => expect(named("元に戻す")).toBeUndefined());
});

it("closes the dialog when the browser goes back", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await says("「旅」を 11 冊に付けます。");
  dispatchEvent(new PopStateEvent("popstate"));
  await vi.waitFor(() => expect(dialog()).toBeNull());
  await says("3 件を選択中");
  expect(edits()).toEqual([]);
  // It opens at its start again.
  await click("選んだ作品のタグ");
  await vi.waitFor(() => expect(named("内容のタグ「旅」を付ける")).toBeTruthy());
});

it("does not say that nothing changed when the lost change may have been the one", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  // The server goes on after the answer was given up, and is done after the next look.
  onEdit = () => new Response(null, { status: 504 });
  await click("11 冊に付ける");
  await says("16 冊のうち 5 冊に「旅」");
  await click("選んだ作品のタグ");
  await click("内容のタグ「旅」を付ける");
  onEdit = () => new Response(null, { status: 409 });
  await click("11 冊に付ける");
  await says("今回は何も変えていません。");
  await says("返事が途切れた前の操作で、もう変わっているかもしれません。");
  // Another tag was not part of it.
  await click("選んだ作品のタグ");
  await click("内容のタグ「海」を付ける");
  await click("16 冊に付ける");
  await says("「海」の付き方・名前・種類が変わりました。何も変えていません。");
  // Known again after an answer.
  onEdit = () => Response.json(result);
  for (const refused of [false, true]) {
    if (refused) onEdit = () => new Response(null, { status: 409 });
    await click("選んだ作品のタグ");
    await click("内容のタグ「旅」を付ける");
    await click("11 冊に付ける");
    await says(refused ? "種類が変わりました。何も変えていません。" : "付けました");
  }
});

it("does not say that nothing changed when a lost undo may have been done", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => new Response(null, { status: 504 });
  await click("元に戻す");
  await says("元に戻せたか分かりません");
  onUndo = () => new Response(null, { status: 403 });
  await click("元に戻す");
  await says("元に戻すには管理者トークンが必要です。今回は何も変えていません。返事が途切れた前の");
});

const move = () => saveServers([{ ...DEFAULT_SERVER, baseUrl: "https://moved.example" }]);

it("names the connection to look at when it changed before an undo was answered", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  await click("11 冊に付ける");
  onUndo = () => {
    move();
    return new Response(null, { status: 503 });
  };
  await click("元に戻す");
  await says("接続先が変わったため、元に戻せたか分かりません。前の接続先で確かめてください。");
  expect(named("元に戻す")).toBeUndefined();
  expect(calls.filter((c) => c.url.includes("moved.example") && c.url.endsWith("/undo"))).toEqual(
    [],
  );
});

it("names the connection to look at when it changed before a change was answered", async () => {
  await open();
  await click("内容のタグ「旅」を付ける");
  onEdit = () => {
    move();
    state.books = -1; // the old connection does not answer either
    throw new TypeError("network");
  };
  const fetched = fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (state.books < 0) throw new TypeError("network");
    return fetched(url, init);
  });
  await click("11 冊に付ける");
  await says("接続先が変わったため、前の接続先で確かめてください。");
  expect(root.textContent).not.toContain("つながったら");
});
