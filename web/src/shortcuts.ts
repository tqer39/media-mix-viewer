// Keyboard shortcuts. One table describes every key the app reacts to: the help
// screen renders it and the shared window listener dispatches with the same `match`
// functions, so the list cannot drift from the behaviour. Screens register handlers
// while they are active. Only standard DOM events are used, so this also works in
// desktop and mobile web views.

import { useLayoutEffect, useRef } from "preact/hooks";
import { readDevice } from "./deviceStorage";
import { fullscreenElement, pageFullscreenAvailable } from "./fullscreen";
import { navigate } from "./router";
import { useActiveScreen } from "./screen";

/**
 * Device preference (same storage as the other "mmv." preferences). Single-character
 * shortcuts such as K can be turned off, for speech input and similar (WCAG 2.1.4).
 */
export const CHARACTER_KEYS = "characterKeys";
export function characterKeys(): boolean {
  return readDevice(`mmv.${CHARACTER_KEYS}`) !== "false";
}

export type KeyLike = Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey">;

export type ShortcutId =
  | "help"
  | "up"
  | "fullscreen"
  | "settings"
  | "back"
  | "playPause"
  | "menu"
  | "next"
  | "prev"
  | "wheel"
  | "nextVolume"
  | "prevVolume"
  | "pageMode"
  | "shiftSpread"
  | "splitResize"
  | "splitReset"
  | "floatMove"
  | "suggestMove"
  | "suggestPick"
  | "suggestClose"
  | "selectRange"
  | "hideSelection"
  | "deleteSelection"
  | "dialogClose";

export interface Shortcut {
  id: ShortcutId;
  /** Section in the shortcut list. */
  group: string;
  /** Key labels shown in the list. */
  keys: string[];
  label: string;
  /**
   * "window": dispatched by the shared listener to registered handlers.
   * "focus": handled by the focused control itself.
   * "native": provided by the browser.
   */
  via: "window" | "focus" | "native";
  /** Auto-repeat runs the action again. Otherwise held keys only keep the default suppressed. */
  repeat?: boolean;
  match: (e: KeyLike) => boolean;
  /** False where the platform cannot do it; the list then says so. */
  available?: () => boolean;
  /** Only listed once a server is known that can do it (`offered`). */
  optional?: true;
}

export const offered = new Set<ShortcutId>();
/** What the lists of keys show. */
export const listed = (s: Shortcut) => !s.optional || offered.has(s.id);

// Ctrl, or Cmd on a Mac. Alt combinations stay with the system and the browser.
const command = (e: KeyLike) => (e.ctrlKey || e.metaKey) && !e.altKey;
const plain = (e: KeyLike) => !e.ctrlKey && !e.metaKey && !e.altKey;
const arrow = (e: KeyLike) => plain(e) && e.key.startsWith("Arrow");

