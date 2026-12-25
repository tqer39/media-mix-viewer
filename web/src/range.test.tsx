import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { clearSelection, selectionKey } from "./selection";
import { DEFAULT_SERVER } from "./servers";
import { CoverCard } from "./views/CoverCard";
import { SelectionBar } from "./views/SelectionBar";

const root = document.createElement("div");
const key = (id: string) => selectionKey(DEFAULT_SERVER, "book", id);
const show = (...lists: string[]) =>
  render(
    <>
      {lists.map((ids, i) => (
        <ul key={i.toString()}>
          {Array.from(ids, (id, at) => (
            <li key={`${id}/${at < ids.indexOf(id) + 1}`}>
              <CoverCard selectKey={key(id)} href="#d" readHref="#r" title={id} cover={null}>
                {id}
              </CoverCard>
            </li>
          ))}
        </ul>
      ))}
      <input type="search" />
      <SelectionBar>
        <button type="button">タグ</button>
      </SelectionBar>
    </>,
    root,
  );
/** Stands in for a device with (or without) a touch screen. */
const touch = (on: boolean) =>
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: on && query.includes("coarse"),
    addEventListener() {},
    removeEventListener() {},
  }));
beforeEach(() => {
  document.body.append(root);
  touch(false);
});
afterEach(() => {
  shift(false);
  render(null, root);
  root.remove();
  clearSelection();
  vi.unstubAllGlobals();
});

const tiles = () => Array.from(root.querySelectorAll<HTMLElement>(".cover-tile"));
const tile = (at: number) => tiles()[at] as HTMLElement;
const box = (at: number) => tile(at).querySelector(".cover-select") as HTMLInputElement;
const chosen = () => tiles().flatMap((_, i) => (box(i).checked ? [i] : []));
const status = () => root.querySelector("[role=status]")?.textContent;
/** Only the click, as from a program that helps to use the page. */
const click = (at: number, init: MouseEventInit = {}) =>
  box(at).dispatchEvent(
    new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, ...init }),
  );
const down = (el: Element, pointerType: string, shiftKey = false) =>
  el.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType, shiftKey }));
const press = (at: number, init: MouseEventInit = {}) => {
  down(box(at), "mouse", init.shiftKey);
  click(at, init);
  if (init.shiftKey && !held) shift(false);
};
const space = (at: number, init: KeyboardEventInit = {}) =>
  box(at).dispatchEvent(
    new KeyboardEvent("keydown", {
      key: " ",
      shiftKey: true,
      bubbles: true,
      cancelable: true,
      ...init,
    }),
  );
/** Long enough for anything that is going to be drawn. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));
let held = false;
const shift = (down: boolean, init: KeyboardEventInit = {}) => {
  held = down;
  (document.activeElement ?? document.body).dispatchEvent(
    new KeyboardEvent(down ? "keydown" : "keyup", {
      key: "Shift",
      shiftKey: down,
      bubbles: true,
      ...init,
    }),
  );
};
let moved = 0;
/** The mouse goes over a cover, or beside all of them. */
const over = (at?: number) =>
  (at === undefined ? root : box(at)).dispatchEvent(
    new PointerEvent("pointermove", {
      bubbles: true,
      pointerType: "mouse",
      clientX: ++moved,
      screenX: moved,
      shiftKey: held,
    }),
  );
/** Like the screen shows it: `+` will be chosen, `-` unchosen, `s` the start, and the label. */
const marks = () =>
  tiles()
    .map((t) => {
      const say = t.querySelector(".range-say")?.textContent;
      return (
        (t.querySelector(".range-start") ? "s" : "") +
        ({ add: "+", remove: "-" }[t.dataset.range ?? ""] ?? ".") +
        (say ? `(${say})` : "")
      );
    })
    .join(" ");
const marked = (text: string) => vi.waitFor(() => expect(marks()).toBe(text));
const button = (name: string) =>
  Array.from(root.querySelectorAll<HTMLButtonElement>(".selection-bar button")).find(
    (b) => b.textContent === name,
  );
