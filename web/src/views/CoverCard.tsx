import type { ComponentChildren } from "preact";
import { useId, useState } from "preact/hooks";
import type { WorkMeta } from "../api/types";
import { filterFromParams, homeHref } from "./Search";

export function PageProgress({ at, total }: { at: number; total: number }) {
  return (
    <progress max={Math.max(1, total)} value={at} aria-label={`${total} ページ中 ${at} ページ`} />
  );
}

// Older servers omit labels and originals. Only link filters the current list understands.
type CoverMeta = WorkMeta & { labels?: string[]; originals?: string[] };
function Metadata({ meta, series }: { meta?: CoverMeta; series?: string }) {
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
                {supported ? <a href={homeHref({ [field]: name })}>{name}</a> : name}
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
  title: string;
  cover: ComponentChildren;
  meta?: CoverMeta;
  series?: string;
  progress?: { at: number; total: number; volume?: string };
  children: ComponentChildren;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <div
      class="cover-tile card"
      onFocusOut={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOpen(false);
      }}
    >
      {props.cover}
      <div id={id} class="cover-details">
        <a class="cover-open" href={props.href}>
          {props.children}
          {props.progress && (
            <span class="card-sub">
              {props.progress.volume && `${props.progress.volume} · `}
              {props.progress.at}/{props.progress.total} ページ
            </span>
          )}
        </a>
        <Metadata meta={props.meta} series={props.series} />
      </div>
      {props.progress && <PageProgress {...props.progress} />}
      <button
        type="button"
        class="cover-info"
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
