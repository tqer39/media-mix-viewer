import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  CHARACTER_KEYS,
  characterKeys,
  focusKey,
  type KeyLike,
  leaveSettings,
  matches,
  OWN_DIALOG,
  openSettings,
  registerShortcut,
  SHORTCUTS,
  type ShortcutId,
  takeReturn,
} from "./shortcuts";

const key = (init: Partial<KeyLike> & { key: string }): KeyLike => ({
  ctrlKey: false,
  metaKey: false,
  altKey: false,
  shiftKey: false,
  ...init,
});

describe("shortcut table", () => {
  it("opens the list with Ctrl + / and Ctrl + Shift + / on US and Japanese layouts", () => {
    // Both layouts report "/" without Shift and "?" with Shift.
    expect(matches("help", key({ key: "/", ctrlKey: true }))).toBe(true);
    expect(matches("help", key({ key: "?", ctrlKey: true, shiftKey: true }))).toBe(true);
    expect(matches("help", key({ key: "/", metaKey: true }))).toBe(true);
    expect(matches("help", key({ key: "/", ctrlKey: true, altKey: true }))).toBe(false);
    expect(matches("help", key({ key: "/" }))).toBe(false);
  });
  it("opens settings with Ctrl or Cmd + comma only", () => {
    expect(matches("settings", key({ key: ",", ctrlKey: true }))).toBe(true);
    expect(matches("settings", key({ key: ",", metaKey: true }))).toBe(true);
    expect(matches("settings", key({ key: "<", ctrlKey: true, shiftKey: true }))).toBe(false);
    expect(matches("settings", key({ key: "," }))).toBe(false);
  });
  it("keeps browser Alt + arrow navigation and maps plain arrows to pages", () => {
    expect(matches("next", key({ key: "ArrowLeft" }))).toBe(true);
    expect(matches("prev", key({ key: "ArrowRight" }))).toBe(true);
    expect(matches("next", key({ key: "ArrowLeft", altKey: true }))).toBe(false);
    expect(matches("menu", key({ key: " " }))).toBe(true);
    expect(matches("next", key({ key: " " }))).toBe(false);
  });
  it("describes every entry", () => {
    const ids = SHORTCUTS.map((s) => s.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const s of SHORTCUTS) {
      expect(s.keys.length).toBeGreaterThan(0);
      expect(s.label).not.toBe("");
    }
  });
});

describe("dispatch", () => {
  const calls: string[] = [];
  let registered: (() => void)[] = [];
  function mount(
    ...probes: {
      id: ShortcutId;
      name: string;
      result?: boolean;
      priority?: number;
      exclusive?: boolean;
    }[]
  ) {
    for (const p of probes)
      registered.push(
        registerShortcut(
          p.id,
          {
            current: () => {
              calls.push(p.name);
              return p.result;
            },
          },
          p,
        ),
      );
  }
  const unmount = () => {
    for (const off of registered) off();
    registered = [];
  };
  const press = (target: EventTarget, init: KeyboardEventInit) => {
    const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
    target.dispatchEvent(e);
    return e;
  };
  beforeEach(() => {
    calls.length = 0;
  });
  afterEach(() => {
    unmount();
    document.body.replaceChildren();
  });

  it("leaves text fields, selects and editable regions alone", async () => {
    mount({ id: "menu", name: "menu" }, { id: "settings", name: "settings" });
    const fields = [
      Object.assign(document.createElement("input"), { type: "text" }),
      document.createElement("textarea"),
      document.createElement("select"),
      Object.assign(document.createElement("div"), { innerHTML: "<p contenteditable>x</p>" })
        .firstElementChild as Element,
    ];
    for (const field of fields) {
      document.body.append(field);
      expect(press(field, { key: " " }).defaultPrevented).toBe(false);
      expect(press(field, { key: ",", ctrlKey: true }).defaultPrevented).toBe(false);
    }
    expect(calls).toEqual([]);
    const slider = Object.assign(document.createElement("input"), { type: "range" });
    document.body.append(slider);
    expect(press(slider, { key: " " }).defaultPrevented).toBe(true);
    expect(calls).toEqual(["menu"]);
  });

  it("ignores keys while an IME composes", async () => {
    mount({ id: "menu", name: "menu" });
    expect(press(window, { key: " ", isComposing: true }).defaultPrevented).toBe(false);
    expect(press(window, { key: " ", keyCode: 229 }).defaultPrevented).toBe(false);
    expect(calls).toEqual([]);
  });

  it("lets Space press a focused button but still takes other keys there", async () => {
    mount({ id: "menu", name: "menu" }, { id: "playPause", name: "play", result: false });
    const b = document.createElement("button");
    document.body.append(b);
    expect(press(b, { key: " " }).defaultPrevented).toBe(false);
    expect(calls).toEqual([]);
    press(b, { key: "k" });
    expect(calls).toEqual(["play"]);
  });

  it("does not treat a focused link as a Space control", async () => {
    mount({ id: "menu", name: "menu" });
    const a = Object.assign(document.createElement("a"), { href: "#/" });
    document.body.append(a);
    expect(press(a, { key: " " }).defaultPrevented).toBe(true);
    expect(calls).toEqual(["menu"]);
  });

  it("checks focused-control keys with the same table and IME guard", () => {
    const key = (init: KeyboardEventInit) => new KeyboardEvent("keydown", init);
    expect(focusKey("floatMove", key({ key: "ArrowLeft" }))).toBe(true);
    expect(focusKey("floatMove", key({ key: "ArrowLeft", altKey: true }))).toBe(false);
    expect(focusKey("splitResize", key({ key: "ArrowLeft", isComposing: true }))).toBe(false);
    expect(focusKey("splitReset", key({ key: " ", keyCode: 229 }))).toBe(false);
    expect(focusKey("splitReset", key({ key: "Enter" }))).toBe(true);
  });

  it("still dispatches inside the app's own modal dialog", async () => {
    mount({ id: "back", name: "back" });
    const dialog = document.createElement("dialog");
    dialog.setAttribute("open", "");
    dialog.setAttribute(OWN_DIALOG, "");
    document.body.append(dialog);
    expect(press(dialog, { key: "Escape" }).defaultPrevented).toBe(true);
    expect(calls).toEqual(["back"]);
  });

  it("leaves every key to an open native dialog", async () => {
    mount({ id: "back", name: "back" });
    const dialog = document.createElement("dialog");
    dialog.setAttribute("open", "");
    document.body.append(dialog);
    expect(press(dialog, { key: "Escape" }).defaultPrevented).toBe(false);
    dialog.remove();
    expect(press(window, { key: "Escape" }).defaultPrevented).toBe(true);
    expect(calls).toEqual(["back"]);
  });

  it("closes the innermost layer first and falls through declined handlers", async () => {
    mount(
      { id: "back", name: "screen" },
      { id: "back", name: "panel", priority: 20, result: false },
      { id: "back", name: "menu", priority: 10 },
    );
    press(window, { key: "Escape" });
    expect(calls).toEqual(["panel", "menu"]);
  });

  it("tries play/pause before the reader menu and lets the browser keep unhandled keys", async () => {
    mount({ id: "playPause", name: "play", result: false }, { id: "menu", name: "menu" });
    press(window, { key: " " });
    expect(calls).toEqual(["play", "menu"]);
    unmount();
    expect(press(window, { key: " " }).defaultPrevented).toBe(false);
  });

  it("runs only exclusive handlers while a modal list is open", async () => {
    mount({ id: "menu", name: "menu" }, { id: "back", name: "list", exclusive: true });
    expect(press(window, { key: " " }).defaultPrevented).toBe(false);
    press(window, { key: "Escape" });
    expect(calls).toEqual(["list"]);
  });

  it("does not toggle again while Space is held but repeats page turns", async () => {
    mount({ id: "menu", name: "menu" }, { id: "next", name: "next" });
    press(window, { key: " " });
    expect(press(window, { key: " ", repeat: true }).defaultPrevented).toBe(true);
    press(window, { key: "ArrowLeft" });
    press(window, { key: "ArrowLeft", repeat: true });
    expect(calls).toEqual(["menu", "next", "next"]);
  });
});

