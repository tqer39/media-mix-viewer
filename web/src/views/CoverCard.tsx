import type { ComponentChildren } from "preact";
import { useId, useState } from "preact/hooks";

export function PageProgress({ at, total }: { at: number; total: number }) {
  return (
    <progress max={Math.max(1, total)} value={at} aria-label={`${total} ページ中 ${at} ページ`} />
  );
}

export function CoverCard(props: {
  href: string;
  title: string;
  cover: ComponentChildren;
  progress?: { at: number; total: number; volume?: string };
  children: ComponentChildren;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <div class="cover-tile">
      <a class="card" href={props.href}>
        {props.cover}
        <div id={id} class="cover-details">
          {props.children}
          {props.progress && (
            <span class="card-sub">
              {props.progress.volume && `${props.progress.volume} · `}
              {props.progress.at}/{props.progress.total} ページ
            </span>
          )}
        </div>
        {props.progress && <PageProgress {...props.progress} />}
      </a>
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
        onBlur={() => setOpen(false)}
        onKeyDown={(event) => {
          if (event.key === "Escape") setOpen(false);
        }}
      >
        <span aria-hidden="true">{open ? "×" : "ⓘ"}</span>
      </button>
    </div>
  );
}
