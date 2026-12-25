import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { WorkMeta } from "../api/types";
import { extending, extendTo, useRangeMark } from "../range";
import { toggleSelection, useSelection } from "../selection";
import { useShortcut } from "../shortcuts";
import { filterFromParams, homeHref } from "./Search";
import "./range.css";

export function PageProgress({ at, total }: { at: number; total: number }) {
  return (
    <progress max={Math.max(1, total)} value={at} aria-label={`${total} ページ中 ${at} ページ`} />
  );
}

// Older servers omit labels and originals. Only link filters the current list understands.
type CoverMeta = WorkMeta & { labels?: string[]; originals?: string[] };
function Metadata({ meta, series, copy }: { copy?: boolean; meta?: CoverMeta; series?: string }) {
  const rows: [string, string, string[] | undefined][] = [
    ["author", "作者", meta?.authors.map((v) => v.name)],
    ["circle", "サークル", meta?.circles.map((v) => v.name)],
    ["series", "シリーズ", [meta?.publicationSeries || series || ""]],
    ["publisher", "出版社", meta?.publishers],
    ["label", "レーベル", meta?.labels],
    ["genre", "ジャンル", meta?.genres],
    ["character", "キャラクター", meta?.characters],
    ["original", "原作", meta?.originals],
    ["fanza", "FANZA 商品番号", meta?.fanzaNumbers],
  ];
  return (
    <>
      {rows.map(([field, label, values]) => {
        const names = values?.filter((name) => name.trim());
        if (!names?.length) return null;
        const supported = field in filterFromParams({ [field]: names[0] ?? "" });
        return (
          <span class="cover-field" key={field}>
            {label}{" "}
            {names.slice(0, 2).map((name, i) => (
              <span key={name}>
                {i > 0 && "、"}
                {supported ? (
                  <a tabIndex={copy ? -1 : undefined} href={homeHref({ [field]: name })}>
                    {name}
                  </a>
                ) : (
                  name
                )}
              </span>
            ))}
            {names.length > 2 && ` ほか ${names.length - 2} 件`}
          </span>
        );
      })}
    </>
  );
}

function BookIcon() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linejoin="round"
    >
      <path d="M12 7C9.5 5 6.5 4.5 2.5 4.8v13.4c4-.3 7 .2 9.5 2.1 2.5-1.9 5.5-2.4 9.5-2.1V4.8C17.5 4.5 14.5 5 12 7zv13.3" />
    </svg>
  );
}

