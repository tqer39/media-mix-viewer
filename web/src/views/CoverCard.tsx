import type { ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { WorkMeta } from "../api/types";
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

export function CoverCard(props: {
  href: string;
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
          preview.current = !open && event.pointerType === "touch";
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
        <a ref={detail} class="cover-open" tabIndex={tabIndex} href={props.href}>
          {props.children}
          {props.progress && (
            <span class="card-sub">
              {props.progress.volume && `${props.progress.volume} · `}
              {props.progress.at}/{props.progress.total} ページ
            </span>
          )}
        </a>
        <a
          class="quick-read button primary"
          tabIndex={tabIndex}
          href={props.readHref}
          aria-label={`すぐ読む · ${props.title}`}
        >
          すぐ読む
        </a>
        <Metadata copy={props.copy} meta={props.meta} series={props.series} />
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
