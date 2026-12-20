import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useRoute } from "../router";
import { clientFor, saveServers, DEFAULT_SERVER as server } from "../servers";
import { Home } from "./Home";
import { Links } from "./Links";
import { dockRequests, OpenPair } from "./pairs";
import { Series } from "./Series";

const root = document.createElement("div");
// The group filter lives in the URL, so Home follows the route like in main.tsx.
function RoutedHome() {
  const route = useRoute();
  return <Home params={route.name === "home" ? route.params : undefined} />;
}
beforeEach(() => saveServers([server]));
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
  location.hash = "";
});

it.each([404, 401, 500])("distinguishes hidden links from request errors (%i)", async (status) => {
  vi.stubGlobal("fetch", async () => new Response(null, { status }));
  render(<Links id="book" server={server} />, root);
  await vi.waitFor(() => expect(root.textContent).not.toBe(""));
  expect(!!root.querySelector(".error")).toBe(status !== 404);
  if (status === 404) expect(root.textContent).toContain("置き場");
});

it("opens the selected partner only after confirmation", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({
      works: ["A", "B"].map((id) => ({ id, title: id, kind: "audio" })),
      admin: false,
    }),
  );
  const opened: string[] = [];
  const handle = (e: Event) => {
    if (e instanceof OpenPair) opened.push(e.media);
  };
  dockRequests.addEventListener("openPair", handle);
  try {
    render(<Links id="book" server={server} />, root);
    await vi.waitFor(() => expect(root.querySelector("select")).toBeTruthy());
    const select = root.querySelector("select") as HTMLSelectElement;
    select.value = "B";
    select.dispatchEvent(new Event("change"));
    await Promise.resolve();
    expect(opened).toEqual([]);
    root.querySelector("button")?.click();
    expect(opened).toEqual(["B"]);
  } finally {
    dockRequests.removeEventListener("openPair", handle);
  }
});

it("refreshes series, continue and group marks for the edited connection", async () => {
  let linked = false;
  const fetch = vi.fn(async (url: string) => {
    const book = { id: "book", title: "Book", seriesTitle: "Series", linked };
    if (url.endsWith("/continue"))
      return Response.json([
        { book, progress: { page: 0, completed: false, updatedAt: "2025-01-01" } },
      ]);
    if (url.endsWith("/series/s")) return Response.json({ books: [book] });
    if (url.endsWith("/groups")) return Response.json([{ id: "g", kind: "tag", name: "Test" }]);
    if (url.includes("/groups/g/books?")) return Response.json([book]);
    return Response.json([]);
  });
  vi.stubGlobal("fetch", fetch);
  render(
    <>
      <RoutedHome />
      <Series serverId={server.id} seriesId="s" />
    </>,
    root,
  );
  await vi.waitFor(() => expect(root.querySelector('option[value="g"]')).toBeTruthy());
  const select = root.querySelector(".groups select") as HTMLSelectElement;
  select.value = "g";
  select.dispatchEvent(new Event("change"));
  await vi.waitFor(() => expect(root.querySelector(".groups ol li")).toBeTruthy());
  const notify = (detail: unknown) =>
    dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail }));
  const count = fetch.mock.calls.length;
  notify({});
  await new Promise((resolve) => setTimeout(resolve, 30));
  expect(fetch.mock.calls.length).toBe(count);
  for (const next of [true, false]) {
    linked = next;
    notify(clientFor(server));
    await vi.waitFor(() => {
      expect(root.querySelector(".groups ol li")).toBeTruthy();
      expect(root.querySelectorAll('[aria-label="紐付いた作品あり"]')).toHaveLength(next ? 3 : 0);
    });
  }
});

it("distinguishes matching names in the list, selector and reader without per-work requests", async () => {
  const works = [
    { id: "abcdef01", title: "Same", kind: "audio" },
    { id: "abcdef02", title: "Same", kind: "audio" },
    { id: "abcdef03", title: "Same", kind: "video" },
  ];
  const fetch = vi.fn(async () => Response.json({ admin: false, works }));
  vi.stubGlobal("fetch", fetch);
  render(<Links id="book" server={server} />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("option")).toHaveLength(3));
  const names = Array.from(root.querySelectorAll("option"), (e) => e.textContent);
  expect(new Set(names).size).toBe(3);
  expect(names[0]).toContain("音声");
  expect(names[2]).toContain("動画");
  for (const name of names) expect(root.textContent?.split(name ?? "").length).toBe(3);
  render(<Links id="book" server={server} reader />, root);
  for (const name of names) expect(root.textContent).toContain(name);
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("shows the series and allowed mount labels for identical volumes", async () => {
  const works = ["A", "B"].map((seriesTitle) => ({
    id: seriesTitle,
    seriesTitle,
    mountName: "Shelf",
    kind: "manga",
    title: "01",
  }));
  vi.stubGlobal("fetch", async () => Response.json({ admin: false, works }));
  render(<Links id="media" media server={server} />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("option")).toHaveLength(2));
  const names = Array.from(root.querySelectorAll("option"), (e) => e.textContent);
  expect(names[0]).toContain("A · 01");
  expect(names[1]).toContain("B · 01");
  expect(names[0]).toContain("Shelf");
});

