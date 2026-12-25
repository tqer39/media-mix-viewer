import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ListFilter, Person, WorkMeta } from "../api/types";
import { mediaOf, withMedia } from "../media";
import { href, parseRoute, type Route } from "../router";
import type { ServerConfig } from "../servers";
import { clientFor } from "../servers";
import { useAsync } from "./common";
import { ReadingCount, useFrequency } from "./Frequency";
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
  ["language", "言語"],
] as const;

const sortLabels = { title: "タイトル", author: "作者", circle: "サークル", path: "フォルダー" };

const labels = {
  author: "作者",
  circle: "サークル",
  series: "シリーズ",
  publisher: "出版社",
  label: "レーベル",
  original: "原作",
  genre: "ジャンル",
  character: "キャラクター",
  fanza: "FANZA商品番号",
} as const;
type Facet = keyof typeof labels;
const fields = Object.keys(labels) as Facet[];
function selected(filter: ListFilter, field: Facet): string[] {
  const v = filter[field];
  return v ? [v].flat() : [];
}
function toggle(filter: ListFilter, field: Facet, name: string): ListFilter {
  const values = selected(filter, field);
  return {
    ...filter,
    [field]: values.includes(name) ? values.filter((v) => v !== name) : [...values, name],
  };
}
const readLabels = { unread: "未読", reading: "読みかけ", finished: "読了" } as const;
const missingLabels: Record<string, string> = {
  any: "いずれかの情報なし",
  author: "作者なし",
  circle: "サークルなし",
  series: "シリーズなし",
  publisher: "出版社なし",
  genre: "ジャンルなし",
  character: "キャラクターなし",
  fanza: "FANZA商品番号なし",
  content: "内容タグなし",
};
// Conditions that can hold several values.
const lists = [...fields, "missing"] as const;
const FILTER_KEYS = ["q", "target", "tag", "read", ...lists, "sort", "order"] as const;

/** The name of a condition as shown to people. */
export function fieldLabel(field: string): string {
  if (field === "tag") return "タグ・コレクション";
  return Object.hasOwn(labels, field) ? labels[field as Facet] : "条件";
}

/** Every active condition with its label and the filter without it. */
export function conditions(
  f: ListFilter,
  tagName?: string,
): { label: string; without: ListFilter }[] {
  const out: { label: string; without: ListFilter }[] = [];
  if (f.q) {
    const target = targets.find(([id]) => id === f.target && id !== "all")?.[1];
    out.push({
      label: `${target ? `${target}に` : ""}「${f.q}」`,
      without: { ...f, q: undefined, target: undefined },
    });
  }
  if (f.read) out.push({ label: readLabels[f.read], without: { ...f, read: undefined } });
  for (const value of [f.missing ?? []].flat())
    out.push({
      label: missingLabels[value] ?? value,
      without: { ...f, missing: [f.missing ?? []].flat().filter((v) => v !== value) },
    });
  for (const field of fields)
    for (const value of selected(f, field))
      out.push({ label: `${labels[field]} ${value}`, without: toggle(f, field, value) });
  if (f.tag)
    out.push({
      label: tagName ? `タグ・コレクション ${tagName}` : "選んだタグ",
      without: { ...f, tag: undefined },
    });
  return out;
}

/**
 * A name for the conditions without their values: a name stays visible to
 * everyone, even when the works that carried a value are hidden later.
 */
export function neutralName(f: ListFilter): string {
  const parts = [
    f.q ? "検索" : "",
    f.read ? readLabels[f.read] : "",
    ...[f.missing ?? []].flat().map((v) => missingLabels[v] ?? ""),
    ...fields.filter((field) => selected(f, field).length > 0).map((field) => labels[field]),
    f.tag ? "タグ・コレクション" : "",
  ];
  return parts.filter(Boolean).join("・").slice(0, 80);
}

/** True when something besides the order is chosen. */
export function hasConditions(f: ListFilter): boolean {
  return conditions(f).length > 0;
}

/** The order in words, or empty for the usual one. */
export function sortLabel(f: ListFilter): string {
  if (!f.sort && f.order !== "desc") return "";
  return `並び順 ${sortLabels[f.sort ?? "title"]} ${f.order === "desc" ? "↓" : "↑"}`;
}

