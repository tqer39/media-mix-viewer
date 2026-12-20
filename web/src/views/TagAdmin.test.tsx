import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import type { Group } from "../api/types";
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
  [...root.querySelectorAll('select[aria-label="タグ・コレクション"] option')].map(
    (o) => o.textContent,
  );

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
  const box = root.querySelector('[aria-label="タグを検索"]') as HTMLInputElement;
  box.value = "別名x";
  box.dispatchEvent(new Event("input"));
  await vi.waitFor(() => expect(options()).toHaveLength(2));
  expect(options()[1]).toContain("まとめ先");
});
