import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ListFilter, Shelf } from "../api/types";
import { groupsChanged } from "../groupChanges";
import { parseRoute, useRoute } from "../router";
import { clearSelection, toggleSelection } from "../selection";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { sameFilter, shelfAt, toShelfFilter } from "../shelves";
import { Home } from "./Home";
import { filterFromParams, homeHref, withFilter } from "./Search";
import { SelectionBar } from "./SelectionBar";

// All names are invented.
const root = document.createElement("div");
function RoutedHome() {
  const route = useRoute();
  return <Home shelf={false} params={route.name === "manga" ? route.params : undefined} />;
}
let shelves: Shelf[];
let admin: boolean;
let calls: {
  method: string;
  url: string; // biome-ignore lint/suspicious/noExplicitAny: request bodies of several shapes
  body?: any;
}[];
let groups: { id: string; kind: string; name: string }[];
let playback: unknown[];
const reading: Shelf = {
  id: "r",
  name: "途中の本",
  filter: { read: "reading" },
  problems: [],
  revision: "r1",
};
const tagged: Shelf = {
  id: "t",
  name: "旅の本",
  tagName: "旅",
  filter: { tag: "g", author: ["作者A"] },
  problems: [],
  revision: "t1",
};
beforeEach(() => {
  document.body.append(root);
  saveServers([DEFAULT_SERVER]);
  shelves = [reading, tagged];
  admin = true;
  calls = [];
  groups = [{ id: "g", kind: "tag", name: "旅" }];
  playback = [];
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const [id, query] = url.split("/api/v1/shelves/")[1]?.split("?") ?? [];
    const old = shelves.find((s) => s.id === id);
    if (url.endsWith("/api/v1/shelves") && method === "GET") return Response.json(shelves);
    if (url.endsWith("/api/v1/shelves")) {
      if (shelves.some((s) => s.name === body.name)) return new Response(null, { status: 409 });
      const made = { id: "new", problems: [], ...body };
      shelves = [...shelves, made];
      return Response.json(made);
    }
    if (id && method === "PUT") {
      const { from, revision, ...changes } = body;
      if (!old) return new Response(null, { status: 404 });
      if ((changes.name && from !== old.name) || (changes.filter && revision !== old.revision))
        return new Response(null, { status: 409 });
      shelves = shelves.map((s) =>
        s.id === id ? { ...s, ...changes, problems: [], revision: `${s.revision}+` } : s,
      );
      return Response.json(shelves.find((s) => s.id === id));
    }
    if (id && method === "DELETE") {
      if (query !== `revision=${old?.revision}`) return new Response(null, { status: 409 });
      shelves = shelves.filter((s) => s.id !== id);
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/shelf-order")) {
      shelves = body.ids.map((x: string) => shelves.find((s) => s.id === x));
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/scan")) return Response.json({ admin });
    if (url.endsWith("/groups")) return Response.json(groups);
    if (url.endsWith("/groups/g/playback")) return Response.json(playback);
    if (url.includes("/api/v1/books?") || url.includes("/groups/g/books?"))
      return Response.json([
        {
          id: "b",
          title: "Vol 1",
          seriesId: "s",
          seriesTitle: "S",
          pageCount: 9,
          progress: null,
          matchedSegments: [{ id: "c", title: "第2話", startPage: 4, endPage: 8 }],
        },
      ]);
    return Response.json([]);
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});
const open = async (hash: string) => {
  location.hash = hash;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelector(".shelf-strip")).toBeTruthy());
};
const named = (label: string) =>
  [...root.querySelectorAll<HTMLElement>("button, a, input, select")].find(
    (e) => e.textContent?.trim() === label || e.getAttribute("aria-label") === label,
  );
const click = async (label: string) => {
  await vi.waitFor(() => expect(named(label), label).toBeTruthy());
  named(label)?.click();
};
const searches = () => calls.filter((c) => c.url.includes("/api/v1/books?")).map((c) => c.url);
const last = (method: string) => calls.filter((c) => c.method === method).at(-1);
const listsEverything = () => calls.some((c) => c.url.includes("/api/v1/series?"));

