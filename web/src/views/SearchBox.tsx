import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type SearchSuggestion } from "../api/types";
import { clientFor, type ServerConfig } from "../servers";
import { composing } from "../shortcuts";
import { matchIn } from "./searchMatch";

const kinds: Record<SearchSuggestion["kind"], string> = {
  series: "シリーズ",
  title: "題名",
  author: "作者",
  circle: "サークル",
  tag: "タグ",
  character: "キャラクター",
  original: "原作",
  genre: "ジャンル",
  label: "レーベル",
  publisher: "出版社",
  language: "言語",
};
const kindOrder = Object.keys(kinds) as SearchSuggestion["kind"][];
const MAX = 12;
const MAX_QUERY = 200;
const DELAY = 80;

/** One name to choose, from every server that has it. */
export interface Suggestion {
  key: string;
  kind: SearchSuggestion["kind"];
  name: string;
  books: number;
  /** IDs belong to a server: a page has one, a tag one for each server with that tag. */
  at: { server: ServerConfig; item: SearchSuggestion }[];
}

type Answer = { server: ServerConfig; items: SearchSuggestion[] };

/** Up to this many series and titles have a place before any other kind. */
const PAGES = 3;

/**
 * Series, titles and then the other names, each kind together. Within a kind the
 * servers take turns, so that each keeps its order of best matches.
 */
export function mergeSuggestions(answers: Answer[]): Suggestion[] {
  const groups = kindOrder.map((kind) => {
    const merged = new Map<string, Suggestion>();
    const lists = answers.map((a) => a.items.filter((item) => item.kind === kind));
    const longest = Math.max(0, ...lists.map((l) => l.length));
    for (let i = 0; i < longest; i++)
      answers.forEach(({ server }, n) => {
        const item = lists[n]?.[i];
        if (!item) return;
        const { name } = item;
        const page = kind === "series" ? item.seriesId : kind === "title" ? item.bookId : undefined;
        // A tag and a plain name are different conditions, also when spelled the same.
        const key = JSON.stringify(page ? [kind, server.id, page] : [kind, name, !!item.tagId]);
        const known = merged.get(key);
        if (known?.at.some((x) => x.server.id === server.id)) return;
        if (known) {
          known.books += item.books;
          known.at.push({ server, item });
        } else merged.set(key, { key, kind, name, books: item.books, at: [{ server, item }] });
      });
    return { page: kind === "series" || kind === "title", list: [...merged.values()], places: 0 };
  });
  let left = MAX;
  const fill = (pages: boolean, most: number) => {
    // One more for each kind in turn, until nothing is left to give.
    for (let n = 0; n < most; n++)
      for (const g of groups)
        if (g.page === pages && left > 0 && g.places === n && n < g.list.length) {
          g.places++;
          left--;
        }
  };
  fill(true, Math.max(PAGES, answers.length)); // the best one of every server
  fill(false, MAX);
  fill(true, MAX);
  return groups.flatMap((g) => g.list.slice(0, g.places));
}

// Servers from before the suggestions answer 404: ask each only once.
const without = new WeakSet<HttpClient>();

async function ask(server: ServerConfig, q: string, target: string, signal: AbortSignal) {
  const client = clientFor(server);
  if (!(client instanceof HttpClient)) return [];
  const named = async (): Promise<SearchSuggestion[]> => {
    if (without.has(client)) return [];
    try {
      return await client.searchSuggestions(q, target, signal);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) without.add(client);
      return [];
    }
  };
  // The few suggestions of one kind are followed by the longer list of names,
  // which every server has.
  const listed = async (): Promise<SearchSuggestion[]> => {
    if (target !== "author" && target !== "circle") return [];
    const people = await client.listFacets(target, q, 0, MAX, undefined, signal).catch(() => []);
    return people
      .filter((p) => p.books > 0)
      .map(({ name, books }) => ({ kind: target, name, books }));
  };
  return (await Promise.all([named(), listed()])).flat();
}

/**
 * The search field with suggestions while typing. Enter without a chosen
 * suggestion is left to the form, so the search works without any of this.
 */
