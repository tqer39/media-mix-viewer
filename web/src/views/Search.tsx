import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ListFilter, Person, WorkMeta } from "../api/types";
import { href } from "../router";
import type { ServerConfig } from "../servers";
import { clientFor } from "../servers";
import { useAsync } from "./common";
import "./search.css";

const targets = [
  ["all", "すべて"],
  ["title", "タイトル"],
  ["author", "作者"],
  ["circle", "サークル"],
  ["tag", "タグ"],
  ["content", "内容"],
  ["character", "キャラクター"],
  ["original", "原作"],
] as const;

const sortLabels = { title: "タイトル", author: "作者", circle: "サークル", path: "フォルダー" };

/** True when the filter narrows the list, so results are listed per book. */
export function narrows(filter: ListFilter | undefined): boolean {
  return !!(filter?.q || filter?.author || filter?.circle || filter?.tag);
}

async function loadPeople(servers: ServerConfig[], role: "author" | "circle"): Promise<Person[]> {
  const lists = await Promise.allSettled(
    servers
      .map((s) => clientFor(s))
      .map((c) => (c instanceof HttpClient ? c.listPeople(role) : Promise.resolve([]))),
  );
  const merged = new Map<string, number>();
  for (const r of lists) {
    if (r.status !== "fulfilled") continue;
    // The list shows manga only: audio and video works are not counted.
    for (const p of r.value)
      if (p.books > 0) merged.set(p.name, (merged.get(p.name) ?? 0) + p.books);
  }
  return [...merged]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([name, books]) => ({ name, books, playback: 0 }));
}

function go(filter: ListFilter) {
  const clean: ListFilter = {};
  for (const [k, v] of Object.entries(filter) as [keyof ListFilter, string | undefined][])
    if (v && !(k === "target" && v === "all")) Object.assign(clean, { [k]: v });
  location.hash = href({ name: "home", filter: clean });
}

/**
 * Search box with its target, the sort order and the active filters of the
 * library list. Names of authors and circles are suggested with their number
 * of works when searching by author or circle.
 */
export function FilterBar(props: { servers: ServerConfig[]; filter?: ListFilter }) {
  const current = props.filter ?? {};
  const [q, setQ] = useState(current.q ?? "");
  const [target, setTarget] = useState<NonNullable<ListFilter["target"]>>(current.target ?? "all");
  const role = target === "author" || target === "circle" ? target : null;
  const people = useAsync(
    () => (role ? loadPeople(props.servers, role) : Promise.resolve([])),
    [props.servers.map((s) => s.id).join(), role],
  );
  const sort = `${current.sort ?? "title"}:${current.order ?? "asc"}`;
  const chips: [keyof ListFilter, string][] = [];
  if (current.q) chips.push(["q", `「${current.q}」`]);
  if (current.author) chips.push(["author", `作者 ${current.author}`]);
  if (current.circle) chips.push(["circle", `サークル ${current.circle}`]);
  if (current.tag) chips.push(["tag", "選んだタグ"]);
  return (
    <form
      class="filter-bar"
      aria-label="漫画を探す"
      onSubmit={(e) => {
        e.preventDefault();
        go({ ...current, q: q.trim(), target });
      }}
    >
      <div class="line">
        <select
          aria-label="検索の対象"
          value={target}
          onChange={(e) => setTarget(e.currentTarget.value as typeof target)}
        >
          {targets.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
        <input
          type="search"
          aria-label="タイトル・作者・サークルを検索"
          placeholder="タイトル・作者・サークルを検索"
          list={role ? "people-names" : undefined}
          value={q}
          onInput={(e) => setQ(e.currentTarget.value)}
        />
        {role && (
          <datalist id="people-names">
            {people.data?.map((p) => (
              <option key={p.name} value={p.name}>
                {p.name}（{p.books} 件）
              </option>
            ))}
          </datalist>
        )}
        <button type="submit">検索</button>
      </div>
      <div class="line">
        <select
          aria-label="並び替え"
          value={sort}
          onChange={(e) => {
            const [s, o] = e.currentTarget.value.split(":") as [
              ListFilter["sort"],
              ListFilter["order"],
            ];
            go({
              ...current,
              sort: s === "title" ? undefined : s,
              order: o === "desc" ? o : undefined,
            });
          }}
        >
          {Object.entries(sortLabels).flatMap(([value, label]) =>
            (["asc", "desc"] as const).map((o) => (
              <option key={`${value}:${o}`} value={`${value}:${o}`}>
                {label} {o === "asc" ? "↑" : "↓"}
              </option>
            )),
          )}
        </select>
      </div>
      {chips.length > 0 && (
        <p class="chips">
          {chips.map(([key, label]) => (
            <button
              type="button"
              key={key}
              class="chip"
              aria-label={`${label} の条件を外す`}
              onClick={() =>
                go({ ...current, [key]: undefined, ...(key === "q" && { target: undefined }) })
              }
            >
              {label} ×
            </button>
          ))}{" "}
          <a href={href({ name: "home", filter: { sort: current.sort, order: current.order } })}>
            解除
          </a>
        </p>
      )}
    </form>
  );
}

/**
 * "Author A ・ Author B ／ Circle C". Each name links to the works filtered by
 * it unless the byline sits inside another link.
 */
export function Byline(props: { meta?: WorkMeta; limit?: number; link?: boolean }) {
  const { meta, limit, link = true } = props;
  if (!meta || meta.authors.length + meta.circles.length === 0) return null;
  const part = (role: "author" | "circle", names: string[]) =>
    names.map((name, i) => (
      <span key={`${role}/${name}`}>
        {i > 0 && " ・ "}
        {link ? (
          <a
            href={href({ name: "home", filter: { [role]: name } })}
            title={role === "author" ? "この作者の作品" : "このサークルの作品"}
          >
            {name}
          </a>
        ) : (
          name
        )}
      </span>
    ));
  const cut = (list: { name: string }[], n?: number) =>
    list.slice(0, n === undefined ? undefined : Math.max(n, 0)).map((v) => v.name);
  const authors = cut(meta.authors, limit);
  const circles = cut(meta.circles, limit === undefined ? undefined : limit - authors.length);
  const more = authors.length + circles.length < meta.authors.length + meta.circles.length;
  return (
    <span class="byline">
      {part("author", authors)}
      {authors.length > 0 && circles.length > 0 && " ／ "}
      {part("circle", circles)}
      {more && " ほか"}
    </span>
  );
}