const addCondition = async (value: string) => {
  await vi.waitFor(() => expect(named("読書状況・足りない情報で絞り込む")).toBeTruthy());
  const more = named("読書状況・足りない情報で絞り込む") as HTMLSelectElement;
  more.value = value;
  more.dispatchEvent(new Event("change"));
};
const parsed = () => {
  const route = parseRoute(location.hash);
  return route.name === "manga" ? route.params : undefined;
};

it("opens a shelf by its current conditions, not by ones kept in the URL", async () => {
  await open("#/manga?size=24");
  expect(named("すべて")?.getAttribute("aria-current")).toBe("true");
  calls = [];
  named("途中の本")?.click();
  await vi.waitFor(() => expect(root.querySelector("h2")?.textContent).toBe("棚「途中の本」1 件"));
  expect(location.hash).toBe("#/manga?size=24&shelf.self=r");
  expect(searches()[0]).toBe("/api/v1/books?read=reading&offset=0&limit=24");
  expect(listsEverything()).toBe(false);
  expect(root.querySelector(".chips")?.textContent).toContain("読みかけ ×");
  render(null, root);
  // Changed on another device: the same URL follows.
  shelves = [{ ...reading, filter: { read: "finished" } }];
  calls = [];
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(searches()[0]).toContain("read=finished");
});

it("saves the conditions on screen under a name and opens the shelf", async () => {
  await open("#/manga?size=24&read=unread&missing=author&sort=author");
  await click("棚に保存");
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚の名前")));
  // Esc closes the panel and goes back to its button, as キャンセル does.
  named("棚の名前")?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  await vi.waitFor(() => expect(root.querySelector(".shelf-panel")).toBeNull());
  expect(document.activeElement).toBe(named("棚に保存"));
  await click("棚に保存");
  await click("キャンセル");
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚に保存")));
  await click("棚に保存");
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚の名前")));
  expect(root.textContent).toContain("条件: 未読、作者なし、並び順 作者 ↑");
  const name = named("棚の名前") as HTMLInputElement;
  expect(name.value).toBe("未読・作者なし");
  name.value = "途中の本";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(root.querySelector(".error")?.textContent).toContain("同じ名前"));
  name.value = "調べる本";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=new"));
  expect(last("POST")?.body).toEqual({
    name: "調べる本",
    filter: { read: "unread", missing: ["author"], sort: "author" },
  });
  await vi.waitFor(() => expect(named("調べる本")?.getAttribute("aria-current")).toBe("true"));
  expect(root.querySelector(".shelf-panel")).toBeNull();
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("調べる本"));
});

it("shows a saved tag as choosing it in the list does", async () => {
  playback = [{ id: "w", title: "架空の音声", tracks: [] }];
  await open("#/manga?size=24");
  const choice = () => root.querySelector(".groups select") as HTMLSelectElement;
  await vi.waitFor(() => expect(choice()?.options.length).toBe(2));
  choice().value = "g";
  choice().dispatchEvent(new Event("change"));
  const list = () => [...root.querySelectorAll(".groups > ol, .groups > ul")];
  await vi.waitFor(() =>
    expect(
      list()
        .map((e) => e.textContent)
        .join(),
    ).toContain("架空の音声"),
  );
  const byHand = list().map((e) => e.innerHTML);
  expect(byHand.join()).toContain("第2話（p.5）から読む");
  await click("棚に保存");
  // The name must not repeat the tag: it stays visible when the works are hidden.
  await vi.waitFor(() =>
    expect((named("棚の名前") as HTMLInputElement).value).toBe("タグ・コレクション"),
  );
  expect(root.querySelector(".shelf-panel")?.textContent).toContain("あとで作品を隠しても残る");
  (named("棚の名前") as HTMLInputElement).form?.requestSubmit();
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=new"));
  expect(last("POST")?.body.filter).toEqual({ tag: "g" });
  await vi.waitFor(() => expect(list().map((e) => e.innerHTML)).toEqual(byHand));
  expect(choice().value).toBe("g");
  expect(searches()).toEqual([]);
});

it("keeps a collection's own reading order in its shelf", async () => {
  groups = [{ id: "g", kind: "collection", name: "順番" }];
  shelves = [{ ...tagged, filter: { tag: "g" } }];
  await open("#/manga?size=24&shelf.self=t");
  await vi.waitFor(() =>
    expect(root.querySelector('.groups ol a[href*="in=g"]')?.textContent).toBe("読む"),
  );
});

