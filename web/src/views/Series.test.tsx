import { type ComponentChildren, render } from "preact";
import { afterEach, expect, it, onTestFinished, vi } from "vitest";
import { openList } from "../listing";
import { parseRoute } from "../router";
import { clearSelection } from "../selection";
import { DEFAULT_SERVER, endpointTag, saveServers } from "../servers";
import { Book } from "./Book";
import { Home } from "./Home";
import { Reader } from "./Reader";
import { SelectionBar } from "./SelectionBar";
import { Series } from "./Series";

const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  clearSelection();
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
});
const book = (id: string, progress: unknown) => ({
  id,
  title: `Vol ${id}`,
  seriesId: "s",
  seriesTitle: "Series",
  pageCount: 10,
  progress,
});
const done = { page: 9, completed: true, updatedAt: "2026-01-01T00:00:00Z" };
const reading = { page: 3, completed: false, updatedAt: "2026-01-02T00:00:00Z" };
function serve(body: (url: string) => unknown) {
  saveServers([DEFAULT_SERVER]);
  vi.stubGlobal("fetch", async (url: string) => {
    // Panels around the tested part only need valid empty answers.
    if (url.endsWith("/links")) return Response.json({ works: [], admin: false });
    if (url.endsWith("/scan")) return Response.json({ running: false, admin: false });
    if (url.endsWith("/groups")) return Response.json([]);
    return Response.json(body(url));
  });
}
const texts = (selector: string) =>
  Array.from(root.querySelectorAll(selector)).map((el) => el.textContent?.trim());

it("offers the book to continue and marks each volume", async () => {
  serve(() => ({
    id: "s",
    title: "Series",
    books: [book("1", done), book("2", reading), book("3", null)],
  }));
  openList({ name: "manga", params: { size: "24", "page.self": "2", "group.self": "g" } });
  render(<Series serverId="self" seriesId="s" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions a")).toBeTruthy());
  const next = root.querySelector(".read-actions a");
  expect(next?.textContent).toBe("「Vol 2」の続きから読む（4 ページ）");
  expect(next?.getAttribute("href")).toBe("#/s/self/read/2");
  expect(
    Array.from(root.querySelectorAll(".quick-read"), (link) => link.getAttribute("href")),
  ).toEqual(["#/s/self/read/1", "#/s/self/read/2", "#/s/self/read/3"]);
  expect(texts(".state")).toEqual(["読了", "読書中", "未読"]);
  // 漫画 leads back to the list as last seen: its page, size and filter.
  expect(root.querySelector(".crumbs a")?.getAttribute("href")).toBe(
    "#/manga?size=24&page.self=2&group.self=g",
  );
});

it("offers to read again when every volume is finished", async () => {
  serve(() => ({ id: "s", title: "Series", books: [book("1", done)] }));
  render(<Series serverId="self" seriesId="s" />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("すべて読み終えました"));
  expect(root.querySelector(".read-actions a")?.getAttribute("href")).toBe(
    `#/s/self/read/1?p=1&at=${endpointTag(DEFAULT_SERVER)}`,
  );
});

it("puts both reading buttons at the top of a book in progress", async () => {
  serve(() => ({ ...book("2", reading), pages: [], segments: [] }));
  render(<Book serverId="self" bookId="2" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions")).toBeTruthy());
  expect(texts(".read-actions a")).toEqual(["続きから読む（4 ページ）", "最初から読む"]);
  const url = root.querySelector(".read-actions a:last-child")?.getAttribute("href");
  const route = parseRoute(url ?? "");
  if (route.name !== "reader") throw Error("reader link missing");
  expect(route.at).toBe(endpointTag(DEFAULT_SERVER));
  expect(route.page).toBe(0);
  expect(texts(".crumbs a")).toEqual(["漫画", "Series"]);
});

it("shows what to continue as a card with its page and a named read button", async () => {
  serve((url) =>
    url.includes("/continue")
      ? [{ book: book("2", reading), progress: reading }]
      : url.includes("/series?")
        ? [{ id: "s", title: "Series", bookCount: 2, coverBookId: "1" }]
        : [],
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".resume")).toBeTruthy());
  await vi.waitFor(() =>
    expect(root.querySelector(".grid progress")?.getAttribute("value")).toBe("4"),
  );
  expect(root.querySelector(".grid .cover-details")?.textContent).toContain("Vol 2");
  for (const selector of [".resume-cover", ".grid"]) {
    const link = root.querySelector(`${selector} .quick-read`);
    expect(link?.getAttribute("href")).toBe("#/s/self/read/2");
    expect(link?.parentElement?.closest("a")).toBeNull();
  }
  expect(root.querySelectorAll(".resume")).toHaveLength(1);
  expect(root.querySelector(".resume-head button")).toBeNull();
  expect(root.querySelector(".resume-cover progress")?.getAttribute("value")).toBe("4");
  // The details over the cover say it all; nothing is repeated below the cover.
  expect(texts(".resume .cover-open > *")).toEqual(["Vol 2", "4/10 ページ"]);
  expect(root.querySelector(".resume .cover-field")?.textContent).toBe("シリーズ Series");
  expect(root.querySelector(".resume")?.textContent).toBe(
    root.querySelector(".resume .cover-tile")?.textContent,
  );
  expect(root.querySelector(".resume .quick-read")?.getAttribute("aria-label")).toBe(
    "続きから読む · Series · Vol 2（4 ページ）",
  );
  expect(root.querySelector(".grid .quick-read")?.getAttribute("aria-label")).toBe(
    "すぐ読む · Series",
  );
  expect(root.querySelector(".resume .cover-open")?.getAttribute("href")).toBe("#/s/self/book/2");
});

