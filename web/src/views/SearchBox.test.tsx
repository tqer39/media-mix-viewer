import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { SearchSuggestion } from "../api/types";
import { parseRoute } from "../router";
import { refreshServers, type ServerConfig, saveServers } from "../servers";
import { FilterBar, filterFromParams } from "./Search";
import { mergeSuggestions } from "./SearchBox";
import { fold, matchIn } from "./searchMatch";

// All names are invented.
const one: ServerConfig = { id: "self", name: "一号", baseUrl: "https://one.test", token: "" };
const two: ServerConfig = { id: "srv-2", name: "二号", baseUrl: "https://two.test", token: "" };
const root = document.createElement("div");
let asked: URL[] = [];

const found: SearchSuggestion[] = [
  { kind: "series", name: "ゴブリン食堂", books: 5, seriesId: "s1" },
  { kind: "title", name: "五月のゴーグル", books: 1, seriesId: "s2", bookId: "b1" },
  { kind: "author", name: "ゴトウ", books: 3 },
  { kind: "tag", name: "ゴハン", books: 4, tagId: "t1" },
  { kind: "publisher", name: "ゴム出版", books: 2 },
];

/** Answers per path ending; anything else is an empty list. */
function serve(answer: (url: URL, init?: RequestInit) => unknown) {
  vi.stubGlobal("fetch", async (input: string, init?: RequestInit) => {
    const url = new URL(input);
    asked.push(url);
    const body = await answer(url, init);
    return body instanceof Response ? body : Response.json(body ?? []);
  });
}
const suggesting = (url: URL) => url.pathname.endsWith("/search-suggestions");
const field = () => root.querySelector("input[type=search]") as HTMLInputElement;
const options = () => [...root.querySelectorAll<HTMLElement>("[role=option]")];
const selected = () => root.querySelector("[aria-selected=true] .name")?.textContent;
const type = (value: string, init?: InputEventInit) => {
  field().focus();
  field().value = value;
  field().dispatchEvent(new InputEvent("input", { bubbles: true, ...init }));
};
/** Returns true when the browser would go on with the key. */
const press = (key: string, init: KeyboardEventInit = {}) =>
  field().dispatchEvent(
    new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init }),
  );
const shows = (n: number) => vi.waitFor(() => expect(options()).toHaveLength(n));
const settle = (ms = 0) => new Promise((r) => setTimeout(r, ms));
const show = (servers = [one], params: Record<string, string> = {}) =>
  render(<FilterBar servers={servers} params={params} />, root);

beforeEach(() => {
  asked = [];
  document.body.append(root);
  saveServers([one, two]);
  serve((url) => suggesting(url) && found);
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
  refreshServers();
  location.hash = "";
});

it("suggests names with their kind and number of books, marking the match", async () => {
  show();
  type("ご");
  await shows(5);
  expect(options().map((o) => o.textContent)).toEqual([
    "シリーズゴブリン食堂5 冊",
    "題名五月のゴーグル",
    "作者ゴトウ3 冊",
    "タグゴハン4 冊",
    "出版社ゴム出版2 冊",
  ]);
  expect(options()[1]?.querySelector("mark")?.textContent).toBe("ゴ");
  expect(field().getAttribute("aria-expanded")).toBe("true");
  expect(root.querySelector("[role=listbox]")?.id).toBe(field().getAttribute("aria-controls"));
  expect(selected()).toBeUndefined();
});

it("asks once after a pause, for the last text and target", async () => {
  show();
  for (const text of ["ゴ", "ゴブ", "ゴブリン"]) type(text);
  await shows(5);
  expect(asked.map((u) => u.searchParams.get("q"))).toEqual(["ゴブリン"]);
  type(" ");
  await shows(0);
  type("ゴ".repeat(201));
  await settle(150);
  expect(asked).toHaveLength(1);
});

