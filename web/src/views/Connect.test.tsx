import { render } from "preact";
import { afterEach, expect, it, vi } from "vitest";
import { DEFAULT_SERVER, loadServers, saveServers } from "../servers";
import { Home } from "./Home";

const root = document.createElement("div");
afterEach(() => {
  render(null, root);
  vi.unstubAllGlobals();
  localStorage.clear();
  dispatchEvent(new StorageEvent("storage", { key: null }));
});
const auth = (init?: RequestInit) => new Headers(init?.headers).get("Authorization");
async function enter(value: string) {
  const input = root.querySelector("form.connect input") as HTMLInputElement;
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() =>
    expect(root.querySelector("button[type=submit]")).toHaveProperty("disabled", false),
  );
}
const submit = () =>
  root.querySelector("form.connect")?.dispatchEvent(new Event("submit", { cancelable: true }));

it.each(["", "incorrect"])("asks for the token on its own screen (%s)", async (token) => {
  saveServers([{ ...DEFAULT_SERVER, token }]);
  const fetch = vi.fn(async (_url: string, init?: RequestInit) =>
    auth(init) === "Bearer example" ? Response.json([]) : new Response(null, { status: 401 }),
  );
  vi.stubGlobal("fetch", fetch);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".connect-screen form")).toBeTruthy());
  expect(root.querySelectorAll("form")).toHaveLength(1);
  expect(root.querySelectorAll("[role=alert]")).toHaveLength(token ? 1 : 0);
  expect(root.textContent).toContain("MMV_API_TOKEN");
  expect(root.textContent).not.toContain("続きから読む");
  expect(fetch.mock.calls.flat().join()).not.toContain("/groups");
  await enter("MMV_API_TOKEN='example'");
  submit();
  await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("example"));
});

it("keeps a rejected token out of storage and says so once under the field", async () => {
  saveServers([{ ...DEFAULT_SERVER, token: "stored" }]);
  vi.stubGlobal("fetch", async () => new Response(null, { status: 401 }));
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("form.connect")).toBeTruthy());
  await enter("typo");
  submit();
  await vi.waitFor(() => expect(root.textContent).toContain("トークンが違います"));
  expect(root.querySelectorAll("[role=alert]")).toHaveLength(1);
  expect(loadServers()[0]?.token).toBe("stored");
});

it("does not overwrite a connection changed while entering a token", async () => {
  vi.stubGlobal("fetch", async (_url: string, init?: RequestInit) =>
    auth(init) ? Response.json([]) : new Response(null, { status: 401 }),
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("form.connect input")).toBeTruthy());
  await enter("example");
  const replacement = [{ ...DEFAULT_SERVER, name: "Updated" }];
  localStorage.setItem("mmv.servers", JSON.stringify(replacement));
  submit();
  // The notice itself lives outside Home (see main.routes.test.tsx).
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(loadServers()).toEqual(replacement);
});

it("asks only the rejected connection for a token when there are several", async () => {
  saveServers([DEFAULT_SERVER, { ...DEFAULT_SERVER, id: "other", name: "Other", baseUrl: "/o" }]);
  vi.stubGlobal("fetch", async (url: string) =>
    url.startsWith("/o/") ? new Response(null, { status: 401 }) : Response.json([]),
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("form.connect")).toBeTruthy());
  expect(root.querySelector(".connect-screen")).toBeNull();
  expect(root.querySelector("form.connect h2")?.textContent).toBe("Other に接続");
});

it("offers a retry instead of an empty list when the server cannot be reached", async () => {
  let up = false;
  vi.stubGlobal("fetch", async () => {
    if (!up) throw new TypeError("Failed to fetch");
    return Response.json([]);
  });
  render(<Home shelf={false} />, root);
  await vi.waitFor(() => expect(root.textContent).toContain("サーバーに接続できません"));
  expect(root.textContent).not.toContain("作品がありません");
  expect(root.querySelector(".notice a")?.getAttribute("href")).toBe("#/settings");
  up = true;
  (root.querySelector(".notice button") as HTMLButtonElement).click();
  await vi.waitFor(() => expect(root.textContent).toContain("0 件"));
});