it("names the server in the details to continue only when there are several, and marks linked works", async () => {
  serve((url) =>
    url.includes("/continue")
      ? [{ book: { ...book("2", reading), linked: true }, progress: reading }]
      : [],
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".resume")).toBeTruthy());
  const marks = () =>
    root.querySelectorAll('.resume .card-title [aria-label="紐付いた作品あり"]').length;
  expect(marks()).toBe(1);
  expect(texts(".resume .card-sub")).toEqual(["4/10 ページ"]);
  render(null, root);
  saveServers([
    { ...DEFAULT_SERVER, name: "One" },
    { ...DEFAULT_SERVER, id: "two", name: "Two", baseUrl: "http://two.example" },
  ]);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelectorAll(".resume")).toHaveLength(2));
  expect(marks()).toBe(2);
  expect(texts(".resume .card-sub")).toEqual(["4/10 ページ", "One", "4/10 ページ", "Two"]);
});

it.each([".quick-read", ".cover-select", ".cover-shade"])(
  "previews a cover on the first touch before allowing %s",
  async (selector) => {
    serve((url) =>
      url.includes("/series?")
        ? [{ id: "s", title: "Series", bookCount: 1, coverBookId: "1" }]
        : [],
    );
    render(<Home shelf={false} />, root);
    await vi.waitFor(() => expect(root.querySelector(`.grid ${selector}`)).toBeTruthy());
    const link = root.querySelector(`.grid ${selector}`);
    if (!link) throw Error("reader link missing");
    expect(root.querySelector(".grid .quick-read")?.getAttribute("href")).toBe("#/s/self/read/1");
    function tap() {
      for (const type of ["pointerdown", "pointerup"])
        link?.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerType: "touch" }));
      const click = new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 });
      link?.dispatchEvent(click);
      return click.defaultPrevented;
    }
    const text = root.querySelector(".grid .cover-text");
    if (!text) throw Error("details missing");
    text.scrollTop = 20;
    expect(tap()).toBe(true);
    expect(text.scrollTop).toBe(0);
    await vi.waitFor(() =>
      expect(root.querySelector(".cover-info")?.getAttribute("aria-expanded")).toBe("true"),
    );
    expect(tap()).toBe(false);
  },
);

