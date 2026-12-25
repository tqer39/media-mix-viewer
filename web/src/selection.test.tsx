import { readFileSync } from "node:fs";
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clearSelection, selectionKey, selectRange, toggleSelection } from "./selection";
import { DEFAULT_SERVER, saveServers } from "./servers";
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
  on.dispatchEvent(
    new PointerEvent("pointerdown", { bubbles: true, pointerType: "mouse", ...init }),
  );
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
  expect(root.querySelector("[role=status]")?.textContent).toBe("1 件を選びました。4 件を選択中");
  // After unchecking, the same action unchecks.
  press(box(0));
  press(box(2), shift);
  await shows(3);
});

it("starts the next range where the last one ended", async () => {
  show(["a", "b", "c", "d", "e"]);
  press(box(0));
  press(box(2), shift);
  await shows(0, 1, 2);
  // Filtered since: a is gone, so only a start moved to c is still in the list.
  show(["c", "d", "e"]);
  press(box(2), shift);
  await shows(0, 1, 2);
});

it("chooses the pressed work when there is nothing to uncheck up to it", async () => {
  show(["a", "b", "c", "d"]);
  press(box(0));
  press(box(0));
  press(box(2), shift);
  await shows(2);
  // It is the new start.
  press(box(3), shift);
  await shows(2, 3);
});

it("forgets a start on a server whose access changed, but not the other choices", async () => {
  const other = { ...DEFAULT_SERVER, id: "other", baseUrl: "http://other.example" };
  saveServers([DEFAULT_SERVER, other]);
  const row = [
    selectionKey(other, "book", "x"),
    selectionKey(DEFAULT_SERVER, "book", "y"),
    selectionKey(DEFAULT_SERVER, "book", "z"),
  ].map((id) => ({ key: id, place: id }));
  render(<SelectionBar />, root);
  toggleSelection(row[1]?.key ?? "");
  toggleSelection(row[0]?.key ?? "");
  saveServers([DEFAULT_SERVER, { ...other, token: "changed" }]);
  selectRange(row, row[2]?.place);
  // Both volumes here: the range must not run back to x and uncheck y.
  await vi.waitFor(() =>
    expect(root.querySelector("[role=status]")?.textContent).toBe("1 件を選びました。2 件を選択中"),
  );
  saveServers([DEFAULT_SERVER]);
});

it("keeps the bar above the dock and below the connect screen", () => {
  const css = (file: string) => readFileSync(`src/${file}`, "utf8");
  const layer = (rules: string, selector: string) =>
    Number(
      rules
        .split("}")
        .find((rule) => rule.includes(`\n${selector} {`) || rule.startsWith(`${selector} {`))
        ?.match(/z-index: (\d+)/)?.[1],
    );
  const bar = layer(css("style.css"), ".selection-bar");
  expect(bar).toBeGreaterThan(layer(css("views/dock.css"), ".dock"));
  expect(bar).toBeLessThan(layer(css("style.css"), ".connect-screen"));
});

it("returns the keyboard to the last chosen cover after clearing from the bar", async () => {
  show(["a", "b"]);
  box(1).click();
  await shows(1);
  const button = root.querySelector<HTMLButtonElement>(".selection-bar button");
  button?.focus();
  button?.click();
  await shows();
  expect(document.activeElement).toBe(box(1));
});

it("leaves the focus alone when cleared with the mouse", async () => {
  show(["a", "b"]);
  box(1).click();
  await shows(1);
  const button = root.querySelector<HTMLButtonElement>(".selection-bar button");
  // A pressed button is focused, but not as with the keyboard.
  const matches = vi.spyOn(HTMLElement.prototype, "querySelector");
  matches.mockImplementation(function (this: HTMLElement, selector: string) {
    return selector === ":focus-visible"
      ? null
      : Element.prototype.querySelector.call(this, selector);
  });
  try {
    button?.focus();
    button?.click();
    await shows();
    expect(document.activeElement).not.toBe(box(1));
  } finally {
    matches.mockRestore();
  }
});

it("keeps the result of an action until it is closed, also without a choice", async () => {
  const close = vi.fn();
  render(
    <SelectionBar noted note={<p>済み</p>} onCloseNote={close}>
      <button type="button">操作</button>
    </SelectionBar>,
    root,
  );
  toggleSelection(key("a"));
  await vi.waitFor(() => expect(root.textContent).toContain("操作"));
  pressEsc();
  await vi.waitFor(() => expect(root.textContent).toBe("済み"));
  expect(close).not.toHaveBeenCalled();
  expect(root.querySelector(".selection-bar")).toBeTruthy();
  pressEsc();
  expect(close).toHaveBeenCalledTimes(1);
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
  box(2).focus();
  box(2).dispatchEvent(new KeyboardEvent("keydown", { key: "Shift", bubbles: true, ...shift }));
  const event = new KeyboardEvent("keydown", {
    key: " ",
    bubbles: true,
    cancelable: true,
    ...shift,
  });
  box(2).dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
  await shows(0, 1, 2);
  // Holding the keys down does nothing more.
  box(2).click();
  await shows(0, 1);
  box(0).click();
  await shows(1);
  box(1).dispatchEvent(
    new KeyboardEvent("keydown", { key: " ", repeat: true, bubbles: true, ...shift }),
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
  await shows(1);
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
  expect(root.querySelector("[role=status]")?.textContent).toBe("1 件を選びました。5 件を選択中");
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

it("tells the page how tall it is while it is shown, also after it wraps", async () => {
  let resized = () => {};
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(run: () => void) {
        resized = run;
      }
      observe() {}
      disconnect() {}
    },
  );
  const height = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(60);
  const known = () => document.documentElement.style.getPropertyValue("--bar-height");
  try {
    show(["a"]);
    press(box(0));
    await vi.waitFor(() => expect(known()).toBe("60px"));
    height.mockReturnValue(140);
    resized();
    expect(known()).toBe("140px");
    press(box(0));
    await vi.waitFor(() => expect(known()).toBe(""));
  } finally {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  }
});