const buttons = () =>
  Array.from(root.querySelectorAll(".selection-bar button"), (b) => b.textContent);

// Clicks before, cover pressed with Shift, what is announced before, and what is chosen after.
it.each<[string, () => void, number, string, number[]]>([
  [
    "chooses all when some of the range is not chosen",
    () => {
      press(1);
      press(3);
    },
    0,
    "+(2件を選ぶ) + + s+ .",
    [0, 1, 2, 3],
  ],
  [
    "unchooses a range that is chosen throughout",
    () => {
      press(0);
      press(4, { shiftKey: true });
    },
    2,
    ". . -(3件を外す) - s-",
    [0, 1],
  ],
  [
    "unchooses after the start was unchosen",
    () => {
      press(0);
      press(3, { shiftKey: true });
      press(3);
    },
    1,
    ". -(2件を外す) - s- .",
    [0],
  ],
  [
    "chooses the pressed cover when nothing up to it is chosen",
    () => {
      press(0);
      press(3);
      press(3);
    },
    1,
    ". +(1件を選ぶ) . s. .",
    [0, 1],
  ],
  ["chooses the pressed cover without a start", () => {}, 2, ". . +(1件を選ぶ) . .", [2]],
])("%s, as shown before", async (_, before, at, shown, after) => {
  show("abcde");
  before();
  over(at);
  await new Promise((resolve) => setTimeout(resolve));
  expect(marks()).toBe(". . . . .");
  shift(true);
  await marked(shown);
  press(at, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual(after));
});

it("starts over from a list without the start, and says so", async () => {
  show("abc", "xyz");
  press(0);
  over(4);
  shift(true);
  await marked(". . . . +(1件を選ぶ) .");
  over();
  await marked("s. . . . . .");
  press(4, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 4]));
});

it("goes on unchoosing from the end of the range just unchosen", async () => {
  show("abcdef");
  press(0);
  press(5, { shiftKey: true });
  press(4, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3]));
  over(2);
  shift(true);
  await marked(". . -(2件を外す) - s- .");
  press(2, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1]));
});

it("counts and marks a work once per copy of a looping shelf", async () => {
  show("abcabc");
  press(2);
  over(3);
  shift(true);
  // c and the a beside it: both copies change.
  await marked("+ . s+ +(1件を選ぶ) . +");
});

it("shows it only for Shift alone, and not while typing or behind a dialog", async () => {
  show("abc");
  press(0);
  over(2);
  const on = "s+ + +(2件を選ぶ)";
  const off = ". . .";
  shift(true);
  await marked(on);
  shift(false);
  await marked(off);
  for (const extra of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
    shift(true);
    await marked(on);
    shift(true, extra);
    await marked(off);
  }
  shift(true);
  await marked(on);
  dispatchEvent(new Event("blur"));
  await marked(off);
  held = false;
  over(1);
  shift(true);
  await marked("s+ +(1件を選ぶ) .");
  root.querySelector<HTMLInputElement>("input[type=search]")?.focus();
  await marked(off);
  (document.activeElement as HTMLElement).blur();
  await marked("s+ +(1件を選ぶ) .");
  const dialog = document.createElement("dialog");
  dialog.setAttribute("open", "");
  dialog.innerHTML = "<button>x</button>";
  document.body.append(dialog);
  dialog.querySelector("button")?.focus();
  await marked(off);
  dialog.remove();
});

it("forgets the cover when the list is drawn again", async () => {
  show("abcd");
  press(0);
  over(3);
  shift(true);
  await marked("s+ + + +(3件を選ぶ)");
  // The same covers in another order: none is added or removed.
  show("adcb");
  await marked("s. . . .");
  over(1);
  await marked("s+ +(1件を選ぶ) . .");
  show("xyz");
  await marked(". . .");
});