it("drops an answer that a later text has overtaken", async () => {
  const waiting = new Map<string, (v: unknown) => void>();
  let aborted = 0;
  serve((url, init) => {
    init?.signal?.addEventListener("abort", () => aborted++);
    return new Promise((done) => waiting.set(url.searchParams.get("q") ?? "", done));
  });
  show();
  type("ゴ");
  await vi.waitFor(() => expect(waiting.has("ゴ")).toBe(true));
  type("ゴム");
  await vi.waitFor(() => expect(waiting.has("ゴム")).toBe(true));
  waiting.get("ゴム")?.([found[4]]);
  await shows(1);
  waiting.get("ゴ")?.(found);
  await settle(20);
  expect(options()).toHaveLength(1);
  expect(aborted).toBe(1);
});

it("chooses with the arrows and opens pages with Enter", async () => {
  show();
  type("ゴ");
  await shows(5);
  expect(press("ArrowDown")).toBe(false);
  await vi.waitFor(() => expect(selected()).toBe("ゴブリン食堂"));
  expect(field().getAttribute("aria-activedescendant")).toBe(options()[0]?.id);
  press("ArrowUp");
  await vi.waitFor(() => expect(selected()).toBeUndefined());
  press("ArrowUp");
  await vi.waitFor(() => expect(selected()).toBe("ゴム出版"));
  press("ArrowDown");
  await vi.waitFor(() => expect(selected()).toBeUndefined());
  press("ArrowDown");
  await vi.waitFor(() => expect(selected()).toBe("ゴブリン食堂"));
  expect(press("Enter")).toBe(false);
  expect(location.hash).toBe("#/s/self/series/s1");
});

it("opens a title, and adds other names to the conditions in place of the text", async () => {
  const params = { size: "24", "page.self": "3", q: "前の語", target: "title", genre: "日常" };
  for (const [i, expected] of [
    [1, { name: "book", serverId: "self", bookId: "b1" }],
    [2, { name: "home", params: { size: "24", genre: "日常", author: "ゴトウ" } }],
    [3, { name: "home", params: { size: "24", genre: "日常", "group.self": "t1" } }],
    [4, { name: "home", params: { size: "24", genre: "日常", publisher: "ゴム出版" } }],
  ] as const) {
    location.hash = `#/?${new URLSearchParams(params)}`;
    show([one], params);
    type("ゴ");
    await shows(5);
    options()[i]?.click();
    expect(parseRoute(location.hash)).toEqual(expected);
    render(null, root);
  }
  // Choosing a name that is a condition already must not take it away.
  location.hash = "#/?author=%E3%82%B4%E3%83%88%E3%82%A6";
  show([one], { author: "ゴトウ" });
  type("ゴ");
  await shows(5);
  options()[2]?.click();
  expect(filterFromParams(parseRoute(location.hash) as never)).toEqual({});
  expect(parseRoute(location.hash)).toEqual({ name: "home", params: { author: "ゴトウ" } });
});

it("keeps an open shelf when a name is added to it", async () => {
  const params = { "shelf.self": "x", draft: "1", genre: "日常" };
  location.hash = `#/?${new URLSearchParams(params)}`;
  show([one], params);
  type("ゴ");
  await shows(5);
  options()[3]?.click();
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    params: { ...params, "group.self": "t1" },
  });
});

it("searches the text as before when nothing is chosen, and closes only the list on Esc", async () => {
  show();
  type("ゴ");
  await shows(5);
  press("ArrowDown");
  await vi.waitFor(() => expect(selected()).toBeTruthy());
  expect(press("Escape")).toBe(false);
  await shows(0);
  expect(field().value).toBe("ゴ");
  // Closed, Esc is the browser's again and the arrow opens the list.
  expect(press("Escape")).toBe(true);
  press("ArrowDown");
  await shows(5);
  expect(selected()).toBeUndefined();
  expect(press("Enter")).toBe(true);
  root.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
  expect(parseRoute(location.hash)).toEqual({ name: "home", params: { q: "ゴ" } });
  await settle(150);
  expect(options()).toHaveLength(0);
});

