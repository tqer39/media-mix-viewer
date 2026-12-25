import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ApiClient, BookDetail, Segment } from "../api/types";
import { href } from "../router";
import { homeHref } from "./Search";

interface WorkTag {
  id: string;
  name: string;
  /** The chapter it is on, or empty for the whole work. */
  segmentId: string;
}

/** Undefined while loading. Loaded when first shown, and again after a failure. */
export type WorkTagList = WorkTag[] | "failed" | undefined;

export function useWorkTagList(client: ApiClient, workId: string, shown: boolean): WorkTagList {
  const [tags, setTags] = useState<WorkTagList>();
  const live = useRef(true);
  const settled = useRef(false);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );
  useEffect(() => {
    if (!shown || settled.current || !(client instanceof HttpClient)) return;
    settled.current = true; // also while it is on its way
    setTags(undefined);
    Promise.all([client.listGroups(), client.workMemberships(workId)]).then(
      ([groups, members]) => {
        if (!live.current) return;
        const byId = new Map(groups.map((g) => [g.id, g]));
        setTags(
          members.flatMap(({ groupId, segmentId }) => {
            const group = byId.get(groupId);
            return group?.kind === "tag" ? [{ id: group.id, name: group.name, segmentId }] : [];
          }),
        );
      },
      (error: unknown) => {
        console.warn("tags not loaded", error);
        settled.current = false;
        if (live.current) setTags("failed");
      },
    );
  }, [client, workId, shown]);
  return tags;
}

function Row(props: { label: string; children: ComponentChildren }) {
  return (
    <>
      <dt>{props.label}</dt>
      <dd>{props.children}</dd>
    </>
  );
}

function Names(props: { field: "author" | "circle"; values?: { name: string }[] }) {
  return props.values?.map(({ name }) => (
    <a key={name} href={homeHref({ [props.field]: name })}>
      {name}
    </a>
  ));
}

/** What is being read, above the page while the reader menu is open. */
export function ReaderInfo(props: {
  serverId: string;
  book: BookDetail;
  segment?: Segment;
  /** For example "12-13 / 24". */
  pages: string;
  tags: WorkTagList;
}) {
  const { serverId, book, segment, pages, tags } = props;
  // A tag of the chapter on screen may be on the whole work as well.
  const names =
    tags === "failed"
      ? []
      : [
          ...new Map(
            tags?.filter((t) => !t.segmentId || t.segmentId === segment?.id).map((t) => [t.id, t]),
          ).values(),
        ];
  return (
    <section class="reader-info" aria-label="作品の情報">
      <h2>{book.meta?.title || book.title}</h2>
      <dl>
        {book.seriesTitle && (
          <Row label="シリーズ">
            <a href={href({ name: "series", serverId, seriesId: book.seriesId })}>
              {book.seriesTitle}
            </a>
          </Row>
        )}
        {!!book.meta?.authors.length && (
          <Row label="作者">
            <Names field="author" values={book.meta.authors} />
          </Row>
        )}
        {!!book.meta?.circles.length && (
          <Row label="サークル">
            <Names field="circle" values={book.meta.circles} />
          </Row>
        )}
        {segment && <Row label="チャプター">{segment.title}</Row>}
        <Row label="ページ">{pages}</Row>
        {names.length > 0 && (
          <Row label="タグ">
            {names.map((t) => (
              <a
                key={t.id}
                class="tag"
                href={href({ name: "tags", params: { server: serverId, group: t.id } })}
              >
                {t.name}
              </a>
            ))}
          </Row>
        )}
        {tags === "failed" && <Row label="タグ">読み込めませんでした</Row>}
      </dl>
    </section>
  );
}
