import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import {
  ApiError,
  type BookSummary,
  type ContinueItem,
  type Paged,
  type SeriesSummary,
} from "../api/types";
import { isUnauthorized } from "../connection";
import {
  listPosition,
  listState,
  openList,
  pageCount,
  saveListPosition,
  storedPageSize,
  withList,
  withPageSize,
} from "../listing";
import { localProgress, newestProgress, startPage } from "../progress";
import { href, parseRoute } from "../router";
import { selectionKey } from "../selection";
import { clientFor, loadServers, type ServerConfig } from "../servers";
import { openProblems, shelfAt, shelfParams, shownFilter } from "../shelves";
import { Connect } from "./Connect";
import { CoverCard } from "./CoverCard";
import { LinkMark, LoadFailure, Thumb, useAsync } from "./common";
import { EmptyLibrary } from "./Empty";
import { Groups } from "./Groups";
import { ListTools } from "./ListTools";
import { Pager } from "./Pager";
import { useLinkData, useLinkRevision } from "./pairs";
import { ResumeShelf } from "./ResumeShelf";
import { FacetBrowser, FilterBar, filterFromParams, narrows } from "./Search";
import { SelectionBar } from "./SelectionBar";
import {
  EditShelves,
  SaveShelf,
  ShelfActions,
  ShelfNotice,
  ShelfStrip,
  useShelves,
} from "./Shelves";

interface ContinueEntry {
  server: ServerConfig;
  item: ContinueItem;
}

async function loadContinue(servers: ServerConfig[]): Promise<ContinueEntry[]> {
  const results = await Promise.allSettled(
    servers.map(async (server) =>
      (await clientFor(server).listContinue()).map((item) => ({ server, item })),
    ),
  );
  return results
    .flatMap((r) => (r.status === "fulfilled" ? r.value : []))
    .map((e) => {
      const p = newestProgress(e.item.progress, localProgress(e.server, e.item.book.id));
      return p ? { ...e, item: { ...e.item, progress: p } } : e;
    })
    .filter((e) => !e.item.progress.completed)
    .sort((a, b) => b.item.progress.updatedAt.localeCompare(a.item.progress.updatedAt));
}

type ListParams = Record<string, string>;

// Apply a change to the list state in the current URL, not to the params this
// render saw, so two lists correcting their pages at once do not undo each other.
// Home and 漫画 share the list state; a change stays on the list it came from.
function go(change: (params: ListParams) => ListParams, replace = false) {
  const route = parseRoute(location.hash);
  // A pending list render can finish after navigation, before hashchange arrives.
  if (route.name !== "home" && route.name !== "manga") return;
  const url = href({
    name: route.name,
    params: change(route.params ?? {}),
  });
  if (replace) location.replace(url);
  else location.hash = url;
}

function readingPages(
  book: Pick<BookSummary, "pageCount" | "progress">,
  progress = book.progress,
  volume?: string,
) {
  if (!progress || progress.completed) return undefined;
  return { at: startPage(progress, book.pageCount) + 1, total: book.pageCount, volume };
}

