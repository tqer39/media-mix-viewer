import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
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
  const stopped = list.scrollLeft;
  play();
  expect(list.scrollLeft).toBe(stopped);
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
