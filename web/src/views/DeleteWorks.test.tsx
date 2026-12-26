import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { TrashOperation, TrashPreview } from "../api/types";
import { useBookChanges } from "../groupChanges";
import { href, type Route } from "../router";
import { clearSelection, selectionKey, toggleSelection } from "../selection";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { offered } from "../shortcuts";
import { pace } from "../trash";
import { BulkGroups } from "./BulkGroups";
import { ShortcutHelp } from "./ShortcutHelp";

// All names are invented.
const root = document.createElement("div");
const BATCH = "0123456789abcdef0123456789abcdef";
const usual = { ...pace };
let canDelete: boolean | undefined;
let narrow: boolean;
let preview: TrashPreview;
// biome-ignore lint/suspicious/noExplicitAny: request bodies of several shapes
let calls: { url: string; body?: any }[];
let onPreview: () => Response | Promise<Response>;
let onDelete: () => Response | Promise<Response>;
let onLook: () => Response;
let onRestore: () => Response;
let reloads: number;

const operation = (more: Partial<TrashOperation> = {}): TrashOperation => ({
  batch: BATCH,
  restore: false,
  running: false,
  total: preview.books,
  done: preview.books,
  failed: [],
  stopped: "",
  ...more,
});
const answer = (more?: Partial<TrashOperation>) => Response.json(operation(more));
const refuse = (code: string, error: string) => Response.json({ code, error }, { status: 409 });

beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  Object.assign(pace, { poll: 5, again: 5, settle: 5 });
  offered.clear();
  canDelete = true;
  narrow = false;
  calls = [];
  preview = {
    batch: BATCH,
    revision: "rev",
    books: 2,
    series: 2,
    missing: [],
    folderless: false,
    hidden: 0,
    size: 1_234_000_000,
    titles: ["架空の巻 1", "架空の巻 2"],
    reading: 1,
    elsewhere: 0,
    limit: 100,
    left: 300,
    inTrash: 0,
    totalLimit: 1000,
    blocked: "",
  };
  onPreview = () => Response.json(preview);
  onDelete = () => answer();
  onLook = () => answer();
  onRestore = () => answer({ restore: true });
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: narrow && query.includes("max-width"),
  }));
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(String(init.body)) : undefined });
    if (url.endsWith("/scan")) return Response.json({ admin: true, canDelete });
    if (url.endsWith("/trash/preview")) return onPreview();
    if (url.endsWith("/trash/restore")) return onRestore();
    if (url.includes("/trash/operations/")) return onLook();
    if (url.endsWith("/trash")) return onDelete();
    return new Response(null, { status: 404 });
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  clearSelection();
  Object.assign(pace, usual);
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
const DELETE = "選んだ作品をゴミ箱へ移す";
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label)?.disabled, label).toBe(false));
  named(label)?.click();
};
const says = (text: string) => vi.waitFor(() => expect(root.textContent).toContain(text));
const press = (key: string, init: KeyboardEventInit = {}, target: EventTarget = document.body) => {
  const e = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  target.dispatchEvent(e);
  return e;
};
const wait = () => new Promise((resolve) => setTimeout(resolve, 40));
const asked = (end: string) => calls.filter((c) => c.url.endsWith(end));
const ready = async (route?: Route) => {
  show(route);
  choose("series", "s");
  choose("book", "b");
  await vi.waitFor(() => expect(named(narrow ? "ほかの操作" : DELETE)).toBeTruthy());
};
const YES = "2 冊をゴミ箱へ移す";
const items = [
  { kind: "series", id: "s" },
  { kind: "book", id: "b" },
];

