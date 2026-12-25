import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { MetadataProposals } from "./MetadataProposals";

const root = document.createElement("div");
it.each(
  [1280, 375].flatMap((width) =>
    [
      "https://example：bad.org/item",
      "javascript:alert(1)",
      "https://bad_.org/",
      "https://example.org/%",
      "https://example.org/%zz",
      "https://example.org/blocked",
    ].map((url) => ({ width, url })),
  ),
)("keeps invalid evidence $url rejectable at $width px", async ({ url, width }) => {
  vi.stubGlobal("innerWidth", width);
  const client = new HttpClient("https://example.org", "dummy");
  const reject = vi.spyOn(client, "decideMetadata").mockResolvedValue(undefined);
  vi.stubGlobal("fetch", async (path: string) =>
    Response.json(
      path.endsWith("/scan")
        ? { admin: true }
        : {
            version: "v",
            missing: [],
            held: [],
            items: [
              {
                id: "p",
                field: "author",
                source: "agent",
                value: "Example",
                reason: "Legacy evidence",
                evidenceValid: false,
                observedAt: "2026-01-01T00:00:00Z",
                url,
              },
            ],
          },
    ),
  );
  render(
    <MetadataProposals serverId="self" client={client} workId="w" onAccepted={() => {}} />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("Legacy evidence"));
  expect(root.querySelector("article a")).toBeNull();
  expect(root.querySelector<HTMLButtonElement>("article button.primary")?.disabled).toBe(true);
  expect(root.textContent).toContain("出典リンクを表示できません");
  root.querySelectorAll("article button").forEach((b) => {
    if (b.textContent === "却下") (b as HTMLButtonElement).click();
  });
  await vi.waitFor(() =>
    expect(reject).toHaveBeenCalledWith("w", "p", false, { version: "v", groupId: undefined }),
  );
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
});
it("shares only typed terms and selected fields; detaching a held tag is opt-in", async () => {
  const calls: unknown[] = [];
  document.body.append(root);
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (url.endsWith("/scan")) return Response.json({ admin: true });
    if (init.method === "POST") {
      calls.push(JSON.parse(String(init.body)));
      return Response.json({ token: "temporary" });
    }
    return Response.json({
      missing: ["genre", "circle"],
      version: "v",
      held: [{ id: "held", name: "Example" }],
      items: [
        {
          id: "p",
          field: "author",
          value: "Example",
          url: "https://example.org/item",
          evidenceValid: true,
          reason: "Edition matches",
          observedAt: "2026-01-01T00:00:00Z",
          source: "agent",
        },
      ],
    });
  });
  render(
    <MetadataProposals
      serverId="self"
      client={new HttpClient("https://example.org", "dummy")}
      workId="w"
      onAccepted={() => {}}
    />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain("Edition matches"));
  expect(root.textContent).toContain("保留中のタグ 1件");
  expect(root.textContent).toContain("「Example」");
  expect(root.textContent).toContain("「タグを編集」で外せます");
  const button = (text: string) =>
    [...root.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement;
  expect(button("一時トークンを発行").disabled).toBe(true);
  expect(root.querySelector<HTMLInputElement>("article input")?.checked).toBe(false);
  const input = root.querySelector<HTMLInputElement>("input[type=text]") as HTMLInputElement;
  input.value = "Selected";
  input.dispatchEvent(new Event("input"));
  root.querySelector<HTMLInputElement>("input[value=genre]")?.click();
  await vi.waitFor(() => expect(button("一時トークンを発行").disabled).toBe(false));
  button("一時トークンを発行").click();
  await vi.waitFor(() =>
    expect(calls).toEqual([{ terms: ["Selected"], fields: ["genre"], version: "v" }]),
  );
  await vi.waitFor(() => expect(button("採用").matches(":disabled")).toBe(false));
  button("採用").click();
  await vi.waitFor(() => expect(calls[1]).toEqual({ version: "v" }));
});

it("loads collection targets only on request and links to the volume", async () => {
  const client = new HttpClient("https://example.org", "dummy");
  vi.stubGlobal("fetch", async (path: string) =>
    Response.json(
      path.endsWith("/scan") ? { admin: true } : { version: "v", missing: [], held: [], items: [] },
    ),
  );
  const load = vi
    .spyOn(client, "metadataTargets")
    .mockResolvedValueOnce({
      items: [{ workId: "b", title: "Example", singleNumber: true, missing: ["genre"] }],
      more: true,
    })
    .mockResolvedValueOnce({ items: [], more: false });
  render(
    <MetadataProposals serverId="self" client={client} workId="w" onAccepted={() => {}} />,
    root,
  );
  const click = (label: string) =>
    [...root.querySelectorAll("button")].find((b) => b.textContent === label)?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("収集対象を表示"));
  expect(load).not.toHaveBeenCalled();
  click("収集対象を表示");
  await vi.waitFor(() =>
    expect(root.querySelector('a[href="#/s/self/book/b"]')?.textContent).toBe("Example"),
  );
  expect(root.textContent).toContain("商品番号1件");
  expect(root.textContent).toContain("ジャンル");
  click("次へ");
  await vi.waitFor(() => expect(load).toHaveBeenLastCalledWith(25, 25));
});
