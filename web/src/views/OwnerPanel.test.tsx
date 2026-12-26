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
let again: (props: Partial<Parameters<typeof OwnerPanel>[0]>) => void;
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
  Object.defineProperty(HTMLDialogElement.prototype, "close", {
    value(this: HTMLDialogElement) {
      this.open = false;
      setTimeout(() => this.dispatchEvent(new Event("close")));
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
  Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
});

async function show(value: LibraryOwner, detail = true) {
  report = value;
  const client = new HttpClient("https://server.test", "token");
  again = (props) =>
    render(
      <OwnerPanel
        client={client}
        server="見本（server.test）"
        detail={detail}
        onChange={changed}
        {...props}
      />,
      root,
    );
  again({});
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
  ["unreadable", "読めるように権限を直してください"],
  ["newer", "新しい版で開いてください"],
  ["unreachable", "つながっているか"],
  ["changed", "違うフォルダー"],
  ["unwritable", "一番上にも書き込めるようにしてください"],
  ["later", "確かめられません"],
])("offers no button that cannot help when a tag is %s", async (state, text) => {
  await show({ ...ok, places: [{ id: "a", name: "編集用", state, placed: false }] }, false);
  expect(root.querySelector("[role=alert]")?.textContent).toContain(`編集用: `);
  expect(root.querySelector("[role=alert]")?.textContent).toContain(text);
  expect(root.querySelector("strong")?.textContent).toBe("ページの編集と取り込みを止めています");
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
  // On a copy this would leave the other places to it.
  expect(root.textContent).not.toContain("設定から外す");
});

it("asks for a restart when the database file was replaced", async () => {
  await show({ ...ok, state: "replaced" });
  expect(root.textContent).toContain("起動し直してください");
  expect(root.querySelectorAll("button")).toHaveLength(1);
  expect(button("もう一度確かめる")).toBeTruthy();
});

it.each([
  [409, { error: "library tags changed" }, "もう一度確かめてください"],
  [409, { error: "scan running" }, "走査中です"],
  [409, { error: "権限を直してください" }, "権限を直してください"],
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
    <OwnerPanel
      client={new HttpClient("https://server.test", "")}
      server="見本"
      detail
      onChange={changed}
    />,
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

// Whoever looks first after a tag is gone owns the place, without being asked.
it.each([
  "own",
  "unsure",
  "waiting",
  "other",
  "broken",
  "newer",
  "unreadable",
  "unreachable",
  "changed",
  "unwritable",
  "later",
])("never suggests removing the tag (%s)", async (state) => {
  await show({ ...ok, places: [{ id: "a", name: "編集用", state, placed: false }] });
  expect(root.textContent).not.toMatch(/消|削除|設定から外/);
  if (["broken", "newer", "unreadable"].includes(state)) {
    expect(root.textContent).toContain("別の DB が使っているかもしれません");
    expect(root.textContent).toContain("写しや試しのサーバーなら、何もしないでください");
  }
});

it("speaks of the button for a broken tag only if it is there", async () => {
  const places = [{ id: "a", name: "編集用", state: "broken", placed: false }];
  await show({ ...ok, places, token: "seen" });
  expect(root.textContent).toContain("下の「この DB を本番で使う」で書き直せます");
  report = { ...ok, places };
  again({ revision: "2" });
  await vi.waitFor(() => expect(root.textContent).toContain("ほかの置き場を直すと"));
  expect(root.textContent).not.toContain("下の「");
});

it("does not tell a copy how to get the free place", async () => {
  await show({
    ...stopped,
    places: [
      ...stopped.places.slice(0, 1),
      { id: "b", name: "空き", state: "waiting", placed: false },
    ],
  });
  expect(root.textContent).toContain("別の DB が使っている置き場がある間は、印を置きません");
  expect(root.textContent).not.toContain("を直すと、印を置きます");
});

it("asks about one connection, and names places that do not come along", async () => {
  await show({
    ...stopped,
    places: [
      ...stopped.places.slice(0, 1),
      { id: "b", name: "外した方", state: "unreachable", placed: false },
    ],
  });
  await open();
  expect(dialog()?.textContent).toContain("接続先: 見本（server.test）");
  expect(dialog()?.textContent).toContain("確かめられない置き場（外した方）は、切り替わりません");
  button("やめる")?.click();
  report = stopped;
  again({ revision: "2" });
  await vi.waitFor(() => expect(root.textContent).not.toContain("外した方"));
  await open();
  expect(dialog()?.textContent).not.toContain("切り替わりません");
});

// Browsers close a dialog by force when Esc is pressed again and again.
it("stays while the answer is to come, however often Esc is pressed", async () => {
  document.body.append(root);
  await show(stopped);
  await open();
  let finish = (_: Response) => {};
  answer = () => new Promise<Response>((done) => (finish = done)) as unknown as Response;
  button("本番で使う")?.click();
  await vi.waitFor(() => expect(posts).toHaveLength(1));
  dialog()?.close();
  await vi.waitFor(() => expect(dialog()?.open).toBe(false));
  await vi.waitFor(() => expect(dialog()?.open).toBe(true));
  finish(Response.json({ error: "scan running" }, { status: 409 }));
  await vi.waitFor(() => expect(dialog()?.textContent).toContain("走査中です"));
  // Closed by force with nothing to wait for: it can be opened again.
  dialog()?.close();
  await vi.waitFor(() => expect(dialog()).toBeNull());
  await open();
  expect(dialog()?.open).toBe(true);
});

it("gives the focus back, or puts it on what became of it", async () => {
  document.body.append(root);
  await show(stopped);
  await open();
  button("やめる")?.click();
  await vi.waitFor(() => expect(dialog()).toBeNull());
  await new Promise((r) => setTimeout(r, 20)); // the state is read again
  expect(document.activeElement?.textContent).toBe("この DB を本番で使う…");
  await open();
  report = ok;
  button("本番で使う")?.click();
  await vi.waitFor(() =>
    expect(document.activeElement?.textContent).toBe("この DB を本番で使うようにしました。"),
  );
  expect(root.querySelector("[role=alert]")).toBeNull();
});

it("never has the focus on the button that decides, not even right after opening", async () => {
  document.body.append(root);
  await show(stopped);
  const showModal = HTMLDialogElement.prototype.showModal;
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    value(this: HTMLDialogElement) {
      showModal.call(this);
      this.querySelector("button")?.focus(); // as browsers do
    },
    configurable: true,
  });
  button("この DB を本番で使う")?.click();
  // Only microtasks: an effect that runs after the first paint would be too late.
  for (let i = 0; i < 20 && !dialog(); i++) await Promise.resolve();
  expect(dialog()?.open).toBe(true);
  expect(document.activeElement?.textContent).toBe("やめる");
});