it("combines a tag with other conditions as the list does, and says what audio follows", async () => {
  playback = [{ id: "w", title: "架空の音声", tracks: [] }];
  await open("#/manga?size=24&shelf.self=t");
  const books = () => calls.filter((c) => c.url.includes("/groups/g/books?")).map((c) => c.url);
  await vi.waitFor(() => expect(root.textContent).toContain("ほかの条件に関係なく"));
  expect(books().at(-1)).toContain("author=");
  await addCondition("read:unread");
  await vi.waitFor(() => expect(books().at(-1)).toContain("read=unread"));
  expect(location.hash).toContain("group.self=g");
  await click("棚の条件を更新");
  await vi.waitFor(() =>
    expect(last("PUT")?.body).toEqual({
      filter: { author: ["作者A"], read: "unread", tag: "g" },
      revision: "t1",
    }),
  );
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=t"));
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("旅の本"));
  // Another tag chosen in the list changes the draft, not the saved shelf.
  await vi.waitFor(() => expect(named("タグ・コレクション")).toBeTruthy());
  const choice = named("タグ・コレクション") as HTMLSelectElement;
  choice.value = "";
  choice.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(searches().at(-1)).toContain("read=unread"));
  expect(searches().at(-1)).toContain("author=");
  expect(shelfAt(parsed())).toEqual({ serverId: "self", id: "t" });
});

it("lists nothing when the tag disappears while its shelf is open", async () => {
  shelves = [{ ...tagged, filter: { tag: "g" } }];
  groups = [];
  await open("#/manga?size=24&shelf.self=t");
  await vi.waitFor(() => expect(root.querySelector(".notice")).toBeTruthy());
  expect(root.querySelector(".notice")?.textContent).toContain("今見られる作品にはありません");
  expect(location.hash).toBe("#/manga?size=24&shelf.self=t");
  expect(listsEverything()).toBe(false);
  expect(searches()).toEqual([]);
});

it("does not overwrite conditions that another device changed", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await addCondition("missing:genre");
  await vi.waitFor(() => expect(named("棚の条件を更新")).toBeTruthy());
  shelves = [{ ...reading, filter: { read: "finished" }, revision: "r2" }, tagged];
  await click("棚の条件を更新");
  await vi.waitFor(() =>
    expect(root.querySelector(".chips [role=alert]")?.textContent).toContain("棚の今の条件: 読了"),
  );
  expect(shelves[0]?.filter).toEqual({ read: "finished" });
  expect(named("棚の条件に戻す")).toBeTruthy();
  // The draft remembers where it started, also after a reload of the page.
  render(null, root);
  calls = [];
  render(<RoutedHome />, root);
  await click("この条件で上書き");
  await vi.waitFor(() =>
    expect(shelves[0]?.filter).toEqual({ read: "reading", missing: ["genre"] }),
  );
  expect(last("PUT")?.body.revision).toBe("r2");
});

it("shows a name changed on another device instead of replacing it", async () => {
  await open("#/manga?size=24");
  await click("棚を編集");
  await vi.waitFor(() => expect(named("棚「途中の本」の名前")).toBeTruthy());
  const name = named("棚「途中の本」の名前") as HTMLInputElement;
  name.value = "私の名前";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  shelves = [{ ...reading, name: "先に変えた名前" }, tagged];
  name.form?.requestSubmit();
  await vi.waitFor(() =>
    expect((named("棚「先に変えた名前」の名前") as HTMLInputElement)?.value).toBe("先に変えた名前"),
  );
  expect(root.querySelector(".error")?.textContent).toContain("ほかの端末で棚が変わりました");
  named("棚「先に変えた名前」の名前")?.dispatchEvent(
    new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
  );
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚を編集")));
});

const esc = (on: EventTarget = document.body, init: KeyboardEventInit = {}) =>
  on.dispatchEvent(
    new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true, ...init }),
  );
const panel = () => root.querySelector(".shelf-panel");

