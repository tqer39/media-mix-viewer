import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import type { LibraryOwner, ScanStatus } from "../api/types";
import { OwnerPanel } from "./OwnerPanel";
import { ScanPanel } from "./ScanPanel";

const ok: LibraryOwner = {
  state: "ok",
  places: [
    { id: "a", name: "編集用", state: "own", since: "2026-01-02T03:04:05Z", placed: true },
    { id: "b", name: "取り込み用", state: "own", since: "2026-01-02T03:04:05Z", placed: false },
  ],
  lastRead: null,
  lastChanged: null,
  mismatched: null,
  unknownTrash: null,
  unfinished: 0,
};
const stopped: LibraryOwner = {
  ...ok,
  state: "stopped",
  token: "seen",
  places: ok.places.map((p) => ({ ...p, state: "other", placed: false })),
  lastRead: "2026-01-01T00:00:00Z",
  lastChanged: "2026-01-03T00:00:00Z",
  mismatched: 3,
  unknownTrash: 2,
  unfinished: 1,
};

const idle: ScanStatus = {
  admin: true,
  running: false,
  startedAt: null,
  finishedAt: null,
  durationMs: null,
  seen: 0,
  added: 0,
  updated: 0,
  unchanged: 0,
  removed: 0,
  failed: 0,
  error: null,
};

let root: HTMLElement;
let report: LibraryOwner;
let answer: () => Response;
let posts: unknown[];
const changed = vi.fn();

beforeEach(() => {
  root = document.createElement("div");
  posts = [];
  changed.mockClear();
  answer = () => new Response(null, { status: 204 });
  vi.stubGlobal("fetch", async (_: string, init?: RequestInit) => {
    if (init?.method !== "POST") return Response.json(report);
    posts.push(JSON.parse(String(init.body)));
    return answer();
  });
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    value(this: HTMLDialogElement) {
      this.open = true; // or nothing in it can have the focus
    },
    configurable: true,
  });
});
afterEach(() => {
  render(null, root);
  root.remove();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
});

async function show(value: LibraryOwner, detail = true) {
  report = value;
  const client = new HttpClient("https://server.test", "token");
  render(<OwnerPanel client={client} detail={detail} onChange={changed} />, root);
  await vi.waitFor(() => expect(root.childElementCount).toBeGreaterThan(0));
}
const button = (label: string) =>
  Array.from(root.querySelectorAll("button")).find((b) => b.textContent?.startsWith(label));
const dialog = () => root.querySelector("dialog");
async function open() {
  button("この DB を本番で使う")?.click();
  await vi.waitFor(() => expect(dialog()).toBeTruthy());
}

it("names the database in use, and a tag that was just made", async () => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-01-02T04:00:00Z") });
  await show(ok);
  const lines = Array.from(root.querySelectorAll("li"), (li) => li.textContent);
  expect(lines[0]).toContain("からこの DB が使っています。印がなかったので、置きました。");
  expect(lines[1]).toContain("からこの DB が使っています。");
  expect(lines[1]).not.toContain("印がなかった");
  expect(root.querySelector("[role=alert]")).toBeNull();
  expect(root.querySelector("button")).toBeNull();
});

it("says a day later no more that the tag was made", async () => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-01-04T04:00:00Z") });
  await show(ok);
  expect(root.textContent).not.toContain("印がなかった");
});

it("explains a stop and takes over only after the question", async () => {
  await show(stopped, false);
  const text = root.querySelector("[role=alert]")?.textContent;
  expect(text).toContain("ページの編集と取り込みを止めています");
  expect(text).toContain("控えや写しかもしれません");
  expect(text).toContain("3 冊");
  expect(text).toContain("2 個");
  await open();
  expect(posts).toEqual([]);
  expect(dialog()?.textContent).toContain("これからこの DB を本番で使いますか");
  expect(dialog()?.textContent).toContain("別の DB で編集した跡があります");
  expect(dialog()?.textContent).toContain("編集の途中だった 1 冊");
  report = ok;
  button("本番で使う")?.click();
  await vi.waitFor(() => expect(root.querySelector("[role=alert]")).toBeNull());
  expect(posts).toEqual([{ token: "seen" }]);
  expect(changed).toHaveBeenCalledTimes(1);
  expect(dialog()).toBeNull();
});

it("does nothing when the person stops", async () => {
  document.body.append(root);
  await show(stopped);
  await open();
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("やめる"));
  button("やめる")?.click();
  await vi.waitFor(() => expect(dialog()).toBeNull());
  expect(posts).toEqual([]);
  expect(changed).not.toHaveBeenCalled();
});

it.each([
  [0, 0, "この起動では見つかりませんでした。安全とは限りません", undefined],
  [null, 0, "数えられませんでした", "確かめられませんでした"],
  [0, null, "数えられませんでした", "確かめられませんでした"],
  [0, 1, "この起動では見つかりませんでした", "前の版の残りです"],
  [null, 1, "1 個（前の版の残りのこともあります）", "前の版の残りです"],
  [1, 1, "1 冊", "別の DB で編集した跡があります"],
])("does not take %s and %s for safe", async (mismatched, unknownTrash, shown, warning) => {
  await show({ ...stopped, mismatched, unknownTrash, unfinished: 0 });
  expect(root.querySelector("dl")?.textContent).toContain(shown);
  expect(root.querySelector("dl")?.textContent).not.toContain("0 冊");
  await open();
  if (warning) expect(dialog()?.querySelector(".notice")?.textContent).toContain(warning);
  else expect(dialog()?.querySelector(".notice")).toBeNull();
  expect(dialog()?.textContent).not.toContain("0 冊");
});