it("says that all is well after looking again", async () => {
  document.body.append(root);
  await show({ ...ok, places: [{ id: "a", name: "編集用", state: "newer", placed: false }] });
  report = ok;
  button("もう一度確かめる")?.click();
  await vi.waitFor(() =>
    expect(document.activeElement?.textContent).toContain("止まっている置き場はありません"),
  );
});

it("keeps the notice and the button when looking again fails", async () => {
  await show(stopped);
  const works = fetch;
  vi.stubGlobal("fetch", async () => {
    throw new TypeError("Failed to fetch");
  });
  button("もう一度確かめる")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("前に確かめたときの表示です"));
  expect(root.textContent).toContain("控えや写しかもしれません");
  // Right above the button that was pressed, not at the far end of the notice.
  const line = button("もう一度確かめる")?.closest(".actions")?.previousElementSibling;
  expect(line?.textContent).toContain("前に確かめたときの表示です");
  vi.stubGlobal("fetch", works);
  button("もう一度確かめる")?.click();
  await vi.waitFor(() => expect(root.textContent).not.toContain("前に確かめたときの表示です"));
});

it("can look again when the first look fails", async () => {
  const works = fetch;
  vi.stubGlobal("fetch", async () => {
    throw new TypeError("Failed to fetch");
  });
  await show(stopped);
  expect(root.textContent).not.toContain("前に確かめたとき");
  vi.stubGlobal("fetch", works);
  button("もう一度確かめる")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("控えや写しかもしれません"));
});

it("asks what was shown, whatever is found out meanwhile", async () => {
  await show(stopped);
  await open();
  report = { ...stopped, token: "later", mismatched: 9 };
  again({ revision: "2" });
  await vi.waitFor(() => expect(root.querySelector("dl")?.textContent).toContain("9 冊"));
  button("本番で使う")?.click();
  await vi.waitFor(() => expect(posts).toEqual([{ token: "seen" }]));
});

// ScanPanel leaves these books to the notice, so one of the two must speak of them.
it.each([
  ["with the notice", 200, "編集の途中の本が 1 冊あります"],
  ["without HTTPS", 426, "ページ編集の片付けが終わっていない本があります"],
  ["when all is well", 0, "ページ編集の片付けが終わっていない本があります"],
])("warns about files of unfinished edits %s", async (_, code, text) => {
  const issue = { bookId: "a", title: "見本", mount: "編集用", kind: "tag", reason: "理由" };
  vi.stubGlobal("fetch", async (url: string) => {
    if (String(url).endsWith("/library-owner"))
      return code > 200 ? new Response("{}", { status: code }) : Response.json(code ? stopped : ok);
    if (String(url).endsWith("/admin/mounts")) return Response.json([]);
    return Response.json({ ...idle, pageEditIssues: [issue] });
  });
  render(
    <ScanPanel serverId="self" client={new HttpClient("https://server.test", "token")} />,
    root,
  );
  await vi.waitFor(() => expect(root.textContent).toContain(text));
  expect(root.textContent).toContain("*.old");
  expect(root.querySelectorAll("[role=alert]")).toHaveLength(1);
});

