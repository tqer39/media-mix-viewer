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
        bookId="b4"
        pageCount={8}
        segments={segments}
        onChange={onChange}
        readHref={(p) => `#p${p}`}
      />,
      el,
    );
    expect(el.textContent).toContain("Story A");
    expect(el.textContent).toContain("p1-4");

    const form = el.querySelector("form") as HTMLFormElement;
    const inputs = [...form.querySelectorAll("input")] as HTMLInputElement[];
    const submit = async (title: string, start: string, end: string) => {
      type(inputs[0] as HTMLInputElement, title);
      type(inputs[1] as HTMLInputElement, start);
      type(inputs[2] as HTMLInputElement, end);
      await flush();
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    };

    await submit("Overlap", "3", "6");
    await vi.waitFor(() => expect(el.textContent).toContain("重なっています"));
    expect(onChange).not.toHaveBeenCalled();

    await submit("Story C", "5", "8");
    await vi.waitFor(() => expect(onChange).toHaveBeenCalledTimes(1));
    expect(segments.map((g) => [g.title, g.startPage, g.endPage])).toEqual([
      ["Story A", 0, 3],
      ["Story C", 4, 7],
    ]);
    el.remove();
  });
});
