import { render } from "preact";
import { describe, expect, it, vi } from "vitest";
import { MockClient } from "../api/mock";
import type { Segment } from "../api/types";
import { SegmentEditor, toInput } from "./SegmentEditor";

describe("toInput", () => {
  it("turns 1-based form values into a zero-based range", () => {
    expect(toInput({ title: " 第1話 ", start: "1", end: "24" }, 40)).toEqual({
      title: "第1話",
      startPage: 0,
      endPage: 23,
    });
    expect(toInput({ title: "あとがき", start: "40", end: "" }, 40)).toEqual({
      title: "あとがき",
      startPage: 39,
      endPage: 39,
    });
  });
  it("rejects empty names and pages outside the book", () => {
    expect(typeof toInput({ title: "", start: "1", end: "2" }, 40)).toBe("string");
    expect(typeof toInput({ title: "x", start: "0", end: "2" }, 40)).toBe("string");
    expect(typeof toInput({ title: "x", start: "3", end: "41" }, 40)).toBe("string");
    expect(typeof toInput({ title: "x", start: "5", end: "4" }, 40)).toBe("string");
  });
});

const flush = () => new Promise((r) => setTimeout(r, 0));

function type(el: HTMLInputElement, value: string) {
  el.value = value;
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("SegmentEditor", () => {
  it("adds a segment, and explains when it overlaps another", async () => {
    const client = new MockClient();
    let segments: Segment[] = await client.listSegments("b4"); // Story A p1-4, Story B p5-8
    await client.deleteSegment("b4", "g2");
    segments = segments.filter((g) => g.id !== "g2");
    const onChange = vi.fn((next: Segment[]) => {
      segments = next;
    });
    const el = document.createElement("div");
    document.body.append(el);
    render(
      <SegmentEditor
        client={client}
        book={await client.getBook("b4")}
        serverId="self"
        segments={segments}
        onChange={onChange}
        readHref={(p) => `#p${p}`}
      />,
      el,
    );
    expect(el.textContent).toContain("Story A");
    expect(el.textContent).toContain("p1-4");

    el.querySelector<HTMLButtonElement>(".chapter-add")?.click();
    await flush();
    const form = el.querySelector("form") as HTMLFormElement;
    const inputs = [...form.querySelectorAll('input:not([type="range"])')] as HTMLInputElement[];
    const submit = async (title: string, start: string, end: string) => {
      type(inputs[0] as HTMLInputElement, title);
      type(inputs[1] as HTMLInputElement, start);
      type(inputs[2] as HTMLInputElement, end);
      await flush();
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    };

    const create = vi.spyOn(client, "createSegment");
    await submit("Overlap", "3", "6");
    await vi.waitFor(() => expect(el.textContent).toContain("重なっています"));
    expect(create).not.toHaveBeenCalled();
    expect(onChange).not.toHaveBeenCalled();

    await submit("Story C", "5", "8");
    await vi.waitFor(() => expect(onChange).toHaveBeenCalledTimes(1));
    expect(segments.map((g) => [g.title, g.startPage, g.endPage])).toEqual([
      ["Story A", 0, 3],
      ["Story C", 4, 7],
    ]);
    render(null, el);
    el.remove();
  });
});

it("uses the visible spread, adjusts either boundary and discards without writing", async () => {
  const client = new MockClient();
  const book = await client.getBook("b5");
  const root = document.createElement("div");
  const onChange = vi.fn();
  render(
    <SegmentEditor
      book={book}
      serverId="self"
      client={client}
      segments={[]}
      current={[1, 2]}
      onChange={onChange}
      onJump={vi.fn()}
    />,
    root,
  );
  const click = async (selector: string) => {
    const button = root.querySelector<HTMLButtonElement>(selector);
    if (!button) throw Error(selector);
    button.click();
    await flush();
  };
  await flush();
  const selected = () =>
    [...root.querySelectorAll(".chapter-page.in-range")].map((el) => el.getAttribute("data-page"));
  expect(selected()).toEqual(["2", "3"]);
  expect(root.querySelectorAll(".chapter-pair")).toHaveLength(3);
  await click('[aria-label="終了を1ページ後に"]');
  expect(selected()).toEqual(["2", "3", "4"]);
  await click('[aria-label="開始ページを選ぶ"]');
  await click('[data-page="3"]');
  expect(selected()).toEqual(["3", "4"]);
  await click('[aria-label="開始を1ページ前に"]');
  expect(selected()).toEqual(["2", "3", "4"]);
  await click(".chapter-reject");
  expect(root.querySelector("form")).toBeNull();
  expect(onChange).not.toHaveBeenCalled();
  expect(await client.listSegments("b5")).toEqual([]);
  render(null, root);
});

it("preserves the chapter ID and single-page layout when editing and retrying a save", async () => {
  const client = new MockClient();
  const book = await client.getBook("b4");
  book.settings = { shift: true, singlePages: [2] };
  const root = document.createElement("div");
  document.body.append(root);
  const onChange = vi.fn();
  const update = vi.spyOn(client, "updateSegment").mockRejectedValueOnce(new Error("offline"));
  render(
    <SegmentEditor
      book={book}
      serverId="self"
      client={client}
      segments={book.segments}
      onChange={onChange}
      readHref={(page) => `#p${page}`}
    />,
    root,
  );
  const edit = root.querySelector<HTMLButtonElement>(".segment-row button");
  edit?.click();
  await flush();
  const pairs = [...root.querySelectorAll(".chapter-pair")].map((pair) =>
    [...pair.querySelectorAll("button")].map((b) => b.dataset.page),
  );
  expect(pairs).toEqual([["1"], ["2"], ["3"], ["4"], ["5"]]);
  const input = root.querySelector<HTMLInputElement>('[aria-label="チャプターの名前"]');
  if (!input) throw Error("missing chapter name");
  type(input, "Revised");
  root.querySelector<HTMLButtonElement>('[aria-label="開始を1ページ後に"]')?.click();
  await flush();
  const save = root.querySelector<HTMLButtonElement>('button[type="submit"]');
  save?.click();
  await vi.waitFor(() =>
    expect(root.querySelector('[role="alert"]')?.textContent).toContain("offline"),
  );
  expect(onChange).not.toHaveBeenCalled();
  expect(input.value).toBe("Revised");
  save?.click();
  await vi.waitFor(() => expect(onChange).toHaveBeenCalledOnce());
  expect(update).toHaveBeenLastCalledWith("b4", "g1", {
    title: "Revised",
    startPage: 1,
    endPage: 3,
  });
  expect((await client.getBook("b4")).segments[0]).toEqual({
    id: "g1",
    title: "Revised",
    startPage: 1,
    endPage: 3,
  });
  render(null, root);
  root.remove();
});

it("previews a split from an overlapping draft, supports both bindings and only writes on confirmation", async () => {
  const client = new MockClient();
  const book = await client.getBook("b4");
  const root = document.createElement("div");
  document.body.append(root);
  const changed = vi.fn();
  render(
    <SegmentEditor
      client={client}
      serverId="self"
      book={book}
      segments={book.segments}
      current={[1, 2]}
      onChange={changed}
      onJump={vi.fn()}
    />,
    root,
  );
  const click = async (selector: string) => {
    const b = root.querySelector<HTMLButtonElement>(selector);
    if (!b) throw Error(selector);
    b.click();
    await flush();
  };
  await click(".chapter-add");
  expect(root.querySelector(".chapter-preview")?.getAttribute("dir")).toBe("rtl");
  await click('[aria-label="左綴じ"]');
  expect(root.querySelector(".chapter-preview")?.getAttribute("dir")).toBe("ltr");
  expect(root.querySelector(".chapter-current button")?.textContent).toContain("左 p.2");
  await click(".chapter-split-offer");
  const fixed = root.querySelector<HTMLInputElement>('[aria-label="終了スライダー"]');
  expect(fixed?.disabled).toBe(true);
  const form = root.querySelector("form");
  form?.dispatchEvent(
    new KeyboardEvent("keydown", {
      key: "ArrowRight",
      shiftKey: true,
      bubbles: true,
      cancelable: true,
    }),
  );
  await flush();
  expect(fixed?.value).toBe("4");
  expect(root.querySelector(".split-review")?.textContent).toContain("p1");
  expect(root.querySelector(".split-review")?.textContent).toContain("p2-4");
  expect(root.querySelector(".split-review")?.textContent).toContain("タグなし");
  await click(".chapter-reject");
  expect((await client.getBook("b4")).segments).toEqual(book.segments);
  await click(".segment-row .chapter-split");
  const name = root.querySelector<HTMLInputElement>('[aria-label="チャプターの名前"]');
  if (!name) throw Error("name");
  type(name, "Part two");
  await flush();
  await click('button[type="submit"]');
  await vi.waitFor(() => expect(changed).toHaveBeenCalledOnce());
  const after = await client.getBook("b4");
  expect(after.segments.map((g) => [g.title, g.startPage, g.endPage])).toEqual([
    ["Story A", 0, 0],
    ["Part two", 1, 3],
    ["Story B", 4, 7],
  ]);
  expect(after.segments[0]?.id).toBe("g1");
  render(null, root);
  root.remove();
});

it("keeps manual corrections when suggestions arrive late and saves only on confirmation", async () => {
  const client = new MockClient();
  let resolve!: (v: { title: string; startPage: number; endPage: number }) => void;
  const promise = new Promise<{ title: string; startPage: number; endPage: number }>((r) => {
    resolve = r;
  });
  const book = await client.getBook("b5");
  const root = document.createElement("div");
  document.body.append(root);
  const onChange = vi.fn();
  const suggestChapter = vi.fn((_book: string, _page: number, _signal: AbortSignal) => promise);
  Object.assign(client, { suggestChapter });
  render(
    <SegmentEditor
      book={book}
      serverId="mock"
      client={client}
      segments={[]}
      current={[2]}
      onChange={onChange}
    />,
    root,
  );
  await vi.waitFor(() => expect(suggestChapter).toHaveBeenCalledOnce());
  const input = (label: string) =>
    root.querySelector<HTMLInputElement>(`[aria-label="${label}"]`) as HTMLInputElement;
  type(input("チャプターの名前"), "手入力");
  type(input("終了スライダー"), "5");
  await flush();
  expect(suggestChapter.mock.calls[0]?.[2].aborted).toBe(true);
  resolve({ title: "目次", startPage: 0, endPage: 3 });
  await flush();
  expect(input("終了ページ").value).toBe("5");
  expect(input("チャプターの名前").value).toBe("手入力");
  expect(onChange).not.toHaveBeenCalled();
  root.querySelector<HTMLButtonElement>('button[type="submit"]')?.click();
  await vi.waitFor(() => expect(onChange).toHaveBeenCalledOnce());
  expect((await client.getBook("b5")).segments[0]).toMatchObject({
    title: "手入力",
    startPage: 2,
    endPage: 4,
  });
  render(null, root);
  root.remove();
});

it("prefills the free side of a spread and confirms the proposal without typing", async () => {
  const client = new MockClient();
  await client.deleteSegment("b4", "g2");
  const book = await client.getBook("b4");
  const root = document.createElement("div");
  document.body.append(root);
  const proposal = { title: "目次の話名", startPage: 4, endPage: 6 };
  const suggestChapter = vi.fn(async () => proposal);
  Object.assign(client, { suggestChapter });
  const changed = vi.fn();
  render(
    <SegmentEditor
      client={client}
      book={book}
      serverId="mock"
      segments={book.segments}
      current={[3, 4]}
      onChange={changed}
    />,
    root,
  );
  await vi.waitFor(() =>
    expect(root.querySelector<HTMLInputElement>('[aria-label="チャプターの名前"]')?.value).toBe(
      proposal.title,
    ),
  );
  expect(suggestChapter).toHaveBeenCalledWith("b4", 4, expect.any(AbortSignal));
  expect(changed).not.toHaveBeenCalled();
  root.querySelector<HTMLButtonElement>('button[type="submit"]')?.click();
  await vi.waitFor(() => expect(changed).toHaveBeenCalledOnce());
  const saved = (await client.getBook("b4")).segments;
  expect(saved[0]).toEqual(book.segments[0]);
  expect(saved[1]).toMatchObject(proposal);
  render(null, root);
  root.remove();
});

it("uses a fixed book axis, mirrors expansion and shrink, and leaves typing alone", async () => {
  const client = new MockClient();
  const book = await client.getBook("b5");
  const root = document.createElement("dialog");
  root.open = true;
  document.body.append(root);
  const reserved = [
    { id: "before", title: "前", startPage: 0, endPage: 0 },
    { id: "after", title: "後", startPage: 5, endPage: 5 },
  ];
  render(
    <SegmentEditor
      client={client}
      book={book}
      serverId="self"
      segments={reserved}
      current={[2]}
      onChange={vi.fn()}
    />,
    root,
  );
  await flush();
  const sliders = [...root.querySelectorAll<HTMLInputElement>(".chapter-axis input[type=range]")];
  expect(sliders.map((s) => [s.min, s.max])).toEqual([
    ["1", "6"],
    ["1", "6"],
  ]);
  expect(root.querySelectorAll(".chapter-occupied")).toHaveLength(2);
  const values = () => sliders.map((s) => Number(s.value));
  const key = async (
    key: string,
    shiftKey = false,
    target: Element = root,
    init: KeyboardEventInit = {},
  ) => {
    const e = new KeyboardEvent("keydown", {
      key,
      shiftKey,
      bubbles: true,
      cancelable: true,
      ...init,
    });
    target.dispatchEvent(e);
    await flush();
    return e.defaultPrevented;
  };
  expect(values()).toEqual([3, 3]);
  const reader = vi.fn();
  window.addEventListener("keydown", reader);
  try {
    expect(await key("ArrowLeft")).toBe(true);
    expect(await key("ArrowRight")).toBe(true);
    expect(reader).not.toHaveBeenCalled();
  } finally {
    window.removeEventListener("keydown", reader);
  }
  expect(values()).toEqual([2, 4]);
  await key("ArrowRight");
  await key("ArrowLeft");
  await key("ArrowLeft");
  expect(values()).toEqual([2, 5]);
  await key("ArrowLeft", true);
  await key("ArrowRight", true);
  expect(values()).toEqual([3, 4]);
  for (const el of root.querySelectorAll("input:not([type=range])"))
    expect(await key("ArrowLeft", false, el)).toBe(false);
  for (const init of [
    { isComposing: true },
    { keyCode: 229 },
    { ctrlKey: true },
    { altKey: true },
    { metaKey: true },
  ])
    expect(await key("ArrowRight", false, root, init)).toBe(false);
  expect(values()).toEqual([3, 4]);
  root.querySelector<HTMLButtonElement>('[aria-label="左綴じ"]')?.click();
  await flush();
  await key("ArrowRight", false, sliders[0]);
  expect(values()).toEqual([3, 5]);
  await key("ArrowLeft");
  expect(values()).toEqual([2, 5]);
  await key("ArrowRight", true);
  await key("ArrowLeft", true);
  await key("ArrowLeft", true);
  await key("ArrowRight", true);
  expect(values()).toEqual([4, 4]);
  type(sliders[0] as HTMLInputElement, "1");
  type(sliders[1] as HTMLInputElement, "6");
  await flush();
  expect(values()).toEqual([2, 5]);
  render(null, root);
  root.remove();
});

it("keeps a continuous drag across preview renders until release or cancellation", async () => {
  const client = new MockClient();
  const book = await client.getBook("b5");
  const root = document.createElement("div");
  render(
    <SegmentEditor
      client={client}
      book={book}
      segments={[]}
      serverId="self"
      current={[2]}
      onChange={vi.fn()}
    />,
    root,
  );
  const rail = root.querySelector(".chapter-rail") as HTMLElement;
  rail.getBoundingClientRect = () => new DOMRect(0, 0, 500, 12);
  const thumb = root.querySelector(".chapter-handle.end input") as HTMLInputElement;
  const capture = vi.fn();
  thumb.setPointerCapture = capture;
  const send = async (type: string, clientX: number, pointerId = 7) => {
    const event = new PointerEvent(type, {
      bubbles: true,
      cancelable: true,
      pointerId,
      isPrimary: true,
      clientX,
      button: 0,
    });
    thumb.dispatchEvent(event);
    await flush();
    return event.defaultPrevented;
  };
  expect(await send("pointerdown", 310)).toBe(true);
  expect(capture).toHaveBeenCalledWith(7);
  for (const [x, page] of [
    [210, 4],
    [110, 5],
    [10, 6],
  ] as const) {
    await send("pointermove", x);
    expect(thumb.valueAsNumber).toBe(page);
    expect(root.querySelector(".chapter-handle.end input")).toBe(thumb);
  }
  await send("pointerup", 10);
  await send("pointermove", 310);
  expect(thumb.value).toBe("6");
  await send("pointerdown", 0);
  await send("pointermove", 200, 8);
  expect(thumb.value).toBe("6");
  await send("pointermove", 100);
  await send("pointercancel", 100);
  await send("pointermove", 300);
  expect(thumb.value).toBe("5");
  render(null, root);
});

it("shows the shifted pairs with every page once in both binding directions", async () => {
  const client = new MockClient();
  const book = await client.getBook("b5"); // 6 tall pages
  const root = document.createElement("div");
  document.body.append(root);
  book.segments = [
    { id: "x", title: "All", startPage: 0, endPage: 5 } as (typeof book.segments)[number],
  ];
  render(
    <SegmentEditor
      book={book}
      serverId="self"
      client={client}
      segments={book.segments}
      shift={true}
      onChange={() => {}}
      readHref={(page) => `#p${page}`}
    />,
    root,
  );
  root.querySelector<HTMLButtonElement>(".segment-row button")?.click();
  await flush();
  const preview = () => root.querySelector(".chapter-preview");
  const pairs = () =>
    [...root.querySelectorAll(".chapter-pair")].map((pair) =>
      [...pair.querySelectorAll("button")].map((b) => b.dataset.page),
    );
  const shifted = [["1"], ["2"], ["3", "4"], ["5", "6"]];
  expect(preview()?.getAttribute("dir")).toBe("rtl");
  expect(pairs()).toEqual(shifted);
  root.querySelector<HTMLButtonElement>('[aria-label="左綴じ"]')?.click();
  await flush();
  expect(preview()?.getAttribute("dir")).toBe("ltr");
  expect(pairs()).toEqual(shifted);
  render(null, root);
  root.remove();
});
