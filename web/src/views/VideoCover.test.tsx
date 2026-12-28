import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DEFAULT_SERVER, saveServers } from "../servers";
import { MediaCatalog } from "./MediaCatalog";
import { type Work, writePreference } from "./playback";

const root = document.createElement("div");
// Invented names. The second has a cover that the server no longer gives.
const video = (id: string, more: Partial<Work>): Work => ({
  id,
  title: id,
  displayTitle: `題名 ${id}`,
  code: id,
  tracks: [{ id: "t", name: `${id}.mp4`, mime: "video/mp4" }],
  ...more,
});
const works = [
  video("ABC-1", {
    info: { studio: "架空の会社", premiered: "2020-01-02", actors: ["甲", "乙"], cover: "c1" },
  }),
  video("ABC-2", { info: { cover: "c2" } }),
  video("ABC-3", {}),
];
let asked: string[];
let revoked: string[];
beforeEach(() => {
  asked = [];
  revoked = [];
  saveServers([DEFAULT_SERVER]);
  vi.stubGlobal("fetch", async (url: string) => {
    asked.push(url);
    return url.includes("ABC-1/cover")
      ? new Response(new Blob(["x"]))
      : new Response(null, { status: 404 });
  });
  URL.createObjectURL = () => "blob:1";
  URL.revokeObjectURL = (url) => revoked.push(url);
});
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
});
const show = () =>
  render(
    <MediaCatalog
      server={DEFAULT_SERVER}
      works={works}
      view={{}}
      onType={() => true}
      onView={() => {}}
      onShow={() => {}}
      onPlay={() => {}}
    />,
    root,
  );

it("lists what was accepted, and asks for no cover at first", async () => {
  show();
  expect(root.querySelector(".entry")?.textContent).toContain(
    "ABC-1 · 架空の会社 · 2020-01-02 · 甲、乙",
  );
  await new Promise((r) => setTimeout(r, 20));
  expect(asked).toEqual([]);
  expect(root.querySelector(".video-cover")).toBeNull();
});

it("shows the number where there is no picture, and drops pictures that are gone", async () => {
  writePreference("videoCovers", true);
  show();
  await vi.waitFor(() => expect(root.querySelectorAll("img")).toHaveLength(1));
  await vi.waitFor(() => expect(asked).toHaveLength(2));
  const frames = [...root.querySelectorAll(".video-cover")];
  expect(frames.map((f) => f.textContent)).toEqual(["", "ABC-2"]);
  render(null, root);
  await vi.waitFor(() => expect(revoked).toEqual(["blob:1"]));
});
