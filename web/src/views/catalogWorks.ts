// What the list of audio and video finds, and in which order. The names come from the
// server (server/internal/videoname); nothing here changes or guesses one.
import type { Work } from "./playback";
import { fold } from "./searchMatch";
import { titleOf } from "./workLabels";

const order = new Intl.Collator("ja", { numeric: true, sensitivity: "base" });

/** By product number, works without one behind; or by title. Equal ones stay as they came. */
export function sortWorks(works: Work[], sort: "code" | "title"): Work[] {
  return [...works].sort((a, b) => {
    if (sort === "code") {
      if (!a.code !== !b.code) return a.code ? -1 : 1;
      const [x, y] = [a.code ?? "", b.code ?? ""];
      // ABC-123 and ABC-0123 are two numbers.
      const codes = order.compare(x, y) || Number(x > y) - Number(x < y);
      if (codes) return codes;
    }
    return order.compare(titleOf(a), titleOf(b));
  });
}

// abc123, ABC-123 and "ABC 123" are one number.
const key = (text: string) => fold(text).replace(/[-_\s\u2010-\u2015\u2212]/g, "");

/** Works holding every typed word in the title, number, names of files and folder, or tags. */
export function findWorks(works: Work[], q: string): Work[] {
  const words = fold(q).split(/\s+/).map(key).filter(Boolean);
  if (!words.length) return works;
  return works.filter((w) => {
    const text = [
      titleOf(w),
      w.title,
      w.code ?? "",
      ...w.tracks.flatMap((t) => [t.name, t.code ?? ""]),
      ...(w.tags ?? []).map((t) => t.name),
    ]
      .map(key)
      .join("\n");
    return words.every((word) => text.includes(word));
  });
}

/** The videos sharing the most of these tags, at most five. */
export function sameTags(works: Work[], tags: Set<string>, without: Set<string>): Work[] {
  const shared = (w: Work) => (w.tags ?? []).filter((t) => tags.has(t.id)).length;
  return works
    .filter(
      (w) =>
        !without.has(w.id) && shared(w) > 0 && w.tracks.some((t) => t.mime.startsWith("video/")),
    )
    .sort((a, b) => shared(b) - shared(a))
    .slice(0, 5);
}

/** The endings of the files no browser opens, such as "mkv". */
export function formatsOf(work: Work): string {
  const names = work.tracks.filter((t) => !t.mime).map((t) => t.name);
  return [...new Set(names.map((n) => n.slice(n.lastIndexOf(".") + 1).toLowerCase()))].join("、");
}
