import { render } from "preact";
import { useRef } from "preact/hooks";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { listHref, listPosition, saveListPosition } from "../listing";
import { useRoute } from "../router";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { Home } from "./Home";

const root = document.createElement("div");
function RoutedHome() {
  const route = useRoute();
  if (route.name === "manga") return <Home shelf={false} params={route.params} />;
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
  expect(location.hash).toBe("#/?size=48&page.self=2");
  // The page is asked for after its number is drawn.
  await vi.waitFor(() => expect(urls).toContain("/api/v1/series?offset=48&limit=48"));
  // Back links from a work return to this page.
  expect(listHref()).toBe("#/?size=48&page.self=2");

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

it("pins the page size into the URL so the URL keeps its items", async () => {
  location.hash = "#/?page.self=2";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(location.hash).toBe("#/?page.self=2&size=48"));
  render(null, root);
  // A later change of the stored size does not change what this URL shows.
  localStorage.setItem("mmv.listPageSize", "96");
  urls.length = 0;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  expect(urls).toContain("/api/v1/series?offset=48&limit=48");
});

it("moves a page past the end to the last page without a history entry", async () => {
  location.hash = "#/?page.self=9&size=48";
  const entries = history.length;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(location.hash).toBe("#/?page.self=3&size=48"));
  expect(history.length).toBe(entries);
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
  await vi.waitFor(() => expect(root.querySelector(".list-count")?.textContent).toBe("60 件"));
  expect(urls).toContain("/api/v1/groups/g/books?offset=48&limit=48");
  expect(urls.some((u) => u.startsWith("/api/v1/series?"))).toBe(false);
  expect(root.querySelector(".groups ol")?.getAttribute("start")).toBe("49");
  const select = root.querySelector(".groups select") as HTMLSelectElement;
  select.value = "";
  select.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(location.hash).toBe("#/?size=48"));
});

it("corrects a group page past the end without a history entry", async () => {
  vi.stubGlobal("fetch", async (url: string) => {
    if (url === "/api/v1/groups") return Response.json([{ id: "g", kind: "tag", name: "T" }]);
    if (url.startsWith("/api/v1/groups/g/books?")) {
      const offset = Number(new URLSearchParams(url.split("?")[1]).get("offset"));
      const items = offset < 60 ? [{ id: "b", title: "V", seriesTitle: "S", pageCount: 1 }] : [];
      return Response.json(items, { headers: { "X-Total-Count": "60" } });
    }
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    return Response.json([]);
  });
  location.hash = "#/?size=48&group.self=g&page.self=9";
  const entries = history.length;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(location.hash).toBe("#/?size=48&group.self=g&page.self=2"));
  expect(history.length).toBe(entries);
});

it("restores the scroll position even when the list fails to load", async () => {
  vi.stubGlobal("fetch", async () => new Response(null, { status: 500 }));
  saveListPosition("#/?size=48", 500);
  const scroll = vi.fn();
  vi.stubGlobal("scrollTo", scroll);
  location.hash = "#/?size=48";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelector(".notice")).toBeTruthy());
  await vi.waitFor(() => expect(scroll).toHaveBeenCalledWith(0, 500));
});

it("corrects two connections past the end at once without undoing each other", async () => {
  saveServers([DEFAULT_SERVER, { ...DEFAULT_SERVER, id: "x", name: "X" }]);
  location.hash = "#/?size=48&page.self=9&page.x=9";
  render(<RoutedHome />, root);
  await vi.waitFor(() => {
    const q = new URLSearchParams(location.hash.slice(3));
    expect([q.get("page.self"), q.get("page.x")]).toEqual(["3", "3"]);
  });
});

it("keeps the position to restore when the short list fires scroll events while loading", async () => {
  saveListPosition("#/?size=48", 700);
  const scroll = vi.fn();
  vi.stubGlobal("scrollTo", scroll);
  const respond = fetch;
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.startsWith("/api/v1/series?")) await held;
    return respond(url);
  });
  location.hash = "#/?size=48";
  render(<RoutedHome />, root);
  await new Promise((resolve) => setTimeout(resolve, 60));
  // The browser clamps the position of the still empty page and reports it.
  dispatchEvent(new Event("scroll"));
  release();
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  await vi.waitFor(() => expect(scroll).toHaveBeenCalledWith(0, 700));
});

