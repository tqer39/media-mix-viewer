import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import {
  listed,
  OWN_DIALOG,
  openShortcutHelp,
  SHORTCUTS,
  shortcutRequests,
  useShortcut,
} from "../shortcuts";

/** Marks the element focus returns to when the guide closes. */
export const RETURN_FOCUS = "data-return-focus";

const groups = [...new Set(SHORTCUTS.map((s) => s.group))];

/** Short list for the settings page: the keys that work on every screen and in the reader menu. */
export function ShortcutSummary() {
  const shown = SHORTCUTS.filter((s) => ["settings", "help", "menu", "back"].includes(s.id));
  return (
    <section class="shortcut-summary" aria-labelledby="shortcut-summary-title">
      <h2 id="shortcut-summary-title">キーボードショートカット</h2>
      <dl>
        {shown.map((s) => (
          <div key={s.id} data-shortcut={s.id}>
            <dt>
              {s.keys.map((k, i) => (
                <span key={k}>
                  {i > 0 && " / "}
                  <kbd>{k}</kbd>
                </span>
              ))}
            </dt>
            <dd>
              {s.label}
              {s.available?.() === false && "（この環境では使えません）"}
            </dd>
          </div>
        ))}
      </dl>
      <button type="button" onClick={openShortcutHelp}>
        ？ すべての操作を見る
      </button>
    </section>
  );
}

/** The shortcut list, rendered from the same table that drives the keys. */
export function ShortcutHelp() {
  const [open, setOpen] = useState(false);
  const close = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const returnFocus = useRef<Element | null>(null);
  useLayoutEffect(() => {
    const show = () => setOpen(true);
    shortcutRequests.addEventListener("help", show);
    return () => shortcutRequests.removeEventListener("help", show);
  }, []);
  useLayoutEffect(() => {
    const d = dialog.current;
    if (!open || !d || d.open) return;
    returnFocus.current = document.activeElement;
    // Keeps a control that is only shown while focused (the small window's buttons)
    // displayed, so focus can go back to it.
    returnFocus.current?.setAttribute(RETURN_FOCUS, "");
    // A native modal keeps focus inside and makes the rest of the page inert.
    if (typeof d.showModal === "function") d.showModal();
    else d.setAttribute("open", "");
  }, [open]);
  useEffect(() => {
    if (!open) return;
    close.current?.focus();
    return () => {
      const el = returnFocus.current;
      if (el instanceof HTMLElement && el.isConnected) el.focus();
      el?.removeAttribute(RETURN_FOCUS);
    };
  }, [open]);
  // While open, the list is modal: only these two keys work.
  useShortcut("help", () => setOpen((o) => !o), { exclusive: open });
  useShortcut("back", () => setOpen(false), { enabled: open, exclusive: true });
  if (!open) return null;
  return (
    <dialog
      ref={dialog}
      class="shortcut-help"
      aria-labelledby="shortcut-help-title"
      {...{ [OWN_DIALOG]: "" }}
      onCancel={(e) => {
        e.preventDefault();
        setOpen(false);
      }}
    >
      <section>
        <header>
          <h2 id="shortcut-help-title">操作ガイド（キーボードショートカット）</h2>
          <button type="button" ref={close} onClick={() => setOpen(false)}>
            閉じる
          </button>
        </header>
        {groups.map((group) => (
          <div key={group}>
            <h3>{group}</h3>
            <dl>
              {SHORTCUTS.filter((s) => s.group === group && listed(s)).map((s) => (
                <div key={s.id} data-shortcut={s.id}>
                  <dt>
                    {s.keys.map((k, i) => (
                      <span key={k}>
                        {i > 0 && " / "}
                        <kbd>{k}</kbd>
                      </span>
                    ))}
                  </dt>
                  <dd>
                    {s.label}
                    {s.available?.() === false && "（この環境では使えません）"}
                  </dd>
                </div>
              ))}
            </dl>
          </div>
        ))}
        <p class="muted">
          Mac では Ctrl の代わりに ⌘ も使えます。文字の入力欄にフォーカスがあるとき、IME
          で変換しているときは働きません。K などの1文字のショートカットは設定で止められます。
        </p>
      </section>
    </dialog>
  );
}
