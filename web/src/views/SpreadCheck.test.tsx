import { render } from "preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockClient } from "../api/mock";
import { saveServers } from "../servers";
import { SpreadCheck } from "./SpreadCheck";

// Images are not under test here; keep blob URLs out of jsdom.
beforeEach(() => {
  vi.stubGlobal("URL", { ...URL, createObjectURL: () => "blob:x", revokeObjectURL: () => {} });
  saveServers([{ id: "self", name: "test", baseUrl: "", token: "" }]);
});
afterEach(() => vi.unstubAllGlobals());

function spreadsShown(el: HTMLElement): string[] {
  return [...el.querySelectorAll(".check-spread")].map((s) =>
    [...s.querySelectorAll(".check-label")].map((l) => l.textContent).join("+"),
  );
}

describe("SpreadCheck", () => {
  it("lays out spreads like the reader and saves single pages and shift", async () => {
    vi.stubEnv("VITE_MOCK", "1");
    const client = new MockClient();
    const servers = await import("../servers");
    vi.spyOn(servers, "clientFor").mockReturnValue(client);
    const put = vi.spyOn(client, "putSettings");

    const el = document.createElement("div");
    document.body.append(el);
    // Mock book b4: 8 pages, pages 1 and 5 (1-based) are wide.
    render(<SpreadCheck serverId="self" bookId="b4" />, el);
    await vi.waitFor(() => expect(el.querySelectorAll(".check-spread").length).toBeGreaterThan(0));
    expect(spreadsShown(el)).toEqual(["1・表紙", "2+3", "4", "5・横長", "6+7", "8"]);

    // Force page 2 to stand alone: 3 pairs with 4 instead.
    const page2 = [...el.querySelectorAll<HTMLButtonElement>(".check-page")].find((b) =>
      b.textContent?.startsWith("2"),
    );
    page2?.click();
    await vi.waitFor(() =>
      expect(spreadsShown(el)).toEqual(["1・表紙", "2・単独", "3+4", "5・横長", "6+7", "8"]),
    );
    expect(el.textContent).toContain("未保存の変更があります");

    (el.querySelector(".check-bar button") as HTMLButtonElement).click();
    await vi.waitFor(() => expect(el.textContent).toContain("保存しました"));
    expect(put).toHaveBeenCalledWith("b4", { shift: false, singlePages: [1] });
    expect((await client.getBook("b4")).settings).toEqual({ shift: false, singlePages: [1] });

    // Wide pages and the cover cannot be toggled.
    const cover = el.querySelector<HTMLButtonElement>(".check-page[title='表紙']");
    expect(cover?.disabled).toBe(true);
    el.remove();
  });
});