it("follows the keyboard, but not a mouse that only the page moved under", async () => {
  show("abcd");
  over(3);
  press(0);
  box(1).focus();
  shift(true);
  await marked("s+ +(1件を選ぶ) . .");
  box(3).dispatchEvent(
    new PointerEvent("pointerover", {
      bubbles: true,
      pointerType: "mouse",
      clientX: moved,
      screenX: moved,
    }),
  );
  await settle();
  expect(marks()).toBe("s+ +(1件を選ぶ) . .");
});

// What the browser reports for a mouse that rests over the last cover. `moves` says whether
// that is a real move, which the range follows.
it.each<[string, { client: number; screen: number; ratio?: number }, boolean]>([
  ["the page is enlarged, by the browser or by pinching", { client: 90, screen: 0 }, false],
  ["the browser's own size changes both", { client: 90, screen: 90, ratio: 1.1 }, false],
  ["the window goes to a screen of another scale", { client: 90, screen: 40, ratio: 2 }, false],
  ["the window moves", { client: 0, screen: 90 }, false],
  ["the mouse moves", { client: 1, screen: 1 }, true],
])("keeps the keyboard's range unless the mouse moves: %s", async (_, by, moves) => {
  show("abcd");
  over(3);
  press(0);
  box(1).focus();
  shift(true);
  const before = "s+ +(1件を選ぶ) . .";
  await marked(before);
  if (by.ratio) vi.stubGlobal("devicePixelRatio", by.ratio);
  const at = { clientX: moved + by.client, screenX: moved + by.screen };
  moved += 100;
  const move = (init: PointerEventInit) =>
    box(3).dispatchEvent(
      new PointerEvent("pointermove", {
        bubbles: true,
        pointerType: "mouse",
        shiftKey: true,
        ...init,
      }),
    );
  if (!moves) {
    // The page may also shrink away from under it.
    document.documentElement.dispatchEvent(
      new PointerEvent("pointerleave", { pointerType: "mouse", ...at }),
    );
    await settle();
    expect(marks()).toBe(before);
  }
  move(at);
  await settle();
  const after = "s+ + + +(3件を選ぶ)";
  expect(marks()).toBe(moves ? after : before);
  // From there a real move is followed as ever.
  move({ clientX: at.clientX + 1, screenX: at.screenX + 1 });
  await marked(after);
});

it("moves to the cover that is pressed before anything is done", async () => {
  show("abcdefgh");
  press(0);
  over(7);
  box(2).focus();
  shift(true);
  await marked("s+ + +(2件を選ぶ) . . . . .");
  // The mouse still rests on the last cover: pressing shows what the click will do.
  const cover = tile(7).querySelector(".cover-shade") as Element;
  down(cover, "mouse", true);
  await marked("s+ + + + + + + +(7件を選ぶ)");
  click(7, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3, 4, 5, 6, 7]));
});

it("only shows the range at first when the key is for another cover than the one shown", async () => {
  show("abcdefgh");
  press(0);
  box(2).focus();
  over(7);
  shift(true);
  await marked("s+ + + + + + + +(7件を選ぶ)");
  space(2);
  await marked("s+ + +(2件を選ぶ) . . . . .");
  await vi.waitFor(() => expect(status()).toBe("もう一度押すと、2 件を選びます。1 件を選択中"));
  // A key that is held down is one press.
  space(2, { repeat: true });
  await settle();
  expect(chosen()).toEqual([0]);
  space(2);
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2]));
  expect(status()).toBe("2 件を選びました。3 件を選択中");
  // The range it shows now is at the focus: one press does it.
  await marked(". . s-(1件を外す) . . . . .");
  space(2);
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1]));
  // Letting go of Shift takes back what was only shown.
  over(5);
  await marked(". . s. . . +(1件を選ぶ) . .");
  space(2);
  await vi.waitFor(() => expect(status()).toBe("もう一度押すと、1 件を選びます。2 件を選択中"));
  shift(false);
  await vi.waitFor(() => expect(status()).toBe("2 件を選択中"));
  // Shown again it is an ordinary range: nobody pressed yet.
  shift(true);
  await marked(". . s+(1件を選ぶ) . . . . .");
  expect(status()).toBe("2 件を選択中");
  shift(false);
  await marked(". . . . . . . .");
  // Shift pressed where the page could not hear it: nothing was shown yet.
  space(2);
  await marked(". . s+(1件を選ぶ) . . . . .");
  expect(chosen()).toEqual([0, 1]);
});

