import { render } from "preact";
import { act } from "preact/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { MockClient } from "../api/mock";
import { endpointTagOf } from "../servers";
import { PageList } from "./PageList";

const root = document.createElement("div");
const client = new MockClient();
const props = {
  client,
  serverId: "self",
  bookId: "b4",
  segments: [{ id: "a", title: "第一章", startPage: 2, endPage: 24 }],
};
afterEach(() => {
  render(null, root);
  history.replaceState(null, "");
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
it("bounds the rendered range, repeats a continued chapter and restores the chosen page", async () => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const load = vi.spyOn(client, "pageThumbnail");
  await act(() => render(<PageList {...props} count={26} />, root));
  expect(root.querySelectorAll("a")).toHaveLength(24);
  expect(load).not.toHaveBeenCalled();
  await act(() => root.querySelector<HTMLButtonElement>("button.next")?.click());
  expect(root.querySelectorAll("a")).toHaveLength(2);
  expect(root.textContent).toContain("第一章（続き）");
  expect(root.querySelector("button.next")?.hasAttribute("disabled")).toBe(true);
  const last = root.querySelectorAll("a")[1];
  if (!last) throw new Error("missing last page");
  vi.stubGlobal("scrollBy", vi.fn());
  expect(last.hash).toContain("page=25");
  expect(last.hash).toContain(`at=${endpointTagOf("self")}`);
  last.addEventListener("click", (e) => e.preventDefault());
  last.click();
  render(null, root);
  await act(() => render(<PageList {...props} count={26} />, root));
  expect(root.querySelector('[aria-current="page"]')?.textContent).toBe("26");
});
it("handles one page without enabling previous or next", async () => {
  await act(() => render(<PageList {...props} count={1} />, root));
  expect(root.querySelectorAll("a")).toHaveLength(1);
  expect(root.querySelectorAll("button:disabled")).toHaveLength(2);
});

it("selects across windows and refuses a whole-book deletion", async () => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const api = new HttpClient("", "test");
  const edit = vi.spyOn(api, "editPages");
  const close = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, "close");
  if (!close)
    Object.defineProperty(HTMLDialogElement.prototype, "close", {
      configurable: true,
      value: () => {},
    });
  await act(() =>
    render(
      <PageList
        {...props}
        client={api}
        count={26}
        edit={{ count: 26, depth: 0, version: "original" }}
      />,
      root,
    ),
  );
  const click = async (selector: string, shift = false) => {
    const el = root.querySelector<HTMLButtonElement>(selector);
    if (!el) throw new Error(selector);
    await act(() => {
      el.dispatchEvent(new MouseEvent("click", { bubbles: true, shiftKey: shift }));
    });
  };
  await click(".page-actions button");
  await click(".page-grid button");
  await click("button.next");
  await click(".page-grid button:last-child", true);
  const confirm = root.querySelector<HTMLButtonElement>(".page-actions .actions button:last-child");
  expect(confirm?.disabled).toBe(true);
  expect(confirm?.textContent).toContain("26枚");
  await click(".page-grid button:first-of-type", true);
  expect(confirm?.disabled).toBe(false);
  expect(confirm?.textContent).toContain("25枚");
  expect(edit).not.toHaveBeenCalled();
  if (!close) Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
});