/** The search and sort part of the home list parameters. */
export function filterFromParams(params?: Record<string, string>): ListFilter {
  const p = params ?? {};
  const f: ListFilter = {};
  if (p.q) f.q = p.q;
  // "tag" or a tag kind ID as well as the fixed targets.
  if (p.target && p.target !== "all" && /^[a-z]{1,32}$/.test(p.target)) f.target = p.target;
  if (p.tag) f.tag = p.tag;
  if (p.read && Object.hasOwn(readLabels, p.read)) f.read = p.read as ListFilter["read"];
  for (const field of lists) {
    const first = p[field];
    if (!first) continue;
    const values = [first];
    for (let i = 1; i < 30; i++) {
      const value = p[`${field}.${i}`];
      if (!value) break;
      values.push(value);
    }
    f[field] = values.length === 1 ? first : values;
  }
  if (p.sort === "title" || p.sort === "author" || p.sort === "circle" || p.sort === "path")
    f.sort = p.sort;
  if (p.order === "desc") f.order = "desc";
  return f;
}

/** Params without the search and sort. */
export function withoutFilter(params: Record<string, string>) {
  return Object.fromEntries(
    Object.entries(params).filter(
      ([k]) =>
        !lists.some((field) => k.startsWith(`${field}.`)) &&
        !(FILTER_KEYS as readonly string[]).includes(k),
    ),
  );
}

/** The params that stand for a search and sort. */
export function writeFilter(filter: ListFilter) {
  const next: Record<string, string> = {};
  for (const k of FILTER_KEYS) {
    const v = filter[k];
    if (v && !(k === "target" && v === "all"))
      [v].flat().forEach((value, i) => {
        next[i ? `${k}.${i}` : k] = value;
      });
  }
  return next;
}

const FACET_PAGE = 24;
/** The page of a list of names, or 1 for anything that is not one. */
function facetPage(value: string | undefined) {
  const page = Number(value);
  return Number.isSafeInteger(page) && page > 0 && page <= Math.floor(2147483647 / FACET_PAGE)
    ? page
    : 1;
}

/** The search, sort and list of names in an address, without values nobody offers. */
export function knownListParams(params: Record<string, string>): Record<string, string> {
  const filter = filterFromParams(params);
  if (filter.missing)
    filter.missing = [filter.missing].flat().filter((v) => Object.hasOwn(missingLabels, v));
  const next = writeFilter(filter);
  const { browse, browseQ } = params;
  if (browse && Object.hasOwn(labels, browse)) {
    next.browse = browse;
    if (browseQ) next.browseQ = browseQ;
    const page = facetPage(params.browsePage);
    if (page > 1) next.browsePage = String(page);
  }
  return next;
}

/** Params with a new search and sort. Every list starts again at page 1. */
export function withFilter(params: Record<string, string>, filter: ListFilter) {
  const kept = Object.entries(withoutFilter(params)).filter(
    ([k]) => !k.startsWith("page.") && k !== "browse" && k !== "browseQ" && k !== "browsePage",
  );
  return { ...Object.fromEntries(kept), ...writeFilter(filter) };
}

/** The list a link leads to: the current one, or home from other screens. */
export function homeRoute(route: Route) {
  const listed = route.name === "home" || route.name === "manga";
  return {
    name: route.name === "manga" ? ("manga" as const) : ("home" as const),
    params: (listed && route.params) || {},
  };
}

const shelfKey = (params: Record<string, string> = {}) =>
  Object.keys(params).find((k) => k.startsWith("shelf."));

/**
 * The home list with only this search (page size and other lists as they are).
 * It leaves an open shelf, unless `open` gives the state that shelf stands for:
 * then the conditions of the shelf change.
 */
export function homeHref(filter: ListFilter, open?: Record<string, string>) {
  const { name, params } = homeRoute(parseRoute(location.hash));
  if (open && shelfKey(open))
    return href({ name, params: { draft: "1", ...withFilter(open, filter) } });
  const next = withFilter(params, filter);
  const shelf = shelfKey(next);
  if (shelf) {
    delete next[shelf];
    delete next.draft;
    delete next[shelf.replace("shelf.", "group.")];
  }
  return href({ name, params: next });
}