// Dispatch follows this order, so a key with several meanings tries the earlier entry first.
export const SHORTCUTS: readonly Shortcut[] = [
  {
    id: "help",
    group: "全体",
    keys: ["Ctrl + ?", "Ctrl + /"],
    label: "操作一覧（このガイド）を開く・閉じる",
    via: "window",
    // "?" is Shift + "/" on both US and Japanese layouts.
    match: (e) => command(e) && (e.key === "/" || e.key === "?"),
  },
  {
    id: "settings",
    group: "全体",
    keys: ["Ctrl + ,"],
    label: "設定を開く",
    via: "window",
    match: (e) => command(e) && !e.shiftKey && e.key === ",",
  },
  {
    id: "back",
    group: "全体",
    keys: ["Esc"],
    label:
      "全画面やダイアログ、操作ガイド、再生の一覧、メニュー、設定を1つずつ閉じる。リーダーでは開く前の画面へ戻る（直リンクなら作品詳細）。閉じるものがなければ作品の選択をすべて解除する",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && e.key === "Escape",
  },
  {
    id: "up",
    group: "全体",
    keys: ["Backspace"],
    label:
      "画面の「← 戻る」と同じく、1つ上の画面へ移る（リーダー → 作品詳細 → シリーズ → ホーム）。文字の入力中は働かない",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && e.key === "Backspace",
  },
  {
    id: "fullscreen",
    group: "全体",
    keys: ["F"],
    label:
      "全画面にする・戻す。リーダーでは画面全体（並べた動画も含む）、再生だけの画面や動画・再生ドックにフォーカスがあるときは動画だけ",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && (e.key === "f" || e.key === "F") && characterKeys(),
    available: () => pageFullscreenAvailable(),
  },
  {
    id: "playPause",
    group: "全体",
    keys: ["K", "Space"],
    label:
      "再生／一時停止。Space はリーダーの外か、再生ドックにフォーカスがあるとき（リーダーでは情報とメニュー）",
    via: "window",
    match: (e) =>
      plain(e) &&
      !e.shiftKey &&
      (e.key === " " || ((e.key === "k" || e.key === "K") && characterKeys())),
  },
  {
    id: "menu",
    group: "リーダー",
    keys: ["Space"],
    label:
      "作品の情報（題名・作者・タグなど）を上に、メニュー（ページ位置・見開きの設定など）を下に、一緒に出す・閉じる。中央タップと同じ",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && e.key === " ",
  },
  {
    id: "next",
    group: "リーダー",
    keys: ["←", "PageDown"],
    label: "次のページ（右綴じ）。最後のページでは次の巻の案内を出し、もう一度で次の巻へ",
    via: "window",
    repeat: true,
    match: (e) => plain(e) && !e.shiftKey && (e.key === "ArrowLeft" || e.key === "PageDown"),
  },
  {
    id: "prev",
    group: "リーダー",
    keys: ["→", "PageUp"],
    label: "前のページ。1ページ目では前の巻の案内を出し、もう一度で前の巻の最後へ",
    via: "window",
    repeat: true,
    match: (e) => plain(e) && !e.shiftKey && (e.key === "ArrowRight" || e.key === "PageUp"),
  },
  {
    id: "wheel",
    group: "リーダー",
    keys: ["ホイールを下", "ホイールを上"],
    label:
      "ページの上で、下に回すと次のページ、上に回すと前のページ。1目盛り、またはトラックパッドの1回の払いで1回進む。動画やメニューの上、拡大中は働かない",
    via: "focus",
    match: () => false,
  },
  {
    id: "nextVolume",
    group: "リーダー",
    keys: ["Shift + ←"],
    label:
      "巻のどのページからでも、次の巻（コレクションから開いたときは次の作品）を1ページ目から開く",
    via: "window",
    match: (e) => plain(e) && e.shiftKey && e.key === "ArrowLeft",
  },
  {
    id: "prevVolume",
    group: "リーダー",
    keys: ["Shift + →"],
    label: "巻のどのページからでも、前の巻を最後のページから開く",
    via: "window",
    match: (e) => plain(e) && e.shiftKey && e.key === "ArrowRight",
  },
  {
    id: "pageMode",
    group: "リーダー",
    keys: ["V"],
    label:
      "見開きと1ページの表示を切り替える（巻ごとに、横長の窓と縦長の窓で別に記憶）。選ぶまでは自動で、横長なら見開き、縦長なら1ページ",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && (e.key === "v" || e.key === "V") && characterKeys(),
  },
  {
    id: "shiftSpread",
    group: "リーダー",
    keys: ["S"],
    label:
      "見開きの組を1ページずらす・元に戻す（巻ごとに記憶）。左右の組がずれている本に使う。1ページ表示のときは変わらない",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && (e.key === "s" || e.key === "S") && characterKeys(),
  },
  {
    id: "splitResize",
    group: "再生ドック（操作部品にフォーカスがあるとき）",
    keys: ["← →", "↑ ↓"],
    label: "並べる表示の境界線で、動画の割合を変える",
    via: "focus",
    match: arrow,
  },
  {
    id: "splitReset",
    group: "再生ドック（操作部品にフォーカスがあるとき）",
    keys: ["Enter", "Space"],
    label: "並べる表示の境界線で、割合を半々に戻す",
    via: "focus",
    match: (e) => plain(e) && (e.key === "Enter" || e.key === " "),
  },
  {
    id: "floatMove",
    group: "再生ドック（操作部品にフォーカスがあるとき）",
    keys: ["← → ↑ ↓"],
    label: "小窓の動画で、小窓を画面の隅へ動かす",
    via: "focus",
    match: arrow,
  },
  {
    id: "suggestMove",
    group: "検索の候補（検索欄にフォーカスがあるとき）",
    keys: ["↓", "↑"],
    label: "候補を選ぶ。候補を閉じているときは、もう一度出す。端まで行くと、入力した文字に戻る",
    via: "focus",
    match: (e) => plain(e) && !e.shiftKey && (e.key === "ArrowDown" || e.key === "ArrowUp"),
  },
  {
    id: "suggestPick",
    group: "検索の候補（検索欄にフォーカスがあるとき）",
    keys: ["Enter"],
    label: "選んだ候補に決める。候補を選んでいなければ、入力した文字で検索する",
    via: "focus",
    match: (e) => plain(e) && !e.shiftKey && e.key === "Enter",
  },
  {
    id: "suggestClose",
    group: "検索の候補（検索欄にフォーカスがあるとき）",
    keys: ["Esc"],
    label: "候補が出ているとき、候補だけを閉じる。入力した文字は残る",
    via: "focus",
    match: (e) => plain(e) && !e.shiftKey && e.key === "Escape",
  },
  {
    id: "selectRange",
    group: "作品の選択",
    keys: ["Shift + クリック", "Shift + Space"],
    label:
      "直前にチェックした作品からここまでを、並んでいる順にまとめて選ぶ。全部選択済みのときと、チェックを外した直後は、まとめて外す。Shift を押している間、起点と、選ぶか外すかと、件数を表紙に出す。クリックは表紙のどこでもよく、Space はチェックにフォーカスがあるとき。別の表紙に出ていたときは、1回目の Space で表示だけを移す。同じ列に表示中の作品だけが対象",
    via: "focus",
    match: (e) => plain(e) && e.shiftKey && e.key === " ",
  },
  {
    id: "hideSelection",
    group: "作品の選択",
    keys: ["H"],
    label:
      "選んだ作品を隠す。ファイルには触らず、すぐ後の「元に戻す」か、管理の「隠した作品」で戻せる。20冊からは先に確かめる。ホーム・漫画の一覧・シリーズの画面で、管理者トークンがあるときだけ働く。音声・動画の一覧を開いている間は働かない",
    via: "window",
    match: (e) => plain(e) && !e.shiftKey && (e.key === "h" || e.key === "H") && characterKeys(),
  },
  {
    id: "deleteSelection",
    group: "作品の選択",
    keys: ["Delete", "D"],
    label:
      "選んだ作品のファイルをゴミ箱へ移す。必ず先に確かめる。Komga など、ほかのソフトからも消える。管理の「ゴミ箱」で戻せる。隠す（H）とは別の操作で、働く画面と条件は同じ",
    via: "window",
    match: (e) =>
      plain(e) &&
      !e.shiftKey &&
      (e.key === "Delete" || ((e.key === "d" || e.key === "D") && characterKeys())),
    optional: true,
  },
  {
    id: "dialogClose",
    group: "ダイアログ",
    keys: ["Esc"],
    label: "ダイアログを閉じる",
    via: "native",
    match: (e) => e.key === "Escape",
  },
];