it("asks, moves the choice, reloads the lists and puts it back", async () => {
  await ready();
  const actions = [...root.querySelectorAll(".selection-actions button")].map((b) => b.textContent);
  expect(actions).toEqual(["タグ", "コレクション", "隠す", "削除…"]);
  named(DELETE)?.focus();
  await click(DELETE);
  await says("2 冊をゴミ箱へ移しますか？");
  for (const text of [
    "Komga からも消えます",
    "まだ自動では消えません",
    "空き容量も増えません",
    "2 シリーズ、合計 1.2 GB",
    "読みかけの本が 1 冊",
    "架空の巻 2",
  ])
    expect(root.textContent).toContain(text);
  // Nothing about a date on which books go away, nor about the room while there is a lot.
  expect(root.querySelector("dialog")?.textContent).not.toMatch(/30|残り|ほか|隠した/);
  expect(document.activeElement?.textContent).toBe("やめる");
  expect(asked("/trash").length).toBe(0);
  await click(YES);
  await says("2 冊をゴミ箱へ移しました。");
  expect(asked("/trash/preview").map((c) => c.body)).toEqual([{ items }]);
  expect(asked("/trash").map((c) => c.body)).toEqual([{ items, revision: "rev", batch: BATCH }]);
  expect(calls.some((c) => c.url.includes("/hidden"))).toBe(false);
  expect(root.textContent).not.toContain("件を選択中");
  expect(reloads).toBe(1);
  await click("元に戻す");
  await says("2 冊を戻しました。");
  expect(asked("/trash/restore").map((c) => c.body)).toEqual([{ batch: BATCH }]);
  expect(named("元に戻す")).toBeUndefined();
  expect(reloads).toBe(2);
});

it.each([undefined, false])("changes nothing where nothing can be deleted (%s)", async (value) => {
  canDelete = value;
  show();
  choose("book", "b");
  await vi.waitFor(() => expect(named("選んだ作品を隠す")).toBeTruthy());
  await wait();
  const actions = [...root.querySelectorAll(".selection-actions button")].map((b) => b.textContent);
  expect(actions).toEqual(["タグ", "コレクション", "隠す"]);
  expect(root.querySelector(".selection-delete")).toBeNull();
  for (const key of ["Delete", "d", "D"]) expect(press(key).defaultPrevented).toBe(false);
  expect(calls.some((c) => c.url.includes("/trash"))).toBe(false);
  press("/", { ctrlKey: true });
  await vi.waitFor(() => expect(root.querySelector(".shortcut-help")).toBeTruthy());
  expect(root.querySelector('[data-shortcut="deleteSelection"]')).toBeNull();
});

it("is in the list of keys once a server can do it", async () => {
  await ready();
  press("/", { ctrlKey: true });
  await vi.waitFor(() =>
    expect(root.querySelector('[data-shortcut="deleteSelection"] dt')?.textContent).toBe(
      "Delete / D",
    ),
  );
});

it.each<[Route, boolean]>([
  [{ name: "home" }, true],
  [{ name: "home", params: { q: "a" } }, true],
  [{ name: "manga" }, true],
  [{ name: "series", serverId: "self", seriesId: "s" }, true],
  [{ name: "tags" }, false],
  [{ name: "settings" }, false],
  [{ name: "admin" }, false],
  [{ name: "book", serverId: "self", bookId: "b" }, false],
  [{ name: "reader", serverId: "self", bookId: "b" }, false],
])("can be done on %j: %s", async (route, can) => {
  show(route);
  choose("book", "b");
  await vi.waitFor(() => expect(asked("/scan").length).toBe(1));
  await wait();
  expect(!!named(DELETE)).toBe(can);
  expect(press("Delete").defaultPrevented).toBe(can);
  if (can) await says("ゴミ箱へ移しますか？");
  else {
    await wait();
    expect(calls.some((c) => c.url.includes("/trash"))).toBe(false);
  }
});

it("takes Delete and D only as keys of their own", async () => {
  await ready();
  const field = root.querySelector("input") as HTMLInputElement;
  for (const key of ["Delete", "d"]) {
    press(key, {}, field);
    for (const with_ of ["shiftKey", "ctrlKey", "altKey", "metaKey", "repeat"])
      press(key, { [with_]: true });
  }
  localStorage.setItem("mmv.characterKeys", "false");
  expect(press("d").defaultPrevented).toBe(false);
  await wait();
  expect(asked("/trash/preview").length).toBe(0);
  // It is no character.
  expect(press("Delete").defaultPrevented).toBe(true);
  await says("ゴミ箱へ移しますか？");
  localStorage.removeItem("mmv.characterKeys");
  await click("やめる");
  await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  press("D");
  await says("ゴミ箱へ移しますか？");
  expect(asked("/trash").length).toBe(0);
  await says("2 件を選択中");
});