it("does the range the key has shown although the mouse keeps moving", async () => {
  show("abcdefgh");
  press(0);
  box(2).focus();
  over(7);
  shift(true);
  await marked("s+ + + + + + + +(7件を選ぶ)");
  space(2);
  const shown = "s+ + +(2件を選ぶ) . . . . .";
  await marked(shown);
  over(6);
  over();
  document.documentElement.dispatchEvent(
    new PointerEvent("pointerleave", { pointerType: "mouse", clientX: ++moved, screenX: moved }),
  );
  over(5);
  await settle();
  expect(marks()).toBe(shown);
  space(2);
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2]));
  // Done: the mouse is followed again.
  over(4);
  await marked(". . s+ + +(2件を選ぶ) . . .");
});

it.each<[string, () => void, string]>([
  ["pressing another cover", () => down(box(5), "mouse", true), "s+ + + + + +(5件を選ぶ) . ."],
  [
    "going to another cover with the keyboard",
    () => {
      box(1).focus();
      over(4);
    },
    "s+ + + + +(4件を選ぶ) . . .",
  ],
  [
    "a mouse that says Shift is no longer down",
    () => {
      held = false;
      over(4);
      held = true;
      over(4);
    },
    "s+ + + + +(4件を選ぶ) . . .",
  ],
])("follows the mouse again after %s", async (_, act, after) => {
  show("abcdefgh");
  press(0);
  box(2).focus();
  over(7);
  shift(true);
  space(2);
  await vi.waitFor(() => expect(status()).toContain("もう一度押すと"));
  vi.spyOn(document, "hasFocus").mockReturnValue(true);
  act();
  await marked(after);
  expect(status()).toBe("1 件を選択中");
  expect(chosen()).toEqual([0]);
  // Coming back is not a second press.
  box(1).focus();
  box(2).focus();
  await marked("s+ + +(2件を選ぶ) . . . . .");
  expect(status()).toBe("1 件を選択中");
  vi.restoreAllMocks();
});

it("does not go on waiting for a second press after the focus left the checkbox", async () => {
  show("abcdefgh");
  press(0);
  box(2).focus();
  over(7);
  shift(true);
  space(2);
  await vi.waitFor(() => expect(status()).toContain("もう一度押すと"));
  // The mouse is over this cover by now, so the range stays when the focus goes to its title.
  const matches = Element.prototype.matches;
  tile(2).matches = (s: string) => s === ":hover" || matches.call(tile(2), s);
  tile(2).querySelector<HTMLElement>(".cover-open")?.focus();
  await vi.waitFor(() => expect(status()).toBe("1 件を選択中"));
  expect(marks()).toBe("s+ + +(2件を選ぶ) . . . . .");
  over(4);
  await marked("s+ + + + +(4件を選ぶ) . . .");
  expect(chosen()).toEqual([0]);
});

it.each(["touch", "pen"])("does by %s with Shift only what was shown", async (kind) => {
  touch(true);
  show("abcdefg");
  press(0);
  box(2).focus();
  shift(true);
  await marked("s+ + +(2件を選ぶ) . . . .");
  const link = tile(5).querySelector(".quick-read") as Element;
  const tap = () => {
    down(link, kind, true);
    link.dispatchEvent(
      new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, shiftKey: true }),
    );
  };
  // As ever the first tap shows the details, and now also the range.
  tap();
  await marked("s+ + + + + +(5件を選ぶ) .");
  expect(chosen()).toEqual([0]);
  await vi.waitFor(() =>
    expect(tile(5).querySelector(".cover-info")?.getAttribute("aria-expanded")).toBe("true"),
  );
  tap();
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3, 4, 5]));
});