it("suggests during a conversion but leaves its keys alone", async () => {
  show();
  field().dispatchEvent(new CompositionEvent("compositionstart"));
  type("ごb", { isComposing: true });
  await shows(5);
  for (const key of ["ArrowDown", "ArrowUp", "Enter", "Escape"])
    expect(press(key, { isComposing: true, keyCode: 229 })).toBe(true);
  // Safari ends the composition before the Enter that confirmed it.
  field().dispatchEvent(new CompositionEvent("compositionend"));
  expect(press("Enter", { keyCode: 229 })).toBe(true);
  await settle(20);
  expect(selected()).toBeUndefined();
  expect(options()).toHaveLength(5);
  expect(location.hash).toBe("");
  press("ArrowDown");
  await vi.waitFor(() => expect(selected()).toBe("ゴブリン食堂"));
});

it("still searches when suggestions fail, and asks an older server only once", async () => {
  serve((url) => new Response("", { status: suggesting(url) ? 404 : 500 }));
  show();
  type("ゴ");
  await vi.waitFor(() => expect(asked).toHaveLength(1));
  type("ゴブ");
  await settle(150);
  expect(asked).toHaveLength(1);
  expect(root.querySelector(".suggestions")).toBeNull();
  expect(press("Enter")).toBe(true);
  root.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
  expect(parseRoute(location.hash)).toEqual({ name: "home", params: { q: "ゴブ" } });
});

it("suggests authors from an older server as before", async () => {
  serve((url) =>
    suggesting(url)
      ? new Response("", { status: 404 })
      : [
          { name: "ゴトウ", books: 3, playback: 0 },
          { name: "声だけの人", books: 0, playback: 2 },
        ],
  );
  show([one], { q: "x", target: "author" });
  type("ゴ");
  await shows(1);
  expect(options()[0]?.textContent).toBe("作者ゴトウ3 冊");
});

it("does not let one server hold up or break the others", async () => {
  serve((url) => {
    if (url.host === "two.test") throw new TypeError("offline");
    return suggesting(url) && found;
  });
  show([two, one]);
  type("ゴ");
  await shows(5);
  serve((url) => (url.host === "two.test" ? new Promise(() => {}) : suggesting(url) && found));
  type("ゴブ");
  await vi.waitFor(() =>
    expect(asked.filter((u) => u.searchParams.get("q") === "ゴブ")).toHaveLength(2),
  );
  await shows(5);
  // A tag or page of one server says whose it is; a plain name counts everywhere.
  expect(options()[0]?.textContent).toBe("シリーズゴブリン食堂5 冊 · 一号");
  expect(options()[2]?.textContent).toBe("作者ゴトウ3 冊");
});

/** Two servers that answer only when told to; the text says which request. */
function byHand() {
  const waiting = new Map<string, { done: (v: unknown) => void; fail: (e: Error) => void }>();
  serve(
    (url) =>
      new Promise((done, fail) =>
        waiting.set(`${url.host[0] === "o" ? 1 : 2}${url.searchParams.get("q")}`, { done, fail }),
      ),
  );
  const at = async (key: string) => {
    await vi.waitFor(() => expect(waiting.has(key)).toBe(true));
    return waiting.get(key) as NonNullable<ReturnType<typeof waiting.get>>;
  };
  return {
    answer: async (key: string, items: SearchSuggestion[] = []) => (await at(key)).done(items),
    fail: async (key: string) => (await at(key)).fail(new TypeError("offline")),
  };
}
/** Nothing is left to choose: Enter searches the text and the arrow finds nothing. */
async function nothingToChoose() {
  expect(options()).toHaveLength(0);
  expect(field().getAttribute("aria-expanded")).toBe("false");
  press("ArrowDown");
  await settle(20);
  expect(selected()).toBeUndefined();
  expect(field().hasAttribute("aria-activedescendant")).toBe(false);
  expect(press("Enter")).toBe(true);
  expect(location.hash).toBe("");
}