it("is behind another button on a narrow screen", async () => {
  narrow = true;
  await ready();
  expect(named(DELETE)).toBeUndefined();
  await click("ほかの操作");
  await vi.waitFor(() => expect(named(DELETE)).toBeTruthy());
  // Esc closes that first, and keeps the choice.
  press("Escape");
  await vi.waitFor(() => expect(named(DELETE)).toBeUndefined());
  await says("2 件を選択中");
  await click("ほかの操作");
  await click(DELETE);
  await says("ゴミ箱へ移しますか？");
});

it("does nothing for a key that is still held", async () => {
  await ready();
  press("Delete");
  await vi.waitFor(() => expect(named(YES)).toBeTruthy());
  const yes = named(YES) as HTMLButtonElement;
  await vi.waitFor(() => expect(yes.disabled).toBe(false));
  for (const key of ["Enter", " "]) {
    expect(press(key, { repeat: true }, yes).defaultPrevented).toBe(true);
    expect(press(key, {}, yes).defaultPrevented).toBe(false);
  }
  expect(asked("/trash").length).toBe(0);
});

it("runs once however often it is pressed", async () => {
  await ready();
  press("Delete");
  press("Delete");
  await vi.waitFor(() => expect(named(YES)).toBeTruthy());
  let done = () => {};
  onDelete = () =>
    new Promise((resolve) => {
      done = () => resolve(answer());
    });
  const yes = named(YES);
  await vi.waitFor(() => expect(yes?.disabled).toBe(false));
  yes?.click();
  yes?.click();
  await says("ゴミ箱へ移しています…");
  press("Delete");
  await click(DELETE);
  await wait();
  expect(asked("/trash/preview").length).toBe(1);
  expect(asked("/trash").length).toBe(1);
  done();
  await says("2 冊をゴミ箱へ移しました。");
});

it.each([
  [19, false, false],
  [20, false, true],
  [1, true, true],
])("wants the number of %i volumes, without a folder %s: %s", async (books, folderless, types) => {
  preview = { ...preview, books, folderless };
  await ready();
  press("Delete");
  await says(`${books} 冊をゴミ箱へ移しますか？`);
  expect(root.textContent?.includes("フォルダーに入っていない")).toBe(folderless);
  expect(root.textContent?.includes(`ほか ${books - 2} 冊`)).toBe(books > 2);
  const yes = named(`${books} 冊をゴミ箱へ移す`) as HTMLButtonElement;
  const field = root.querySelector<HTMLInputElement>("dialog input");
  expect(!!field).toBe(types);
  await wait();
  expect(yes.disabled).toBe(types);
  if (!field) return;
  const type = (text: string) => {
    field.value = text;
    field.dispatchEvent(new Event("input", { bubbles: true }));
  };
  type(`${books}1`);
  await wait();
  expect(yes.disabled).toBe(true);
  type(String(books).replace(/\d/g, (d) => String.fromCharCode(d.charCodeAt(0) + 0xfee0)));
  await vi.waitFor(() => expect(yes.disabled).toBe(false));
});

it("tells how many hidden volumes stay", async () => {
  preview.hidden = 3;
  await ready();
  press("Delete");
  await says("隠した巻が 3 冊あり、移しません。");
  expect(root.querySelector("#delete-what")?.textContent).toContain("隠した巻");
});

it("tells how much room is left when there is little", async () => {
  preview.inTrash = 899;
  await ready();
  press("Delete");
  await says("ゴミ箱の残りは 99 冊になります。");
});

it.each<[string, Partial<TrashPreview>, string]>([
  ["blocked", { blocked: "削除の係が止まっています" }, "削除の係が止まっています。"],
  ["elsewhere", { elsewhere: 1 }, "1 冊は、削除できない置き場にあります"],
  ["one at a time", { limit: 1 }, "一度に削除できるのは 1 冊までです"],
  ["full", { inTrash: 1000, left: 0 }, "ゴミ箱がいっぱいです（1,000 冊）"],
  ["day", { left: 0 }, "24時間に移せる冊数に達しています"],
  ["nearly", { left: 1 }, "あと 1 冊です"],
])("says why nothing can be deleted: %s", async (_, change, text) => {
  Object.assign(preview, change);
  await ready();
  press("Delete");
  await says(text);
  await says("今回は何も削除していません。");
  expect(root.querySelector("dialog")).toBeNull();
  await says("2 件を選択中");
});