const box = (selector: string) => {
  const input = root.querySelector<HTMLInputElement>(`${selector} .cover-select`);
  if (!input) throw Error("select control missing");
  return input;
};

const withBar = (screen: ComponentChildren) => (
  <>
    {screen}
    <SelectionBar />
  </>
);

it("keeps a choice across lists, tells folders from volumes and clears it", async () => {
  serve((url) =>
    url.includes("/continue")
      ? [{ book: book("2", reading), progress: reading }]
      : url.includes("/series?")
        ? [{ id: "s", title: "Series", bookCount: 2, coverBookId: "1" }]
        : url.includes("/series/")
          ? { id: "s", title: "Series", books: [book("1", done), book("2", reading)] }
          : [],
  );
  render(withBar(<Home />), root);
  await vi.waitFor(() => expect(root.querySelector(".resume")).toBeTruthy());
  await vi.waitFor(() => expect(root.querySelector(".grid .cover-select")).toBeTruthy());
  const at = location.hash;
  expect(root.querySelector(".selection-bar")).toBeNull();
  expect(box(".resume").getAttribute("aria-label")).toBe("Vol 2 を選択");
  box(".resume").click();
  await vi.waitFor(() => expect(texts("[role=status]")).toEqual(["1 件を選択中"]));
  expect(box(".resume").checked).toBe(true);
  expect(box(".grid").checked).toBe(false);
  expect(location.hash).toBe(at);
  box(".grid").click();
  await vi.waitFor(() => expect(texts("[role=status]")).toEqual(["2 件を選択中"]));
  render(withBar(<Series serverId="self" seriesId="s" />), root);
  await vi.waitFor(() =>
    expect(
      Array.from(root.querySelectorAll<HTMLInputElement>(".cover-select"), (i) => i.checked),
    ).toEqual([false, true]),
  );
  root.querySelector<HTMLButtonElement>(".selection-bar button")?.click();
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
  expect(box(".grid").checked).toBe(false);
  expect(root.querySelector(".cover-select:checked")).toBeNull();
});

it.each([
  ["address", { baseUrl: "http://other.example" }],
  ["token", { token: "another" }],
])("drops choices on a server whose %s changed", async (_, change) => {
  serve(() => ({ id: "s", title: "Series", books: [book("1", done)] }));
  render(withBar(<Series serverId="self" seriesId="s" />), root);
  await vi.waitFor(() => expect(root.querySelector(".grid .cover-select")).toBeTruthy());
  box(".grid").click();
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeTruthy());
  saveServers([DEFAULT_SERVER, { ...DEFAULT_SERVER, id: "other" }]);
  expect(root.querySelector(".selection-bar")).toBeTruthy();
  saveServers([{ ...DEFAULT_SERVER, ...change }]);
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
});

it("shows a saved page past the end as the last page, as the reader opens it", async () => {
  const beyond = { page: 11, completed: false, updatedAt: "2026-01-03T00:00:00Z" };
  const short = (id: string) => ({ ...book(id, beyond), pageCount: 5 });
  serve((url) =>
    url.includes("/continue")
      ? [{ book: short("1"), progress: beyond }]
      : url.includes("/series/")
        ? { id: "s", title: "Series", books: [short("1")] }
        : { ...short("1"), pages: [], segments: [] },
  );
  render(<Series serverId="self" seriesId="s" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions a")).toBeTruthy());
  expect(root.querySelector(".read-actions a")?.textContent).toContain("（5 ページ）");
  expect(root.querySelector(".card progress")?.getAttribute("value")).toBe("5");
  expect(root.querySelector(".cover-details")?.textContent).toContain("5/5");
  render(null, root);
  render(<Book serverId="self" bookId="1" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions a")).toBeTruthy());
  expect(root.querySelector(".read-actions a")?.textContent).toBe("続きから読む（5 ページ）");
  render(null, root);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".resume")).toBeTruthy());
  expect(texts(".resume .card-sub")).toEqual(["5/5 ページ"]);
});

