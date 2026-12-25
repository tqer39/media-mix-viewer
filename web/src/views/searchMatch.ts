// Where a name matches what was typed, to mark it in the suggestions. The server
// decides what is suggested; this follows its rules (foldName in
// server/internal/library/search_suggest.go) closely enough to show why.

const marks = "\u3099\u309a\u309b\u309c\uff9e\uff9f";

/** Ignores width, letter case, hiragana or katakana, and how a voiced mark is written. */
export function fold(text: string): string {
  return text
    .replace(/[\u309b\uff9e]/g, "\u3099")
    .replace(/[\u309c\uff9f]/g, "\u309a")
    .normalize("NFKC")
    .toLowerCase()
    .replace(/[ァ-ヶヽヾ]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0x60));
}

/** The start and end of the match in `name`, if the name itself (not an alias) matches. */
export function matchIn(name: string, typed: string): [number, number] | undefined {
  // Fold letter by letter, each with its voiced marks, to find the way back.
  let folded = "";
  const from: number[] = [];
  const to: number[] = [];
  for (const m of name.matchAll(new RegExp(`[^][${marks}]*`, "gu"))) {
    const piece = fold(m[0]);
    folded += piece;
    for (let i = 0; i < piece.length; i++) {
      from.push(m.index);
      to.push(m.index + m[0].length);
    }
  }
  const q = fold(typed.trim());
  // Letters an unfinished conversion leaves behind kana, as in "ごb".
  const kana = q.match(/^(.*[ぁ-ゟー])[a-z]{1,3}$/u)?.[1];
  for (const part of [q, kana]) {
    const at = part ? folded.indexOf(part) : -1;
    if (part && at >= 0) return [from[at] ?? 0, to[at + part.length - 1] ?? name.length];
  }
  return undefined;
}