it("tells how far it is, and what stayed", async () => {
  const running = { running: true, total: 12, done: 3 };
  onDelete = () => answer(running);
  onLook = () => answer({ ...running, done: 5 });
  await ready();
  press("Delete");
  await click(YES);
  await says("ゴミ箱へ移しています… 5 / 12 冊");
  preview.missing = [{ kind: "series", id: "s" }];
  onLook = () =>
    answer({
      total: 12,
      done: 7,
      failed: [
        { title: "架空の巻 8", reason: "ファイルが変わっています" },
        { title: "架空の巻 9", reason: "空きがありません" },
      ],
      stopped: "空きがありません",
    });
  await says("12 冊中 7 冊をゴミ箱へ移しました。残り 5 冊は移せませんでした。空きがありません。");
  await says("「架空の巻 8」: ファイルが変わっています。");
  expect(root.textContent).not.toContain("架空の巻 9");
  // What is left can be tried again.
  await says("1 件を選択中");
  expect(reloads).toBe(1);
  await click("元に戻す");
  await vi.waitFor(() => expect(asked("/trash/restore").length).toBe(1));
});

it("finds the end when the answer is lost", async () => {
  let looks = 0;
  onDelete = () => {
    throw new TypeError("network");
  };
  onLook = () => {
    if (++looks < 3) throw new TypeError("network");
    return answer();
  };
  await ready();
  press("Delete");
  await click(YES);
  await says("2 冊をゴミ箱へ移しました。");
  expect(asked("/trash").length).toBe(1);
});

it("does not say for sure that nothing was moved when the server never heard of it", async () => {
  onDelete = () => {
    throw new TypeError("network");
  };
  onLook = () => new Response(null, { status: 404 });
  await ready();
  press("Delete");
  await click(YES);
  await says(
    "移していないようです。後から移ることがあるので、一覧から消えたら、管理の「ゴミ箱」を見てください。",
  );
  expect(root.textContent).not.toContain("何も移していません");
  expect(calls.filter((c) => c.url.includes("/operations/")).length).toBe(2);
  expect(named("元に戻す")).toBeUndefined();
  await says("2 件を選択中");
});

it("does not claim to know the end while the server is away", async () => {
  onDelete = onLook = () => new Response(null, { status: 502 });
  await ready();
  press("Delete");
  await click(YES);
  await says("移せたか分かりません。つながったら、管理の「ゴミ箱」で確かめてください。");
  expect(reloads).toBe(1);
});

it("tells what is in the trash after the server was started anew", async () => {
  onDelete = () => answer({ running: true, total: 9, done: 1 });
  onLook = () => answer({ total: 0, done: 4, stopped: "この操作の途中経過は残っていません" });
  await ready();
  press("Delete");
  await click(YES);
  await says("この操作の途中経過は残っていません。今、4 冊がゴミ箱にあります。");
  expect(root.textContent).not.toContain("残りは移していません");
  expect(named("元に戻す")).toBeTruthy();
});

it("starts over when the works changed after the question", async () => {
  onDelete = () => Response.json({ error: "changed" }, { status: 409 });
  await ready();
  press("Delete");
  await click(YES);
  await says("一覧が変わりました。もう一度選んでください。今回は何も削除していません。");
  expect(root.textContent).not.toContain("件を選択中");
});

it("says what the server says when it is at something else", async () => {
  onDelete = () => refuse("scan", "走査か取り込みが動いています");
  await ready();
  press("Delete");
  await click(YES);
  await says("走査か取り込みが動いています。今回は何も削除していません。");
  await says("2 件を選択中");
});

it("does not say that nothing was deleted when the same request came before", async () => {
  onDelete = () => refuse("used", "この削除の要求は、前に届いています");
  await ready();
  press("Delete");
  await click(YES);
  await says("この削除の要求は、前に届いています。");
  expect(root.textContent).not.toContain("何も削除していません");
});

