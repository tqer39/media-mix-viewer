import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import type { WorkMeta } from "../api/types";
import { parseRoute } from "../router";
import { saveServers, DEFAULT_SERVER as server } from "../servers";
import { Home } from "./Home";
import { MetaEditor } from "./MetaPanel";
import { Byline, FilterBar } from "./Search";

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
  render(<FilterBar servers={[server]} filter={{ author: "山田花子", sort: "author" }} />, root);
  const target = root.querySelector("select") as HTMLSelectElement;
  target.value = "author";
  target.dispatchEvent(new Event("change"));
  await vi.waitFor(() =>
    expect(root.querySelector("datalist option")?.textContent).toBe("山田花子（4 件）"),
  );
  input(root.querySelector("input[type=search]"), " 花子 ");
  await new Promise((r) => setTimeout(r));
  root.querySelector("form")?.dispatchEvent(new Event("submit"));
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    filter: { q: "花子", target: "author", author: "山田花子", sort: "author" },
  });

  const chip = [...root.querySelectorAll(".chip")].find((c) => c.textContent?.includes("山田花子"));
  (chip as HTMLButtonElement).click();
  expect(parseRoute(location.hash)).toEqual({ name: "home", filter: { sort: "author" } });
});

it("sorts by each field in both directions", () => {
  render(<FilterBar servers={[]} />, root);
  const sort = root.querySelectorAll("select")[1] as HTMLSelectElement;
  expect([...sort.options].map((o) => o.textContent)).toContain("作者 ↓");
  sort.value = "circle:desc";
  sort.dispatchEvent(new Event("change"));
  expect(parseRoute(location.hash)).toEqual({
    name: "home",
    filter: { sort: "circle", order: "desc" },
  });
});

it("links each author and circle to its works", () => {
  render(<Byline meta={meta} />, root);
  expect(root.textContent).toBe("山田花子 ・ 鈴木一郎 ／ 架空サークル");
  const link = root.querySelector("a") as HTMLAnchorElement;
  expect(parseRoute(link.getAttribute("href") ?? "")).toEqual({
    name: "home",
    filter: { author: "山田花子" },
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
          meta,
        },
      ]);
    return Response.json([]);
  });
  render(<Home filter={{ circle: "架空サークル" }} />, root);
  await vi.waitFor(() => expect(root.querySelector(".card-title")?.textContent).toBe("星の庭"));
  expect(urls.some((u) => u.includes("/api/v1/series"))).toBe(false);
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