/** True when the filter narrows the list, so results are listed per book. */
export function narrows(filter: ListFilter | undefined): boolean {
  return (
    !!filter &&
    (!!filter.q ||
      !!filter.tag ||
      !!filter.read ||
      lists.some((field) => [filter[field] ?? []].flat().length > 0))
  );
}

async function loadPeople(
  servers: ServerConfig[],
  role: "author" | "circle",
  q: string,
): Promise<Person[]> {
  const lists = await Promise.allSettled(
    servers
      .map((s) => clientFor(s))
      .map((c) => (c instanceof HttpClient ? c.listFacets(role, q, 0, 24) : Promise.resolve([]))),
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

/** How the two conditions count, where that differs from what one may expect. */
function countNotes(f: ListFilter): string[] {
  const missing = [f.missing ?? []].flat();
  return [
    f.read === "reading" &&
      "「読みかけ」は読んでいる途中の本をすべて出します。ホームの「続きから読む」は、そのうち最新の20冊までです。",
    missing.some((v) => v === "any" || v === "author" || v === "circle") &&
      "シリーズに手で付けた作者・サークルは、その中の本にも「ある」と数えます。",
  ].filter((v): v is string => !!v);
}

/**
 * Search box with its target, the sort order and the active filters of the
 * library list. Names of authors and circles are suggested with their number
 * of works when searching by author or circle.
 */
export function FilterBar(props: {
  servers: ServerConfig[];
  params?: Record<string, string>;
  /** Current name of the tag in the filter, when known. */
  tagName?: string;
  /** Shown after the conditions, for example to save them. */
  children?: ComponentChildren;
}) {
  const current = filterFromParams(props.params);
  const go = (filter: ListFilter) => {
    location.hash = homeHref(filter, props.params);
  };
  const notes = countNotes(current);
  const [explained, explain] = useState(false);
  const [q, setQ] = useState(current.q ?? "");
  const [target, setTarget] = useState<NonNullable<ListFilter["target"]>>(current.target ?? "all");
  const role = target === "author" || target === "circle" ? target : null;
  const people = useAsync(
    () => (role ? loadPeople(props.servers, role, q) : Promise.resolve([])),
    [props.servers.map((s) => s.id).join(), role, q],
  );
  const sort = `${current.sort ?? "title"}:${current.order ?? "asc"}`;
  const chips = conditions(current, props.tagName);
  const missing = [current.missing ?? []].flat();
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
        <select
          class="more-conditions"
          aria-label="読書状況・足りない情報で絞り込む"
          value=""
          onChange={(e) => {
            const [kind, value = ""] = e.currentTarget.value.split(":");
            if (kind === "read") go({ ...current, read: value as ListFilter["read"] });
            else go({ ...current, missing: [...missing, value] });
          }}
        >
          <option value="">ほかの条件</option>
          <optgroup label="読書状況">
            {Object.entries(readLabels).map(([value, label]) => (
              <option key={value} value={`read:${value}`} disabled={current.read === value}>
                {label}
              </option>
            ))}
          </optgroup>
          <optgroup label="足りない情報">
            {Object.entries(missingLabels).map(([value, label]) => (
              <option key={value} value={`missing:${value}`} disabled={missing.includes(value)}>
                {label}
              </option>
            ))}
          </optgroup>
        </select>
      </div>
      <div class="chips">
        {chips.map(({ label, without: next }) => (
          <button
            type="button"
            key={label}
            class="chip"
            aria-label={`${label} の条件を外す`}
            onClick={() => go(next)}
          >
            {label} ×
          </button>
        ))}
        {chips.length > 0 && (
          <a href={homeHref({ sort: current.sort, order: current.order })}>解除</a>
        )}
        {notes.length > 0 && (
          <button
            type="button"
            class="link"
            aria-expanded={explained}
            onClick={() => explain(!explained)}
          >
            数え方
          </button>
        )}
        {props.children}
        {explained && notes.length > 0 && <p class="muted">{notes.join("")}</p>}
      </div>
    </form>
  );
}

function browseHref(params: Record<string, string> = {}, field?: Facet, term = "", page = 1) {
  const next = { ...params };
  delete next.browse;
  delete next.browseQ;
  delete next.browsePage;
  if (page > 1) next.browsePage = String(page);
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
      {fields.map((field) => (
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
  if (!field || !Object.hasOwn(labels, field)) return null;
  return <FacetList key={field} field={field as Facet} servers={servers} params={params ?? {}} />;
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
  const [version, refresh] = useState(0);
  const frequency = useFrequency(
    servers.map(clientFor).filter((c): c is HttpClient => c instanceof HttpClient),
    () => refresh((v) => v + 1),
  );
  const term = params.browseQ ?? "";
  const size = FACET_PAGE;
  const page = facetPage(params.browsePage);
  const state = useAsync(async () => {
    const clients = servers.flatMap((server) => {
      const client = clientFor(server);
      return client instanceof HttpClient ? [{ client, server }] : [];
    });
    const lists = await Promise.allSettled(
      clients.map(async ({ client, server }) => {
        const items = await client.listFacets(
          field,
          term.trim(),
          (page - 1) * size,
          size + 1,
          frequency.rank,
        );
        return { server, client, items: items.slice(0, size), more: items.length > size };
      }),
    );
    const groups = lists.flatMap((result) => (result.status === "fulfilled" ? [result.value] : []));
    return {
      partial: groups.length !== clients.length,
      groups,
      hasNext: groups.some((g) => g.more),
      empty: groups.every((g) => !g.items.length),
    };
  }, [field, term, page, version, frequency.rank, ...servers.map(clientFor)]);
  const label = labels[field];
  const current = filterFromParams(params);
  const active = selected(current, field);
  return (
    <section class="facet-list" aria-label={`${label}一覧`}>
      <div class="facet-head">
        <h2>{label}一覧</h2>
        <a href={browseHref(params)}>閉じる</a>
      </div>
      <input
        type="search"
        maxLength={200}
        aria-label={`${label}名で検索`}
        placeholder={`${label}名で検索`}
        value={term}
        onInput={(e) =>
          location.replace(
            withMedia(browseHref(params, field, e.currentTarget.value), mediaOf(location.hash)),
          )
        }
      />
      {frequency.controls}
      <p>選んだ条件をすべて満たす作品を表示します（各項目30件まで）。</p>
      <p role="status">
        {label}を{active.length}件選択中
        {active.length >= 30 ? "（上限です。追加するには条件を外してください）" : ""}
      </p>
      {state.loading ? (
        <p>読み込み中…</p>
      ) : (
        <>
          {state.data?.partial && <p role="alert">読み込めない接続先があります。</p>}
          {state.data?.empty && <p>該当する{label}はありません。</p>}
          {state.data?.groups.map(
            ({ server, client, items }) =>
              items.length > 0 && (
                <div key={server.id}>
                  {servers.length > 1 && <h3>{server.name}</h3>}
                  <ul aria-label={`${server.name}の${label}候補`}>
                    {items.map(({ name, books, frequency: usage }) => {
                      const pressed = active.includes(name);
                      return (
                        <li key={name}>
                          <button
                            type="button"
                            aria-pressed={pressed}
                            disabled={
                              frequency.forgetting ? !usage : !pressed && active.length >= 30
                            }
                            onClick={() => {
                              if (frequency.forgetting) {
                                void frequency.forget(client, field, name, name);
                                return;
                              }
                              location.hash = browseHref(
                                withFilter(params, toggle(current, field, name)),
                                field,
                                term,
                                page,
                              );
                            }}
                          >
                            <span style={{ fontSize: frequency.size(usage) }}>
                              {pressed && <span aria-hidden="true">✓ </span>}
                              {frequency.forgetting && usage ? "消去：" : ""}
                              {name}
                              <ReadingCount value={usage} />
                            </span>
                            <small>{books} 件</small>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              ),
          )}
          {(page > 1 || state.data?.hasNext) && (
            <nav class="facet-head" aria-label="候補のページ">
              {page > 1 && (
                <a rel="prev" href={browseHref(params, field, term, page - 1)}>
                  前の候補
                </a>
              )}
              <span>{page}ページ目</span>
              {state.data?.hasNext && (
                <a rel="next" href={browseHref(params, field, term, page + 1)}>
                  次の候補
                </a>
              )}
            </nav>
          )}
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
