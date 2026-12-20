import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { WorkTags } from "./WorkTags";

// All names are invented.
const root = document.createElement("div");
afterEach(() => {
  render(null, root);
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

it("groups tags by kind and offers a character's original", async () => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(<WorkTags client={new HttpClient("http://localhost", "t")} workId="w" />, root);
  await vi.waitFor(() => expect(root.querySelectorAll(".tag-kind")).toHaveLength(3));
  const text = (kind: string) => root.querySelector(`.tag-kind-${kind}`)?.textContent ?? "";
  expect(text("content")).toContain("自動 ・ 日常");
  expect(text("character")).toContain("架空の主人公");
  // The character's original is offered, not attached.
  const offer = root.querySelector(".tag-kind-original .suggest") as HTMLButtonElement;
  expect(offer.textContent).toContain("架空原作");
  offer.click();
  await vi.waitFor(() => expect(calls.some((c) => c.url.endsWith("/groups/o/books"))).toBe(true));
  expect(calls.find((c) => c.url.endsWith("/groups/o/books"))?.body).toEqual({
    action: "add",
    bookId: "w",
    segmentId: "",
  });
});

it("adds through an alias instead of creating a variant", async () => {
  const calls: { url: string; body?: unknown }[] = [];
  serve(true, calls);
  render(<WorkTags client={new HttpClient("http://localhost", "t")} workId="w" />, root);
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

it("shows viewers links, not editing controls", async () => {
  serve(false, []);
  render(<WorkTags client={new HttpClient("http://localhost", "t")} workId="w" />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("a.chip")).toHaveLength(2));
  expect(root.querySelector("input")).toBeNull();
  expect(root.querySelector("button")).toBeNull();
});
