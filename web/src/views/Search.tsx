import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ListFilter, Person, WorkMeta } from "../api/types";
import { href, parseRoute } from "../router";
import type { ServerConfig } from "../servers";
import { clientFor } from "../servers";
import { useAsync } from "./common";
import "./search.css";

const targets = [
  ["all", "すべて"],
  ["title", "タイトル"],
  ["author", "作者"],
  ["circle", "サークル"],
  ["label", "レーベル"],
  ["genre", "ジャンル"],
  ["tag", "タグ"],
  ["content", "内容"],
  ["character", "キャラクター"],
  ["original", "原作"],
] as const;

const sortLabels = { title: "タイトル", author: "作者", circle: "サークル", path: "フォルダー" };

const FILTER_KEYS = [
  "q",
  "target",
  "tag",
  "author",
  "circle",
  "original",
  "label",
  "genre",
  "character",
  "sort",
  "order",
] as const;

/** The search and sort part of the home list parameters. */
export function filterFromParams(params?: Record<string, string>): ListFilter {
  const p = params ?? {};
  const f: ListFilter = {};
  if (p.q) f.q = p.q;
  // "tag" or a tag kind ID as well as the fixed targets.
  if (p.target && p.target !== "all" && /^[a-z]{1,32}$/.test(p.target)) f.target = p.target;
  if (p.tag) f.tag = p.tag;
  if (p.author) f.author = p.author;
  if (p.circle) f.circle = p.circle;
  if (p.original) f.original = p.original;
  if (p.label) f.label = p.label;
  if (p.genre) f.genre = p.genre;
  if (p.character) f.character = p.character;
  if (p.sort === "title" || p.sort === "author" || p.sort === "circle" || p.sort === "path")
    f.sort = p.sort;
  if (p.order === "desc") f.order = "desc";
  return f;
}

/** Params with a new search and sort. Every list starts again at page 1. */
export function withFilter(params: Record<string, string>, filter: ListFilter) {
  const next: Record<string, string> = {};
  for (const [k, v] of Object.entries(params))
    if (
      !k.startsWith("page.") &&
      k !== "browse" &&
      k !== "browseQ" &&
      !(FILTER_KEYS as readonly string[]).includes(k)
    )
      next[k] = v;
  for (const k of FILTER_KEYS) {
    const v = filter[k];
    if (v && !(k === "target" && v === "all")) next[k] = v;
  }
  return next;
}

/** The home list with only this search (page size and other lists as they are). */
export function homeHref(filter: ListFilter) {
  const route = parseRoute(location.hash);
  return href({
    name: route.name === "manga" ? "manga" : "home",
    params: withFilter(
      route.name === "home" || route.name === "manga" ? (route.params ?? {}) : {},
      filter,
    ),
  });
}

/** True when the filter narrows the list, so results are listed per book. */
export function narrows(filter: ListFilter | undefined): boolean {
  return !!(
    filter?.q ||
    filter?.author ||
    filter?.circle ||
    filter?.tag ||
    filter?.original ||
    filter?.label ||
    filter?.genre ||
    filter?.character
  );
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
  location.hash = homeHref(filter);
}

/**
 * Search box with its target, the sort order and the active filters of the
 * library list. Names of authors and circles are suggested with their number
 * of works when searching by author or circle.
 */
export function FilterBar(props: { servers: ServerConfig[]; params?: Record<string, string> }) {
  const current = filterFromParams(props.params);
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
  if (current.original) chips.push(["original", `原作 ${current.original}`]);
  if (current.label) chips.push(["label", `レーベル ${current.label}`]);
  if (current.genre) chips.push(["genre", `ジャンル ${current.genre}`]);
  if (current.character) chips.push(["character", `キャラクター ${current.character}`]);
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
        <FacetLinks params={props.params} />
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
          <a href={homeHref({ sort: current.sort, order: current.order })}>解除</a>
        </p>
      )}
    </form>
  );
}

const labels = {
  original: "原作",
  label: "レーベル",
  genre: "ジャンル",
  character: "キャラクター",
} as const;
type Facet = keyof typeof labels;

function browseHref(params: Record<string, string> = {}, field?: Facet, term = "") {
  const next = { ...params };
  delete next.browse;
  delete next.browseQ;
  if (field) next.browse = field;
  if (term) next.browseQ = term;
  return href({
    name: parseRoute(location.hash).name === "manga" ? "manga" : "home",
    params: next,
  });
}

function FacetLinks({ params }: { params?: Record<string, string> }) {
  return (
    <>
      {(["genre", "character", "label", "original"] as const).map((field) => (
        <a
          key={field}
          class="button"
          aria-expanded={params?.browse === field}
          href={browseHref(params, params?.browse === field ? undefined : field)}
        >
          {labels[field]}一覧
        </a>
      ))}
    </>
  );
}

export function FacetBrowser({
  servers,
  params,
}: {
  servers: ServerConfig[];
  params?: Record<string, string>;
}) {
  const field = params?.browse;
  if (field !== "original" && field !== "label" && field !== "genre" && field !== "character")
    return null;
  return <FacetList key={field} field={field} servers={servers} params={params ?? {}} />;
}

function FacetList({
  field,
  servers,
  params,
}: {
  field: Facet;
  servers: ServerConfig[];
  params: Record<string, string>;
}) {
  const state = useAsync(async () => {
    const clients = servers.map(clientFor).filter((c): c is HttpClient => c instanceof HttpClient);
    const lists = await Promise.allSettled(clients.map((c) => c.listFacets(field)));
    const counts = new Map<string, number>();
    for (const list of lists)
      if (list.status === "fulfilled")
        for (const item of list.value) {
          if (item.books > 0) counts.set(item.name, (counts.get(item.name) ?? 0) + item.books);
        }
    return {
      partial: lists.some((l) => l.status === "rejected"),
      items: [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0], "ja")),
    };
  }, [field, ...servers.map(clientFor)]);
  const term = params.browseQ ?? "";
  const matches =
    state.data?.items.filter(([name]) => name.toLowerCase().includes(term.trim().toLowerCase())) ??
    [];
  const label = labels[field];
  return (
    <section class="facet-list" aria-label={`${label}一覧`}>
      <div class="facet-head">
        <h2>
          {label}一覧 <small>{matches.length} 件</small>
        </h2>
        <a href={browseHref(params)}>閉じる</a>
      </div>
      <input
        type="search"
        aria-label={`${label}名で検索`}
        placeholder={`${label}名で検索`}
        value={term}
        onInput={(e) => location.replace(browseHref(params, field, e.currentTarget.value))}
      />
      {state.loading ? (
        <p>読み込み中…</p>
      ) : (
        <>
          {state.data?.partial && <p role="status">読み込めない接続先があります。</p>}
          {!matches.length && <p>該当する{label}はありません。</p>}
          <ul>
            {matches.map(([name, n]) => (
              <li key={name}>
                <a href={homeHref({ ...filterFromParams(params), [field]: name })}>
                  <span>{name}</span>
                  <small>{n} 件</small>
                </a>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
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
            href={homeHref({ [role]: name })}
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