it("drops the previous suggestions at once when the text changes", async () => {
  const servers = byHand();
  show([one, two]);
  type("ゴ");
  await servers.answer("1ゴ", found);
  await shows(5);
  press("ArrowDown");
  await vi.waitFor(() => expect(selected()).toBe("ゴブリン食堂"));
  // No server has answered yet.
  type("ゴ無い語");
  await settle();
  await nothingToChoose();
});

it("does not go back to earlier suggestions while one server never answers", async () => {
  const servers = byHand();
  show([one, two]);
  type("ゴ");
  await servers.answer("1ゴ", found);
  await shows(5);
  type("ゴ無い語");
  await servers.answer("1ゴ無い語");
  await settle(150);
  await nothingToChoose();
});

it("shows nothing while no server answers, then each answer as it comes", async () => {
  const servers = byHand();
  show([one, two]);
  type("ゴ");
  await servers.answer("1ゴ", found);
  await shows(5);
  type("ゴム");
  await settle(150);
  expect(options()).toHaveLength(0);
  await servers.answer("2ゴム");
  await settle(20);
  expect(options()).toHaveLength(0);
  await servers.answer("1ゴム", found.slice(4));
  await shows(1);
});

it("ignores answers to an earlier text, in whatever order they come", async () => {
  const servers = byHand();
  show([one, two]);
  type("ゴ");
  await servers.answer("1ゴ", found.slice(0, 2));
  await shows(2);
  type("ゴム");
  await servers.answer("2ゴム", found.slice(4));
  await shows(1);
  await servers.answer("2ゴ", found);
  await settle(20);
  expect(options().map((o) => o.querySelector(".name")?.textContent)).toEqual(["ゴム出版"]);
  // Back at the first text, its old answers do not count either.
  await servers.answer("1ゴム");
  type("ゴ");
  await settle();
  await nothingToChoose();
});

it("drops the previous suggestions when servers fail", async () => {
  const servers = byHand();
  show([one, two]);
  type("ゴ");
  await servers.answer("1ゴ", found);
  await shows(5);
  type("ゴ無い語");
  await servers.fail("2ゴ無い語");
  await settle(20);
  expect(options()).toHaveLength(0);
  await servers.fail("1ゴ無い語");
  await settle(20);
  await nothingToChoose();
});

it("drops the previous suggestions when the target changes", async () => {
  const servers = byHand();
  show([one]);
  type("ゴ");
  await servers.answer("1ゴ", found);
  await shows(5);
  const select = root.querySelector("select") as HTMLSelectElement;
  select.value = "genre";
  select.dispatchEvent(new Event("change", { bubbles: true }));
  await settle();
  await nothingToChoose();
});

it("stays closed when the answer comes after Esc", async () => {
  const servers = byHand();
  show([one]);
  type("ゴ");
  await vi.waitFor(() => expect(asked).toHaveLength(1));
  // There is no list to close: the key is still the browser's.
  expect(press("Escape")).toBe(true);
  await servers.answer("1ゴ", found);
  await settle(150);
  expect(options()).toHaveLength(0);
  press("ArrowDown");
  await vi.waitFor(() => expect(asked).toHaveLength(2));
  await servers.answer("1ゴ", found);
  await shows(5);
});

it("stays closed when input arrives after the field was left", async () => {
  show();
  type("ゴ");
  await shows(5);
  field().blur();
  await shows(0);
  field().value = "ゴブ";
  field().dispatchEvent(new InputEvent("input", { bubbles: true }));
  await settle(150);
  expect(options()).toHaveLength(0);
  expect(field().value).toBe("ゴブ");
  field().focus();
  field().click();
  await shows(5);
});

