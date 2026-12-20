import { render } from "preact";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/types";
import { ErrorNote } from "./common";

describe("ErrorNote", () => {
  it("points to the token form on the home screen on 401", () => {
    const el = document.createElement("div");
    render(<ErrorNote error={new ApiError(401, "GET /api/v1/series: 401")} />, el);
    expect(el.textContent).toContain("トークン");
    expect(el.querySelector("a")?.getAttribute("href")).toBe("#/");
  });

  it("shows other errors as they are", () => {
    const el = document.createElement("div");
    render(<ErrorNote error={new ApiError(500, "GET /api/v1/series: 500")} />, el);
    expect(el.textContent).toContain("500");
    expect(el.querySelector("a")).toBeNull();
  });
});