export function SearchBox(props: {
  servers: ServerConfig[];
  target: string;
  value: string;
  onInput: (value: string) => void;
  onPick: (suggestion: Suggestion) => void;
}) {
  const { servers, target, value } = props;
  const id = useId();
  const [open, setOpen] = useState(false);
  const [found, setFound] = useState<{ request: string; list: Suggestion[] }>();
  const [chosen, choose] = useState("");
  const text = value.trim();
  const usable = text !== "" && [...text].length <= MAX_QUERY;
  // Suggestions for an earlier text are never shown: Enter would open one of them.
  const request = JSON.stringify([text, target, servers.map((s) => s.id)]);
  const list = found?.request === request ? found.list : [];
  useEffect(() => {
    if (!open || !usable) {
      setFound(undefined);
      choose("");
      return;
    }
    const abort = new AbortController();
    const timer = setTimeout(() => {
      const answers: (Answer | undefined)[] = servers.map(() => undefined);
      servers.forEach(async (server, i) => {
        const items = await ask(server, text, target, abort.signal);
        if (abort.signal.aborted) return;
        answers[i] = { server, items };
        // A server that is slow or gone does not hold up the others.
        setFound({ request, list: mergeSuggestions(answers.filter((a) => a !== undefined)) });
      });
    }, DELAY);
    return () => {
      clearTimeout(timer);
      abort.abort();
    };
  }, [open, usable, request]);

  const shown = open && usable && list.length > 0;
  const index = shown ? list.findIndex((s) => s.key === chosen) : -1;
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const option = index < 0 ? undefined : box.current?.children[index];
    if (!box.current || !(option instanceof HTMLElement)) return;
    const top = option.offsetTop;
    const bottom = top + option.offsetHeight;
    if (top < box.current.scrollTop) box.current.scrollTop = top;
    else if (bottom > box.current.scrollTop + box.current.clientHeight)
      box.current.scrollTop = bottom - box.current.clientHeight;
  }, [index]);
  // The list ends inside the visible part of a low window, or above an on-screen keyboard.
  useLayoutEffect(() => {
    const el = box.current;
    if (!shown || !el) return;
    const view = globalThis.visualViewport;
    const limitHeight = () => {
      const bottom = view ? view.offsetTop + view.height : innerHeight;
      const below = (el.parentElement?.offsetHeight ?? 0) - el.offsetHeight;
      const room = bottom - el.getBoundingClientRect().top - below;
      el.style.setProperty("--room", `${Math.floor(room)}px`);
    };
    limitHeight();
    const sources = [globalThis, ...(view ? [view] : [])];
    for (const s of sources)
      for (const type of ["resize", "scroll"])
        s.addEventListener(type, limitHeight, { passive: true });
    return () => {
      for (const s of sources)
        for (const type of ["resize", "scroll"]) s.removeEventListener(type, limitHeight);
    };
  }, [shown]);

  const pick = (s: Suggestion) => {
    setOpen(false);
    props.onPick(s);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    // Until a conversion is confirmed, these keys belong to the input method.
    if (composing(e) || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (!usable) return;
      e.preventDefault();
      if (!shown) return setOpen(true);
      // One step past either end is the text itself, with nothing chosen.
      const count = list.length + 1;
      const next = (index + 1 + (e.key === "ArrowDown" ? 1 : -1) + count) % count;
      choose(list[next - 1]?.key ?? "");
    } else if (e.key === "Enter") {
      const s = list[index];
      if (s) {
        e.preventDefault();
        pick(s);
      } else setOpen(false);
    } else if (e.key === "Escape") {
      // The browser would also clear the field.
      if (shown) e.preventDefault();
      setOpen(false);
    }
  };
  return (
    <div class="search-box">
      <input
        type="search"
        // biome-ignore lint/a11y/noRedundantRoles: without a list the role is searchbox
        role="combobox"
        list={undefined}
        aria-label="タイトル・作者・サークルを検索"
        aria-autocomplete="list"
        aria-expanded={shown}
        aria-controls={shown ? id : undefined}
        aria-activedescendant={index < 0 ? undefined : `${id}-${index}`}
        autocomplete="off"
        placeholder="タイトル・作者・サークルを検索"
        value={value}
        onInput={(e) => {
          choose("");
          // Some input methods hand over their text only after the field was left.
          setOpen(document.activeElement === e.currentTarget);
          props.onInput(e.currentTarget.value);
        }}
        onClick={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onKeyDown={onKeyDown}
      />
      {shown && (
        // Pressing the mouse must not take the focus away before the click.
        // biome-ignore lint/a11y/noStaticElementInteractions: keys are handled by the input
        <div class="suggestions" onMouseDown={(e) => e.preventDefault()}>
          <div id={id} ref={box} role="listbox" aria-label="検索の候補">
            {list.map((s, i) => (
              // biome-ignore lint/a11y/useKeyWithClickEvents: the input keeps the focus and has the keys
              // biome-ignore lint/a11y/useFocusableInteractive: see aria-activedescendant
              <div
                key={s.key}
                id={`${id}-${i}`}
                role="option"
                aria-selected={i === index}
                onClick={() => pick(s)}
              >
                <span class="kind">{kinds[s.kind]}</span>
                <span class="name">
                  <Marked name={s.name} typed={text} />
                </span>
                <small>
                  {[
                    s.kind !== "title" && `${s.books.toLocaleString()} 冊`,
                    // A page or tag that only some servers have applies only there.
                    s.at.some((x) => x.item.seriesId || x.item.tagId) &&
                      s.at.length < servers.length &&
                      s.at.map((x) => x.server.name).join("、"),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </small>
              </div>
            ))}
          </div>
          <p class="hint">Enter：この文字で検索</p>
        </div>
      )}
    </div>
  );
}

function Marked({ name, typed }: { name: string; typed: string }) {
  const [from, to] = matchIn(name, typed) ?? [0, 0];
  return (
    <>
      {name.slice(0, from)}
      {to > from && <mark>{name.slice(from, to)}</mark>}
      {name.slice(to)}
    </>
  );
}
