import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { MetaValue, WorkMeta, WorkMetaEdit } from "../api/types";
import { ErrorNote, useAsync } from "./common";
import { homeHref } from "./Search";

type KomgaField = NonNullable<WorkMeta["fromKomga"]>[number];

/** Says that a field was imported from Komga, not read from the book itself. */
function FromKomga({ meta, field }: { meta?: WorkMeta; field: KomgaField }) {
  return meta?.fromKomga?.includes(field) ? <small class="muted"> Komga から</small> : null;
}

export function PublicationDetails({ meta }: { meta?: WorkMeta }) {
  return (
    <>
      {(["genre", "character"] as const).map((field) => {
        const names = field === "genre" ? meta?.genres : meta?.characters;
        return names?.length ? (
          <p class="facet-values" key={field}>
            {field === "genre" ? "ジャンル" : "キャラクター"}{" "}
            {names.map((name) => (
              <a key={name} href={homeHref({ [field]: name })}>
                {name}
              </a>
            ))}
            <FromKomga meta={meta} field={field} />
          </p>
        ) : null;
      })}
      {(
        [
          ["series", "シリーズ", meta?.publicationSeries ? [meta.publicationSeries] : []],
          ["publisher", "出版社", meta?.publishers],
          ["label", "レーベル", meta?.labels],
          ["original", "原作", meta?.originals],
          ["fanza", "FANZA商品番号", meta?.fanzaNumbers],
        ] as const
      ).map(([field, label, names]) =>
        names?.length ? (
          <p key={field}>
            {label}{" "}
            {names.map((name, i) => (
              <span key={name}>
                {i > 0 ? "、" : ""}
                <a href={homeHref({ [field]: name })}>{name}</a>
              </span>
            ))}
            {field === "original" && <FromKomga meta={meta} field={field} />}
          </p>
        ) : null,
      )}
    </>
  );
}

export const sourceLabels: Record<MetaValue["source"], string> = {
  manual: "手動",
  comicinfo: "自動取得・ComicInfo.xml",
  filename: "自動取得・ファイル名",
  folder: "自動取得・フォルダー名",
  path: "元の名前",
  nfo: "動画の情報ファイル",
};

type Field = "title" | "authors" | "circles";

function NameChips(props: {
  label: string;
  names: string[];
  /** Receives an update so that quick successive edits do not overwrite each other. */
  onChange: (update: (names: string[]) => string[]) => void;
}) {
  const [draft, setDraft] = useState("");
  const add = () => {
    const name = draft.trim();
    if (name) props.onChange((names) => (names.includes(name) ? names : [...names, name]));
    setDraft("");
  };
  return (
    <p class="chips">
      {props.names.map((n) => (
        <button
          type="button"
          class="chip"
          key={n}
          aria-label={`${n} を外す`}
          onClick={() => props.onChange((names) => names.filter((x) => x !== n))}
        >
          {n} ×
        </button>
      ))}
      <input
        aria-label={`${props.label}を追加`}
        placeholder={`${props.label}の名前`}
        value={draft}
        onInput={(e) => setDraft(e.currentTarget.value)}
        onKeyDown={(e) => {
          // Enter also confirms an IME conversion; only a plain Enter adds.
          if (e.key === "Enter" && !e.isComposing && e.keyCode !== 229) {
            e.preventDefault();
            add();
          }
        }}
      />
      <button type="button" disabled={!draft.trim()} onClick={add}>
        ＋ 追加
      </button>
    </p>
  );
}

/**
 * "作品情報を編集" for administrators: the title, authors and circles with
 * where each came from. Saved values are manual, win over every automatic
 * source and survive rescans; "自動に戻す" drops them.
 */
export function MetaEditor(props: {
  client: HttpClient;
  workId: string;
  meta?: WorkMeta;
  onChange: (meta: WorkMeta) => void;
}) {
  const { client, workId, meta } = props;
  const status = useAsync(() => client.getScanStatus(), [client]);
  const [open, setOpen] = useState(false);
  const [title, setTitle] = useState("");
  const [authors, setAuthors] = useState<string[]>([]);
  const [circles, setCircles] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  if (!meta || !status.data?.admin) return null;
  const start = () => {
    setTitle(meta.title);
    setAuthors(meta.authors.map((v) => v.name));
    setCircles(meta.circles.map((v) => v.name));
    setError(undefined);
    setOpen(true);
  };
  const save = async (edit: WorkMetaEdit) => {
    setBusy(true);
    setError(undefined);
    try {
      props.onChange(await client.editWorkMetadata(workId, edit));
      setOpen(false);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  if (!open)
    return (
      <button type="button" onClick={start}>
        管理者用・作品情報を編集
      </button>
    );
  const manual = (f: Field) => meta.overrides.includes(f);
  const origin = (f: Field, values: MetaValue[]) => {
    if (manual(f)) return sourceLabels.manual;
    const first = values[0];
    return first ? sourceLabels[first.source] : "未取得";
  };
  const same = (a: string[], b: MetaValue[]) => a.join("\n") === b.map((v) => v.name).join("\n");
  const reset = (f: Field) =>
    manual(f) && (
      <button type="button" class="link" onClick={() => save({ [f]: null })}>
        自動に戻す
      </button>
    );
  return (
    <form
      class="meta-form"
      onSubmit={(e) => {
        e.preventDefault();
        // Only changed fields become manual values.
        const edit: WorkMetaEdit = {};
        if (title.trim() && title.trim() !== meta.title) edit.title = title.trim();
        if (!same(authors, meta.authors)) edit.authors = authors;
        if (!same(circles, meta.circles)) edit.circles = circles;
        if (Object.keys(edit).length) save(edit);
        else setOpen(false);
      }}
    >
      <fieldset disabled={busy}>
        <legend>作品情報を編集</legend>
        <label>
          タイトル ・ {manual("title") ? sourceLabels.manual : sourceLabels[meta.titleSource]}{" "}
          {reset("title")}
          <input value={title} onInput={(e) => setTitle(e.currentTarget.value)} />
        </label>
        <div>
          作者（複数可） ・ {origin("authors", meta.authors)} {reset("authors")}
          <NameChips label="作者" names={authors} onChange={setAuthors} />
          {manual("authors") && authors.length === 0 && <small>作者なし（手動）</small>}
        </div>
        <div>
          サークル ・ {origin("circles", meta.circles)} {reset("circles")}
          <NameChips label="サークル" names={circles} onChange={setCircles} />
        </div>
        <p class="muted">この訂正は再走査後も保持されます。</p>
        <div class="actions">
          <button type="submit">変更を保存</button>
          <button type="button" onClick={() => setOpen(false)}>
            キャンセル
          </button>
        </div>
      </fieldset>
      {error !== undefined && <ErrorNote error={error} />}
    </form>
  );
}
