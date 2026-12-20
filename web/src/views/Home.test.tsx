import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { Home } from "./Home";

const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
});

it.each(["", "incorrect"])(
  "offers one credential form for a rejected token (%s)",
  async (token) => {
    saveServers([{ ...DEFAULT_SERVER, token }]);
    const fetch = vi.fn(async (_url: string) => new Response(null, { status: 401 }));
    vi.stubGlobal("fetch", fetch);
    render(<Home />, root);
    await vi.waitFor(() => expect(root.querySelectorAll("form")).toHaveLength(1));
    expect(root.querySelectorAll(".error")).toHaveLength(token ? 1 : 0);
    expect(root.textContent).toContain(token ? "トークンが違います" : "MMV_API_TOKEN");
    expect(fetch.mock.calls.flat().join()).not.toContain("/groups");
    const input = root.querySelector("input") as HTMLInputElement;
    input.value = " example ";
    input.dispatchEvent(new Event("input"));
    await Promise.resolve();
    root.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
    expect(loadServers()[0]?.token).toBe("example");
  },
);

it("shows one library error without loading filters", async () => {
  vi.stubGlobal("fetch", async () => new Response(null, { status: 500 }));
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".error")).toBeTruthy());
  expect(root.querySelectorAll(".error")).toHaveLength(1);
  expect(root.querySelector(".groups")).toBeNull();
});

it("does not overwrite a connection changed while entering a token", async () => {
  vi.stubGlobal("fetch", async () => new Response(null, { status: 401 }));
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("input")).toBeTruthy());
  const input = root.querySelector("input") as HTMLInputElement;
  input.value = "example";
  input.dispatchEvent(new Event("input"));
  await Promise.resolve();
  const replacement = [{ ...DEFAULT_SERVER, name: "Updated" }];
  localStorage.setItem("mmv.servers", JSON.stringify(replacement));
  root.querySelector("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
  expect(loadServers()).toEqual(replacement);
});

it("links an empty library to its own settings", async () => {
  saveServers([{ ...DEFAULT_SERVER, id: "a/b" }]);
  vi.stubGlobal("fetch", async () => Response.json([]));
  render(<Home />, root);
  await vi.waitFor(() =>
    expect(root.querySelector(".empty a")?.getAttribute("href")).toBe("#/settings?scan=a%2Fb"),
  );
});