it("joins the same names of two servers and keeps each server's tag", async () => {
  serve((url) => {
    if (!suggesting(url)) return [];
    if (url.host === "one.test") return found;
    return [
      { kind: "tag", name: "ゴハン", books: 6, tagId: "other" },
      { kind: "series", name: "ゴブリン食堂", books: 2, seriesId: "s1" },
      { kind: "author", name: "ゴトウ", books: 1 },
    ];
  });
  show([one, two]);
  type("ゴ");
  await shows(6);
  await vi.waitFor(() =>
    expect(options().map((o) => o.textContent)).toContain("シリーズゴブリン食堂2 冊 · 二号"),
  );
  expect(options().map((o) => o.textContent)).toContain("作者ゴトウ4 冊");
  options()
    .find((o) => o.textContent === "タグゴハン10 冊")
    ?.click();
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    params: { "group.self": "t1", "group.srv-2": "other" },
  });
});

it("puts series and titles first and keeps kinds together with several servers", () => {
  const items = (server: string, kind: SearchSuggestion["kind"], n: number) =>
    Array.from({ length: n }, (_, i): SearchSuggestion => {
      const page = kind === "series" || kind === "title" ? { seriesId: `${i}` } : {};
      return {
        kind,
        name: `${server}${i}`,
        books: 1,
        ...page,
        ...(kind === "title" && { bookId: `${i}` }),
      };
    });
  const names = (list: ReturnType<typeof mergeSuggestions>) =>
    list.map((s) => `${s.kind}:${s.name}`);
  // The names of the first server alone would fill the list.
  const many = (["author", "circle", "tag", "genre"] as const).flatMap((k) => items("A", k, 3));
  const pages = [...items("B", "series", 2), ...items("B", "title", 1), ...items("B", "author", 1)];
  expect(
    names(
      mergeSuggestions([
        { server: one, items: many },
        { server: two, items: pages },
      ]),
    ),
  ).toEqual([
    "series:B0",
    "series:B1",
    "title:B0",
    "author:A0",
    "author:B0",
    "author:A1",
    "circle:A0",
    "circle:A1",
    "tag:A0",
    "tag:A1",
    "genre:A0",
    "genre:A1",
  ]);
  // Every server shows its best series, and other kinds keep some room.
  const both = names(
    mergeSuggestions([
      { server: one, items: [...items("A", "series", 3), ...items("A", "title", 3), ...many] },
      { server: two, items: [...items("B", "series", 3), ...items("B", "title", 3)] },
    ]),
  );
  expect(both.slice(0, 7)).toEqual([
    "series:A0",
    "series:B0",
    "series:A1",
    "title:A0",
    "title:B0",
    "title:A1",
    "author:A0",
  ]);
  expect(both).toHaveLength(12);
  // Without other kinds the pages take all the room.
  expect(
    mergeSuggestions([
      { server: one, items: items("A", "series", 3) },
      { server: two, items: items("B", "series", 3) },
    ]),
  ).toHaveLength(6);
});

it("ignores kinds it does not know and stops at twelve", () => {
  const items = Array.from({ length: 20 }, (_, i) => ({
    kind: "genre" as const,
    name: `G${i}`,
    books: 1,
  }));
  const strange = { kind: "future", name: "x", books: 1 } as unknown as SearchSuggestion;
  expect(mergeSuggestions([{ server: one, items: [strange, ...items] }])).toHaveLength(12);
  expect(mergeSuggestions([])).toEqual([]);
});

it("finds the match in every spelling", () => {
  for (const q of ["ゴ", "ご", "ｺﾞ", "コ゛", "ごb", "ごｂｒ"])
    expect(matchIn("五月のゴーグル", q)).toEqual([3, 4]);
  expect(matchIn("ｺﾞﾌﾞﾘﾝ X", "ぶり")).toEqual([2, 5]);
  expect(matchIn("ABC", "ｂc")).toEqual([1, 3]);
  expect(matchIn("㌔𠮷野家", "吉")).toBeUndefined();
  expect(matchIn("㌔𠮷野家", "野")).toEqual([3, 4]);
  expect(matchIn("別名で当たる", "ゴ")).toBeUndefined();
  expect(fold("コ")).not.toBe(fold("ゴ"));
});
