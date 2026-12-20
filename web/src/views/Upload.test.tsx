import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { Upload } from "./Upload";

afterEach(() => vi.unstubAllGlobals());

it.each(["published", "unregistered"])(
  "recovers after a lost response when %s",
  async (outcome) => {
    const el = document.createElement("div");
    const cancel = vi.fn(async () => "existing");
    const api = {
      begin: async () => ({ id: "pending", offset: 0 }),
      append: async () => {
        throw new Error("lost response");
      },
      cancel,
    };
    vi.stubGlobal("crypto", { subtle: { digest: async () => new ArrayBuffer(32) } });
    render(
      <Upload
        api={api}
        serverId="self"
        mounts={[{ id: "extra", name: "Books", enabled: true, writable: true, freeBytes: null }]}
      />,
      el,
    );
    try {
      const select = el.querySelector("select");
      if (!select) throw new Error("missing select");
      select.value = "extra";
      select.dispatchEvent(new Event("change"));
      const input = el.querySelector("input");
      if (!input) throw new Error("missing input");
      const file = {
        name: "demo.zip",
        size: 1,
        slice: () => ({ arrayBuffer: async () => new ArrayBuffer(1) }),
      };
      Object.defineProperty(input, "files", { value: [file] });
      input.dispatchEvent(new Event("change"));
      await vi.waitFor(() => expect(el.querySelector("button")?.disabled).toBe(false));
      el.querySelector("button")?.click();
      await vi.waitFor(() => expect(el.textContent).toContain("キャンセル"));
      if (outcome === "unregistered") {
        render(
          <Upload
            api={api}
            serverId="self"
            mounts={[
              { id: "other", name: "Other", enabled: true, writable: true, freeBytes: null },
            ]}
          />,
          el,
        );
        await vi.waitFor(() => expect(select.disabled).toBe(false));
        expect(input.disabled).toBe(false);
        expect(select.value).toBe("");
        expect(el.textContent).not.toContain("キャンセル");
        expect(cancel).not.toHaveBeenCalled();
        return;
      }
      Array.from(el.querySelectorAll("button"))
        .find((b) => b.textContent === "キャンセル")
        ?.click();
      await vi.waitFor(() => expect(el.textContent).toContain("登録済み"));
      expect(cancel).toHaveBeenCalledWith("extra", "pending");
      expect(el.textContent).not.toContain("転送を取り消しました");
      expect(el.querySelector("progress")?.value).toBe(100);
      expect(el.querySelector("a")?.getAttribute("href")).toBe("#/s/self/book/existing");
    } finally {
      render(null, el);
    }
  },
);

it("resumes at the acknowledged byte and links the completed book", async () => {
  const el = document.createElement("div");
  const chunk = 4 * 1024 * 1024;
  const bytes = new Uint8Array(chunk + 2);
  bytes.set([42, 43], chunk);
  const file = new File([bytes], "book.zip");
  let offset = 0;
  const sent: number[] = [];
  const api = {
    begin: async () => ({ id: "pending", offset }),
    append: async (_mount: string, _id: string, start: number, blob: Blob) => {
      sent.push(start);
      const part = new Uint8Array(await blob.arrayBuffer());
      if (start === 0) {
        expect(part.length).toBe(chunk);
        offset = chunk;
        return { id: "pending", offset };
      }
      expect([...part]).toEqual([42, 43]);
      if (sent.length === 2) throw new Error("interrupted");
      return { id: "pending", offset: file.size, bookId: "done" };
    },
    cancel: async () => undefined,
  };
  vi.stubGlobal("crypto", { subtle: { digest: async () => new ArrayBuffer(32) } });
  render(
    <Upload
      api={api}
      serverId="self"
      mounts={[{ id: "extra", name: "Books", enabled: true, writable: true, freeBytes: null }]}
    />,
    el,
  );
  try {
    const select = el.querySelector("select");
    const input = el.querySelector("input");
    if (!select || !input) throw new Error("missing fields");
    select.value = "extra";
    select.dispatchEvent(new Event("change"));
    Object.defineProperty(input, "files", { value: [file] });
    input.dispatchEvent(new Event("change"));
    await vi.waitFor(() => expect(el.querySelector("button")?.disabled).toBe(false));
    el.querySelector("button")?.click();
    await vi.waitFor(() => expect(el.querySelector("button")?.textContent).toBe("再開"));
    el.querySelector("button")?.click();
    await vi.waitFor(() =>
      expect(el.querySelector("a")?.getAttribute("href")).toBe("#/s/self/book/done"),
    );
    expect(sent).toEqual([0, chunk, chunk]);
    expect(el.querySelector("progress")?.value).toBe(100);
  } finally {
    render(null, el);
  }
});