it.each([
  ["棚を編集", "棚「途中の本」の名前"],
  ["棚に保存", "棚の名前"],
])(
  "closes %s with Esc from anywhere before the choice, and asks about a typed name",
  async (button, field) => {
    await open("#/manga?size=24&read=unread");
    render(
      <>
        <RoutedHome />
        <SelectionBar />
      </>,
      root,
    );
    toggleSelection("[]");
    try {
      const bar = () => root.querySelector(".selection-bar");
      await vi.waitFor(() => expect(bar()).toBeTruthy());
      const ask = vi.fn(() => false);
      vi.stubGlobal("confirm", ask);
      await click(button);
      await vi.waitFor(() => expect(named(field)).toBeTruthy());
      esc();
      await vi.waitFor(() => expect(panel()).toBeNull());
      expect(ask).not.toHaveBeenCalled();

      await click(button);
      await vi.waitFor(() => expect(named(field)).toBeTruthy());
      const input = named(field) as HTMLInputElement;
      input.value = "書きかけ";
      input.dispatchEvent(new Event("input"));
      await new Promise((r) => setTimeout(r));
      for (const from of [document.body, input]) {
        ask.mockClear();
        esc(from);
        esc(from, { repeat: true });
        expect(ask).toHaveBeenCalledTimes(1);
        await new Promise((r) => setTimeout(r));
        expect((named(field) as HTMLInputElement).value).toBe("書きかけ");
        expect(bar()).toBeTruthy();
      }
      ask.mockReturnValue(true);
      esc();
      await vi.waitFor(() => expect(panel()).toBeNull());
      expect(bar()).toBeTruthy();
      esc();
      await vi.waitFor(() => expect(bar()).toBeNull());
    } finally {
      clearSelection();
    }
  },
);

const type = async (field: string, text: string) => {
  await vi.waitFor(() => expect(named(field)).toBeTruthy());
  const input = named(field) as HTMLInputElement;
  input.value = text;
  input.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
};

it.each([
  ["棚を編集", "棚「途中の本」の名前"],
  ["棚に保存", "棚の名前"],
])("does not ask about an emptied name in %s", async (button, field) => {
  const ask = vi.fn(() => false);
  vi.stubGlobal("confirm", ask);
  await open("#/manga?size=24&read=unread");
  await click(button);
  await type(field, "");
  esc();
  await vi.waitFor(() => expect(panel()).toBeNull());
  expect(ask).not.toHaveBeenCalled();
});

it.each([
  ["棚を編集", "棚「途中の本」の名前"],
  ["棚に保存", "棚の名前"],
])("ignores Esc in %s while the name is being saved", async (button, field) => {
  const ask = vi.fn(() => false);
  vi.stubGlobal("confirm", ask);
  await open("#/manga?size=24&read=unread");
  await click(button);
  await type(field, "新しい名前");
  let answer = (_: Response) => {};
  const others = fetch;
  vi.stubGlobal("fetch", (url: string, init: RequestInit = {}) =>
    /PUT|POST/.test(init.method ?? "")
      ? new Promise<Response>((resolve) => {
          answer = resolve;
        })
      : others(url, init),
  );
  const form = named(field)?.closest("form");
  form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r));
  esc();
  esc(named(field));
  await new Promise((r) => setTimeout(r));
  expect(ask).not.toHaveBeenCalled();
  expect(panel()).toBeTruthy();
  // Not saved after all: the name is still there, and leaving asks again.
  answer(new Response(null, { status: 500 }));
  await vi.waitFor(() => expect(panel()?.querySelector("[role=alert]")).toBeTruthy());
  expect((named(field) as HTMLInputElement).value).toBe("新しい名前");
  const submit = () => form?.querySelector<HTMLButtonElement>("[type=submit]");
  await vi.waitFor(() => expect(submit()?.disabled).toBe(false));
  esc();
  expect(ask).toHaveBeenCalledTimes(1);
});

