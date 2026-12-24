import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clearSelection, selectionKey } from "./selection";
import { DEFAULT_SERVER } from "./servers";
import { registerShortcut } from "./shortcuts";
import { CoverCard } from "./views/CoverCard";
import { SelectionBar } from "./views/SelectionBar";

const root = document.createElement("div");
const key = (id: string) => selectionKey(DEFAULT_SERVER, "book", id);
const show = (...lists: string[][]) =>
  render(
    <>
      {lists.map((ids, i) => (
        <ul key={i.toString()}>
          {ids.map((id, at) => (
            <li key={`${id}/${at < ids.indexOf(id) + 1}`}>
              <CoverCard selectKey={key(id)} href="#d" readHref="#r" title={id} cover={null}>
                {id}
              </CoverCard>
            </li>
          ))}
        </ul>
      ))}
      <input type="search" />
      <SelectionBar />
    </>,
    root,
  );
beforeEach(() => {
  document.body.append(root);
});
afterEach(() => {
  render(null, root);
  root.remove();
  clearSelection();
});

const boxes = () => Array.from(root.querySelectorAll<HTMLInputElement>(".cover-select"));
const box = (at: number) => boxes()[at] as HTMLInputElement;
const chosen = () => boxes().flatMap((b, i) => (b.checked ? [i] : []));
const press = (on: Element, init: MouseEventInit = {}) => {
  const event = new MouseEvent("click", {
    bubbles: true,
    cancelable: true,
    detail: 1,
    ...init,
  });
  on.dispatchEvent(event);
  return event;
};
const shift = { shiftKey: true };
const shows = (...at: number[]) => vi.waitFor(() => expect(chosen()).toEqual(at));
const pressEsc = (on: Element = document.body, init: KeyboardEventInit = {}) =>
  on.dispatchEvent(
    new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true, ...init }),
  );

it("chooses from the last check to a Shift+click, in either direction", async () => {
  show(["a", "b", "c", "d", "e"]);
  press(box(1));
  press(box(3), shift);
  await shows(1, 2, 3);
  // The next range starts where the last one ended.
  press(box(0), shift);
  await shows(0, 1, 2, 3);
  expect(root.querySelector("[role=status]")?.textContent).toBe("4 件を選択中");
  // After unchecking, the same action unchecks.
  press(box(0));
  press(box(2), shift);
  await shows(3);
});

it("takes Shift+click anywhere on a cover without opening it or selecting text", async () => {
  show(["a", "b", "c", "d"]);
  press(box(0));
  const area = (at: number, part: string) =>
    root.querySelectorAll(".cover-tile")[at]?.querySelector(part) as Element;
  for (const [at, part] of [
    [1, ".cover-shade"],
    [2, ".quick-read"],
    [3, ".cover-open"],
  ] as const) {
    const down = new MouseEvent("mousedown", { bubbles: true, cancelable: true, ...shift });
    area(at, part).dispatchEvent(down);
    expect(down.defaultPrevented).toBe(true);
    expect(press(area(at, part), shift).defaultPrevented).toBe(true);
  }
  await shows(0, 1, 2, 3);
  // Without Shift, or with Ctrl or Cmd as well, a cover is still an ordinary link.
  for (const keys of [{}, { ctrlKey: true }, { ctrlKey: true, shiftKey: true }])
    expect(press(area(1, ".cover-shade"), keys).defaultPrevented).toBe(false);
  await shows(0, 1, 2, 3);
});

it("extends with Shift+Space from the keyboard", async () => {
  show(["a", "b", "c"]);
  box(0).click();
  const event = new KeyboardEvent("keydown", {
    key: " ",
    bubbles: true,
    cancelable: true,
    ...shift,
  });
  box(2).dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
  await shows(0, 1, 2);
});

it("starts over in another list or page instead of choosing works that are not shown", async () => {
  show(["a", "b", "c"], ["x", "y", "z"]);
  press(box(0));
  press(box(4), shift);
  await shows(0, 4);
  press(box(5), shift);
  await shows(0, 4, 5);
  show(["d", "e", "f"]);
  await shows();
  press(box(2), shift);
  await shows(2);
  press(box(1), shift);
  await shows(1, 2);
  expect(root.querySelector("[role=status]")?.textContent).toBe("5 件を選択中");
});

it("continues from the same work after the list was drawn again", async () => {
  show(["a", "b", "c"]);
  press(box(0));
  render(null, root);
  show(["a", "b", "c"]);
  press(box(2), shift);
  await shows(0, 1, 2);
});

it("follows the order on screen where a looping shelf starts over", async () => {
  show(["a", "b", "c", "d", "a", "b", "c", "d"]);
  press(box(3));
  press(box(4), shift);
  // d and the a beside it, each in both copies, but not b and c.
  await shows(0, 3, 4, 7);
});

it("clears everything with Esc, after whatever else Esc closes", async () => {
  show(["a", "b"]);
  press(box(0));
  press(box(1));
  await shows(0, 1);
  const search = root.querySelector("input[type=search]") as Element;
  pressEsc(search);
  pressEsc(document.body, { isComposing: true });
  const closed = vi.fn();
  const off = registerShortcut("back", { current: closed });
  pressEsc();
  off();
  expect(closed).toHaveBeenCalledTimes(1);
  // An open cover's details close first.
  root.querySelector<HTMLButtonElement>(".cover-info")?.click();
  const open = () => root.querySelector('.cover-info[aria-expanded="true"]');
  await vi.waitFor(() => expect(open()).toBeTruthy());
  pressEsc();
  await vi.waitFor(() => expect(open()).toBeNull());
  await shows(0, 1);
  pressEsc(box(0));
  await shows();
  expect(root.querySelector(".selection-bar")).toBeNull();
});

it("follows the visible part of a page enlarged by pinching", async () => {
  const view = Object.assign(new EventTarget(), {
    scale: 1,
    offsetLeft: 0,
    offsetTop: 0,
    width: 1200,
    height: 800,
  });
  vi.stubGlobal("visualViewport", view);
  vi.spyOn(document.documentElement, "clientHeight", "get").mockReturnValue(800);
  try {
    show(["a"]);
    press(box(0));
    await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeTruthy());
    const style = root.querySelector<HTMLElement>(".selection-bar")?.style;
    expect(style?.getPropertyValue("--view-scale")).toBe("");
    Object.assign(view, { scale: 2, offsetLeft: 100, offsetTop: 50, width: 600, height: 400 });
    view.dispatchEvent(new Event("resize"));
    expect(style?.getPropertyValue("--view-bottom")).toBe("355px");
    expect(style?.getPropertyValue("--view-center")).toBe("400px");
    expect(style?.getPropertyValue("--view-scale")).toBe("0.5");
    Object.assign(view, { scale: 1 });
    view.dispatchEvent(new Event("resize"));
    expect(style?.getPropertyValue("--view-bottom")).toBe("");
  } finally {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  }
});
