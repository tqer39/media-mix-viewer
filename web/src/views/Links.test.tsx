import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clientFor, saveServers, DEFAULT_SERVER as server } from "../servers";
import { Home } from "./Home";
import { Links } from "./Links";
import { dockRequests, OpenPair } from "./pairs";
import { Series } from "./Series";

const root = document.createElement("div");
beforeEach(() => saveServers([server]));
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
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
    if (url.endsWith("/groups/g/books")) return Response.json([book]);
    return Response.json([]);
  });
  vi.stubGlobal("fetch", fetch);
  render(
    <>
      <Home />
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