it("takes back the question about deleting a shelf without asking about a typed name", async () => {
  const ask = vi.fn(() => false);
  vi.stubGlobal("confirm", ask);
  await open("#/manga?size=24");
  await click("棚を編集");
  await type("棚「途中の本」の名前", "書きかけ");
  const remove = () => panel()?.querySelector<HTMLElement>('[aria-expanded][data-key$="/delete"]');
  remove()?.click();
  await vi.waitFor(() => expect(remove()?.getAttribute("aria-expanded")).toBe("true"));
  esc();
  await vi.waitFor(() => expect(remove()?.getAttribute("aria-expanded")).toBe("false"));
  expect(ask).not.toHaveBeenCalled();
  expect((named("棚「途中の本」の名前") as HTMLInputElement).value).toBe("書きかけ");
});

it("folds the display menu with Esc before clearing the choice", async () => {
  await open("#/manga?size=24");
  const bar = document.createElement("div");
  render(<SelectionBar />, bar);
  toggleSelection("[]");
  try {
    await vi.waitFor(() => expect(bar.querySelector("button")).toBeTruthy());
    const menu = root.querySelector<HTMLDetailsElement>(".list-tools-narrow");
    if (!menu) throw Error("menu missing");
    menu.open = true;
    esc();
    expect(menu.open).toBe(false);
    expect(document.activeElement).toBe(menu.querySelector("summary"));
    await new Promise((r) => setTimeout(r, 20));
    expect(bar.querySelector("button")).toBeTruthy();
    // Out of sight on a wide screen, it takes no key.
    menu.open = true;
    menu.style.display = "none";
    esc();
    await vi.waitFor(() => expect(bar.querySelector("button")).toBeNull());
  } finally {
    clearSelection();
    render(null, bar);
  }
});

it("passes the row of shelves with one key press and explains the counting", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await vi.waitFor(() => expect(root.querySelector("h2")?.textContent).toContain("途中の本"));
  await click("棚を飛ばして一覧へ");
  expect(document.activeElement?.textContent).toContain("棚「途中の本」");
  await click("数え方");
  await vi.waitFor(() => expect(root.textContent).toContain("最新の20冊まで"));
});

it("changes the conditions of an open shelf only when told to", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(named("棚の条件を更新")).toBeUndefined();
  await addCondition("missing:genre");
  await click("棚の条件を更新");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=r"));
  expect(last("PUT")).toMatchObject({
    url: "/api/v1/shelves/r",
    body: { filter: { read: "reading", missing: ["genre"] } },
  });
  await vi.waitFor(() => expect(searches().at(-1)).toContain("missing=genre"));

  // Dropping every condition offers the way back, never an empty shelf.
  await click("読みかけ の条件を外す");
  await vi.waitFor(() => expect(named("読みかけ の条件を外す")).toBeUndefined());
  await click("ジャンルなし の条件を外す");
  await vi.waitFor(() => expect(named("ジャンルなし の条件を外す")).toBeUndefined());
  expect(named("棚の条件を更新")).toBeUndefined();
  await click("棚の条件に戻す");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24&shelf.self=r"));
});

it("explains unusable conditions and never lists without them", async () => {
  shelves = [{ ...tagged, problems: [{ field: "tag", value: "旅", reason: "deleted" }] }];
  await open("#/manga?size=24&shelf.self=t");
  await vi.waitFor(() =>
    expect(root.querySelector(".notice")?.textContent).toContain("「旅」は削除されました"),
  );
  expect(searches()).toEqual([]);
  expect(listsEverything()).toBe(false);
  expect(root.querySelector(".shelf-strip [aria-label=使えない条件あり]")).toBeTruthy();
  await click("タグ・コレクション 旅 の条件を外す");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
  expect(searches()[0]).not.toContain("tag=");
  expect(searches()[0]).toContain("author=");
  expect(root.querySelector(".notice")).toBeNull();
  await click("棚の条件を更新");
  await vi.waitFor(() =>
    expect(last("PUT")?.body).toEqual({
      filter: { author: ["作者A"] },
      revision: "t1",
    }),
  );
});

it("lets viewers open shelves but not change them", async () => {
  admin = false;
  shelves = [
    reading,
    { id: "x", name: "見られない棚", problems: [{ field: "tag", reason: "unavailable" }] },
  ];
  await open("#/manga?size=24&shelf.self=x");
  await vi.waitFor(() => expect(root.querySelector(".notice")).toBeTruthy());
  expect(root.querySelector(".notice")?.textContent).toContain("管理者が直せます");
  expect(searches()).toEqual([]);
  expect(listsEverything()).toBe(false);
  for (const label of ["棚を編集", "棚に保存", "棚の条件を更新"])
    expect(named(label)).toBeUndefined();
  await click("途中の本");
  await vi.waitFor(() => expect(searches()).toHaveLength(1));
});