export function matches(id: ShortcutId, e: KeyLike): boolean {
  return SHORTCUTS.some((s) => s.id === id && s.match(e));
}

const nonText = new Set([
  "range",
  "checkbox",
  "radio",
  "button",
  "submit",
  "reset",
  "image",
  "file",
  "color",
]);

/** Text fields keep every key: typing, Space, Ctrl + , and Esc behave as usual there. */
export function isTextEntry(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  if (target.closest('[contenteditable]:not([contenteditable="false"])')) return true;
  if (target instanceof HTMLTextAreaElement || target instanceof HTMLSelectElement) return true;
  return target instanceof HTMLInputElement && !nonText.has(target.type);
}

// Links are not here: Space scrolls on a link rather than following it.
const activatable =
  'button, summary, video[controls], audio[controls], input, [role="button"], [role="checkbox"], [role="switch"], [role="tab"], [role="menuitem"]';

/** Controls that Space or Enter presses. */
function pressesOnSpace(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  const control = target.closest(activatable);
  return !!control && !(control instanceof HTMLInputElement && control.type === "range");
}

type Handler = (e: KeyboardEvent) => unknown;
interface Entry {
  id: ShortcutId;
  handler: { current: Handler };
  priority: number;
  exclusive: boolean;
}

const entries = new Set<Entry>();
// Keys held down after a handled press, each with the shortcut it ran.
const held = new Map<string, ShortcutId>();

/** True while an IME is composing text: the key belongs to the input method. */
export function composing(e: KeyboardEvent): boolean {
  return e.isComposing || e.keyCode === 229;
}