it("looks again when a scan ends or a place is registered", async () => {
  let looks = 0;
  let status: ScanStatus = { ...idle, running: true };
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (init?.method === "PUT") return new Response(null, { status: 204 });
    if (String(url).endsWith("/library-owner")) {
      looks++;
      return Response.json(ok);
    }
    if (String(url).endsWith("/admin/mounts"))
      return Response.json([
        { id: "a", name: "編集用", enabled: false, writable: true, freeBytes: null },
      ]);
    return Response.json(status);
  });
  const client = new HttpClient("https://server.test", "token");
  render(<ScanPanel serverId="self" client={client} pollMs={5} />, root);
  await vi.waitFor(() => expect(looks).toBe(1));
  status = { ...idle, finishedAt: "2026-01-02T03:04:05Z" };
  await vi.waitFor(() => expect(looks).toBe(2));
  await vi.waitFor(() => expect(button("登録")).toBeTruthy());
  button("登録")?.click();
  await vi.waitFor(() => expect(looks).toBe(3));
});

type Trash = NonNullable<LibraryOwner["trash"]>;
const heldTrash: Trash = {
  state: "other",
  since: "2026-01-02T03:04:05Z",
  lastContact: 86400,
  wait: 0,
};
const alone = (trash: Trash, token: string | null = "seen"): LibraryOwner => ({
  ...ok,
  token: token ?? undefined,
  trash,
});
const alertText = () => root.querySelector("[role=alert]")?.textContent ?? "";
const day = (iso: string) => new Date(iso).toLocaleDateString();

it.each<[string, LibraryOwner, string[]]>([
  [
    "another database, silent for long",
    alone(heldTrash),
    [
      `漫画のゴミ箱は、${day("2026-01-02T03:04:05Z")} から別の DB が使っています。`,
      `最後の連絡: ${new Date("2026-01-09T03:00:00Z").toLocaleString()}。写しや試しのサーバーなら、何もしないでください。`,
    ],
  ],
  [
    "another database, never heard of",
    alone({ ...heldTrash, lastContact: undefined }),
    [
      "最後の連絡: 移動係の準備ができてからは、ありません。写しや試しのサーバーなら、何もしないでください。",
    ],
  ],
  [
    "another viewer at work",
    alone({ ...heldTrash, lastContact: 20, wait: 100 }),
    [
      "別の viewer から、20 秒前に連絡がありました。本番がそちらなら、何もしないでください。",
      "替えるなら、そちらを止め、2分待ってから押すと、1回で済みます。",
    ],
  ],
  [
    "the mover has just begun",
    alone({ ...heldTrash, lastContact: undefined, wait: 40 }),
    [
      "写しや試しのサーバーなら、何もしないでください。ほかの viewer が使っていないか確かめています。あと 40 秒待つと、1回で済みます。",
    ],
  ],
  [
    "nobody",
    alone({ state: "unset", wait: 0 }),
    ["まだ決まっていません。写しや試しのサーバーなら、何もしないでください。"],
  ],
  [
    "broken",
    alone({ state: "broken", wait: 0 }),
    ["記録が壊れています。写しや試しのサーバーなら、何もしないでください。"],
  ],
  [
    "a disk that cannot tell",
    alone({ state: "unsure" }, null),
    ["写しを見分けられません。DB を、サーバーと同じ機械の普通のディスクに置いてください。"],
  ],
  ["a later version", alone({ state: "newer" }, null), ["新しい版で開いてください。"]],
  ["another version of the mover", alone({ state: "version" }, null), ["版が合いません"]],
  ["no mover", alone({ state: "stopped" }, null), ["今は確かめられません", "動いているか"]],
  ["a mover that is not ready", alone({ state: "unknown" }, null), ["今は確かめられません"]],
])("tells about the trash: %s", async (_, value, texts) => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-01-10T03:00:00Z") });
  await show(value, false);
  for (const text of ["漫画をゴミ箱へ移せません", ...texts]) expect(alertText()).toContain(text);
  // This is not about the places.
  expect(alertText()).not.toContain("ページの編集");
  expect(alertText()).not.toContain("合わない本");
  expect(alertText()).not.toContain("最後に読んだ日時");
  expect(root.textContent).not.toMatch(/owner\.json|消し|削除/);
  expect(!!button("この DB を本番で使う")).toBe(!!value.token);
});

