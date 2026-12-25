import { afterEach, describe, expect, it, vi } from "vitest";
import { HttpClient } from "./api/http";
import { MockClient } from "./api/mock";
import { ApiError, type BookSummary } from "./api/types";
import { candidates, firstOpenable, loadSequence, rememberStart, takeStart } from "./volumes";

const book = (id: string, title = id): BookSummary => ({
  id,
  title,
  seriesId: "s",
  seriesTitle: "S",
  pageCount: 3,
  progress: null,
});

describe("volume sequence", () => {
  afterEach(() => vi.restoreAllMocks());

  it("follows the series page order, which is natural (3 before 10)", async () => {
    const mock = new MockClient();
    const seq = await loadSequence(mock, { seriesId: "s1" });
    expect(seq.map((b) => b.title)).toEqual(["Volume 1", "Volume 2", "Volume 3", "Volume 10"]);
    expect((await mock.getSeries("s1")).books).toEqual(seq);
  });

  it("uses the collection order when opened from a collection", async () => {
    const client = new HttpClient("", "");
    const order = [book("c2"), book("c1")];
    const groupBooks = vi
      .spyOn(client, "groupBooks")
      .mockResolvedValue({ items: order, total: order.length });
    const series = vi.spyOn(client, "getSeries");
    expect(await loadSequence(client, { seriesId: "s" }, "g1")).toBe(order);
    // The whole collection: no window is passed.
    expect(groupBooks).toHaveBeenCalledWith("g1");
    expect(series).not.toHaveBeenCalled();
  });

  it("lists candidates nearest first in each direction", () => {
    const seq = ["a", "b", "c", "d"].map((id) => book(id));
    expect(candidates(seq, "b", "next").map((b) => b.id)).toEqual(["c", "d"]);
    expect(candidates(seq, "c", "prev").map((b) => b.id)).toEqual(["b", "a"]);
    expect(candidates(seq, "d", "next")).toEqual([]);
    expect(candidates(seq, "x", "next")).toEqual([]);
  });

  it("skips books that cannot be opened and reports them", async () => {
    const mock = new MockClient();
    const get = vi.spyOn(mock, "getBook").mockImplementation(async (id) => {
      if (id === "gone") throw new ApiError(404, "not found");
      const d = await new MockClient().getBook("b6");
      return { ...d, id, pageCount: id === "empty" ? 0 : d.pageCount };
    });
    const n = await firstOpenable(mock, [book("gone"), book("empty"), book("ok"), book("later")]);
    expect(n.target?.id).toBe("ok");
    expect(n.skipped.map((b) => b.id)).toEqual(["gone", "empty"]);
    expect(get).toHaveBeenCalledTimes(3);
    expect(await firstOpenable(mock, [book("gone")])).toEqual({ skipped: [book("gone")] });
  });

  it.each([new Error("offline"), new ApiError(503, "busy"), new ApiError(500, "error")])(
    "does not pass over a book that could not be asked for (%s)",
    async (error) => {
      const mock = new MockClient();
      vi.spyOn(mock, "getBook").mockRejectedValueOnce(error);
      await expect(firstOpenable(mock, [book("b6"), book("b5")])).rejects.toBe(error);
      expect((await firstOpenable(mock, [book("b6"), book("b5")])).target?.id).toBe("b6");
    },
  );
});

describe("start page of the next screen", () => {
  it("is used once and only for the same endpoint and book", () => {
    rememberStart({ key: "k1", page: 4 });
    expect(takeStart("k2")).toBeUndefined();
    expect(takeStart("k1")).toBeUndefined();
    rememberStart({ key: "k1", page: 4 });
    expect(takeStart("k1")?.page).toBe(4);
    expect(takeStart("k1")).toBeUndefined();
  });
});