/** For keys handled by a focused control: same table, same IME guard. */
export function focusKey(id: ShortcutId, e: KeyboardEvent): boolean {
  return !e.defaultPrevented && !composing(e) && matches(id, e);
}

/** Marks the app's own modal dialogs, whose keys still go through this table. */
export const OWN_DIALOG = "data-shortcuts";

export function handleShortcut(e: KeyboardEvent): void {
  if (e.defaultPrevented || composing(e)) return;
  // The first Esc may have been consumed by native fullscreen or a dialog.
  if (e.key === "Escape" && e.repeat) return;
  // Native modal dialogs keep their own keys, including Esc.
  if (document.querySelector(`dialog[open]:not([${OWN_DIALOG}])`)) return;
  // Fullscreen: the browser leaves it on Esc, so Esc is never taken. A single fullscreen
  // video keeps its native controls; only F (to leave) still works there.
  const full = fullscreenElement();
  if (
    full &&
    (e.key === "Escape" || (full !== document.documentElement && !matches("fullscreen", e)))
  )
    return;
  if (isTextEntry(e.target)) return;
  if ((e.key === " " || e.key === "Enter") && pressesOnSpace(e.target)) return;
  const holding = e.repeat ? held.get(e.key) : undefined;
  if (holding && !SHORTCUTS.find((s) => s.id === holding)?.repeat) {
    e.preventDefault();
    return;
  }
  if (!e.repeat) held.delete(e.key);
  let pool = [...entries];
  if (pool.some((x) => x.exclusive)) pool = pool.filter((x) => x.exclusive);
  for (const def of SHORTCUTS) {
    if (def.via !== "window" || !def.match(e)) continue;
    const candidates = pool.filter((x) => x.id === def.id).sort((a, b) => b.priority - a.priority);
    for (const c of candidates) {
      if (c.handler.current(e) === false) continue;
      e.preventDefault();
      if (!e.repeat) held.set(e.key, def.id);
      return;
    }
  }
}

let installed = false;
function install() {
  if (installed || typeof window === "undefined") return;
  installed = true;
  window.addEventListener("keydown", handleShortcut);
}

/**
 * Registers a handler while the calling screen is active. Return false to pass the
 * key on to the next handler, or to the browser when none takes it. With several
 * handlers for one shortcut, higher priority runs first. While an exclusive handler
 * is registered (a modal overlay), only exclusive handlers run.
 */
export function useShortcut(
  id: ShortcutId,
  handler: Handler,
  options: { enabled?: boolean; priority?: number; exclusive?: boolean } = {},
): void {
  const ref = useRef(handler);
  ref.current = handler;
  // A hidden screen (the reader under settings) takes no keys.
  const shown = useActiveScreen();
  const { priority = 0, exclusive = false } = options;
  const enabled = (options.enabled ?? true) && shown;
  // Layout effect: the keys work as soon as the screen is shown.
  useLayoutEffect(() => {
    if (!enabled) return;
    return registerShortcut(id, ref, { priority, exclusive });
  }, [id, enabled, priority, exclusive]);
}

/** Non-hook form of useShortcut. Returns the function that unregisters it. */
export function registerShortcut(
  id: ShortcutId,
  handler: { current: Handler },
  options: { priority?: number; exclusive?: boolean } = {},
): () => void {
  const entry: Entry = {
    id,
    handler,
    priority: options.priority ?? 0,
    exclusive: options.exclusive ?? false,
  };
  entries.add(entry);
  install();
  return () => {
    entries.delete(entry);
  };
}

export const shortcutRequests = new EventTarget();
export function openShortcutHelp(): void {
  shortcutRequests.dispatchEvent(new Event("help"));
}

const RETURN = "mmvReturn";

/**
 * Opens settings so that Esc comes back to the same screen. The screen stays mounted
 * under settings (RoutedViews in main.tsx), so the reader keeps its page as it is.
 */
export function openSettings(): void {
  if (!navigate({ name: "settings" })) return;
  history.replaceState({ [RETURN]: true }, "");
}

export function leaveSettings(): void {
  const state: unknown = history.state;
  // More than one entry when the list of audio and video was opened over it (pushHere in media.ts).
  if (state && typeof state === "object" && RETURN in state) history.go(-Number(state[RETURN]));
  else location.hash = "#/";
}