it("says so when the shelf is gone", async () => {
  await open("#/manga?size=24&shelf.self=old");
  await vi.waitFor(() =>
    expect(root.querySelector(".notice")?.textContent).toContain("見つかりません"),
  );
  expect(listsEverything()).toBe(false);
});

it("renames, reorders and deletes shelves without losing the keyboard position", async () => {
  await open("#/manga?size=24&shelf.self=r");
  await click("棚を編集");
  await click("棚「途中の本」を後ろへ");
  await vi.waitFor(() => expect(shelves.map((s) => s.id)).toEqual(["t", "r"]));
  // The button is disabled at the end, so the focus moves to its counterpart.
  await vi.waitFor(() => expect(document.activeElement).toBe(named("棚「途中の本」を前へ")));
  const name = named("棚「旅の本」の名前") as HTMLInputElement;
  name.value = "旅行";
  name.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  name.form?.requestSubmit();
  await vi.waitFor(() => expect(named("旅行")).toBeTruthy());
  expect(last("PUT")?.body).toEqual({ name: "旅行", from: "旅の本" });

  await click("棚「途中の本」を削除");
  await vi.waitFor(() =>
    expect(root.textContent).toContain("作品、読書記録、タグ、コレクションはそのまま"),
  );
  expect(document.activeElement).toBe(named("キャンセル"));
  expect(calls.some((c) => c.method === "DELETE")).toBe(false);
  await click("棚だけを削除");
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=24"));
  expect(shelves.map((s) => s.id)).toEqual(["t"]);
});

it("shows nothing extra without shelves or on servers from before them", async () => {
  shelves = [];
  location.hash = "#/manga?size=24";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(listsEverything()).toBe(true));
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/shelves"))).toBe(true));
  expect(root.querySelector(".shelf-strip")).toBeNull();
  expect(named("棚に保存")).toBeUndefined();
});

it("keeps the shelf while its conditions change and leaves it for other searches", () => {
  location.hash = "#/manga?size=24&page.self=3&shelf.self=r";
  const view = { size: "24", "shelf.self": "r", "group.self": "g", draft: "r1", "page.self": "3" };
  expect(homeHref({ read: "unread" }, view)).toBe(
    "#/manga?draft=r1&size=24&shelf.self=r&group.self=g&read=unread",
  );
  expect(homeHref({ author: "作者A" })).toBe(
    `#/manga?size=24&author=${encodeURIComponent("作者A")}`,
  );
  expect(shelfAt({ "shelf.srv-1": "a", draft: "1" })).toEqual({
    serverId: "srv-1",
    id: "a",
  });
});

it("compares and stores conditions by meaning", () => {
  const filter: ListFilter = { read: "reading", missing: ["author", "genre"], tag: "g", q: "a" };
  expect(filterFromParams(withFilter({}, filter))).toEqual(filter);
  expect(filterFromParams({ read: "constructor" })).toEqual({});
  expect(toShelfFilter({ target: "author", sort: "title", order: "asc", genre: "A" })).toEqual({
    genre: ["A"],
  });
  expect(sameFilter({ genre: ["A", "B"] }, { genre: ["B", "A"], order: "asc" })).toBe(true);
  expect(sameFilter({ genre: "A" }, { genre: "A", order: "desc" })).toBe(false);
});

it.each([
  ["#/manga?size=24", "/series?"],
  ["#/manga?size=24&shelf.self=t", "/groups/g/books?"],
])("loads the list and the tags at %s again after a bulk change", async (hash, list) => {
  const loaded = (part: string) => calls.some((c) => c.url.includes(part));
  await open(hash);
  await vi.waitFor(() => expect(loaded(list)).toBe(true));
  await new Promise((r) => setTimeout(r, 50));
  calls = [];
  groupsChanged();
  await vi.waitFor(() => expect(loaded(list)).toBe(true));
  expect(calls.some((c) => c.url.endsWith("/groups"))).toBe(true);
});