it("shows the same layout in the options of every connection", async () => {
  saveServers([DEFAULT_SERVER, { ...DEFAULT_SERVER, id: "x", name: "X" }]);
  location.hash = "#/?size=48";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelectorAll(".list-tools-wide")).toHaveLength(2));
  const widths = () =>
    Array.from(
      root.querySelectorAll<HTMLSelectElement>(".list-tools-wide label:nth-of-type(1) select"),
      (s) => s.value,
    );
  const first = root.querySelector(".list-tools-wide label select") as HTMLSelectElement;
  first.value = "full";
  first.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(widths()).toEqual(["full", "full"]));
  const second = root.querySelectorAll<HTMLSelectElement>(
    ".list-tools-wide label:nth-of-type(2) select",
  )[1];
  if (!second) throw new Error("no thumbnail select");
  second.value = "small";
  second.dispatchEvent(new Event("change"));
  // Changing the thumbnail size in the other section keeps the new width.
  expect(JSON.parse(localStorage.getItem("mmv.listLayout") ?? "{}")).toEqual({
    width: "full",
    card: "small",
  });
});

function adminGroups(groups: { id: string; name: string; count?: number }[], requests: string[]) {
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    requests.push(`${init?.method ?? "GET"} ${url}`);
    if (url === "/api/v1/groups") return Response.json(groups.map((g) => ({ ...g, kind: "tag" })));
    if (url.startsWith("/api/v1/groups/") && url.includes("/books?"))
      return Response.json([], { headers: { "X-Total-Count": "0" } });
    if (url.endsWith("/scan")) return Response.json({ admin: true });
    if (url.startsWith("/api/v1/series?"))
      return Response.json([], { headers: { "X-Total-Count": "0" } });
    return Response.json([]);
  });
}

it("drops a pending deletion when the filter changes through the URL", async () => {
  const requests: string[] = [];
  adminGroups(
    [
      { id: "a", name: "A" },
      { id: "b", name: "B" },
    ],
    requests,
  );
  location.hash = "#/?size=48&group.self=a";
  render(<RoutedHome />, root);
  const remove = () =>
    Array.from(root.querySelectorAll<HTMLButtonElement>(".groups button.danger"))[0];
  await vi.waitFor(() => expect(root.querySelector(".edit-groups")).toBeTruthy());
  expect(remove()).toBeUndefined();
  root.querySelector<HTMLButtonElement>(".edit-groups")?.click();
  await vi.waitFor(() => expect(remove()?.textContent).toBe("削除"));
  // After the other group is drawn the panel starts over and then asks for its books.
  const asked = (id: string) =>
    requests.filter((r) => r.startsWith(`GET /api/v1/groups/${id}/books?`)).length;
  location.hash = "#/?size=48&group.self=b";
  await vi.waitFor(() =>
    expect(root.querySelector<HTMLSelectElement>(".groups select")?.value).toBe("b"),
  );
  await vi.waitFor(() => expect(asked("b")).toBe(1));
  remove()?.click();
  await vi.waitFor(() => expect(remove()?.textContent).toBe("全作品から削除する"));
  // Browser back to A: the confirmation was for B and must not apply to A.
  const before = asked("a");
  location.hash = "#/?size=48&group.self=a";
  await vi.waitFor(() =>
    expect(root.querySelector<HTMLSelectElement>(".groups select")?.value).toBe("a"),
  );
  expect(remove()?.textContent).toBe("削除");
  await vi.waitFor(() => expect(asked("a")).toBeGreaterThan(before));
  remove()?.click();
  // The click only asks again.
  await vi.waitFor(() => expect(remove()?.textContent).toBe("全作品から削除する"));
  expect(requests.filter((r) => r.startsWith("DELETE"))).toEqual([]);
});

it.each([undefined, 3])(
  "tells what a deletion takes from hidden volumes (%s)",
  async (hiddenCount) => {
    adminGroups([{ id: "a", name: "A", ...(hiddenCount && { hiddenCount }) }], []);
    location.hash = "#/?size=48&group.self=a";
    render(<RoutedHome />, root);
    await vi.waitFor(() => expect(root.querySelector(".edit-groups")).toBeTruthy());
    root.querySelector<HTMLButtonElement>(".edit-groups")?.click();
    await vi.waitFor(() => expect(root.querySelector(".groups button.danger")).toBeTruthy());
    root.querySelector<HTMLButtonElement>(".groups button.danger")?.click();
    await vi.waitFor(() => expect(root.textContent).toContain("全作品から削除します"));
    const text = "隠した本に 3 件付いています。消すと、戻しても付きません。";
    expect(!!root.textContent?.includes(text)).toBe(!!hiddenCount);
    expect(root.textContent?.includes("隠した本")).toBe(!!hiddenCount);
  },
);

