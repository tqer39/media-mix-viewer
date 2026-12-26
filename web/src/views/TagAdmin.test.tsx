import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import type { Group } from "../api/types";
import { parseRoute } from "../router";
import { endpointTagOf } from "../servers";
import { Groups } from "./Groups";
import { TagAdmin } from "./TagAdmin";

// All names are invented.
const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
});
const kinds = [
  { id: "content", label: "内容", weight: 1 },
  { id: "original", label: "原作", weight: 3 },
];
const groups: Group[] = [
  { id: "a", kind: "tag", tagKind: "original", name: "架空原作", count: 2 },
  { id: "b", kind: "tag", tagKind: "content", name: "まとめ先", aliases: ["別名X"], count: 5 },
  { id: "c", kind: "collection", name: "棚", count: 1 },
];

it("merges only after a confirmation that names both tags", async () => {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    calls.push(url);
    return new Response(null, { status: 204 });
  });
  const changes: (string | undefined)[] = [];
  render(
    <TagAdmin
      client={new HttpClient("http://localhost", "t")}
      group={groups[0] as Group}
      groups={groups}
      kinds={kinds}
      onChange={(id) => changes.push(id)}
    />,
    root,
  );
  const selects = root.querySelectorAll("select");
  const select = selects[selects.length - 1] as HTMLSelectElement;
  select.value = "b";
  select.dispatchEvent(new Event("change"));
  await Promise.resolve();
  [...root.querySelectorAll("button")].find((b) => b.textContent === "まとめる")?.click();
  await Promise.resolve();
  expect(calls).toEqual([]);
  expect(root.textContent).toContain("原作 · 架空原作（2 件）を 内容 · まとめ先（5 件）");
  expect(root.textContent).toContain("元に戻せません");
  [...root.querySelectorAll("button")].find((b) => b.textContent === "まとめて消す")?.click();
  await vi.waitFor(() => expect(changes).toEqual(["b"]));
  expect(calls).toEqual(["http://localhost/api/v1/groups/a/merge"]);
});

function serve() {
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.endsWith("/api/v1/groups")) return Response.json(groups);
    if (url.endsWith("/api/v1/tag-kinds")) return Response.json(kinds);
    if (url.endsWith("/api/v1/scan")) return Response.json({ admin: true });
    return Response.json([]);
  });
}
const options = () =>
  [...root.querySelectorAll(".groups select:first-of-type option")].map((o) => o.textContent);

it("keeps the book page panel to collections", async () => {
  serve();
  render(<Groups client={new HttpClient("http://localhost", "t")} serverId="s" bookId="w" />, root);
  await vi.waitFor(() => expect(options()).toHaveLength(2));
  expect(options()[1]).toContain("棚");
  expect(root.textContent).not.toContain("のタグを作成");
});

it("finds tags by name and alias in a long list", async () => {
  serve();
  render(<Groups client={new HttpClient("http://localhost", "t")} serverId="s" />, root);
  await vi.waitFor(() => expect(options()).toHaveLength(4));
  const box = root.querySelector('[aria-label="タグ・コレクションを検索"]') as HTMLInputElement;
  box.value = "別名x";
  box.dispatchEvent(new Event("input"));
  await vi.waitFor(() => expect(options()).toHaveLength(2));
  expect(options()[1]).toContain("まとめ先");
});

it("keeps browsing separate from edits and filters by kind and alias", async () => {
  serve();
  const client = new HttpClient("http://localhost", "t");
  render(<Groups client={client} serverId="s" browse="tag" />, root);
  const badges = () =>
    [...root.querySelectorAll(".group-options button")].map((b) => b.textContent);
  await vi.waitFor(() => expect(badges()).toHaveLength(2));
  expect(root.querySelector(".danger")).toBeNull();
  expect(root.querySelector('[aria-label="名前"]')).toBeNull();
  const kind = root.querySelector<HTMLSelectElement>('[aria-label="種類で絞り込み"]');
  if (!kind) throw Error("missing filter");
  kind.value = "original";
  kind.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(badges()).toEqual(["原作 架空原作 2"]));
  kind.value = "";
  kind.dispatchEvent(new Event("change"));
  const input = root.querySelector<HTMLInputElement>('input[type="search"]');
  if (!input) throw Error("missing search");
  input.value = "別名x";
  input.dispatchEvent(new Event("input"));
  await vi.waitFor(() => expect(badges()).toEqual(["内容 まとめ先 5"]));
  root.querySelector<HTMLButtonElement>(".edit-groups")?.click();
  await vi.waitFor(() => expect(root.querySelector('[aria-label="名前"]')).toBeTruthy());
  expect(root.textContent).not.toContain("コレクションを作成");
});

it("tells beside a tag how many volumes in the trash have it", async () => {
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.endsWith("/groups"))
      return Response.json([
        { ...groups[0], id: "x", name: "片付け", count: 0, trashCount: 1200 },
        { ...groups[0], id: "y", name: "ほか", count: 0 },
      ]);
    if (url.endsWith("/scan")) return Response.json({ admin: true });
    return Response.json([]);
  });
  render(
    <Groups client={new HttpClient("http://localhost", "t")} serverId="s" browse="tag" />,
    root,
  );
  const badges = () =>
    [...root.querySelectorAll(".group-options button")].map((b) => b.textContent);
  await vi.waitFor(() => expect(badges()).toHaveLength(2));
  expect(badges().filter((b) => b?.includes("片付け 0（ゴミ箱に 1,200）"))).toHaveLength(1);
  expect(badges().filter((b) => b?.includes("ゴミ箱"))).toHaveLength(1);
});

it("opens each matching story at its first page on the same endpoint", async () => {
  const urls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url.endsWith("/groups")) return Response.json(groups);
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    if (url.includes("/groups/a/books?"))
      return Response.json(
        [
          {
            id: "w",
            title: "架空の本",
            seriesTitle: "物語",
            pageCount: 5,
            matchedSegments: [
              { id: "x", title: "出発", startPage: 0, endPage: 1 },
              { id: "y", title: "帰り道", startPage: 3, endPage: 4 },
            ],
          },
        ],
        { headers: { "X-Total-Count": "1" } },
      );
    return Response.json([]);
  });
  render(
    <Groups
      client={new HttpClient("http://localhost", "t")}
      serverId="self"
      browse="tag"
      selected="a"
      onSelect={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelectorAll(".chapter-matches a")).toHaveLength(2));
  const links = [...root.querySelectorAll<HTMLAnchorElement>(".chapter-matches a")];
  expect(links.map((a) => parseRoute(a.hash))).toEqual(
    [0, 3].map((page) => ({
      name: "reader",
      serverId: "self",
      bookId: "w",
      page,
      at: endpointTagOf("self"),
    })),
  );
  expect(links[1]?.textContent).toContain("帰り道");
  expect(root.querySelectorAll("ol > li")).toHaveLength(1);
  expect(root.querySelector('a[href="#/s/self/read/w"]')).toBeTruthy();
  expect(root.querySelector(".edit-groups")).toBeNull();
  expect(urls.some((url) => url.includes("/books/w/"))).toBe(false);
});