it.each([
  ["unreadable", ".mmv-owner を置き場から手で消してください"],
  ["newer", ".mmv-owner を手で消してください"],
  ["unreachable", "つながっているか"],
  ["changed", "違うフォルダー"],
  ["unwritable", "一番上にも書き込めるようにしてください"],
  ["later", "確かめられません"],
])("offers no button that cannot help when a tag is %s", async (state, text) => {
  await show({ ...ok, places: [{ id: "a", name: "編集用", state, placed: false }] }, false);
  expect(root.querySelector("[role=alert]")?.textContent).toContain(`編集用: `);
  expect(root.querySelector("[role=alert]")?.textContent).toContain(text);
  expect(root.querySelector("[role=alert]")?.textContent).toContain("一部の置き場で");
  expect(button("この DB を本番で使う")).toBeUndefined();
  expect(button("もう一度確かめる")).toBeTruthy();
});

// The state of the whole is "ok" then: only the places tell.
it.each(
  ["broken", "newer", "unreadable", "unwritable"].flatMap((state) =>
    (["mounts", "scan", "upload"] as const).map((focus) => [state, focus] as const),
  ),
)("tells of a stopped place (%s) in the part %s though the state is ok", async (state, focus) => {
  const places = [ok.places[0], { id: "b", name: "止まった置き場", state, placed: false }];
  vi.stubGlobal("fetch", async (url: string) =>
    Response.json(
      String(url).endsWith("/library-owner")
        ? { ...ok, places }
        : String(url).endsWith("/admin/mounts")
          ? []
          : idle,
    ),
  );
  const client = new HttpClient("https://server.test", "token");
  render(<ScanPanel serverId="self" client={client} focus={focus} />, root);
  await vi.waitFor(() => expect(root.querySelector(".owner-notice")).toBeTruthy());
  const notice = root.querySelector(".owner-notice");
  expect(notice?.getAttribute("role")).toBe("alert");
  expect(notice?.closest("[hidden]")).toBeNull();
  expect(notice?.textContent).toContain("一部の置き場で、ページの編集と取り込みを止めています");
  expect(notice?.textContent).toContain("止まった置き場: ");
  expect(notice?.textContent).not.toContain("編集用: ");
});

it("offers to rewrite a broken tag", async () => {
  await show({
    ...stopped,
    state: "ok",
    places: [{ id: "a", name: "編集用", state: "broken", placed: false }],
  });
  expect(root.textContent).toContain("印が壊れています");
  expect(button("この DB を本番で使う")).toBeTruthy();
});

it("names the place that keeps the others from being protected", async () => {
  await show({
    ...ok,
    places: [
      { id: "a", name: "編集用", state: "waiting", placed: false },
      { id: "b", name: "外した置き場", state: "unreachable", placed: false },
    ],
  });
  expect(root.textContent).toContain("まだ守られていません。確かめられない置き場（外した置き場）");
});

it("asks for a restart when the database file was replaced", async () => {
  await show({ ...ok, state: "replaced" });
  expect(root.textContent).toContain("起動し直してください");
  expect(root.querySelector("button")).toBeNull();
});

it.each([
  [409, { error: "library tags changed" }, "もう一度確かめてください"],
  [409, { error: "scan running" }, "走査中です"],
  [409, { error: "手で消してください" }, "手で消してください"],
  [500, {}, "HTTP 500"],
])("stays open and says why it did not work (%s %s)", async (status, body, text) => {
  await show(stopped);
  await open();
  answer = () => Response.json(body, { status });
  button("本番で使う")?.click();
  await vi.waitFor(() =>
    expect(dialog()?.querySelector("[role=alert]")?.textContent).toContain(text),
  );
  expect(changed).not.toHaveBeenCalled();
  expect(button("本番で使う")?.disabled).toBe(false);
});

it("is quiet with servers that know no tags", async () => {
  vi.stubGlobal("fetch", async () => new Response(null, { status: 404 }));
  render(
    <OwnerPanel client={new HttpClient("https://server.test", "")} detail onChange={changed} />,
    root,
  );
  await new Promise((r) => setTimeout(r, 20));
  expect(root.textContent).toBe("");
});

it.each([
  ["mounts", "置き場の管理"],
  ["scan", "走査・進捗"],
  ["upload", undefined],
] as const)("is seen once in the part %s, below its heading", async (focus, heading) => {
  const status: ScanStatus = {
    ...idle,
    pageEditIssues: [
      { bookId: "a", title: "見本", mount: "編集用", kind: "owner", reason: "別の DB" },
    ],
  };
  vi.stubGlobal("fetch", async (url: string) =>
    Response.json(
      String(url).endsWith("/library-owner")
        ? stopped
        : String(url).endsWith("/admin/mounts")
          ? []
          : status,
    ),
  );
  const client = new HttpClient("https://server.test", "token");
  render(<ScanPanel serverId="self" client={client} focus={focus} />, root);
  await vi.waitFor(() => expect(root.querySelector(".owner-notice")).toBeTruthy());
  expect(root.querySelectorAll("[role=alert]")).toHaveLength(1);
  const notice = root.querySelector(".owner-notice");
  expect(notice?.closest("[hidden]")).toBeNull();
  const top = heading
    ? Array.from(root.querySelectorAll("h3")).find((h) => h.textContent === heading)
    : root.querySelector("[aria-label=漫画の取り込み]");
  expect(
    Number(notice && top?.compareDocumentPosition(notice)) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});
