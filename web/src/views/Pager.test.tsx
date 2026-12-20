import { render } from "preact";
import { expect, it, vi } from "vitest";
import { Pager } from "./Pager";

const button = (root: Element, label: string) =>
  root.querySelector(`[aria-label="${label}"]`) as HTMLButtonElement;

it("shows the page and moves to the previous or next page", () => {
  const root = document.createElement("div");
  const onPage = vi.fn();
  render(<Pager label="p" page={2} size={48} total={100} onPage={onPage} />, root);
  expect(root.textContent).toContain("2 / 3 ページ");
  button(root, "次のページ").click();
  button(root, "前のページ").click();
  expect(onPage.mock.calls).toEqual([[3], [1]]);
  expect(root.querySelector('[aria-label="ページ指定"]')).toBeNull();
  render(<Pager label="p" page={3} size={48} total={100} onPage={onPage} />, root);
  expect(button(root, "次のページ").disabled).toBe(true);
  render(<Pager label="p" page={1} size={48} total={0} onPage={onPage} />, root);
  expect(root.textContent).toContain("1 / 1 ページ");
  expect(button(root, "前のページ").disabled).toBe(true);
});

it("jumps to a page number, kept within the pages", async () => {
  const root = document.createElement("div");
  const onPage = vi.fn();
  render(<Pager label="p" page={2} size={10} total={100} onPage={onPage} jump />, root);
  const field = root.querySelector('[aria-label="ページ指定"]') as HTMLInputElement;
  const form = root.querySelector("form") as HTMLFormElement;
  // The browser must not reject 0 or 99 before they are clamped.
  expect(form.noValidate).toBe(true);
  for (const value of ["7", "99", "0"]) {
    field.value = value;
    field.dispatchEvent(new Event("input"));
    await Promise.resolve();
    form.dispatchEvent(new Event("submit", { cancelable: true }));
  }
  expect(onPage.mock.calls).toEqual([[7], [10], [1]]);
});
