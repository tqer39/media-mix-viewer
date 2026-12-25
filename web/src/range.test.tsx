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
const press = (at: number, init: MouseEventInit = {}) =>
  box(at).dispatchEvent(
    new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1, ...init }),
  );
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
    new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse", clientX: moved }),
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(marks()).toBe("s+ +(1件を選ぶ) . .");
});

it("moves to the cover that is pressed before anything is done, by mouse or by key", async () => {
  show("abcdefgh");
  press(0);
  over(7);
  box(2).focus();
  shift(true);
  await marked("s+ + +(2件を選ぶ) . . . . .");
  // The mouse still rests on the last cover: pressing shows what the click will do.
  const cover = tile(7).querySelector(".cover-shade") as Element;
  const down = { bubbles: true, pointerType: "mouse", clientX: moved, shiftKey: true };
  cover.dispatchEvent(new PointerEvent("pointerdown", down));
  await marked("s+ + + + + + + +(7件を選ぶ)");
  press(7, { shiftKey: true });
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1, 2, 3, 4, 5, 6, 7]));
  // The other way round: the mouse shows a range, and the key is for the cover with the focus.
  over(5);
  await marked(". . . . . -(3件を外す) - s-");
  box(2).dispatchEvent(
    new KeyboardEvent("keydown", { key: " ", shiftKey: true, bubbles: true, cancelable: true }),
  );
  await vi.waitFor(() => expect(chosen()).toEqual([0, 1]));
  await marked(". . s+(1件を選ぶ) . . . . .");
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
  const down = new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch" });
  link.dispatchEvent(down);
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
