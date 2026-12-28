import type { components } from "../api/schema.gen";

type PlaybackWork = components["schemas"]["PlaybackWork"];
type LinkedWork = components["schemas"]["LinkedWork"];
type Work = LinkedWork | PlaybackWork;
export const labels = { manga: "漫画", audio: "音声", video: "動画" };

/** How a list names one work. */
export type WorkName = {
  /** Only where the works in the list could be taken for another kind. */
  kind?: string;
  title: string;
  /** The product number, the parts, and what tells works of one name apart. */
  details: string[];
};

/** The name every list shows. Older servers only know a corrected title and the folder's name. */
export const titleOf = (work: Work) =>
  work.displayTitle || ("tracks" in work && work.meta?.title) || work.title;

/** What an accepted information file adds to the name of a video. */
export const infoOf = ({ info }: PlaybackWork) =>
  [info?.studio, info?.premiered, info?.actors?.join("、")].filter((v): v is string => !!v);

export const playable = (work: PlaybackWork) => work.tracks.some((t) => t.mime);

/**
 * The file that goes on where this video ends: the next part of a recording the server knows
 * to be complete. Anything else in the folder may be another work or another edition, and a
 * part that cannot be played is not skipped.
 */
export function nextPart(work: PlaybackWork, track: PlaybackWork["tracks"][number]) {
  // With sound among the files the server leaves them in the order of their names.
  if (work.parts?.state !== "split" || work.parts.count !== work.tracks.length) return;
  const at = work.tracks.findIndex((t) => t.id === track.id);
  const next = at < 0 ? undefined : work.tracks[at + 1];
  return next?.mime ? next : undefined;
}

function kindOf(work: Work): keyof typeof labels | undefined {
  if ("kind" in work) return work.kind;
  if (work.tracks.some((t) => t.mime.startsWith("video/"))) return "video";
  return playable(work) ? "audio" : undefined;
}

function partsOf(work: PlaybackWork): string | undefined {
  const { parts, tracks } = work;
  switch (parts?.state) {
    case "split":
      return `${parts.count}本に分割`;
    case "gap":
      return "分割の一部（抜けがあるかもしれません）";
    case "editions":
      return `別の版が${parts.count}本`;
    default:
      return tracks.length > 1 ? `${tracks.length}ファイル` : undefined;
  }
}

function nameOf(work: Work, mixed: boolean): WorkName {
  const kind = kindOf(work);
  // Next to manga, sound still says what it is; a video says so only next to sound.
  const told = mixed || kind === "manga" || (kind === "audio" && "kind" in work);
  const title = titleOf(work);
  const linked = "kind" in work ? work : undefined;
  return {
    ...(told && kind ? { kind: labels[kind] } : {}),
    title: [linked?.seriesTitle, title].filter(Boolean).join(" · "),
    details: [
      work.code === title ? undefined : work.code,
      "tracks" in work ? partsOf(work) : undefined,
      linked?.mountName,
    ].filter((v): v is string => !!v),
  };
}

export const joined = ({ kind, title, details }: WorkName) =>
  [kind, title, ...details].filter(Boolean).join(" · ").replace(/\s+/g, " ").trim();

/** Names works so that no two in the list look the same. */
export function workNames(works: Work[]): Map<string, WorkName> {
  const kinds = new Set(works.map(kindOf));
  const mixed = kinds.has("audio") && kinds.has("video");
  const groups = new Map<string, Work[]>();
  const names = new Map<string, WorkName>();
  for (const work of works) {
    const name = nameOf(work, mixed);
    names.set(work.id, name);
    groups.set(joined(name), [...(groups.get(joined(name)) ?? []), work]);
  }
  for (const same of groups.values()) {
    if (same.length === 1) continue;
    // The folders tell copies of one number apart. Otherwise expand the opaque ID
    // until even names with the same short prefix can be distinguished.
    const folders = new Set(same.map((w) => w.title)).size === same.length;
    let size = 6;
    while (size < 64 && new Set(same.map((w) => w.id.slice(0, size))).size < same.length) size++;
    for (const work of same) {
      const extra = folders ? work.title : `#${work.id.slice(0, size)}`;
      if (extra !== titleOf(work)) names.get(work.id)?.details.push(extra);
    }
  }
  return names;
}

/** The same names in one line each. */
export function workLabels(works: Work[]): Map<string, string> {
  return new Map(Array.from(workNames(works), ([id, name]) => [id, joined(name)]));
}
