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

  it("asks for one page and reads the total from the header", async () => {
    const fetch = stubFetch(Response.json([{ id: "s" }], { headers: { "X-Total-Count": "120" } }));
    const page = await new HttpClient("", "").listSeries({ offset: 48, limit: 48 });
    expect(fetch.mock.calls[0]?.[0]).toBe("/api/v1/series?offset=48&limit=48");
    expect(page).toEqual({ items: [{ id: "s" }], total: 120 });
  });

  it("answers a save with its record, and with nothing where there is none", async () => {
    const save = () => new HttpClient("", "").putProgress("b1", { page: 2, completed: false });
    const record = { page: 2, completed: false, updatedAt: "2026-01-01T00:00:00Z" };
    stubFetch(Response.json(record));
    expect(await save()).toEqual(record);
    stubFetch(new Response(null, { status: 204 })); // an older server
    expect(await save()).toBeUndefined();
    stubFetch(new Response('{"page":2,', { status: 200 })); // cut off after it was saved
    expect(await save()).toBeUndefined();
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

it("distinguishes a published book from a successful cancellation", async () => {
  const api = new HttpClient("", "test").uploads;
  stubFetch(Response.json({ id: "abc", offset: 23, bookId: "book" }, { status: 409 }));
  expect(await api.cancel("extra", "abc")).toBe("book");
  stubFetch(new Response(null, { status: 204 }));
  expect(await api.cancel("extra", "abc")).toBeUndefined();
  stubFetch(Response.json({ error: "busy" }, { status: 409 }));
  await expect(api.cancel("extra", "abc")).rejects.toMatchObject({ status: 409 });
});

it("blocks remote HTTP before sending management credentials or upload bytes", async () => {
  const fetch = stubFetch(Response.json({}));
  for (const base of ["http://192.0.2.1:8080", "http://localhost.example.test", "//example.test"]) {
    const client = new HttpClient(base, "test");
    await expect(client.editSource("a", "", "https://example.org/")).rejects.toMatchObject({
      status: 426,
    });
    await expect(client.editLink("a", "b", true)).rejects.toMatchObject({ status: 426 });
    await expect(client.editLink("a", "b", false)).rejects.toMatchObject({ status: 426 });
    const api = client.uploads;
    await expect(client.listMounts()).rejects.toMatchObject({ status: 426 });
    await expect(
      api.begin("extra", { name: "a.zip", size: 1, hashes: ["x"] }),
    ).rejects.toMatchObject({ status: 426 });
    await expect(api.append("extra", "id", 0, new Blob(["x"]))).rejects.toMatchObject({
      status: 426,
    });
    await expect(api.cancel("extra", "id")).rejects.toMatchObject({ status: 426 });
  }
  expect(fetch).not.toHaveBeenCalled();
});

it("allows HTTPS and loopback without following redirects", async () => {
  for (const base of [
    "https://example.test",
    "http://localhost",
    "http://127.0.0.1",
    "http://[::1]",
  ]) {
    const fetch = stubFetch(Response.json([]));
    await new HttpClient(base, "test").listMounts();
    await new HttpClient(base, "test").editLink("a", "b", true);
    await new HttpClient(base, "test").editLink("a", "b", false);
    await new HttpClient(base, "test").editSource("a", "1");
    expect(fetch.mock.calls.map(([, init]) => init?.redirect)).toEqual([
      "error",
      "error",
      "error",
      "error",
    ]);
  }
});

it("aborts uploads and playback together when a connection is replaced", async () => {
  const client = new HttpClient("https://old.example.test", "test");
  const fetch = stubFetch(Response.json([]));
  await client.uploads.begin("extra", { name: "a.zip", size: 1, hashes: ["x"] });
  fetch.mockResolvedValueOnce(Response.json([]));
  await client.listPlayback();
  client.dispose();
  for (const [, init] of fetch.mock.calls) expect(init?.signal?.aborted).toBe(true);
  await expect(client.uploads.append("extra", "id", 0, new Blob(["x"]))).rejects.toMatchObject({
    name: "AbortError",
  });
  await expect(client.listPlayback()).rejects.toMatchObject({ name: "AbortError" });
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("sends the displayed page generation for every page-dependent save, including unload and undo", async () => {
  const fetch = stubFetch(Response.json({ pageRevision: "edited" }));
  const client = new HttpClient("", "test");
  await client.getBook("b");
  const input = { title: "chapter", startPage: 0, endPage: 1 };
  for (const save of [
    () => client.putProgress("b", { page: 1, completed: false }),
    () => client.putProgress("b", { page: 1, completed: false }, { keepalive: true }),
    () => client.putSettings("b", { singlePages: [], shift: true }),
    () => client.createSegment("b", input),
    () => client.updateSegment("b", "s", input),
    () => client.splitSegment("b", "s", { expected: input, splitPage: 1, title: "second" }),
    () => client.deleteSegment("b", "s"),
  ]) {
    fetch.mockResolvedValueOnce(Response.json({}));
    await save();
    expect(fetch.mock.calls.at(-1)?.[0]).toContain("?pageRevision=edited");
  }
  fetch.mockResolvedValueOnce(Response.json({ pageRevision: "restored" }));
  await client.getBook("b");
  fetch.mockResolvedValueOnce(Response.json({}));
  await client.putProgress("b", { page: 0, completed: false });
  expect(fetch.mock.calls.at(-1)?.[0]).toContain("?pageRevision=restored");
});
