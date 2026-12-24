import { render } from "preact";
import { expect, it, vi } from "vitest";
import { HttpClient } from "../api/http";
import { ComicInfoPanel } from "./ComicInfoPanel";

it("counts the unread books that could not be read and offers to try again", async () => {
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (url: string | URL | Request, init?: RequestInit) => {
    calls.push(`${init?.method ?? "GET"} ${String(url)}`);
    return init?.method === "POST"
      ? new Response(null, { status: 202 })
      : Response.json({
          running: false,
          total: 10,
          pending: 3,
          done: 7,
          failed: 0,
          unreadable: 2,
          startedAt: "2026-01-01T00:00:00Z",
          finishedAt: "2026-01-01T00:00:02Z",
          error: null,
        });
  });
  const root = document.createElement("div");
  try {
    render(<ComicInfoPanel client={new HttpClient("https://server.test", "token")} />, root);
    await vi.waitFor(() =>
      expect(root.textContent).toContain("未確認 3 冊（うち読めなかった本 2 冊"),
    );
    root.querySelector("button")?.click();
    await vi.waitFor(() => expect(calls.some((c) => c.startsWith("POST "))).toBe(true));
  } finally {
    render(null, root);
    vi.unstubAllGlobals();
  }
});
