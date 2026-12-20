import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { ApiClient, BookDetail, Segment } from "../api/types";
import { href } from "../router";
import { endpointTagOf } from "../servers";
import { Thumb } from "./common";
import { PageActions, type Selection } from "./PageActions";
import "./page-list.css";

const size = 24;

// Segments are ordered and disjoint. Skip chapters before this window.
function firstChapter(segments: Segment[], start: number) {
  let lo = 0,
    hi = segments.length;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if ((segments[mid]?.endPage ?? Infinity) < start) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

export function PageList({
  client,
  serverId,
  bookId,
  count,
  segments,
  edit,
  editRequest,
}: {
  editRequest?: number;
  edit?: BookDetail["pageEdit"];
  client: ApiClient;
  serverId: string;
  bookId: string;
  count: number;
  segments: Segment[];
}) {
  const [range, setRange] = useState<Selection>();
  const at = endpointTagOf(serverId);
  const key = JSON.stringify([serverId, at, bookId]);
  const [position, setPosition] = useState<{ page: number; top?: number; focus?: boolean }>(() => {
    const saved = history.state?.mmvPages;
    return saved?.key === key &&
      Number.isInteger(saved.page) &&
      saved.page >= 0 &&
      saved.page < count
      ? saved
      : { page: 0 };
  });
  const selected = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const link = selected.current;
    if (!link) return;
    if (position.top !== undefined)
      window.scrollBy(0, link.getBoundingClientRect().top - position.top);
    if (position.focus === false) link.scrollIntoView?.({ block: "nearest" });
    if (position.focus) {
      link.focus({ preventScroll: true });
      link.scrollIntoView?.({ block: "center" });
    }
  }, [position]);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (!editRequest || !edit || !(client instanceof HttpClient)) return;
    if (edit.count >= 2) setRange((current) => current ?? { anchor: -1 });
    heading.current?.focus({ preventScroll: true });
    heading.current?.scrollIntoView?.({ block: "start" });
  }, [editRequest, edit, client]);
  if (count < 1) return null;
  const list = Math.floor(position.page / size);
  const start = list * size;
  const end = Math.min(start + size, count);
  const total = Math.ceil(count / size);
  function remember(page: number, top?: number) {
    history.replaceState({ ...history.state, mmvPages: { key, page, top } }, "");
  }
  function go(page: number, focus = false) {
    if (!Number.isInteger(page) || page < 0 || page >= count) return;
    remember(page);
    setPosition({ page, focus });
  }
  let chapter = firstChapter(segments, start);
  const cells = [];
  for (let page = start; page < end; page++) {
    const segment = segments[chapter];
    if (segment && segment.startPage <= page) {
      if (page === start || page === segment.startPage)
        cells.push(
          <h3 key={`chapter-${segment.id}`}>
            {segment.title}
            {segment.startPage < start && "（続き）"}
          </h3>,
        );
      if (page === segment.endPage) chapter++;
    } else if (page > start && segments[chapter - 1]?.endPage === page - 1) {
      cells.push(<hr key={`gap-${page}`} />);
    }
    const active = page === position.page;
    const end = range?.end ?? range?.anchor ?? -1;
    const chosen =
      range && page >= Math.min(range.anchor, end) && page <= Math.max(range.anchor, end);
    const preview = (
      <>
        <Thumb
          client={client}
          serverId={serverId}
          bookId={bookId}
          page={page}
          alt=""
          margin="0px"
        />
        {page + 1}
      </>
    );
    if (range) {
      cells.push(
        <button
          type="button"
          key={page}
          aria-pressed={!!chosen}
          ref={
            active
              ? (node) => {
                  selected.current = node;
                }
              : undefined
          }
          aria-label={`${page + 1} ページを選択`}
          onClick={(e) =>
            setRange(
              range.anchor < 0 || (!e.shiftKey && range.end !== undefined)
                ? { anchor: page }
                : { ...range, end: page },
            )
          }
        >
          {preview}
        </button>,
      );
      continue;
    }
    cells.push(
      <a
        key={page}
        ref={
          active
            ? (node) => {
                selected.current = node;
              }
            : undefined
        }
        aria-current={active ? "page" : undefined}
        aria-label={`${page + 1} ページから読む`}
        href={href({ name: "reader", serverId, bookId, page, at })}
        onClick={(e) => remember(page, e.currentTarget.getBoundingClientRect().top)}
      >
        {preview}
      </a>,
    );
  }
  return (
    <section class="page-list">
      <h2 ref={heading} tabIndex={-1}>
        ページ一覧
      </h2>
      <div class="actions">
        <button type="button" disabled={!list} onClick={() => go(start - size)}>
          前へ
        </button>
        <form
          key={list}
          onSubmit={(e) => {
            e.preventDefault();
            go((Number(new FormData(e.currentTarget).get("list")) - 1) * size);
          }}
        >
          <label>
            一覧{" "}
            <input
              type="number"
              name="list"
              inputMode="numeric"
              min={1}
              max={total}
              required
              defaultValue={list + 1}
            />{" "}
            / {total}
          </label>
          <button type="submit">表示</button>
        </form>
        <button class="next" type="button" disabled={end === count} onClick={() => go(end)}>
          次へ
        </button>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            go(Number(new FormData(e.currentTarget).get("page")) - 1, true);
          }}
        >
          <label>
            巻内{" "}
            <input type="number" name="page" inputMode="numeric" min={1} max={count} required /> /{" "}
            {count} ページ
          </label>
          <button type="submit">移動</button>
        </form>
      </div>
      <p aria-live="polite">
        {start + 1}〜{end} ページ ·{" "}
        {range ? "削除する範囲を選択してください" : "選ぶとそのページから読めます"}
      </p>
      {edit && client instanceof HttpClient && (
        <PageActions {...{ client, bookId, serverId, edit, range, setRange }} />
      )}
      <div class="page-grid">{cells}</div>
    </section>
  );
}