export function CoverCard(props: {
  href: string;
  /** Names this work in the selection (selectionKey). */
  selectKey: string;
  readHref: string;
  /** Name of the read button for screen readers, where the title alone is not enough. */
  readLabel?: string;
  copy?: boolean;
  title: string;
  cover: ComponentChildren;
  meta?: CoverMeta;
  series?: string;
  progress?: { at: number; total: number; volume?: string };
  /** Where the work is, for a list of several servers. */
  serverName?: string;
  children: ComponentChildren;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const preview = useRef(false);
  const tapped = useRef(false);
  const selected = useSelection().has(props.selectKey);
  const tile = useRef<HTMLDivElement>(null);
  const mark = useRangeMark(props.selectKey, tile);
  const detail = useRef<HTMLAnchorElement>(null);
  const text = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLDivElement>(null);
  const info = useRef<HTMLButtonElement>(null);
  // Height of text that does not fit, measured when the mouse arrives.
  const [overflow, setOverflow] = useState(0);
  const hold = useRef<ReturnType<typeof setTimeout>>(undefined);
  const cancelHold = () => clearTimeout(hold.current);
  useEffect(() => cancelHold, []);
  // Details always start at the title, wherever they were left.
  function toTop() {
    if (text.current) text.current.scrollTop = 0;
  }
  function leave(tile: Element) {
    setOverflow(0);
    if (!tile.contains(document.activeElement)) toTop();
  }
  function showDetails() {
    toTop();
    detail.current?.focus({ preventScroll: true });
    setOpen(true);
  }
  // Before the selection is cleared (SelectionBar). Focus inside would keep the details shown.
  useShortcut(
    "back",
    () => {
      info.current?.focus({ preventScroll: true });
      setOpen(false);
    },
    { enabled: open, priority: 5 },
  );
  const tabIndex = props.copy ? -1 : undefined;
  return (
    <div
      ref={tile}
      class="cover-tile card"
      data-select={props.selectKey}
      data-range={mark.range}
      onPointerEnter={(event) => {
        const el = text.current;
        if (event.pointerType !== "mouse" || !el) return;
        setOverflow(el.scrollHeight > el.clientHeight + 1 ? el.scrollHeight : 0);
      }}
      onPointerLeave={(event) => {
        if (event.pointerType !== "mouse") return;
        const tile = event.currentTarget;
        if (!event.buttons) return leave(tile);
        // The scrollbar may be dragged past the cover: wait until the button is released.
        const released = (move: PointerEvent) => {
          if (move.buttons) return;
          removeEventListener("pointermove", released);
          if (!tile.matches(":hover")) leave(tile);
        };
        addEventListener("pointermove", released);
      }}
      onFocusOut={(event) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
        setOpen(false);
        toTop();
      }}
    >
      {props.cover}
      <section
        id={id}
        aria-label={props.title}
        class="cover-details"
        onMouseDown={(event) => {
          // Shift would select the text between the two clicks.
          if (extending(event)) event.preventDefault();
        }}
        onPointerDown={(event) => {
          cancelHold();
          const touch = event.pointerType !== "mouse";
          preview.current = !open && touch;
          tapped.current = open && touch;
          if (preview.current) hold.current = setTimeout(showDetails, 500);
        }}
        onPointerUp={cancelHold}
        onPointerCancel={cancelHold}
        onPointerMove={cancelHold}
        onContextMenu={(event) => {
          if (!preview.current) return;
          event.preventDefault();
          showDetails();
        }}
        onClickCapture={(event) => {
          if (event.detail === 0) return;
          if (!preview.current) {
            // The checkbox handles its own click: cancelling it would undo its new state.
            if (!extending(event) || event.target instanceof HTMLInputElement) return;
            // Links would open a new window.
            event.preventDefault();
            event.stopPropagation();
            extendTo(event.currentTarget);
            return;
          }
          preview.current = false;
          event.preventDefault();
          event.stopPropagation();
          showDetails();
        }}
      >
        {/* biome-ignore lint/a11y/useAnchorContent: the title below is this link for the keyboard and screen readers. */}
        <a class="cover-shade" tabIndex={-1} aria-hidden="true" href={props.href} />
        <input
          type="checkbox"
          class="cover-select"
          tabIndex={tabIndex}
          aria-label={`${props.title} を選択`}
          checked={selected}
          onClick={(event) => {
            const box = event.currentTarget;
            if (extending(event)) {
              // Only shown: the box goes back to what it was.
              if (!extendTo(box)) event.preventDefault();
            } else toggleSelection(props.selectKey, box.closest("[data-select]"));
            if (tapped.current) {
              // Safari does not focus a tapped checkbox, which would close the details.
              box.focus({ preventScroll: true });
              setOpen(true);
            } else if (event.detail > 0 && !box.matches(":focus-visible")) {
              // Focus left by a mouse click would keep the shelf from moving again.
              box.blur();
            }
          }}
          onKeyDown={(event) => {
            if (event.key !== " " || !extending(event)) return;
            event.preventDefault();
            if (!event.repeat) extendTo(event.currentTarget);
          }}
        />
        <a
          class="quick-read"
          tabIndex={tabIndex}
          href={props.readHref}
          aria-label={props.readLabel ?? `すぐ読む · ${props.title}`}
        >
          <BookIcon />
        </a>
        <div
          ref={text}
          class="cover-text"
          onScroll={(event) => {
            if (bar.current) bar.current.scrollTop = event.currentTarget.scrollTop;
          }}
        >
          <a ref={detail} class="cover-open" tabIndex={tabIndex} href={props.href}>
            {props.children}
            {props.progress && (
              <span class="card-sub">
                {props.progress.volume && `${props.progress.volume} · `}
                {props.progress.at}/{props.progress.total} ページ
              </span>
            )}
            {props.serverName && <span class="card-sub">{props.serverName}</span>}
          </a>
          <Metadata copy={props.copy} meta={props.meta} series={props.series} />
        </div>
        {overflow > 0 && (
          <div
            ref={bar}
            class="cover-scroll"
            tabIndex={-1}
            aria-hidden="true"
            onScroll={(event) => {
              if (text.current) text.current.scrollTop = event.currentTarget.scrollTop;
            }}
          >
            <div style={{ height: `${overflow}px` }} />
          </div>
        )}
      </section>
      {props.progress && <PageProgress {...props.progress} />}
      {/* Only to look at: the bar tells what a range did. */}
      {mark.start && (
        <span class="range-start" aria-hidden="true">
          起点
        </span>
      )}
      {mark.label && (
        <span class="range-say" aria-hidden="true">
          {mark.label}
        </span>
      )}
      <button
        ref={info}
        type="button"
        class="cover-info"
        tabIndex={tabIndex}
        aria-label={`${props.title} の詳細`}
        aria-expanded={open}
        aria-controls={id}
        // Safari does not focus a pressed button but takes the focus from the details. That
        // would close them, and the click would open them again.
        onMouseDown={(event) => event.preventDefault()}
        onClick={(event) => {
          event.currentTarget.focus({ preventScroll: true });
          if (!open) toTop();
          setOpen(!open);
        }}
      >
        <span aria-hidden="true">{open ? "×" : "ⓘ"}</span>
      </button>
    </div>
  );
}
