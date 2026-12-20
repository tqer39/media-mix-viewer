// Leaving 管理 while a manga file is being sent: the app asks before its own
// moves (links, menu, key commands) and before the page closes, never touches
// the history, and tells on the next visit how to resume an interrupted send.
import { render } from "preact";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { guardLinks, navigate, useRoute } from "../router";
import { openSettings } from "../shortcuts";
import { Nav } from "./Nav";
import { Upload } from "./Upload";

const el = document.createElement("div");
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
let release: (() => void) | undefined;
let confirm: ReturnType<typeof vi.spyOn>;
let unguard = () => {};
function Screen() {
  const route = useRoute();
  return (
    <>
      <p class="route">{route.name}</p>
      <Nav route={route} />
      <a class="inline" href="#/tags">
        タグ
      </a>
    </>
  );
}
const api = {
  begin: () =>
    new Promise<{ id: string; offset: number }>((resolve) => {
      release = () => resolve({ id: "u", offset: 0 });
    }),
  append: async () => ({ id: "u", offset: 1, bookId: "b" }),
  cancel: async () => "",
};
const mounts = [{ id: "extra", name: "Books", enabled: true, writable: true, freeBytes: null }];
const upload = () => <Upload api={api} serverId="self" mounts={mounts} />;
async function startSending() {
  const select = el.querySelector(".upload select") as HTMLSelectElement;
  select.value = "extra";
  select.dispatchEvent(new Event("change"));
  const input = el.querySelector(".upload input") as HTMLInputElement;
  const file = {
    name: "demo.zip",
    size: 1,
    slice: () => ({ arrayBuffer: async () => new ArrayBuffer(1) }),
  };
  Object.defineProperty(input, "files", { value: [file] });
  input.dispatchEvent(new Event("change"));
  const start = () =>
    Array.from(el.querySelectorAll<HTMLButtonElement>(".upload button")).find(
      (b) => b.textContent === "取り込み・再開",
    );
  await vi.waitFor(() => expect(start()?.disabled).toBe(false));
  release = undefined;
  start()?.click();
  await vi.waitFor(() => expect(release).toBeDefined());
  await vi.waitFor(() => expect(el.textContent).toContain("ファイルを照合中"));
}
async function finish() {
  release?.();
  await vi.waitFor(() => expect(el.textContent).toContain("取り込みました"));
}
const click = (selector: string) => {
  const event = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
  el.querySelector(selector)?.dispatchEvent(event);
  return event;
};
const shown = () => el.querySelector(".route")?.textContent;

beforeEach(async () => {
  document.body.append(el);
  localStorage.clear();
  vi.stubGlobal("crypto", { subtle: { digest: async () => new ArrayBuffer(32) } });
  confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  unguard = guardLinks();
  history.replaceState(null, "", "#/admin");
  render(
    <>
      <Screen />
      {upload()}
    </>,
    el,
  );
  await tick();
});
afterEach(async () => {
  render(null, el);
  release?.();
  // Let navigations started by the test finish before the next one begins.
  await new Promise((resolve) => setTimeout(resolve, 20));
  el.remove();
  unguard();
  confirm.mockRestore();
  vi.unstubAllGlobals();
  localStorage.clear();
  history.replaceState(null, "", "#/");
});

it("asks before a link or the menu leaves during a send, and stays when declined", async () => {
  await startSending();
  expect(click("a.inline").defaultPrevented).toBe(true);
  expect(click('.app-nav a[href="#/settings"]').defaultPrevented).toBe(true);
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(location.hash).toBe("#/admin");
  // A link inside 管理 is not leaving.
  const inside = document.createElement("a");
  inside.href = "#/admin?server=self&focus=mounts";
  el.append(inside);
  inside.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
  expect(confirm).toHaveBeenCalledTimes(2);
  inside.remove();
  // Accepted: the link is followed.
  confirm.mockReturnValueOnce(true);
  expect(click("a.inline").defaultPrevented).toBe(false);
  expect(confirm).toHaveBeenCalledTimes(3);
});

it("asks before the settings shortcut changes the route or return state", async () => {
  await startSending();
  openSettings();
  expect(location.hash).toBe("#/admin");
  expect(history.state).toBeNull();
  confirm.mockReturnValueOnce(true);
  openSettings();
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(location.hash).toBe("#/settings");
  expect(history.state).toEqual({ mmvReturn: true });
});

it("lets key commands ask through navigate", async () => {
  await startSending();
  expect(navigate("#/settings")).toBe(false);
  expect(location.hash).toBe("#/admin");
  confirm.mockReturnValueOnce(true);
  expect(navigate({ name: "tags" })).toBe(true);
  expect(location.hash).toBe("#/tags");
});

it("asks before the page closes only while sending", async () => {
  const before = () => {
    const event = new Event("beforeunload", { cancelable: true });
    dispatchEvent(event);
    return event.defaultPrevented;
  };
  expect(before()).toBe(false);
  await startSending();
  expect(before()).toBe(true);
  await finish();
  expect(before()).toBe(false);
});

it("never asks, loops or rewrites history on back and forward", async () => {
  await startSending();
  const length = history.length;
  // Entries the app knows nothing about, then going back over two of them at once.
  history.pushState(null, "", "#/more");
  history.pushState(null, "", "#/settings");
  dispatchEvent(new HashChangeEvent("hashchange"));
  await vi.waitFor(() => expect(shown()).toBe("settings"));
  history.go(-2);
  await vi.waitFor(() => expect(location.hash).toBe("#/admin"));
  history.back();
  history.back();
  history.forward();
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(confirm).not.toHaveBeenCalled();
  expect(history.length).toBe(length + 2);
});

it("tells how to resume a send cut off by leaving, and forgets it after a finished run", async () => {
  await startSending();
  // Leaving by the browser's back button unmounts 管理 mid-send.
  render(<Screen />, el);
  render(
    <>
      <Screen />
      {upload()}
    </>,
    el,
  );
  await vi.waitFor(() =>
    expect(el.textContent).toContain("前回の取り込み（demo.zip）は中断されました"),
  );
  expect(el.textContent).toContain("同じ置き場とファイルを選ぶと続きから再開できます");
  await startSending();
  expect(el.textContent).not.toContain("中断されました");
  await finish();
  render(null, el);
  render(upload(), el);
  await tick();
  expect(el.textContent).not.toContain("中断されました");
});
