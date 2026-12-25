import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { filterQuery, type WorkMeta } from "../api/types";
import { parseRoute } from "../router";
import { saveServers, DEFAULT_SERVER as server } from "../servers";
import { Book } from "./Book";
import { Home } from "./Home";
import { MetaEditor } from "./MetaPanel";
import { Byline, FacetBrowser, FilterBar, filterFromParams, withFilter } from "./Search";

// All names are invented.
const root = document.createElement("div");
beforeEach(() => saveServers([server]));
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});

const meta: WorkMeta = {
  title: "星の庭",
  titleSource: "filename",
  authors: [
    { name: "山田花子", source: "filename" },
    { name: "鈴木一郎", source: "filename" },
  ],
  circles: [{ name: "架空サークル", source: "folder" }],
  overrides: [],
};

const input = (el: Element | null, value: string) => {
  const i = el as HTMLInputElement;
  i.value = value;
  i.dispatchEvent(new Event("input"));
};

it("searches the chosen target and removes filters with chips", async () => {
  vi.stubGlobal("fetch", async () => Response.json([{ name: "山田花子", books: 3, playback: 1 }]));
  location.hash = "#/?size=24&page.self=3&author=%E5%B1%B1%E7%94%B0%E8%8A%B1%E5%AD%90&sort=author";
  render(<FilterBar servers={[server]} params={{ author: "山田花子", sort: "author" }} />, root);
  const target = root.querySelector("select") as HTMLSelectElement;
  target.value = "author";
  target.dispatchEvent(new Event("change"));
  await vi.waitFor(() =>
    expect(root.querySelector("datalist option")?.textContent).toBe("山田花子（3 件）"),
  );
  input(root.querySelector("input[type=search]"), " 花子 ");
  await new Promise((r) => setTimeout(r));
  root.querySelector("form")?.dispatchEvent(new Event("submit"));
  // A new search keeps the page size and starts every list at page 1.
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    params: { size: "24", q: "花子", target: "author", author: "山田花子", sort: "author" },
  });

  const chip = [...root.querySelectorAll(".chip")].find((c) => c.textContent?.includes("山田花子"));
  (chip as HTMLButtonElement).click();
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    params: { size: "24", sort: "author" },
  });
});

it("sorts by each field in both directions", () => {
  render(<FilterBar servers={[]} />, root);
  const sort = root.querySelector('[aria-label="並び替え"]') as HTMLSelectElement;
  expect([...sort.options].map((o) => o.textContent)).toContain("作者 ↓");
  sort.value = "circle:desc";
  sort.dispatchEvent(new Event("change"));
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    params: { sort: "circle", order: "desc" },
  });
});

it("links each author and circle to its works", () => {
  render(<Byline meta={meta} />, root);
  expect(root.textContent).toBe("山田花子 ・ 鈴木一郎 ／ 架空サークル");
  const link = root.querySelector("a") as HTMLAnchorElement;
  expect(parseRoute(link.getAttribute("href") ?? "")).toEqual({
    name: "home",
    params: { author: "山田花子" },
  });
  render(<Byline meta={meta} limit={1} link={false} />, root);
  expect(root.textContent).toBe("山田花子 ほか");
});

it("lists matching books with display titles when narrowed", async () => {
  const urls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url.includes("/api/v1/books?"))
      return Response.json([
        {
          id: "b",
          title: "[元] 名前",
          seriesId: "s",
          seriesTitle: "s",
          pageCount: 1,
          progress: null,
          meta: {
            ...meta,
            genres: ["Demo A", "Demo B", "Demo C"],
            publishers: ["Demo Press"],
            characters: ["Demo X"],
            labels: ["Demo Label"],
            originals: ["Demo Original"],
            fanzaNumbers: ["DEMO-001"],
          },
        },
      ]);
    return Response.json([]);
  });
  render(<Home params={{ size: "24", circle: "架空サークル" }} />, root);
  await vi.waitFor(() => expect(root.querySelector(".card-title")?.textContent).toBe("星の庭"));
  const details = root.querySelector(".cover-details");
  expect(details?.textContent).toContain("ほか 1 件");
  expect(details?.textContent).not.toContain("Demo C");
  for (const value of ["Demo Press", "Demo Label", "Demo Original", "DEMO-001"])
    expect(details?.textContent).toContain(value);
  expect(details?.querySelector("a a")).toBeNull();
  for (const field of ["author", "circle", "series", "publisher", "genre", "character", "fanza"])
    expect(details?.querySelector(`a[href*="${field}="]`), field).toBeTruthy();
  expect(details?.querySelector('a[href*="genre="]')?.getAttribute("href")).toMatch(
    /genre=Demo(%20|\+)A/,
  );
  expect(urls.some((u) => u.includes("/api/v1/series"))).toBe(false);
  expect(urls.find((u) => u.includes("/api/v1/books?"))).toContain("limit=24");
  expect(root.textContent).toContain("1 件");
});

