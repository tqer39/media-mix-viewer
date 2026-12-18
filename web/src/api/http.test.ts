import { afterEach, describe, expect, it, vi } from "vitest";
import { HttpClient } from "./http";

afterEach(() => vi.unstubAllGlobals());

function stubFetch(response: Response) {
  const fn = vi.fn(async (_url: string, _init?: RequestInit) => response);
  vi.stubGlobal("fetch", fn);
  return fn;
}

describe("HttpClient", () => {
  it("sends the bearer token in a header, never in the URL", async () => {
    const fetch = stubFetch(new Response(new Blob(["x"], { type: "image/webp" })));
    await new HttpClient("https://a.example.test/", "secret-token").pageImage("b 1", 3);
    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe("https://a.example.test/api/v1/books/b%201/pages/3");
    expect(url).not.toContain("secret-token");
    expect(new Headers(init?.headers).get("Authorization")).toBe("Bearer secret-token");
  });

  it("uses the serving origin when no base URL is set and omits empty tokens", async () => {
    const fetch = stubFetch(Response.json([]));
    await new HttpClient("", "").listSeries();
    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe("/api/v1/series");
    expect(new Headers(init?.headers).has("Authorization")).toBe(false);
  });

  it("sends progress as JSON and raises on errors", async () => {
    const fetch = stubFetch(new Response(null, { status: 204 }));
    await new HttpClient("", "t").putProgress("b1", { page: 2, completed: false });
    const [, init] = fetch.mock.calls[0] ?? [];
    expect(init?.method).toBe("PUT");
    expect(init?.body).toBe('{"page":2,"completed":false}');

    stubFetch(new Response(null, { status: 401 }));
    await expect(new HttpClient("", "bad").listSeries()).rejects.toMatchObject({ status: 401 });
  });
});