it("does nothing but show the range for a click that nothing announced", async () => {
  show("abcd");
  press(0);
  over(1);
  shift(true);
  await marked("s+ +(1件を選ぶ) . .");
  click(3, { shiftKey: true });
  await marked("s+ + + +(3件を選ぶ)");
  expect(chosen()).toEqual([0]);
  click(3, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3]));
});

it("does not do a range that changed after it was shown", async () => {
  show("abcd");
  press(0);
  over(3);
  shift(true);
  await marked("s+ + + +(3件を選ぶ)");
  // The same place now stands for another work, and no cover was added or removed.
  tile(1).dataset.select = key("z");
  click(3, { shiftKey: true });
  await settle();
  expect(chosen()).toEqual([0]);
  tile(1).dataset.select = key("b");
});

it("shows the range on pressing a cover while a text field has the focus", async () => {
  show("abc");
  press(0);
  root.querySelector<HTMLInputElement>("input[type=search]")?.focus();
  shift(true);
  await settle();
  expect(marks()).toBe(". . .");
  down(box(2), "mouse", true);
  await marked("s+ + +(2件を選ぶ)");
  expect(chosen()).toEqual([0]);
  click(2, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2]));
});

it("shows nothing over the button for the details, where a click does not choose", async () => {
  show("abc");
  press(0);
  over(2);
  shift(true);
  await marked("s+ + +(2件を選ぶ)");
  tile(2)
    .querySelector(".cover-info")
    ?.dispatchEvent(
      new PointerEvent("pointermove", {
        bubbles: true,
        pointerType: "mouse",
        clientX: ++moved,
        screenX: moved,
        shiftKey: true,
      }),
    );
  await marked("s. . .");
});

it("does not say again what a range did after leaving the next one or the reader", async () => {
  touch(true);
  show("abcd");
  press(0);
  press(2, { shiftKey: true });
  await vi.waitFor(() => expect(status()).toBe("2 件を選びました。3 件を選択中"));
  button("範囲")?.click();
  await vi.waitFor(() => expect(status()).toBe("終わりの表紙をタップ"));
  button("やめる")?.click();
  await vi.waitFor(() => expect(status()).toBe("3 件を選択中"));
  press(3, { shiftKey: true });
  await vi.waitFor(() => expect(status()).toBe("1 件を選びました。4 件を選択中"));
  render(<SelectionBar hidden />, root);
  await vi.waitFor(() => expect(status()).toBe(""));
  render(<SelectionBar />, root);
  await vi.waitFor(() => expect(status()).toBe("4 件を選択中"));
});

it("says once what a range did, also when nothing is left", async () => {
  show("abc");
  press(0);
  await vi.waitFor(() => expect(status()).toBe("1 件を選択中"));
  press(2, { shiftKey: true });
  await vi.waitFor(() => expect(status()).toBe("2 件を選びました。3 件を選択中"));
  over(1);
  shift(true);
  await marked(". -(2件を外す) s-");
  // Only looking says nothing.
  expect(status()).toBe("2 件を選びました。3 件を選択中");
  press(0, { shiftKey: true });
  await vi.waitFor(() => expect(status()).toBe("3 件を外しました。選択はありません"));
  expect(root.querySelector(".selection-bar")).toBeNull();
  press(1);
  await vi.waitFor(() => expect(status()).toBe("1 件を選択中"));
});

it("offers the range button only for touch and with the start in a list", async () => {
  show("abc");
  press(0);
  await vi.waitFor(() => expect(buttons()).toEqual(["選択を解除", "タグ"]));
  render(null, root);
  touch(true);
  show("abc");
  await vi.waitFor(() => expect(buttons()).toEqual(["選択を解除", "範囲", "タグ"]));
  show("xyz");
  await vi.waitFor(() => expect(buttons()).toEqual(["選択を解除", "タグ"]));
});

