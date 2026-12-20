import { render } from "preact";
import { expect, it, vi } from "vitest";
import { Pager, pageNumbers } from "./Pager";

it("shows the ends and the pages around the current one", () => {
  expect(pageNumbers(1, 1)).toEqual([1]);
  expect(pageNumbers(1, 10)).toEqual([1, 2, 3, "gap", 10]);
  expect(pageNumbers(6, 10)).toEqual([1, "gap", 4, 5, 6, 7, 8, "gap", 10]);
  expect(pageNumbers(10, 10)).toEqual([1, "gap", 8, 9, 10]);
});

it("reports the range and moves between pages", () => {
  const root = document.createElement("div");
  const onPage = vi.fn();
  const onSize = vi.fn();
  render(<Pager label="p" page={2} size={48} total={100} onPage={onPage} onSize={onSize} />, root);
  expect(root.textContent).toContain("100 件中 49–96 件");
  expect(root.querySelector('[aria-current="page"]')?.textContent).toBe("2");
  (root.querySelector('[aria-label="次のページ"]') as HTMLButtonElement).click();
  (root.querySelector('[aria-label="先頭のページ"]') as HTMLButtonElement).click();
  expect(onPage.mock.calls).toEqual([[3], [1]]);
  const select = root.querySelector("select") as HTMLSelectElement;
  select.value = "96";
  select.dispatchEvent(new Event("change"));
  expect(onSize).toHaveBeenCalledWith(96);
  render(<Pager label="p" page={3} size={48} total={100} onPage={onPage} />, root);
  expect((root.querySelector('[aria-label="次のページ"]') as HTMLButtonElement).disabled).toBe(
    true,
  );
  expect(root.querySelector("select")).toBeNull();
});
