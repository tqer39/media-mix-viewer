import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { groupsChanged } from "../groupChanges";
import { WorkTags } from "./WorkTags";

// All names are invented.
const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
});

const kinds = [
  { id: "content", label: "内容", weight: 1 },
  { id: "character", label: "キャラクター", weight: 3 },
  { id: "original", label: "原作", weight: 3 },
];
const groups = [
  { id: "c", kind: "tag", tagKind: "character", name: "架空の主人公", originals: ["o"], count: 1 },
  {
    id: "o",
    kind: "tag",
    tagKind: "original",
    name: "架空原作",
    aliases: ["かくうげんさく"],
    count: 0,
  },
  { id: "t", kind: "tag", tagKind: "content", name: "日常", count: 1 },
];

function serve(admin: boolean, calls: { url: string; body?: unknown }[]) {
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (url.includes("/suggestions") && !init?.body)
      return Response.json({
        open: [
          {
            key: "g:o",
            name: "架空原作",
            tagKind: "original",
            new: false,
            strength: 0.9,
            reasons: [{ text: "キャラクターの原作" }],
          },
          {
            key: "n:content/候補",
            name: "候補",
            tagKind: "content",
            new: true,
            strength: 0.5,
            reasons: [{ text: "同じシリーズの作品" }],
          },
        ],
        accepted: [{ key: "g:t", name: "日常", tagKind: "content", new: false }],
        hidden: [{ key: "g:c", name: "人物", tagKind: "character", new: false }],
      });
    if (url.endsWith("/api/v1/tag-kinds")) return Response.json(kinds);
    if (url.endsWith("/api/v1/groups")) return Response.json(groups);
    if (url.endsWith("/api/v1/scan")) return Response.json({ admin });
    if (url.endsWith("/works/w/groups"))
      return Response.json([
        { groupId: "c", segmentId: "", auto: false },
        { groupId: "t", segmentId: "", auto: true },
      ]);
    return new Response(null, { status: 204 });
  });
}

const input = (el: Element | null, value: string) => {
  const i = el as HTMLInputElement;
  i.value = value;
  i.dispatchEvent(new Event("input"));
};

async function startEditing() {
  await vi.waitFor(() => expect(root.querySelector(".edit-tags")).toBeTruthy());
  root.querySelector<HTMLButtonElement>(".edit-tags")?.click();
}
it("groups tags by kind and offers a character's original", async () => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(
    <WorkTags serverId="demo" client={new HttpClient("http://localhost", "t")} workId="w" />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelectorAll("a.chip")).toHaveLength(2));
  expect(root.querySelector("input")).toBeNull();
  expect(calls.some((c) => c.url.includes("/suggestions"))).toBe(false);
  await startEditing();
  await vi.waitFor(() => expect(root.querySelectorAll(".tag-kind")).toHaveLength(3));
  const text = (kind: string) => root.querySelector(`.tag-kind-${kind}`)?.textContent ?? "";
  expect(text("content")).toContain("自動 ・ 日常");
  expect(text("character")).toContain("架空の主人公");
  // The character's original is offered, not attached.
  await vi.waitFor(() => expect(root.textContent).toContain("キャラクターの原作"));
  expect(root.textContent).toContain("新規の候補");
  root.querySelector<HTMLButtonElement>('[aria-label="架空原作を採用"]')?.click();
  await vi.waitFor(() =>
    expect(calls.find((c) => c.url.includes("/suggestions") && c.body)?.body).toEqual({
      action: "accept",
      items: [{ key: "g:o", segmentId: "" }],
    }),
  );
});

it("adds through an alias instead of creating a variant", async () => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(
    <WorkTags serverId="demo" client={new HttpClient("http://localhost", "t")} workId="w" />,
    root,
  );
  await startEditing();
  await vi.waitFor(() => expect(root.querySelector('[aria-label="原作を追加"]')).toBeTruthy());
  input(root.querySelector('[aria-label="原作を追加"]'), "かくうげんさく");
  await Promise.resolve();
  const add = root.querySelector(
    ".tag-kind-original .chips:last-child button",
  ) as HTMLButtonElement;
  add.click();
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/groups/o/books"))).toBe(true));
  expect(calls.some((c) => c.url.endsWith("/api/v1/groups") && c.body)).toBe(false);
});