it("shows reading progress from the series page without fetching the continue shelf", async () => {
  const urls: string[] = [];
  serve((url) => {
    urls.push(url);
    return url.includes("/series?")
      ? [{ id: "s", title: "Series", coverBookId: "1", bookCount: 2, reading: book("2", reading) }]
      : [];
  });
  render(<Home shelf={false} />, root);
  await vi.waitFor(() =>
    expect(root.querySelector(".grid progress")?.getAttribute("value")).toBe("4"),
  );
  expect(root.querySelector(".cover-details")?.textContent).toContain("Vol 2");
  expect(root.querySelector(".grid .quick-read")?.getAttribute("href")).toBe("#/s/self/read/2");
  expect(urls.some((url) => url.includes("/continue") || url.includes("/series/"))).toBe(false);
});

function stubDialogClose() {
  const prototype = HTMLDialogElement.prototype;
  if (!prototype.close) {
    Object.defineProperty(prototype, "close", { configurable: true, value: vi.fn() });
    onTestFinished(() => {
      Reflect.deleteProperty(prototype, "close");
    });
  }
}
it.each([0, 1, 10])("opens the available page controls for edit count %i", async (count) => {
  stubDialogClose();
  const enabled = count > 0;
  serve(() => ({
    ...book("2", null),
    pageCount: count || 10,
    pages: [],
    segments: [],
    pageEdit: enabled ? { count, depth: 0, version: "v" } : undefined,
  }));
  render(<Book serverId="self" bookId="2" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions")).toBeTruthy());
  const button = root.querySelector<HTMLButtonElement>(".read-actions button");
  expect(button?.textContent).toBe(enabled ? "ページを編集" : undefined);
  button?.click();
  await vi.waitFor(() =>
    expect(!!root.querySelector(".page-grid input[type=checkbox]")).toBe(count > 1),
  );
  if (count === 1)
    await vi.waitFor(() =>
      expect(root.textContent).toContain("1ページの巻はページを削除できません"),
    );
});

it.each([
  ["unfinished", "理由A", "片付けが終わっていない"],
  ["unfinished", undefined, "片付けが終わっていない"],
  ["owner", "理由C", "止めています: 理由C。置き場の管理で確かめられます"],
  ["later", "理由B", "使えません: 理由B"],
])("says why page edits of a book are off (%s, %s)", async (kind, reason, text) => {
  serve(() => ({
    ...book("2", null),
    pageCount: 10,
    pages: [],
    segments: [],
    pageEditBlocked: kind,
    pageEditReason: reason,
  }));
  render(<Book serverId="self" bookId="2" />, root);
  await vi.waitFor(() => expect(root.querySelector(".notice")?.textContent).toContain(text));
  expect(root.querySelector(".notice")?.textContent).not.toContain("undefined");
  expect(root.querySelector(".read-actions button")).toBeNull();
});

it.each([false, true])(
  "says that a volume in a read-only place cannot be edited once asked, by address: %s",
  async (editPages) => {
    serve(() => ({
      ...book("2", null),
      pageCount: 10,
      pages: [],
      segments: [],
      pageEditBlocked: "readOnly",
    }));
    render(<Book serverId="self" bookId="2" editPages={editPages} />, root);
    await vi.waitFor(() => expect(root.querySelector(".read-actions button")).toBeTruthy());
    const button = root.querySelector<HTMLButtonElement>(".read-actions button");
    expect(button?.textContent).toBe("ページを編集");
    const text =
      "この本のページは消せません。前からある漫画は、ページ単位の編集に対応していないためです。作品ごと隠すことはできます。";
    expect(!!root.textContent?.includes(text)).toBe(editPages);
    button?.click();
    await vi.waitFor(() => expect(root.textContent).toContain(text));
    expect(root.querySelector(".page-grid input[type=checkbox]")).toBeNull();
  },
);

it("offers to delete a read-only volume as a whole where that is possible", async () => {
  serve(() => ({
    ...book("2", null),
    pageCount: 10,
    pages: [],
    segments: [],
    pageEditBlocked: "readOnly",
  }));
  const served = fetch;
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) =>
    url.endsWith("/scan")
      ? Promise.resolve(Response.json({ running: false, admin: false, canDelete: true }))
      : served(url, init),
  );
  render(<Book serverId="self" bookId="2" />, root);
  await vi.waitFor(() => expect(root.querySelector(".read-actions button")).toBeTruthy());
  root.querySelector<HTMLButtonElement>(".read-actions button")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("作品ごと隠すか、削除できます。"));
});

