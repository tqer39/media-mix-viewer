import { render } from "preact";
import { act } from "preact/test-utils";
import { afterEach, expect, it, vi } from "vitest";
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