it.each([undefined, 3])("tells of the volumes in the trash (%s)", async (trashCount) => {
  adminGroups([{ id: "a", name: "A", count: 0, ...(trashCount && { trashCount }) }], []);
  location.hash = "#/?size=48&group.self=a";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelector(".edit-groups")).toBeTruthy());
  await vi.waitFor(() =>
    expect(root.querySelector('.groups option[value="a"]')?.textContent).toContain(
      trashCount ? "A（0、ゴミ箱に 3）" : "A（0）",
    ),
  );
  root.querySelector<HTMLButtonElement>(".edit-groups")?.click();
  await vi.waitFor(() => expect(root.querySelector(".groups button.danger")).toBeTruthy());
  root.querySelector<HTMLButtonElement>(".groups button.danger")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("全作品から削除します"));
  const text = "ゴミ箱の本に 3 件付いています。消すと、戻しても付きません。";
  expect(!!root.textContent?.includes(text)).toBe(!!trashCount);
  expect(root.textContent?.includes("ゴミ箱")).toBe(!!trashCount);
});

it("drops a filter that names a deleted group without a history entry", async () => {
  adminGroups([{ id: "a", name: "A" }], []);
  location.hash = "#/?size=48&group.self=missing&page.self=2";
  const entries = history.length;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(location.hash).toBe("#/?size=48"));
  expect(history.length).toBe(entries);
  await vi.waitFor(() => expect(root.querySelector(".error")).toBeNull());
});

it("does not record scrolling after the list URL was left", async () => {
  // The list stays mounted for a moment after the URL changes, as during navigation.
  function Lagging() {
    const route = useRoute();
    const last = useRef<Record<string, string> | undefined>(undefined);
    if (route.name === "home") last.current = route.params;
    return <Home params={last.current} />;
  }
  const y = (value: number) =>
    Object.defineProperty(window, "scrollY", { value, configurable: true });
  location.hash = "#/?size=48";
  render(<Lagging />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  y(600);
  dispatchEvent(new Event("scroll"));
  expect(listPosition("#/?size=48")).toBe(600);
  location.hash = "#/s/self/series/s3";
  await new Promise((resolve) => setTimeout(resolve, 20));
  // The next screen is short; the browser clamps the position and reports it.
  y(0);
  dispatchEvent(new Event("scroll"));
  expect(listPosition("#/?size=48")).toBe(600);
  y(0);
});

it("drops a filter whose group was deleted in another tab after the list was loaded", async () => {
  let groups = [
    { id: "a", name: "A", kind: "tag" },
    { id: "b", name: "B", kind: "tag" },
  ];
  vi.stubGlobal("fetch", async (url: string) => {
    if (url === "/api/v1/groups") return Response.json(groups);
    const m = /^\/api\/v1\/groups\/(\w+)\/books\?/.exec(url);
    if (m)
      return groups.some((g) => g.id === m[1])
        ? Response.json([], { headers: { "X-Total-Count": "0" } })
        : Response.json({ error: "not found" }, { status: 404 });
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    return Response.json([], { headers: { "X-Total-Count": "0" } });
  });
  location.hash = "#/?size=48&group.self=a";
  render(<RoutedHome />, root);
  const selected = () => root.querySelector<HTMLSelectElement>(".groups select")?.value;
  await vi.waitFor(() => expect(selected()).toBe("a"));
  location.hash = "#/?size=48&group.self=b";
  await vi.waitFor(() => expect(selected()).toBe("b"));
  // Another tab deletes A; this tab still holds the list that includes it.
  groups = groups.filter((g) => g.id !== "a");
  location.hash = "#/?size=48&group.self=a";
  await vi.waitFor(() => expect(location.hash).toBe("#/?size=48"));
  await vi.waitFor(() => expect(root.querySelector(".error")).toBeNull());
});

it("does not treat the previous group's 404 as the next group's", async () => {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    calls.push(url);
    if (url === "/api/v1/groups")
      return Response.json([
        { id: "a", name: "A", kind: "tag" },
        { id: "b", name: "B", kind: "tag" },
      ]);
    // A stays listed but its books keep failing.
    if (url.startsWith("/api/v1/groups/a/books?"))
      return Response.json({ error: "not found" }, { status: 404 });
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    return Response.json([], { headers: { "X-Total-Count": "0" } });
  });
  const count = (prefix: string) => calls.filter((u) => u.startsWith(prefix)).length;
  const groupLists = () => calls.filter((u) => u === "/api/v1/groups").length;
  location.hash = "#/?size=48&group.self=a";
  render(<RoutedHome />, root);
  // A's 404 reloads the group list once (A is still listed, so the error stays).
  await vi.waitFor(() => expect(count("/api/v1/groups/a/books?")).toBe(2));
  await vi.waitFor(() => expect(root.querySelector(".error")).toBeTruthy());
  const lists = groupLists();
  location.hash = "#/?size=48&group.self=b";
  await vi.waitFor(() => expect(count("/api/v1/groups/b/books?")).toBe(1));
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(count("/api/v1/groups/b/books?")).toBe(1);
  expect(groupLists()).toBe(lists);
});

