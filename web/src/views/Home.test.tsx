import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { listHref } from "../listing";
import { useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { Home } from "./Home";

const root = document.createElement("div");
function RoutedHome() {
  const route = useRoute();
  return <Home params={route.name === "home" ? route.params : undefined} />;
}
const urls: string[] = [];
beforeEach(() => {
  saveServers([DEFAULT_SERVER]);
  urls.length = 0;
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url.startsWith("/api/v1/series?")) {
      const q = new URLSearchParams(url.split("?")[1]);
      const offset = Number(q.get("offset"));
      const items = Array.from(
        { length: Math.min(Number(q.get("limit")), 100 - offset) },
        (_, i) => ({
          id: `s${offset + i}`,
          title: `Series ${offset + i}`,
          bookCount: 1,
          coverBookId: `b${offset + i}`,
        }),
      );
      return Response.json(items, { headers: { "X-Total-Count": "100" } });
    }
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    if (url.includes("/thumbnail")) return new Response(null, { status: 404 });
    return Response.json([]);
  });
});
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});
const cards = () => root.querySelectorAll("ul.grid > li");
const button = (label: string) =>
  root.querySelector(`[aria-label="${label}"]`) as HTMLButtonElement;

it("loads one page at a time and keeps page and size in the URL", async () => {
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  expect(urls).toContain("/api/v1/series?offset=0&limit=48");
  expect(root.querySelector(".list-count")?.textContent).toBe("100 件");
  expect(root.textContent).toContain("1 / 3 ページ");

  button("次のページ").click();
  await vi.waitFor(() => expect(root.textContent).toContain("2 / 3 ページ"));
  expect(location.hash).toBe("#/?page.self=2");
  expect(urls).toContain("/api/v1/series?offset=48&limit=48");
  // Back links from a work return to this page.
  expect(listHref()).toBe("#/?page.self=2");

  const size = root.querySelector('[aria-label="1 ページの件数"]') as HTMLSelectElement;
  size.value = "24";
  size.dispatchEvent(new Event("change"));
  // Item 49 stays in view: it is on page 3 of 24.
  await vi.waitFor(() => expect(root.textContent).toContain("3 / 5 ページ"));
  expect(cards()[0]?.textContent).toContain("Series 48");
  expect(new URLSearchParams(location.hash.slice(3)).get("page.self")).toBe("3");
  expect(localStorage.getItem("mmv.listPageSize")).toBe("24");

  const jump = root.querySelector('[aria-label="ページ指定"]') as HTMLInputElement;
  jump.value = "5";
  jump.dispatchEvent(new Event("input"));
  await Promise.resolve();
  jump.form?.dispatchEvent(new Event("submit", { cancelable: true }));
  await vi.waitFor(() => expect(cards()).toHaveLength(4));
});

it("opens at the page in the URL with the size stored on the device", async () => {
  localStorage.setItem("mmv.listPageSize", "96");
  location.hash = "#/?page.self=2";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(4));
  expect(urls).toContain("/api/v1/series?offset=96&limit=96");
});

it("moves a page past the end to the last page", async () => {
  location.hash = "#/?page.self=9";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(location.hash).toBe("#/?page.self=3"));
  await vi.waitFor(() => expect(cards()).toHaveLength(4));
});

it("pages a group filter from the URL and restarts at page 1 when it is cleared", async () => {
  const book = (i: number) => ({ id: `b${i}`, title: `Vol ${i}`, seriesTitle: "S", pageCount: 1 });
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url === "/api/v1/groups") return Response.json([{ id: "g", kind: "tag", name: "T" }]);
    if (url.startsWith("/api/v1/groups/g/books?")) {
      const offset = Number(new URLSearchParams(url.split("?")[1]).get("offset"));
      return Response.json([book(offset)], { headers: { "X-Total-Count": "60" } });
    }
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    return Response.json([]);
  });
  location.hash = "#/?group.self=g&page.self=2";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("2 / 2 ページ"));
  expect(root.querySelector(".list-count")?.textContent).toBe("60 件");
  expect(urls).toContain("/api/v1/groups/g/books?offset=48&limit=48");
  expect(urls.some((u) => u.startsWith("/api/v1/series?"))).toBe(false);
  expect(root.querySelector(".groups ol")?.getAttribute("start")).toBe("49");
  const select = root.querySelector(".groups select") as HTMLSelectElement;
  select.value = "";
  select.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(location.hash).toBe("#/"));
});