function ServerSeries(props: {
  continuing?: ContinueEntry[];
  server: ServerConfig;
  servers: ServerConfig[];
  /** Also reloads what else failed with this list, such as the continue shelf. */
  onRetry: () => void;
  onAccess: (id: string, denied: boolean) => void;
  params?: ListParams;
  /** Heading in place of 漫画, such as the open shelf. */
  title?: string;
  /** With a shelf open: its tag or collection is gone. Never drop it silently. */
  onGroupGone?: () => void;
  /** The list URL; a section reports when it has loaded what that URL asks for. */
  listKey: string;
  onSettled: (id: string, listKey: string) => void;
}) {
  const { server, servers, params } = props;
  // The shelf is newest first. Only index its already loaded entries.
  const latest = new Map<string, ContinueItem>();
  for (const entry of props.continuing ?? []) {
    const { item } = entry;
    if (entry.server.id === server.id && !latest.has(item.book.seriesId))
      latest.set(item.book.seriesId, item);
  }
  const [attempt, retry] = useState(0);
  const client = clientFor(server);
  const { size, page, group } = listState(params, server.id);
  // Search and sort apply to every server; a search lists books instead of series.
  const filter = filterFromParams(params);
  // With a tag or collection chosen, the search and sort apply to its books
  // (listed by Groups); otherwise a search lists matching books.
  const byBook = narrows(filter) && !group && client instanceof HttpClient;
  const section = useRef<HTMLElement>(null);
  const want = JSON.stringify([page, size, group, filter]);
  // Keep the previous page on screen while the next one loads, so the layout
  // does not collapse; this component never changes server. A filtered view
  // lists the group instead (in Groups), so the series are not fetched.
  // A failure is tagged with its request too, so it settles this URL but an
  // older failure never settles a newer one.
  const state = useAsync(
    async () => {
      try {
        const window = { offset: (page - 1) * size, limit: size };
        if (byBook && client instanceof HttpClient)
          return { want, page: undefined, books: await client.searchBooks(filter, window) };
        return { want, page: group ? undefined : await client.listSeries(window, filter) };
      } catch (error) {
        return { want, page: undefined, error: error ?? new Error("failed") };
      }
    },
    [server.id, want, attempt],
    true,
  );
  const books: Paged<BookSummary> | undefined = state.data?.books;
  const data: Paged<SeriesSummary | BookSummary> | undefined = state.data?.page ?? books;
  const failure = state.data?.error;
  const total = data?.total ?? 0;
  const [groupTotal, setGroupTotal] = useState<{ want: string; total: number }>();
  const grouped = group && !byBook;
  const settled = grouped ? groupTotal?.want === want : !state.loading && state.data?.want === want;
  useEffect(() => {
    if (settled) props.onSettled(server.id, props.listKey);
  }, [settled, props.listKey]);
  useEffect(() => {
    // A page past the end (the library shrank): show the last page instead.
    if (data && page > pageCount(total, size)) toPage(pageCount(total, size), true);
  }, [data]);
  // A correction (page past the end) replaces the history entry, so going back
  // does not land on the bad URL again.
  function toPage(next: number, replace = false) {
    go((p) => withList(p, server.id, { page: next }), replace);
    if (replace) return;
    // From the lower pager, bring the top of this list back into view.
    const top = section.current?.getBoundingClientRect().top;
    if (top !== undefined && top < 0) section.current?.scrollIntoView();
  }
  const pager = (label: string, jump: boolean) => (
    <Pager label={label} page={page} size={size} total={total} onPage={toPage} jump={jump} />
  );
  const tools = <ListTools size={size} onSize={(n) => go((p) => withPageSize(p, n))} />;
  // The heading shows how many works the current view holds (all, or the filter).
  const shown = grouped ? (groupTotal?.want === want ? groupTotal.total : undefined) : data?.total;
  // A filtered list loads through Groups only, which reports a refused token here.
  const [denied, setDenied] = useState(false);
  const refused = isUnauthorized(failure) || denied;
  useLayoutEffect(() => props.onAccess(server.id, refused), [server.id, refused]);
  if (refused) return <Connect server={server} servers={servers} alone={servers.length === 1} />;
  return (
    <section ref={section}>
      <h2>
        {props.title ?? "漫画"}
        {servers.length > 1 && ` · ${server.name}`}
        {shown !== undefined && <span class="list-count">{shown.toLocaleString()} 件</span>}
      </h2>
      {!(client instanceof HttpClient) && tools}
      {state.data && !failure && !byBook && client instanceof HttpClient && (
        <Groups
          client={client}
          serverId={server.id}
          selected={group}
          onSelect={(id, replace) => {
            if (replace && props.onGroupGone) props.onGroupGone();
            // An open shelf is not in the URL as conditions yet: start from what it shows.
            else
              go(
                (p) => withList(props.onGroupGone && params ? params : p, server.id, { group: id }),
                replace,
              );
          }}
          tools={tools}
          onUnauthorized={() => setDenied(true)}
          filter={filter}
          list={{
            page,
            size,
            onPage: toPage,
            onLoaded: (n) => setGroupTotal({ want, total: n }),
          }}
        />
      )}
      {byBook && tools}
      {(!group || byBook) && (
        <>
          {state.loading && !data && <p class="muted">読み込み中…</p>}
          {failure instanceof ApiError && failure.status === 404 && filter.tag ? (
            <p class="notice" role="alert">
              条件に使ったタグ・コレクションは削除されたか、今は見られません。上の「×」で条件を外してください。
            </p>
          ) : (
            failure !== undefined && (
              <LoadFailure
                error={failure}
                onRetry={() => {
                  retry((n) => n + 1);
                  props.onRetry();
                }}
              />
            )
          )}
          {data &&
            total === 0 &&
            (byBook ? (
              <p class="muted">見つかりませんでした。</p>
            ) : (
              <EmptyLibrary
                client={client}
                serverId={server.id}
                baseUrl={server.baseUrl}
                onScanned={() => retry((n) => n + 1)}
              />
            ))}
          {data && total > size && pager("ページ（上）", false)}
          <ul class="grid" aria-busy={state.loading}>
            {books?.items.map((b) => (
              <li key={b.id}>
                <CoverCard
                  selectKey={selectionKey(server, "book", b.id)}
                  readHref={href({ name: "reader", serverId: server.id, bookId: b.id })}
                  href={href({ name: "book", serverId: server.id, bookId: b.id })}
                  title={b.meta?.title ?? b.title}
                  meta={b.meta}
                  series={b.seriesTitle}
                  progress={readingPages(
                    b,
                    newestProgress(b.progress, localProgress(server, b.id)),
                  )}
                  cover={<Thumb client={client} serverId={server.id} bookId={b.id} alt="" />}
                >
                  <span class="card-title">
                    {b.meta?.title ?? b.title}
                    {b.linked && <LinkMark />}
                  </span>
                </CoverCard>
              </li>
            ))}
            {state.data?.page?.items.map((s) => {
              const recent = latest.get(s.id);
              const reading = s.reading;
              const progress = reading
                ? newestProgress(reading.progress, localProgress(server, reading.id))
                : null;
              return (
                <li key={s.id}>
                  <CoverCard
                    selectKey={selectionKey(server, "series", s.id)}
                    readHref={href({
                      name: "reader",
                      serverId: server.id,
                      bookId: reading?.id ?? recent?.book.id ?? s.coverBookId,
                    })}
                    href={href({ name: "series", serverId: server.id, seriesId: s.id })}
                    title={s.meta?.title ?? s.title}
                    meta={s.meta}
                    series={s.meta?.title ?? s.title}
                    progress={
                      reading
                        ? readingPages(reading, progress, reading.title)
                        : recent &&
                          readingPages(
                            recent.book,
                            recent.progress,
                            recent.book.meta?.title ?? recent.book.title,
                          )
                    }
                    cover={
                      <Thumb client={client} serverId={server.id} bookId={s.coverBookId} alt="" />
                    }
                  >
                    <span class="card-title">{s.meta?.title ?? s.title}</span>
                    <span class="card-sub">
                      {s.mountName && `${s.mountName} · `}
                      {s.bookCount} 冊
                    </span>
                  </CoverCard>
                </li>
              );
            })}
          </ul>
          {data && total > size && pager("ページ（下）", true)}
        </>
      )}
    </section>
  );
}