describe("settings return", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    history.replaceState(null, "", "#/");
  });
  it("keeps the live reader page out of the URL and goes back", () => {
    history.replaceState(null, "", "#/s/self/read/b1?page=1");
    const before = history.length;
    openSettings({ key: "k1", page: 5 });
    expect(location.hash).toBe("#/settings");
    // The reader entry is untouched: Back and reload see the URL it was opened with.
    expect(history.length).toBe(before + 1);
    const back = vi.spyOn(history, "back").mockImplementation(() => {});
    leaveSettings();
    expect(back).toHaveBeenCalled();
    expect(takeReturn("k1")).toBe(5);
    // Used once.
    expect(takeReturn("k1")).toBeUndefined();
  });
  it("drops the return page for another endpoint or book", () => {
    openSettings({ key: "k1", page: 5 });
    expect(takeReturn("k2")).toBeUndefined();
    expect(takeReturn("k1")).toBeUndefined();
    openSettings({ key: "k1", page: 5 });
    expect(takeReturn(null)).toBeUndefined();
    expect(takeReturn("k1")).toBeUndefined();
  });
  it("goes home when settings was opened directly", () => {
    history.replaceState(null, "", "#/settings");
    const back = vi.spyOn(history, "back");
    leaveSettings();
    expect(back).not.toHaveBeenCalled();
    expect(location.hash).toBe("#/");
  });
});

describe("held keys and single-character shortcuts", () => {
  const calls: string[] = [];
  const offs: (() => void)[] = [];
  const press = (init: KeyboardEventInit) => {
    const e = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
    window.dispatchEvent(e);
    return e;
  };
  afterEach(() => {
    for (const off of offs.splice(0)) off();
    calls.length = 0;
    localStorage.clear();
  });
  const on = (id: ShortcutId) =>
    offs.push(registerShortcut(id, { current: () => void calls.push(id) }));

  it("keeps a held Space from toggling again after another key is pressed", () => {
    on("menu");
    on("next");
    press({ key: " " });
    press({ key: "ArrowLeft" });
    expect(press({ key: " ", repeat: true }).defaultPrevented).toBe(true);
    expect(calls).toEqual(["menu", "next"]);
    // A fresh press works again.
    press({ key: " " });
    expect(calls).toEqual(["menu", "next", "menu"]);
  });

  it("lets K be turned off on this device", () => {
    on("playPause");
    press({ key: "k" });
    localStorage.setItem(`mmv.${CHARACTER_KEYS}`, "false");
    expect(characterKeys()).toBe(false);
    expect(press({ key: "k" }).defaultPrevented).toBe(false);
    // Space is not a character shortcut and keeps working.
    press({ key: " " });
    expect(calls).toEqual(["playPause", "playPause"]);
  });
});