it("takes no second tap for an answer", async () => {
  pace.settle = 150;
  await ready();
  press("Delete");
  await vi.waitFor(() => expect(named(YES)).toBeTruthy());
  const yes = named(YES) as HTMLButtonElement;
  expect(yes.disabled).toBe(true);
  yes.click();
  // Not where the button that asked was, and the way out is open at once.
  const choices = [...root.querySelectorAll<HTMLButtonElement>(".bulk-choices button")];
  expect(choices.map((b) => b.textContent)).toEqual([YES, "やめる"]);
  expect(choices[1]?.disabled).toBe(false);
  expect(document.activeElement).toBe(choices[1]);
  // Whoever goes on tapping has not read it yet.
  for (let i = 0; i < 6; i++) {
    await wait();
    yes.dispatchEvent(new Event("pointerdown", { bubbles: true }));
    yes.click();
  }
  expect(yes.disabled).toBe(true);
  expect(asked("/trash").length).toBe(0);
  await click(YES);
  await says("2 冊をゴミ箱へ移しました。");
  expect(asked("/trash").length).toBe(1);
});

it.each(["hidden", "trash"] as const)("leaves the screen of %s works free", async (focus) => {
  const away: Route = { name: "admin", server: "self", focus };
  await ready();
  show(away);
  await vi.waitFor(() => expect(root.textContent).not.toContain("件を選択中"));
  expect(root.querySelector(".selection-bar")).toBeNull();
  // Esc is not about what is not shown, and the choice is there again on the lists.
  press("Escape");
  await wait();
  show();
  await says("2 件を選択中");
  // What a deletion did, and the way back, stay.
  press("Delete");
  await click(YES);
  await says("2 冊をゴミ箱へ移しました。");
  choose("book", "c");
  await says("1 件を選択中");
  press("Delete");
  onDelete = () => answer({ done: 1, failed: [{ title: "架空の巻 1", reason: "使用中です" }] });
  await click(YES);
  await says("1 冊は移せませんでした。");
  show(away);
  await vi.waitFor(() => expect(root.textContent).not.toContain("件を選択中"));
  await says("1 冊は移せませんでした。");
  expect(root.querySelector(".selection-bar")).toBeTruthy();
  await click("元に戻す");
  await says("2 冊を戻しました。");
});

it("takes works that are gone out of the choice", async () => {
  preview.missing = [{ kind: "book", id: "b" }];
  await ready();
  press("Delete");
  await says("選んだ作品のうち 1 件は、もう一覧にないため選択から外しました。");
  await says("1 件を選択中");
  expect(root.querySelector("dialog")).toBeNull();
});

it("moves nothing if the choice, the screen or the connection changed since the question", async () => {
  const copy = { ...DEFAULT_SERVER, token: "another-token-0123" };
  const changes: [string, () => void][] = [
    ["選択", () => choose("book", "c")],
    ["画面", () => show({ name: "settings" })],
    ["接続先", () => saveServers([copy])],
  ];
  for (const [what, change] of changes) {
    saveServers([DEFAULT_SERVER]);
    clearSelection();
    await ready();
    let done = () => {};
    onPreview = () =>
      new Promise((resolve) => {
        done = () => resolve(Response.json(preview));
      });
    press("Delete");
    await vi.waitFor(() => expect(asked("/trash/preview").length).toBeGreaterThan(0));
    await wait();
    change();
    await wait();
    done();
    await wait();
    expect(root.querySelector("dialog"), what).toBeNull();
    expect(asked("/trash").length, what).toBe(0);
    calls = [];
    render(null, root);
  }
});

it("closes the question with Back", async () => {
  await ready();
  press("Delete");
  await says("ゴミ箱へ移しますか？");
  history.replaceState(null, "", href({ name: "manga" }));
  dispatchEvent(new PopStateEvent("popstate"));
  await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  expect(asked("/trash").length).toBe(0);
});

it("keeps the button to undo while undoing may still work", async () => {
  await ready();
  press("Delete");
  await click(YES);
  onRestore = () => new Response(null, { status: 503 });
  await click("元に戻す");
  await says("戻せたか分かりません");
  onRestore = () => refuse("gone", "もうゴミ箱にありません");
  await click("元に戻す");
  await says("もうゴミ箱にはありません。");
  expect(named("元に戻す")).toBeUndefined();
});
