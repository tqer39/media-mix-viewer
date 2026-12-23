import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { WorkMeta } from "../api/types";
import { toggleSelection, useSelection } from "../selection";
import { filterFromParams, homeHref } from "./Search";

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
  copy?: boolean;
  title: string;
  cover: ComponentChildren;
  meta?: CoverMeta;
  series?: string;
  progress?: { at: number; total: number; volume?: string };
  children: ComponentChildren;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const preview = useRef(false);
  const tapped = useRef(false);
  const selected = useSelection().has(props.selectKey);
  const detail = useRef<HTMLAnchorElement>(null);
  const hold = useRef<ReturnType<typeof setTimeout>>(undefined);
  const cancelHold = () => clearTimeout(hold.current);
  useEffect(() => cancelHold, []);
  function showDetails() {
    detail.current?.focus({ preventScroll: true });
    setOpen(true);
  }
  const tabIndex = props.copy ? -1 : undefined;
  return (
    <div
      class="cover-tile card"
      onFocusOut={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOpen(false);
      }}
    >
      {props.cover}
      <section
        id={id}
        aria-label={props.title}
        class="cover-details"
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
          if (!preview.current || event.detail === 0) return;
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
            toggleSelection(props.selectKey);
            const box = event.currentTarget;
            if (tapped.current) {
              // Safari does not focus a tapped checkbox, which would close the details.
              box.focus({ preventScroll: true });
              setOpen(true);
            } else if (event.detail > 0 && !box.matches(":focus-visible")) {
              // Focus left by a mouse click would keep the shelf from moving again.
              box.blur();
            }
          }}
        />
        <a
          class="quick-read"
          tabIndex={tabIndex}
          href={props.readHref}
          aria-label={`すぐ読む · ${props.title}`}
        >
          <BookIcon />
        </a>
        <div class="cover-text">
          <a ref={detail} class="cover-open" tabIndex={tabIndex} href={props.href}>
            {props.children}
            {props.progress && (
              <span class="card-sub">
                {props.progress.volume && `${props.progress.volume} · `}
                {props.progress.at}/{props.progress.total} ページ
              </span>
            )}
          </a>
          <Metadata copy={props.copy} meta={props.meta} series={props.series} />
        </div>
      </section>
      {props.progress && <PageProgress {...props.progress} />}
      <button
        type="button"
        class="cover-info"
        tabIndex={tabIndex}
        aria-label={`${props.title} の詳細`}
        aria-expanded={open}
        aria-controls={id}
        onClick={(event) => {
          event.currentTarget.focus({ preventScroll: true });
          setOpen(!open);
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape") setOpen(false);
        }}
      >
        <span aria-hidden="true">{open ? "×" : "ⓘ"}</span>
      </button>
    </div>
  );
}