it("names the trash in use among the places", async () => {
  await show({ ...ok, trash: { state: "own", since: "2026-01-02T03:04:05Z" } });
  expect(root.querySelector("section")?.textContent).toContain(
    `漫画のゴミ箱: ${day("2026-01-02T03:04:05Z")} からこの DB が使っています。`,
  );
  expect(root.querySelector("[role=alert]")).toBeNull();
  expect(root.querySelector("button")).toBeNull();
});

it("takes the trash alone after a question about the trash alone", async () => {
  document.body.append(root);
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-01-10T03:00:00Z") });
  await show({
    ...alone(heldTrash),
    // It is out of reach, which does not matter here.
    places: ok.places.map((p, i) => (i ? { ...p, state: "unreachable" } : p)),
  });
  expect(alertText()).toContain("一部の置き場で");
  await open();
  const text = dialog()?.textContent;
  expect(text).toContain("別の DB が使い始めた日");
  expect(text).toContain(day("2026-01-02T03:04:05Z"));
  expect(text).toContain(new Date("2026-01-09T03:00:00Z").toLocaleString());
  expect(text).toContain("漫画をゴミ箱へ移せるのは、この DB だけになります。");
  expect(text).not.toContain("本を変えられなくなります");
  expect(text).not.toContain("⚠");
  expect(text).not.toContain("切り替わりません");
  expect(document.activeElement?.textContent).toBe("やめる");
  report = { ...ok, trash: { state: "own" } };
  button("本番で使う")?.click();
  await vi.waitFor(() => expect(root.textContent).toContain("本番で使うようにしました。"));
  expect(root.textContent).not.toContain("ただし");
  expect(posts).toEqual([{ token: "seen" }]);
});

it("takes the places and the trash with one press, and says what is left", async () => {
  const both = { ...stopped, trash: { ...heldTrash, lastContact: 20, wait: 100 } };
  await show(both, false);
  expect(alertText()).toContain("ページの編集と取り込みを止めています");
  expect(alertText()).toContain("20 秒前に連絡がありました");
  expect(root.querySelectorAll("[role=alert]").length).toBe(1);
  await open();
  const text = dialog()?.textContent;
  expect(text).toContain("今まで使っていた DB は、本を変えられなくなります。");
  expect(text).toContain("漫画をゴミ箱へ移せるのも、この DB だけになります。");
  expect(text).toContain("別の viewer が動いている間は、ゴミ箱は切り替わりません。");
  report = { ...ok, token: "next", trash: both.trash };
  button("本番で使う")?.click();
  await vi.waitFor(() =>
    expect(root.textContent).toContain("ただし、漫画のゴミ箱は切り替わっていません。"),
  );
  expect(alertText()).toContain("20 秒前に連絡がありました");
  expect(alertText()).not.toContain("ページの編集");
  expect(button("この DB を本番で使う")).toBeTruthy();
});

it("does not warn any more after the time to wait", async () => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-01-10T03:00:00Z") });
  await show(alone({ ...heldTrash, lastContact: undefined, wait: 40 }));
  await open();
  expect(dialog()?.textContent).toContain("ゴミ箱は切り替わりません");
  button("やめる")?.click();
  await vi.waitFor(() => expect(dialog()).toBeNull());
  await vi.waitFor(() => expect(button("もう一度確かめる")).toBeTruthy());
  vi.setSystemTime(new Date("2026-01-10T03:00:41Z"));
  await open();
  expect(dialog()?.textContent).not.toContain("ゴミ箱は切り替わりません");
});

it("shows why the mover refused", async () => {
  await show(alone(heldTrash));
  await open();
  for (const [error, text] of [
    ["動いているので、切り替えませんでした。", "動いているので、切り替えませんでした。"],
    ["library tags changed", "置き場か漫画のゴミ箱の状態が変わりました"],
  ]) {
    answer = () => Response.json({ error }, { status: 409 });
    button("本番で使う")?.click();
    await vi.waitFor(() => expect(dialog()?.textContent).toContain(text));
  }
  expect(changed).not.toHaveBeenCalled();
});

it("offers nothing for the trash beside a tag of a later version", async () => {
  const places = [
    { id: "a", name: "編集用", state: "other", placed: false },
    { id: "b", name: "取り込み用", state: "newer", placed: false },
  ];
  await show({ ...stopped, token: undefined, places, trash: heldTrash });
  expect(button("この DB を本番で使う")).toBeUndefined();
  expect(alertText()).toContain("新しい版で開いてください");
  expect(alertText()).not.toContain("押すと");
});

it("does not speak of the trash when the database was replaced", async () => {
  await show({ ...ok, state: "replaced", places: [], trash: { state: "unknown" } });
  expect(alertText()).toContain("起動し直してください");
  expect(alertText()).toContain("漫画をゴミ箱へ移せません");
  expect(alertText()).not.toContain("確かめられません");
});