// With a tag chosen, sort and search apply to its books in the same request,
// and the heading counts the combined result. All names are invented.
it("sorts and searches inside a chosen tag", async () => {
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url === "/api/v1/groups") return Response.json([{ id: "g", kind: "tag", name: "T" }]);
    if (url.startsWith("/api/v1/groups/g/books?")) {
      const q = new URLSearchParams(url.split("?")[1]);
      const n = q.get("q") ? 2 : 7;
      const items = Array.from({ length: n }, (_, i) => ({
        id: `b${i}`,
        title: `Vol ${i}`,
        seriesTitle: "S",
        pageCount: 1,
      }));
      return Response.json(items, { headers: { "X-Total-Count": String(n) } });
    }
    if (url.endsWith("/scan")) return Response.json({ admin: false });
    return Response.json([]);
  });
  location.hash = "#/?size=48&group.self=g";
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelector(".list-count")?.textContent).toBe("7 件"));
  const sort = root.querySelector('select[aria-label="並び替え"]') as HTMLSelectElement;
  sort.value = "author:desc";
  sort.dispatchEvent(new Event("change"));
  await vi.waitFor(() =>
    expect(urls).toContain("/api/v1/groups/g/books?sort=author&order=desc&offset=0&limit=48"),
  );
  await vi.waitFor(() => expect(root.querySelector(".list-count")?.textContent).toBe("7 件"));
  expect(location.hash).toContain("group.self=g");

  const box = root.querySelector('input[type="search"]') as HTMLInputElement;
  box.value = "Vol";
  box.dispatchEvent(new Event("input"));
  await new Promise((r) => setTimeout(r));
  root.querySelector("form")?.dispatchEvent(new Event("submit"));
  await vi.waitFor(() => expect(root.querySelector(".list-count")?.textContent).toBe("2 件"));
  // The tag stays chosen and no search outside it is made.
  expect(urls.some((u) => u.startsWith("/api/v1/books?"))).toBe(false);
  expect((root.querySelector(".groups select") as HTMLSelectElement).value).toBe("g");
});

// Reordering a collection needs the whole list: up and down are off while
// a search or an author or circle narrows it. All names are invented.
it.each(["author=A", "tag=t"])("does not reorder a collection narrowed by %s", async (query) => {
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (url === "/api/v1/groups")
      return Response.json([{ id: "c", kind: "collection", name: "棚" }]);
    if (url.startsWith("/api/v1/groups/c/books?")) {
      const items = ["A1", "A2"].map((t) => ({ id: t, title: t, seriesTitle: "S", pageCount: 1 }));
      return Response.json(items, { headers: { "X-Total-Count": "2" } });
    }
    if (url.endsWith("/scan")) return Response.json({ admin: true });
    return Response.json([]);
  });
  location.hash = `#/?size=48&group.self=c&${query}`;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(root.querySelectorAll(".groups ol li")).toHaveLength(2));
  const buttons = (label: string) =>
    [...root.querySelectorAll(".groups ol button")].filter((b) => b.textContent === label);
  expect(buttons("外す")).toHaveLength(0);
  root.querySelector<HTMLButtonElement>(".edit-groups")?.click();
  await vi.waitFor(() => expect(buttons("外す")).toHaveLength(2));
  expect(buttons("上へ").every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
  expect(buttons("下へ").every((b) => (b as HTMLButtonElement).disabled)).toBe(true);
  expect(buttons("外す").some((b) => !(b as HTMLButtonElement).disabled)).toBe(true);
  expect(root.textContent).toContain("絞り込みを解除してから並べ替えてください");
});