it("takes a range by touch: button, cover, confirm", async () => {
  touch(true);
  show("abcde");
  press(0);
  press(4, { shiftKey: true });
  await vi.waitFor(() => expect(button("範囲")).toBeTruthy());
  button("範囲")?.click();
  await vi.waitFor(() => expect(status()).toBe("終わりの表紙をタップ"));
  expect(buttons()).toEqual(["やめる"]);
  await marked(". . . . s.");
  // Anywhere on the cover, and without opening it, its details or a long press menu.
  const link = tile(2).querySelector(".quick-read") as Element;
  down(link, "touch");
  const click = new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 });
  link.dispatchEvent(click);
  expect(click.defaultPrevented).toBe(true);
  await marked(". . -(3件を外す) - s-");
  expect(tile(2).querySelector(".cover-info")?.getAttribute("aria-expanded")).toBe("false");
  expect(chosen()).toEqual([0, 1, 2, 3, 4]);
  // Another cover changes the end; the checkbox does not choose now.
  press(3);
  await marked(". . . -(2件を外す) s-");
  expect(chosen()).toEqual([0, 1, 2, 3, 4]);
  button("2件を外す")?.click();
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2]));
  expect(status()).toBe("2 件を外しました。3 件を選択中");
  await marked(". . . . .");
  expect(buttons()).toEqual(["選択を解除", "範囲", "タグ"]);
  press(4);
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 4]));
});

it("ends the range by touch also when the keyboard does it", async () => {
  touch(true);
  show("abcd");
  press(0);
  await vi.waitFor(() => expect(button("範囲")).toBeTruthy());
  button("範囲")?.click();
  await vi.waitFor(() => expect(button("やめる")).toBeTruthy());
  press(2);
  await marked("s+ + +(2件を選ぶ) .");
  box(2).focus();
  shift(true);
  space(2);
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2]));
  await vi.waitFor(() => expect(status()).toBe("2 件を選びました。3 件を選択中"));
  expect(buttons()).toEqual(["選択を解除", "範囲", "タグ"]);
});

it("goes on with the range by touch when its button only showed another one", async () => {
  touch(true);
  show("abcd");
  press(0);
  await vi.waitFor(() => expect(button("範囲")).toBeTruthy());
  button("範囲")?.click();
  await vi.waitFor(() => expect(button("やめる")).toBeTruthy());
  press(3);
  await marked("s+ + + +(3件を選ぶ)");
  // The list changed without adding or removing a cover: c is now another copy of b.
  tile(2).dataset.select = key("b");
  button("3件を選ぶ")?.click();
  await vi.waitFor(() => expect(buttons()).toEqual(["2件を選ぶ", "やめる"]));
  expect(chosen()).toEqual([0]);
  expect(status()).toBe("終わりの表紙をタップ");
  tile(2).dataset.select = key("c");
  button("2件を選ぶ")?.click();
  await vi.waitFor(() => expect(buttons()).toEqual(["3件を選ぶ", "やめる"]));
  button("3件を選ぶ")?.click();
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3]));
  await vi.waitFor(() => expect(buttons()).toEqual(["選択を解除", "範囲", "タグ"]));
});

it("leaves the range with Esc before the choice, and when the start goes away", async () => {
  touch(true);
  show("abc");
  press(0);
  const esc = () =>
    document.body.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
    );
  await vi.waitFor(() => expect(button("範囲")).toBeTruthy());
  button("範囲")?.click();
  await vi.waitFor(() => expect(button("やめる")).toBeTruthy());
  press(2);
  await marked("s+ + +(2件を選ぶ)");
  esc();
  await marked(". . .");
  expect(chosen()).toEqual([0]);
  await vi.waitFor(() => expect(button("範囲")).toBeTruthy());
  button("範囲")?.click();
  await vi.waitFor(() => expect(button("やめる")).toBeTruthy());
  show("xyz");
  await vi.waitFor(() => expect(buttons()).toEqual(["選択を解除", "タグ"]));
  esc();
  await vi.waitFor(() => expect(root.querySelector(".selection-bar")).toBeNull());
});
