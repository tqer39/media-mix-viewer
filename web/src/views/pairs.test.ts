// @vitest-environment jsdom
import { expect, it } from "vitest";
import { preferred, remember } from "./pairs";

it("remembers both directions by endpoint and ignores hidden partners", () => {
  const s = { id: "test", baseUrl: "https://example.invalid/" };
  remember(s, "a", "c");
  expect(preferred({ ...s, baseUrl: "https://example.invalid" }, "a", ["b", "c"])).toBe("c");
  expect(preferred(s, "c", ["b", "a"])).toBe("a");
  expect(preferred(s, "a", ["b"])).toBe("b");
  expect(preferred({ ...s, id: "other" }, "a", ["b", "c"])).toBe("b");
  expect(preferred({ ...s, baseUrl: "" }, "a", ["b", "c"])).toBe("b");
});