it("sends only changed fields and can return them to automatic values", async () => {
  const bodies: unknown[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.endsWith("/api/v1/scan")) return Response.json({ admin: true });
    bodies.push(JSON.parse(String(init?.body)));
    return Response.json({
      ...meta,
      overrides: ["authors"],
      authors: [{ name: "直した人", source: "manual" }],
    });
  });
  const changes: WorkMeta[] = [];
  const client = new HttpClient("http://localhost", "t");
  const view = (m: WorkMeta) => (
    <MetaEditor client={client} workId="w" meta={m} onChange={(x) => changes.push(x)} />
  );
  render(view(meta), root);
  await vi.waitFor(() =>
    expect(root.querySelector("button")?.textContent).toBe("管理者用・作品情報を編集"),
  );
  root.querySelector("button")?.click();
  await vi.waitFor(() => expect(root.querySelector("form")).toBeTruthy());
  expect(root.textContent).toContain("自動取得・ファイル名");
  // Remove both authors, then add one.
  for (const name of ["山田花子", "鈴木一郎"])
    (root.querySelector(`[aria-label="${name} を外す"]`) as HTMLButtonElement).click();
  await Promise.resolve();
  input(root.querySelector('[aria-label="作者を追加"]'), "直した人");
  await Promise.resolve();
  const add = [...root.querySelectorAll("button")].find((b) => b.textContent === "＋ 追加");
  add?.click();
  await Promise.resolve();
  root.querySelector("form")?.dispatchEvent(new Event("submit"));
  await vi.waitFor(() => expect(changes).toHaveLength(1));
  expect(bodies).toEqual([{ authors: ["直した人"] }]);

  render(view(changes[0] as WorkMeta), root);
  root.querySelector("button")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("自動に戻す"));
  const reset = [...root.querySelectorAll("button")].find((b) => b.textContent === "自動に戻す");
  reset?.click();
  await vi.waitFor(() => expect(bodies).toHaveLength(2));
  expect(bodies[1]).toEqual({ authors: null });
});

it("does not add a name while an IME conversion is confirmed", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ admin: true }));
  render(
    <MetaEditor
      client={new HttpClient("http://localhost", "t")}
      workId="w"
      meta={meta}
      onChange={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelector("button")).toBeTruthy());
  root.querySelector("button")?.click();
  await vi.waitFor(() => expect(root.querySelector('[aria-label="作者を追加"]')).toBeTruthy());
  const field = root.querySelector('[aria-label="作者を追加"]') as HTMLInputElement;
  input(field, "やまだ");
  await Promise.resolve();
  field.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", isComposing: true }));
  await Promise.resolve();
  expect(field.value).toBe("やまだ");
  expect(root.textContent).not.toContain("やまだ ×");
});

