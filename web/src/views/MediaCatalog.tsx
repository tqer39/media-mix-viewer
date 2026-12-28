import { useEffect, useMemo, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ListView } from "../media";
import { clientFor, type ServerConfig } from "../servers";
import { findWorks, formatsOf, sameTags, sortWorks } from "./catalogWorks";
import { LinkMark } from "./common";
import type { Work } from "./playback";
import { coversOn, WorkCover } from "./VideoCover";
import { infoOf, playable, type WorkName, workNames } from "./workLabels";

export const UNPLAYABLE = "ファイルは無事です。この形式は、ブラウザーでは開けません。";

function Row(props: {
  server: ServerConfig;
  work: Work;
  name: WorkName | undefined;
  onShow: (work: Work) => void;
  onPlay?: (work: Work) => void;
}) {
  const { work, name, onPlay, server } = props;
  const client = clientFor(server);
  const small = [
    name?.kind,
    ...(name?.details ?? []),
    ...infoOf(work),
    !onPlay && formatsOf(work),
  ].filter(Boolean);
  const text = (
    <>
      <b>{name?.title}</b>
      {work.linked && <LinkMark />}
      {small.length > 0 && <small>{small.join(" · ")}</small>}
    </>
  );
  const covered = work.info && coversOn() && client instanceof HttpClient;
  return (
    <div class="entry">
      <button
        type="button"
        class={covered ? "entryName covered" : "entryName"}
        onClick={() => props.onShow(work)}
      >
        {covered ? (
          <>
            <WorkCover client={client} work={work} />
            <span>{text}</span>
          </>
        ) : (
          text
        )}
      </button>
      {onPlay && (
        <button type="button" onClick={() => onPlay(work)}>
          再生
        </button>
      )}
    </div>
  );
}

/** The works of one connection: those that fit the open book first, then all. */
export function MediaCatalog(props: {
  server: ServerConfig;
  works: Work[];
  /** The book being read, if it is on this connection. */
  bookId?: string;
  view: ListView;
  /** False when the address could not take the change. */
  onType: (q: string) => boolean;
  onView: (view: Pick<ListView, "sort" | "unplayable">) => void;
  onShow: (work: Work) => void;
  onPlay: (work: Work) => void;
}) {
  const { server, works, bookId, view, onShow, onPlay } = props;
  // Typed text the address does not have, because the browser refused it.
  const [typed, setTyped] = useState<{ over: string; text: string }>();
  const inUrl = view.q ?? "";
  const q = typed?.over === inUrl ? typed.text : inUrl;
  const names = useMemo(() => workNames(works), [works]);
  const sorted = useMemo(() => sortWorks(works, view.sort ?? "code"), [works, view.sort]);
  const found = useMemo(() => findWorks(sorted, q), [sorted, q]);
  const shown = found.filter(playable);
  const rest = found.filter((w) => !playable(w));
  const searching = q.trim() !== "";
  // A search that only finds these must not look empty.
  const only = searching && shown.length === 0;
  const near = useSameTags(server, works, bookId);
  const row = (w: Work) => (
    <Row
      key={w.id}
      server={server}
      work={w}
      name={names.get(w.id)}
      onShow={onShow}
      onPlay={onPlay}
    />
  );
  return (
    <>
      <div class="catalogTools">
        <input
          type="search"
          aria-label="音声・動画を探す"
          placeholder="題名・品番・ファイル名・タグ"
          value={q}
          onInput={(e) => {
            const text = e.currentTarget.value;
            setTyped(props.onType(text) ? undefined : { over: inUrl, text });
          }}
        />
        <select
          aria-label="並び順"
          value={view.sort ?? "code"}
          onChange={(e) =>
            props.onView({ sort: e.currentTarget.value === "title" ? "title" : undefined })
          }
        >
          <option value="code">品番の順</option>
          <option value="title">題名の順</option>
        </select>
      </div>
      {!searching && near.length > 0 && (
        <>
          <h3>同じタグの動画</h3>
          {near.map(row)}
        </>
      )}
      {!searching && bookId && <h3>すべて</h3>}
      {shown.map(row)}
      {found.length === 0 && <p class="muted">見つかりません。</p>}
      {rest.length > 0 && (
        <section class="unplayable">
          <button
            type="button"
            aria-expanded={only || !!view.unplayable}
            disabled={only}
            onClick={() => props.onView({ unplayable: view.unplayable ? undefined : true })}
          >
            再生できない形式（{rest.length}本）
          </button>
          {(only || view.unplayable) && (
            <>
              <p class="muted">{UNPLAYABLE}</p>
              {rest.map((w) => (
                <Row key={w.id} server={server} work={w} name={names.get(w.id)} onShow={onShow} />
              ))}
            </>
          )}
        </section>
      )}
    </>
  );
}

/** Videos with the tags of the open book, without those already linked to it. */
function useSameTags(server: ServerConfig, works: Work[], bookId: string | undefined): Work[] {
  const [book, setBook] = useState<{ id: string; tags: Set<string>; linked: Set<string> }>();
  const client = clientFor(server);
  const tagged = works.some((w) => w.tags?.length);
  useEffect(() => {
    if (!bookId || !tagged || !(client instanceof HttpClient)) return;
    let live = true;
    Promise.all([client.workMemberships(bookId), client.links(bookId)]).then(
      ([members, links]) => {
        if (live)
          setBook({
            id: bookId,
            tags: new Set(members.map((m) => m.groupId)),
            linked: new Set(links.works.map((w) => w.id)),
          });
      },
      // The whole list below still has them.
      () => {},
    );
    return () => {
      live = false;
    };
  }, [client, bookId, tagged, works]);
  return book && book.id === bookId ? sameTags(works, book.tags, book.linked) : [];
}
