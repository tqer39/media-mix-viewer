import { render } from "preact";
import { afterEach, expect, it, onTestFinished, vi } from "vitest";
import { clearSelection, toggleSelection } from "../selection";
import { CoverCard } from "./CoverCard";
import { ResumeShelf } from "./ResumeShelf";

const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  clearSelection();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("holds a looping shelf while one of its works is chosen, in both copies", async () => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  // Step the animation by hand, so a busy machine cannot change the result.
  let now = performance.now();
  const frames = new Map<number, FrameRequestCallback>();
  let nextFrame = 1;
  vi.stubGlobal("requestAnimationFrame", (run: FrameRequestCallback) => {
    frames.set(nextFrame, run);
    return nextFrame++;
  });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => frames.delete(id));
  const play = () => {
    for (let i = 0; i < 10; i++) {
      const due = [...frames.values()];
      frames.clear();
      now += 1000;
      for (const run of due) run(now);
    }
  };
  // jsdom has no layout: each of the two works is 100px wide in a 100px list.
  vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(100);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const at = Array.from(this.parentElement?.children ?? []).indexOf(this);
    return new DOMRect(at * 100, 0, 100, 140);
  });
  render(
    <ResumeShelf items={["a", "b"]} keyOf={(id) => id}>
      {(id, copy) => (
        <li key={`${copy}/${id}`}>
          <CoverCard copy={copy} selectKey={id} href="#d" readHref="#r" title={id} cover={null}>
            {id}
          </CoverCard>
        </li>
      )}
    </ResumeShelf>,
    root,
  );
  const boxes = () => Array.from(root.querySelectorAll<HTMLInputElement>(".cover-select"));
  await vi.waitFor(() => expect(boxes()).toHaveLength(4));
  const list = root.querySelector("ul");
  if (!list) throw Error("shelf missing");
  await vi.waitFor(() => {
    play();
    expect(list.scrollLeft).toBeGreaterThan(0);
  });

  boxes()[3]?.click();
  await vi.waitFor(() => expect(boxes().map((b) => b.checked)).toEqual([false, true, false, true]));
  const toggle = root.querySelector<HTMLButtonElement>(".resume-head button:last-child");
  await vi.waitFor(() => expect(toggle?.disabled).toBe(true));
  // The movement ends in an effect, which may run a little after the button changes.
  await vi.waitFor(() => {
    const stopped = list.scrollLeft;
    play();
    expect(list.scrollLeft).toBe(stopped);
  });
  // The reader can still step through the shelf.
  root.querySelector<HTMLButtonElement>('[aria-label="次の作品"]')?.click();
  expect(list.scrollLeft).toBe(100);

  // A choice outside the shelf does not hold it.
  clearSelection();
  toggleSelection("elsewhere");
  await vi.waitFor(() => expect(toggle?.disabled).toBe(false));
  await vi.waitFor(() => {
    play();
    expect(list.scrollLeft).not.toBe(100);
  });
});

it("closes the details with their button also where a pressed button takes no focus", async () => {
  document.body.append(root);
  onTestFinished(() => root.remove());
  render(
    <CoverCard selectKey="a" href="#d" readHref="#r" title="A" cover={null}>
      A
    </CoverCard>,
    root,
  );
  const button = root.querySelector<HTMLButtonElement>(".cover-info");
  if (!button) throw Error("button missing");
  // Like Safari: pressing takes the focus from where it was, and gives it to nothing.
  const press = async () => {
    const down = new MouseEvent("mousedown", { bubbles: true, cancelable: true });
    if (button.dispatchEvent(down)) (document.activeElement as HTMLElement | null)?.blur();
    await new Promise((resolve) => setTimeout(resolve));
    button.click();
    await new Promise((resolve) => setTimeout(resolve));
    return button.getAttribute("aria-expanded");
  };
  expect(await press()).toBe("true");
  expect(await press()).toBe("false");
  expect(await press()).toBe("true");
});

it("gives the mouse a scrollbar only for details that do not fit, and starts over on leaving", async () => {
  const height = vi.spyOn(Element.prototype, "scrollHeight", "get").mockReturnValue(50);
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(50);
  render(
    <CoverCard selectKey="a" href="#d" readHref="#r" title="A" cover={null}>
      A
    </CoverCard>,
    root,
  );
  const tile = root.querySelector(".cover-tile");
  const text = root.querySelector(".cover-text");
  if (!tile || !text) throw Error("cover missing");
  const pointer = async (type: string, pointerType = "mouse", buttons = 0) => {
    const target = type === "pointermove" ? window : tile;
    target.dispatchEvent(new PointerEvent(type, { pointerType, buttons }));
    await new Promise((resolve) => setTimeout(resolve));
  };
  await pointer("pointerenter");
  expect(root.querySelector(".cover-scroll")).toBeNull();
  height.mockReturnValue(200);
  await pointer("pointerenter");
  const bar = root.querySelector(".cover-scroll");
  if (!bar) throw Error("scrollbar missing");
  expect(bar.querySelector("div")?.style.height).toBe("200px");
  bar.scrollTop = 40;
  bar.dispatchEvent(new Event("scroll"));
  expect(text.scrollTop).toBe(40);
  // Lifting a finger is not leaving.
  await pointer("pointerleave", "touch");
  expect(text.scrollTop).toBe(40);
  // Nor is dragging the scrollbar past the cover, until the button is released.
  await pointer("pointerleave", "mouse", 1);
  await pointer("pointermove", "mouse", 1);
  expect(text.scrollTop).toBe(40);
  await pointer("pointermove");
  expect(text.scrollTop).toBe(0);
  expect(root.querySelector(".cover-scroll")).toBeNull();
  await pointer("pointerenter");
  text.scrollTop = 40;
  await pointer("pointerleave");
  expect(text.scrollTop).toBe(0);
});