it.each([true, false])(
  "gates the reader edit link on pageEdit=%s and keeps the reading position",
  async (enabled) => {
    stubDialogClose();
    serve(() => ({
      ...book("2", null),
      pages: Array.from({ length: 10 }, () => ({ width: 600, height: 800 })),
      settings: { shift: false, singlePages: [] },
      segments: [],
      pageEdit: enabled ? { count: 10, depth: 0, version: "v" } : undefined,
    }));
    render(
      <Reader serverId="self" bookId="2" startAt={4} currentPage={{ current: undefined }} />,
      root,
    );
    await vi.waitFor(() => expect(root.querySelector(".stage")).toBeTruthy());
    const stage = root.querySelector<HTMLElement>(".stage");
    if (!stage) throw Error("missing stage");
    vi.spyOn(stage, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 400, 600));
    stage.dispatchEvent(new MouseEvent("click", { clientX: 200 }));
    await vi.waitFor(() => expect(root.querySelector(".menu")).toBeTruthy());
    const link = Array.from(root.querySelectorAll<HTMLAnchorElement>(".menu a")).find(
      (a) => a.textContent === "ページを編集",
    );
    expect(!!link).toBe(enabled);
    const target = link ?? root.querySelector<HTMLAnchorElement>(".menu a");
    const route = parseRoute(target?.hash ?? "");
    if (route.name !== "book") throw Error("missing book route");
    render(<Book {...route} />, root);
    await vi.waitFor(() => expect(root.querySelector(".page-grid")).toBeTruthy());
    expect(!!root.querySelector(".page-grid input[type=checkbox]")).toBe(enabled);
    expect(root.querySelector(".read-actions a")?.textContent).toBe("続きから読む（5 ページ）");
  },
);

it("counts the held tags again after one was taken off the book", async () => {
  let held = [{ id: "h", name: "架空のタグ" }];
  serve(() => ({}));
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (init?.method && init.method !== "GET") {
      held = [];
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/links")) return Response.json({ works: [], admin: true });
    if (url.endsWith("/scan")) return Response.json({ running: false, admin: true });
    if (url.endsWith("/tag-kinds"))
      return Response.json([{ id: "content", label: "内容", weight: 1 }]);
    if (url.endsWith("/works/1/groups"))
      return Response.json(held.map((h) => ({ groupId: h.id, segmentId: "", auto: true })));
    if (url.endsWith("/groups"))
      return Response.json([{ ...held[0], id: "h", kind: "tag", tagKind: "content", count: 1 }]);
    if (url.includes("/metadata"))
      return Response.json({ version: "v", missing: [], items: [], held });
    if (url.includes("/suggestions")) return Response.json({ open: [], accepted: [], hidden: [] });
    return Response.json(book("1", null));
  });
  render(<Book serverId="self" bookId="1" />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("保留中のタグ 1件"));
  await vi.waitFor(() => expect(root.querySelector(".edit-tags")).toBeTruthy());
  root.querySelector<HTMLButtonElement>(".edit-tags")?.click();
  await vi.waitFor(() => expect(root.querySelector(".work-tags button.chip")).toBeTruthy());
  root.querySelector<HTMLButtonElement>(".work-tags button.chip")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("作品情報の候補（0件）"));
});