it("keeps the token typed for another rejected connection when one is saved", async () => {
  const other = { ...DEFAULT_SERVER, id: "other", name: "Other", baseUrl: "/o" };
  saveServers([DEFAULT_SERVER, other]);
  vi.stubGlobal("fetch", async (_url: string, init?: RequestInit) =>
    auth(init) ? Response.json([]) : new Response(null, { status: 401 }),
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("form.connect")).toHaveLength(2));
  const [first, second] = root.querySelectorAll<HTMLInputElement>("form.connect input");
  if (!first || !second) throw Error("forms");
  second.value = "half-typed";
  second.dispatchEvent(new Event("input", { bubbles: true }));
  first.value = "example";
  first.dispatchEvent(new Event("input", { bubbles: true }));
  await vi.waitFor(() =>
    expect(root.querySelector("form.connect button")).toHaveProperty("disabled", false),
  );
  root.querySelector("form.connect")?.dispatchEvent(new Event("submit", { cancelable: true }));
  await vi.waitFor(() => expect(loadServers()[0]?.token).toBe("example"));
  // Home is rebuilt from scratch, as RoutedViews does after a save.
  render(null, root);
  render(<Home />, root);
  await vi.waitFor(() =>
    expect(root.querySelector<HTMLInputElement>("form.connect input")?.value).toBe("half-typed"),
  );
});

it("locks the field while the token is being checked", async () => {
  let answer: (r: Response) => void = () => {};
  vi.stubGlobal("fetch", (_url: string, init?: RequestInit) =>
    auth(init)
      ? new Promise<Response>((resolve) => {
          answer = resolve;
        })
      : Promise.resolve(new Response(null, { status: 401 })),
  );
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector("form.connect input")).toBeTruthy());
  await enter("example");
  submit();
  await vi.waitFor(() =>
    expect(root.querySelector("form.connect input")).toHaveProperty("readOnly", true),
  );
  answer(new Response(null, { status: 401 }));
  await vi.waitFor(() =>
    expect(root.querySelector("form.connect input")).toHaveProperty("readOnly", false),
  );
});

it("reloads the continue shelf too when retrying after a network failure", async () => {
  let up = false;
  const urls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    if (!up) throw new TypeError("Failed to fetch");
    return Response.json([]);
  });
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelector(".notice button")).toBeTruthy());
  const before = urls.filter((u) => u.includes("/continue")).length;
  up = true;
  (root.querySelector(".notice button") as HTMLButtonElement).click();
  await vi.waitFor(() =>
    expect(urls.filter((u) => u.includes("/continue")).length).toBeGreaterThan(before),
  );
});

it("drops a typed token when another tab points the connection elsewhere", async () => {
  const other = { ...DEFAULT_SERVER, id: "other", name: "Other", baseUrl: "/o" };
  saveServers([DEFAULT_SERVER, other]);
  vi.stubGlobal("fetch", async () => new Response(null, { status: 401 }));
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("form.connect")).toHaveLength(2));
  const typed = root.querySelectorAll<HTMLInputElement>("form.connect input")[1];
  if (!typed) throw Error("form");
  typed.value = "meant-for-o";
  typed.dispatchEvent(new Event("input", { bubbles: true }));
  // Another tab moves the same connection ID to a different server.
  const moved = [DEFAULT_SERVER, { ...other, baseUrl: "/elsewhere" }];
  localStorage.setItem("mmv.servers", JSON.stringify(moved));
  dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
  render(null, root);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("form.connect")).toHaveLength(2));
  expect(root.querySelectorAll<HTMLInputElement>("form.connect input")[1]?.value).toBe("");
  // Moving it back does not bring the old draft back either.
  localStorage.setItem("mmv.servers", JSON.stringify([DEFAULT_SERVER, other]));
  dispatchEvent(new StorageEvent("storage", { key: "mmv.servers" }));
  render(null, root);
  render(<Home />, root);
  await vi.waitFor(() => expect(root.querySelectorAll("form.connect")).toHaveLength(2));
  expect(root.querySelectorAll<HTMLInputElement>("form.connect input")[1]?.value).toBe("");
});

it("asks for the token on a filtered list too, keeping the filter in the URL", async () => {
  history.replaceState(null, "", "#/?size=48&group.self=g");
  vi.stubGlobal("fetch", async () => new Response(null, { status: 401 }));
  render(<Home params={{ size: "48", "group.self": "g" }} />, root);
  await vi.waitFor(() => expect(root.querySelector(".connect-screen form")).toBeTruthy());
  expect(root.textContent).not.toContain("0 件");
  expect(location.hash).toBe("#/?size=48&group.self=g");
  history.replaceState(null, "", "#/");
});