it("labels identical candidates from the search response alone", async () => {
  const items = [
    { id: "a", kind: "manga", seriesTitle: "First", title: "01" },
    { id: "b", kind: "manga", seriesTitle: "Second", title: "01" },
    { id: "c", kind: "audio", mountName: "Shelf", title: "Match" },
    { id: "d", kind: "audio", mountName: "Shelf", title: "Match" },
    { id: "e", kind: "video", mountName: "Shelf", title: "Match" },
  ];
  const fetch = vi.fn(async (url: string) =>
    Response.json(url.endsWith("/links") ? { admin: true, works: [] } : items),
  );
  vi.stubGlobal("fetch", fetch);
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    value: vi.fn(),
    configurable: true,
  });
  try {
    render(<Links id="base" server={server} />, root);
    await vi.waitFor(() => expect(root.querySelector("button")).toBeTruthy());
    root.querySelector("button")?.click();
    await vi.waitFor(() => expect(root.querySelectorAll("dialog label")).toHaveLength(5));
    const choices = Array.from(root.querySelectorAll("dialog label"), (e) => e.textContent);
    expect(new Set(choices).size).toBe(5);
    expect(choices[0]).toContain("First · 01");
    expect(choices[3]).toContain("Shelf");
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  }
});

it("keeps focused targets on refresh but hides them when the source changes", async () => {
  const data = { admin: false, works: [{ id: "partner", title: "Test", kind: "audio" }] };
  const fetch = vi.fn(async () => Response.json(data));
  vi.stubGlobal("fetch", fetch);
  document.body.append(root);
  try {
    render(<Links id="book" server={server} />, root);
    await vi.waitFor(() => expect(root.querySelector("button")).toBeTruthy());
    const button = root.querySelector("button");
    button?.focus();
    fetch.mockImplementation(() => new Promise<Response>(() => {}));
    dockRequests.dispatchEvent(new CustomEvent("linksChanged", { detail: clientFor(server) }));
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(document.activeElement === button).toBe(true);
    render(<Links id="another" server={server} />, root);
    await vi.waitFor(() => expect(root.querySelector("button")).toBeNull());
  } finally {
    root.remove();
  }
});

it("names pair actions with the selected or row-specific target", async () => {
  const works = ["A", "B"].map((title) => ({ id: title, title, kind: "audio" }));
  vi.stubGlobal("fetch", async () => Response.json({ works, admin: false }));
  render(<Links id="book" server={server} />, root);
  await vi.waitFor(() => expect(root.querySelector("select")).toBeTruthy());
  const select = root.querySelector("select") as HTMLSelectElement;
  select.value = "B";
  select.dispatchEvent(new Event("change"));
  await Promise.resolve();
  const names = () =>
    Array.from(root.querySelectorAll("button"), (b) => b.getAttribute("aria-label"));
  expect(names()).toEqual([
    "音声 · B と一緒に開く",
    "音声 · A と一緒に開く",
    "音声 · B と一緒に開く",
  ]);
  render(<Links id="book" reader server={server} />, root);
  expect(names()).toEqual(["音声 · A を再生", "音声 · B を再生"]);
});

it("reports a rejected library only once and skips filters", async () => {
  const fetch = vi.fn(async (_url: string) => new Response(null, { status: 401 }));
  vi.stubGlobal("fetch", fetch);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("form.connect")).toBeTruthy());
  expect(root.querySelectorAll("form")).toHaveLength(1);
  expect(root.querySelectorAll(".error")).toHaveLength(0);
  expect(fetch.mock.calls.flat().join()).not.toContain("/groups");
});

it.each([true, false])("shows safe sources and scopes editing to admins (%s)", async (admin) => {
  const fetch = vi.fn(async () =>
    Response.json({
      admin,
      works: [],
      sources: [
        { id: "1", url: "https://example.org/a" },
        { id: "2", url: "javascript:alert(1)" },
        { id: "3", url: "https://user@example.org/" },
      ],
    }),
  );
  vi.stubGlobal("fetch", fetch);
  render(<Links id="media" media server={server} />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("a")).toHaveLength(1));
  const link = root.querySelector("a");
  expect(link?.rel).toBe("noopener noreferrer");
  expect(link?.target).toBe("_blank");
  expect(root.querySelectorAll('button[aria-label$="を削除"]')).toHaveLength(admin ? 3 : 0);
  expect(Boolean(root.querySelector('input[type="url"]'))).toBe(admin);
  for (const action of ["編集", "削除"]) {
    expect(
      Boolean(root.querySelector(`button[aria-label="https://example.org/a を${action}"]`)),
    ).toBe(admin);
  }
  expect(fetch).toHaveBeenCalledTimes(1);
});
