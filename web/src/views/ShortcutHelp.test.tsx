import { render } from "preact";
import { afterAll, afterEach, beforeEach, expect, it, vi } from "vitest";
import { listed, openShortcutHelp, SHORTCUTS, useShortcut } from "../shortcuts";
import { RETURN_FOCUS, ShortcutHelp, ShortcutSummary } from "./ShortcutHelp";

const root = document.createElement("div");
let menus = 0;
function Menu() {
  useShortcut("menu", () => {
    menus++;
  });
  return <button type="button">外のボタン</button>;
}
const press = (init: KeyboardEventInit, target: EventTarget = window) => {
  const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
  target.dispatchEvent(e);
  return e;
};
const tick = () => new Promise((resolve) => setTimeout(resolve, 30));
const list = () => root.querySelector(".shortcut-help");

beforeEach(() => {
  menus = 0;
  document.body.append(root);
  render(
    <>
      <Menu />
      <ShortcutHelp />
    </>,
    root,
  );
});
// Let Preact finish its pending after-paint callback while jsdom still owns rAF.
afterAll(async () => {
  await new Promise<void>((resolve) => requestAnimationFrame(() => setTimeout(resolve, 0)));
});
afterEach(() => {
  render(null, root);
  root.remove();
});

it("lists every shortcut from the shared table", async () => {
  await tick();
  press({ key: "/", ctrlKey: true });
  await tick();
  const shown = [...root.querySelectorAll("[data-shortcut]")].map((e) =>
    e.getAttribute("data-shortcut"),
  );
  // Without a server that can delete, nothing tells of the keys for it.
  const all = SHORTCUTS.filter(listed);
  expect(SHORTCUTS.filter((s) => !listed(s)).map((s) => s.id)).toEqual(["deleteSelection"]);
  expect(shown).toEqual(all.map((s) => s.id));
  for (const s of all)
    expect(root.querySelector(`[data-shortcut="${s.id}"]`)?.textContent).toContain(s.label);
});

it("toggles with Ctrl + Shift + / and closes with Esc, restoring focus", async () => {
  await tick();
  const outside = root.querySelector("button") as HTMLButtonElement;
  outside.focus();
  press({ key: "?", ctrlKey: true, shiftKey: true }, outside);
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("閉じる"));
  // Modal: the reader menu behind it does not react.
  press({ key: " " });
  expect(menus).toBe(0);
  expect(press({ key: "Escape" }, document.activeElement as Element).defaultPrevented).toBe(true);
  await vi.waitFor(() => expect(list()).toBeNull());
  // The focus goes back after the closed guide is drawn.
  await vi.waitFor(() => expect(document.activeElement).toBe(outside));
  press({ key: " " });
  expect(menus).toBe(1);
  press({ key: "/", metaKey: true });
  await vi.waitFor(() => expect(list()).not.toBeNull());
  press({ key: "/", metaKey: true });
  await vi.waitFor(() => expect(list()).toBeNull());
});

it("opens from a menu or settings entry", async () => {
  await tick();
  openShortcutHelp();
  await tick();
  expect(list()?.textContent).toContain("操作ガイド");
});

it("shows the main keys on the settings page from the same table", async () => {
  const box = document.createElement("div");
  render(<ShortcutSummary />, box);
  for (const id of ["settings", "help", "menu", "back"]) {
    const s = SHORTCUTS.find((x) => x.id === id);
    expect(box.querySelector(`[data-shortcut="${id}"]`)?.textContent).toContain(s?.label);
  }
  render(null, box);
});

it("is a native modal dialog, so focus cannot leave it for the page behind", async () => {
  const showModal = vi.fn(function (this: HTMLDialogElement) {
    this.setAttribute("open", "");
  });
  const original = HTMLDialogElement.prototype.showModal;
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    configurable: true,
    value: showModal,
  });
  try {
    await tick();
    openShortcutHelp();
    await tick();
    const dialog = root.querySelector("dialog.shortcut-help") as HTMLDialogElement;
    expect(showModal).toHaveBeenCalledTimes(1);
    expect(dialog.open).toBe(true);
    // Keys inside it still go through the table: Esc closes it.
    const e = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true });
    dialog.dispatchEvent(e);
    expect(e.defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(root.querySelector("dialog")).toBeNull());
  } finally {
    Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
      configurable: true,
      value: original,
    });
  }
});

it("keeps the control it returns focus to displayed while open", async () => {
  await tick();
  const outside = root.querySelector("button") as HTMLButtonElement;
  outside.focus();
  press({ key: "/", ctrlKey: true }, outside);
  await vi.waitFor(() => expect(outside.hasAttribute(RETURN_FOCUS)).toBe(true));
  await vi.waitFor(() => expect(document.activeElement?.textContent).toBe("閉じる"));
  press({ key: "Escape" });
  await vi.waitFor(() => expect(outside.hasAttribute(RETURN_FOCUS)).toBe(false));
  expect(document.activeElement).toBe(outside);
});