/**
 * Returns to the saved scroll position of this list URL once every list on the
 * page has loaded, unless the user has started scrolling by then.
 */
function useListScroll(hash: string, ready: boolean) {
  const touched = useRef(false);
  // Take the target when the URL is entered: scroll events while the list is
  // still short (the browser clamping the position) must not replace it.
  const target = useMemo(() => listPosition(hash), [hash]);
  // A layout effect, so the listeners go away as soon as the list is left; and
  // only scrolling on this very URL is recorded (the next screen's clamping is not).
  useLayoutEffect(() => {
    touched.current = false;
    const stop = () => {
      touched.current = true;
    };
    const save = () => {
      if (location.hash === hash) saveListPosition(hash, scrollY);
    };
    const events = ["wheel", "touchstart", "keydown"] as const;
    for (const e of events) addEventListener(e, stop, { passive: true });
    addEventListener("scroll", save, { passive: true });
    return () => {
      for (const e of events) removeEventListener(e, stop);
      removeEventListener("scroll", save);
    };
  }, [hash]);
  useLayoutEffect(() => {
    if (ready && target !== undefined && !touched.current) scrollTo(0, target);
  }, [hash, ready]);
}

/** `shelf` adds what to continue reading above the list (the home screen); 漫画 has none. */
export function Home(props: { params?: ListParams; shelf?: boolean }) {
  const shelf = props.shelf ?? true;
  const servers = loadServers();
  // The page size is part of the URL, so a list URL keeps meaning the same items
  // when the size stored on the device changes later.
  const params = props.params?.size
    ? props.params
    : { ...props.params, size: String(storedPageSize()) };
  const hash = openList({ name: shelf ? "home" : "manga", params });
  useLayoutEffect(() => {
    if (params !== props.params)
      go((p) => ({ ...p, size: p.size ?? String(storedPageSize()) }), true);
  }, [params !== props.params]);
  const [settled, setSettled] = useState<ReadonlyMap<string, string>>(() => new Map());
  const onSettled = useCallback(
    (id: string, key: string) =>
      setSettled((prev) => (prev.get(id) === key ? prev : new Map(prev).set(id, key))),
    [],
  );
  const [refused, setRefused] = useState<ReadonlySet<string>>(() => new Set());
  const onAccess = useCallback((id: string, denied: boolean) => {
    setRefused((prev) => {
      if (prev.has(id) === denied) return prev;
      const next = new Set(prev);
      if (denied) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);
  const at = shelfAt(params);
  const clients = servers.map(clientFor);
  const linkRevision = useLinkRevision(...clients);
  const [attempt, retry] = useState(0);
  const cont = useLinkData(
    () => (shelf ? loadContinue(servers) : Promise.resolve([])),
    clients,
    linkRevision,
    attempt,
  );
  const shelves = useShelves(servers, at?.id, attempt);
  const entry = at && shelves.list.find((s) => s.server.id === at.serverId);
  const open = shelves.stale ? undefined : entry?.shelves.find((s) => s.id === at?.id);
  const problems = open && at ? [...openProblems(open, params, at.serverId)] : [];
  // A tag the list could not find any more, although the shelf had it.
  const [gone, setGone] = useState("");
  let view = at ? shelfParams(params, open, at.serverId) : params;
  const tag = at && shownFilter(view, at.serverId).tag;
  if (open && tag && gone === `${open.id}/${tag}` && !problems.some((p) => p.field === "tag"))
    problems.push({ field: "tag", reason: "unavailable" });
  // An open shelf stands for its conditions: the lists and links below see those.
  if (at && problems.some((p) => p.field === "tag"))
    view = shelfParams(params, open, at.serverId, true);
  // A shelf belongs to one server. Nothing is listed until its conditions are
  // known and usable; they are never dropped to show more.
  const waiting = !!at && !open && (shelves.pending || shelves.stale);
  const shown = at
    ? servers.filter((s) => s.id === at.serverId && open && problems.length === 0)
    : servers;
  const [panel, setPanel] = useState<"save" | "edit">();
  // Closing a panel or changing a shelf removes the focused button: go on from
  // the button that opened it, or from the shelf, once that is on screen.
  const strip = useRef<HTMLDivElement>(null);
  const focusNext = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    const next = focusNext.current;
    if (!next) return;
    const target = strip.current?.querySelector<HTMLElement>(`[data-focus="${CSS.escape(next)}"]`);
    // A shelf appears with the next list; the button of a panel is there now or gone.
    if (!target && next !== "save" && next !== "edit") return;
    focusNext.current = undefined;
    if (document.activeElement && document.activeElement !== document.body) return;
    (target ?? strip.current?.querySelector<HTMLElement>("input[type=search]"))?.focus();
  });
  const closePanel = () => {
    focusNext.current = panel;
    setPanel(undefined);
  };
  useListScroll(hash, !cont.loading && !waiting && shown.every((s) => settled.get(s.id) === hash));
  return (
    <main class="page list-page">
      <h1 class="visually-hidden">{shelf ? "ホーム" : "漫画"}</h1>
      {servers.length === 0 && (
        <p role="alert">接続先を読み込めません。設定から再読み込みしてください。</p>
      )}
      {cont.data && cont.data.length > 0 && (
        <ResumeShelf
          items={cont.data}
          keyOf={({ server, item }) => selectionKey(server, "book", item.book.id)}
        >
          {({ server, item }, copy) => {
            const read = href({ name: "reader", serverId: server.id, bookId: item.book.id });
            // The page the reader will open at (a saved page past the end is clamped).
            const at = startPage(item.progress, item.book.pageCount) + 1;
            return (
              <li
                aria-hidden={copy || undefined}
                key={`${copy}/${server.id}/${item.book.id}`}
                class="resume"
              >
                <div class="resume-cover">
                  <CoverCard
                    copy={copy}
                    selectKey={selectionKey(server, "book", item.book.id)}
                    href={href({ name: "book", serverId: server.id, bookId: item.book.id })}
                    readHref={read}
                    title={item.book.meta?.title ?? item.book.title}
                    meta={item.book.meta}
                    series={item.book.seriesTitle}
                    progress={{ at, total: item.book.pageCount }}
                    cover={
                      <Thumb
                        client={clientFor(server)}
                        serverId={server.id}
                        bookId={item.book.id}
                        alt=""
                      />
                    }
                  >
                    <span class="card-title">{item.book.meta?.title ?? item.book.title}</span>
                  </CoverCard>
                </div>
                <div class="resume-body">
                  <a
                    tabIndex={copy ? -1 : undefined}
                    class="resume-title"
                    href={href({ name: "book", serverId: server.id, bookId: item.book.id })}
                  >
                    {item.book.seriesTitle}
                  </a>
                  <span class="card-sub">
                    {item.book.meta?.title ?? item.book.title}
                    {item.book.linked && <LinkMark />}
                    {servers.length > 1 && ` · ${server.name}`}
                  </span>
                  <span class="resume-pages">
                    {at}/{item.book.pageCount}
                    <span class="visually-hidden"> ページ</span>
                  </span>
                  <a
                    tabIndex={copy ? -1 : undefined}
                    class="button primary"
                    href={read}
                    aria-label={`続きから読む · ${item.book.seriesTitle} · ${item.book.meta?.title ?? item.book.title}`}
                  >
                    続きから読む
                  </a>
                </div>
              </li>
            );
          }}
        </ResumeShelf>
      )}
      {servers.some((server) => !refused.has(server.id)) && (
        <div ref={strip}>
          <ShelfStrip
            list={shelves.list}
            current={at}
            editing={panel === "edit"}
            onEdit={() => setPanel(panel === "edit" ? undefined : "edit")}
          />
          {panel === "edit" && (
            <EditShelves
              list={shelves.list}
              current={at}
              onClose={closePanel}
              onChanged={shelves.reload}
            />
          )}
          <FilterBar
            key={JSON.stringify(filterFromParams(view))}
            servers={at ? servers.filter((s) => s.id === at.serverId) : servers}
            params={view}
            tagName={
              open?.filter?.tag && open.filter.tag === filterFromParams(view).tag
                ? open.tagName
                : undefined
            }
          >
            {!waiting && (
              <ShelfActions
                list={at ? (entry ? [entry] : []) : shelves.list}
                params={view}
                open={open && entry ? { entry, shelf: open } : undefined}
                saving={panel === "save"}
                onSave={() => setPanel(panel === "save" ? undefined : "save")}
                onChanged={(id) => {
                  focusNext.current = id;
                  shelves.reload();
                }}
                onRevert={(id) => {
                  focusNext.current = id;
                }}
              />
            )}
          </FilterBar>
          {panel === "save" && !waiting && (
            <SaveShelf
              list={at ? (entry ? [entry] : []) : shelves.list}
              params={view}
              onClose={closePanel}
              onSaved={(id) => {
                focusNext.current = id;
                setPanel(undefined);
                shelves.reload();
              }}
            />
          )}
        </div>
      )}
      <FacetBrowser
        servers={servers.filter((s) => !refused.has(s.id) && (!at || s.id === at.serverId))}
        params={view}
      />
      {waiting && <p class="muted">読み込み中…</p>}
      {at && !waiting && shown.length === 0 && entry?.error === undefined && (
        <ShelfNotice shelf={open} problems={problems} />
      )}
      {at &&
        entry?.error !== undefined &&
        (isUnauthorized(entry.error) ? (
          <Connect server={entry.server} servers={servers} alone={servers.length === 1} />
        ) : (
          <LoadFailure error={entry.error} onRetry={() => retry((n) => n + 1)} />
        ))}
      {shown.map((s) => (
        <ServerSeries
          continuing={cont.data}
          key={s.id}
          server={s}
          servers={servers}
          onRetry={() => retry((n) => n + 1)}
          params={view}
          title={open && `棚「${open.name}」`}
          onGroupGone={
            open &&
            (() => {
              setGone(`${open.id}/${tag}`);
              shelves.reload();
            })
          }
          listKey={hash}
          onSettled={onSettled}
          onAccess={onAccess}
        />
      ))}
      <SelectionBar />
    </main>
  );
}