it("distinguishes an empty search result from an empty library", async () => {
  render(<Home params={{ q: "absent", size: "24" }} />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("見つかりませんでした。"));
  expect(root.querySelector(".empty")).toBeNull();
});

it("does not normalize a stale list over a reader URL before hashchange arrives", () => {
  const reader = "#/s/self/read/b1?page=5&at=demo";
  history.replaceState(null, "", reader);
  render(<Home />, root);
  expect(location.hash).toBe(reader);
});

it("keeps manga pagination and history when page two takes 180 ms", async () => {
  const request = fetch;
  let delayed = false;
  vi.stubGlobal("fetch", async (url: string) => {
    if (url.includes("offset=48")) {
      delayed = true;
      await new Promise((resolve) => setTimeout(resolve, 180));
    }
    return request(url);
  });
  history.replaceState(null, "", "#/manga");
  const entries = history.length;
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  expect(location.hash).toBe("#/manga?size=48");
  expect(history.length).toBe(entries);
  button("次のページ").click();
  const second = "#/manga?size=48&page.self=2";
  await vi.waitFor(() => expect(delayed).toBe(true));
  expect(location.hash).toBe(second);
  history.back();
  await vi.waitFor(() => expect(location.hash).toBe("#/manga?size=48"));
  await vi.waitFor(() => expect(cards()[0]?.textContent).toContain("Series 0"));
  history.forward();
  await vi.waitFor(() => expect(cards()[0]?.textContent).toContain("Series 48"));
  expect(location.hash).toBe(second);
  expect(listHref()).toBe(second);
  expect(history.length).toBe(entries + 1);
});

it("pages server candidates and restores multiple pressed filters on back", async () => {
  const request = fetch;
  const queries: URLSearchParams[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    if (!url.includes("/facets?")) return request(url);
    const q = new URLSearchParams(url.split("?")[1]);
    queries.push(q);
    return Response.json(
      Array.from({ length: q.get("offset") === "0" ? 25 : 2 }, (_, i) => ({
        name: `Demo ${Number(q.get("offset")) + i}`,
        books: 1,
        playback: 0,
      })),
    );
  });
  history.replaceState(null, "", "#/manga?browse=genre&browseQ=Demo&size=48");
  render(<RoutedHome />, root);
  const choices = () =>
    root.querySelectorAll<HTMLButtonElement>(".facet-list li button[aria-pressed]");
  const pressed = () => [...choices()].filter((c) => c.getAttribute("aria-pressed") === "true");
  await vi.waitFor(() => expect(choices()).toHaveLength(24));
  expect(queries[0]?.get("q")).toBe("Demo");
  expect(queries[0]?.get("limit")).toBe("25");
  choices()[0]?.click();
  await vi.waitFor(() => expect(pressed()).toHaveLength(1));
  choices()[1]?.click();
  await vi.waitFor(() => expect(pressed()).toHaveLength(2));
  expect(root.querySelector(".facet-list [role=status]")?.textContent).toContain("2件選択中");
  const both = location.hash;
  root.querySelector<HTMLAnchorElement>(".facet-list a[rel=next]")?.click();
  await vi.waitFor(() => expect(choices()).toHaveLength(2));
  expect(queries.at(-1)?.get("offset")).toBe("24");
  history.back();
  await vi.waitFor(() => expect(pressed()).toHaveLength(2));
  expect(location.hash).toBe(both);
  history.back();
  await vi.waitFor(() => expect(pressed()).toHaveLength(1));
  expect(location.hash).not.toContain("genre.1");
});

it("toggles cover details independently of the navigation link", async () => {
  render(<RoutedHome />, root);
  await vi.waitFor(() => expect(cards()).toHaveLength(48));
  const tile = cards()[0];
  if (!tile) throw new Error("missing tile");
  const info = tile.querySelector("button");
  if (!info) throw new Error("missing details button");
  expect(info.getAttribute("aria-label")).toContain("Series 0");
  expect(tile.querySelector("a")?.contains(info)).toBe(false);
  info.click();
  await vi.waitFor(() => expect(info.getAttribute("aria-expanded")).toBe("true"));
  info.click();
  await vi.waitFor(() => expect(info.getAttribute("aria-expanded")).toBe("false"));
});