it("loads the tags again after a bulk change", async () => {
  document.body.append(root);
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  const client = new HttpClient("", "t");
  render(<WorkTags client={client} workId="w" serverId="self" />, root);
  const loaded = () => calls.some((c) => c.url.endsWith("/works/w/groups"));
  await vi.waitFor(() => expect(root.textContent).toContain("日常"));
  calls.length = 0;
  groupsChanged();
  await vi.waitFor(() => expect(loaded()).toBe(true));
});

it("shows viewers links, not editing controls", async () => {
  const calls: { url: string }[] = [];
  serve(false, calls);
  render(
    <WorkTags serverId="demo" client={new HttpClient("http://localhost", "t")} workId="w" />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelectorAll("a.chip")).toHaveLength(2));
  expect(calls.some((c) => c.url.includes("/suggestions"))).toBe(false);
  expect(root.querySelector("input")).toBeNull();
  expect(root.querySelector("button")).toBeNull();
  expect(root.querySelector("a.chip")?.getAttribute("href")).toContain("#/tags?server=demo&group=");
});

it.each([
  ["今後出さない", "hide", "g:o"],
  ["採用を取り消す", "undo", "g:t"],
  ["再表示", "show", "g:c"],
])("sends %s for its candidate", async (label, action, key) => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(
    <WorkTags serverId="demo" client={new HttpClient("http://localhost", "t")} workId="w" />,
    root,
  );
  await startEditing();
  await vi.waitFor(() => expect(root.textContent).toContain(label));
  [...root.querySelectorAll("button")].find((b) => b.textContent === label)?.click();
  await vi.waitFor(() =>
    expect(calls.find((c) => c.body)?.body).toEqual({ action, items: [{ key, segmentId: "" }] }),
  );
});

it("accepts selected tags and maps a new term to an existing tag", async () => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(
    <WorkTags serverId="demo" client={new HttpClient("http://localhost", "t")} workId="w" />,
    root,
  );
  await startEditing();
  await vi.waitFor(() => expect(root.querySelectorAll('input[type="checkbox"]')).toHaveLength(2));
  document.body.append(root);
  const select = root.querySelector<HTMLSelectElement>('[aria-label="候補の登録先"]');
  if (!select) throw Error("missing select");
  select.value = "t";
  select.dispatchEvent(new Event("change"));
  for (const box of root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')) {
    box.click();
    await Promise.resolve();
  }
  await vi.waitFor(() => expect(root.textContent).toContain("選択したタグを採用（2）"));
  [...root.querySelectorAll("button")]
    .find((b) => b.textContent?.includes("選択したタグ"))
    ?.click();
  await vi.waitFor(() =>
    expect(calls.find((c) => c.body)?.body).toEqual({
      action: "accept",
      items: [
        { key: "g:o", segmentId: "" },
        { key: "n:content/候補", name: "候補", tagKind: "content", segmentId: "", into: "t" },
      ],
    }),
  );
});

it("keeps the dock for a new tab and closes it for in-place navigation", async () => {
  serve(false, []);
  const onBrowse = vi.fn();
  render(
    <WorkTags
      client={new HttpClient("http://localhost", "t")}
      workId="w"
      serverId="demo"
      onBrowse={onBrowse}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.querySelector("a.chip")).toBeTruthy());
  const link = root.querySelector("a.chip");
  link?.dispatchEvent(new MouseEvent("click", { ctrlKey: true }));
  expect(onBrowse).not.toHaveBeenCalled();
  link?.dispatchEvent(new MouseEvent("click"));
  expect(onBrowse).toHaveBeenCalledOnce();
});
