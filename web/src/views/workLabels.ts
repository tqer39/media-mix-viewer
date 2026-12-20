import type { components } from "../api/schema.gen";

type Work = components["schemas"]["LinkedWork"] | components["schemas"]["PlaybackWork"];
export const labels = { manga: "漫画", audio: "音声", video: "動画" };

function label(work: Work) {
  if ("tracks" in work) {
    const kind = work.tracks.some((t) => t.mime.startsWith("video/"))
      ? "動画"
      : work.tracks.some((t) => t.mime.startsWith("audio/"))
        ? "音声"
        : "未対応";
    return `${kind} · ${work.title}`;
  }
  return [labels[work.kind], work.seriesTitle, work.title, work.mountName]
    .filter(Boolean)
    .join(" · ");
}

// Older servers may omit the display metadata. Expand the opaque ID prefix
// until even names with the same short prefix can be distinguished.
export function workLabels(works: Work[]) {
  const groups = new Map<string, string[]>();
  const names = new Map<string, string>();
  for (const work of works) {
    const name = label(work).replace(/\s+/g, " ").trim();
    const ids = groups.get(name) ?? [];
    ids.push(work.id);
    groups.set(name, ids);
  }
  for (const [name, ids] of groups) {
    if (ids.length === 1 && ids[0] !== undefined) {
      names.set(ids[0], name);
      continue;
    }
    let size = 6;
    while (size < 64 && new Set(ids.map((id) => id.slice(0, size))).size < ids.length) size++;
    for (const id of ids) names.set(id, `${name} · #${id.slice(0, size)}`);
  }
  return names;
}