it("shows each book's own information after a correction elsewhere", async () => {
  const fetched = (id: string, title: string) => ({
    id,
    title,
    seriesId: "s",
    seriesTitle: "s",
    pageCount: 1,
    progress: null,
    pages: [{ index: 0, width: 1, height: 1 }],
    settings: { shift: false, singlePages: [] },
    segments: [],
    meta: {
      ...meta,
      title,
      authors: [],
      publicationSeries: id === "a" ? "架空シリーズ" : undefined,
      publishers: id === "a" ? ["架空出版"] : [],
      originals: id === "a" ? ["架空原作"] : [],
      labels: id === "a" ? ["架空文庫"] : [],
      genres: id === "a" ? ["Mystery", "History"] : [],
      characters: id === "a" ? ["Iris"] : [],
      fromKomga: id === "a" ? ["genre", "original"] : undefined,
      fanzaNumbers: id === "a" ? ["d_000012", "d_123456"] : [],
    },
  });
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.endsWith("/api/v1/scan")) return Response.json({ admin: true });
    if (url.endsWith("/metadata-proposals"))
      return Response.json({ items: [], held: [], missing: [], version: "sample" });
    if (url.includes("/suggestions")) return Response.json({ open: [], accepted: [], hidden: [] });
    if (url.includes("/admin/works/a/metadata"))
      return Response.json({ ...meta, title: "直したA", overrides: ["title"] });
    if (url.endsWith("/api/v1/books/a")) return Response.json(fetched("a", "本A"));
    if (url.endsWith("/api/v1/books/b")) return Response.json(fetched("b", "本B"));
    void init;
    if (url.includes("/links")) return Response.json({ works: [], admin: true });
    return Response.json([]);
  });
  render(<Book serverId={server.id} bookId="a" />, root);
  await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("本A"));
  expect(root.textContent).toContain("FANZA商品番号 d_000012、d_123456");
  expect(root.textContent).toContain("出版社 架空出版");
  expect(root.textContent).toContain("レーベル 架空文庫");
  expect(root.textContent).toContain("シリーズ 架空シリーズ");
  expect([...root.querySelectorAll(".facet-values a")].map((a) => a.textContent)).toEqual([
    "Mystery",
    "History",
    "Iris",
  ]);
  const imported = [...root.querySelectorAll("p")].filter((p) =>
    p.textContent?.endsWith("Komga から"),
  );
  expect(imported.map((p) => p.textContent)).toEqual([
    "ジャンル MysteryHistory Komga から",
    "原作 架空原作 Komga から",
  ]);
  for (const [field, name] of Object.entries({
    publisher: "架空出版",
    label: "架空文庫",
    original: "架空原作",
    series: "架空シリーズ",
    fanza: "d_000012",
  })) {
    const link = [...root.querySelectorAll("a")].find((a) => a.textContent === name);
    expect(parseRoute(link?.hash ?? "")).toEqual({ name: "home", params: { [field]: name } });
  }
  const edit = () =>
    [...root.querySelectorAll("button")].find((b) => b.textContent === "管理者用・作品情報を編集");
  await vi.waitFor(() => expect(edit()).toBeTruthy());
  edit()?.click();
  await vi.waitFor(() => expect(root.querySelector(".meta-form input")).toBeTruthy());
  input(root.querySelector(".meta-form input"), "直したA");
  await Promise.resolve();
  root.querySelector(".meta-form")?.dispatchEvent(new Event("submit"));
  await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("直したA"));
  render(<Book serverId={server.id} bookId="b" />, root);
  await vi.waitFor(() => expect(root.querySelector("h1")?.textContent).toBe("本B"));
  expect(root.textContent).not.toContain("FANZA商品番号");
  expect(root.textContent).not.toContain("出版社");
  expect(root.querySelector(".facet-values")).toBeNull();
  expect(root.textContent).not.toContain("架空シリーズ");
});

it("round trips multiple values without splitting punctuation and keeps the tag", () => {
  const filter = {
    genre: ["A,B", "C & D"],
    tag: "t",
    publisher: "Press",
    label: ["Line", "Second"],
    original: ["One", "Two"],
    series: "Set",
    fanza: "d_000012",
  };
  const params = withFilter({ "page.self": "3", "genre.2": "stale" }, filter);
  expect(filterFromParams(params)).toEqual(filter);
  expect(params["page.self"]).toBeUndefined();
  expect(new URLSearchParams(filterQuery(filterFromParams(params))).getAll("genre")).toEqual(
    filter.genre,
  );
});

it("sorts visible metadata by recent or lifetime reading frequency", async () => {
  vi.stubGlobal("fetch", async (url: string) =>
    Response.json(
      [
        { name: "A", books: 3, frequency: { opens: 15, pages: 20, recent: 0.1 } },
        { name: "B", books: 1, frequency: { opens: 2, pages: 3, recent: 2.1 } },
      ].sort(() => (url.includes("rank=recent") ? -1 : 0)),
    ),
  );
  render(<FacetBrowser servers={[server]} params={{ browse: "genre" }} />, root);
  const first = () => root.querySelector("li")?.textContent;
  await vi.waitFor(() => expect(first()).toContain("閲覧 15回・20ページ"));
  const select = root.querySelector("select") as HTMLSelectElement;
  select.value = "popular";
  select.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(first()).toContain("閲覧 2回・3ページ"));
  const decay = root.querySelector("input[type=checkbox]") as HTMLInputElement;
  decay.checked = false;
  decay.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(first()).toContain("閲覧 15回・20ページ"));
});
