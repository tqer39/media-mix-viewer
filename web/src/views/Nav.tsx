import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { href, type Route } from "../router";
import { dockRequests } from "./pairs";
import "./nav.css";

/** Asks the playback dock to show its list of audio and video. */
export function openMediaList() {
  dockRequests.dispatchEvent(new Event("openCatalog"));
}

/** The id of the dock's audio and video list, for aria-controls. */
export const MEDIA_LIST_ID = "media-list";

/** Following a menu link closes the audio and video list. */
function closeMediaList() {
  dockRequests.dispatchEvent(new Event("closeCatalog"));
}

/**
 * Leaving 管理 unmounts its import form, which stops a transfer in progress.
 * Ask first; the transfer can be resumed later with the same file.
 */
function confirmLeave(e: MouseEvent) {
  if (
    document.querySelector(".upload input[type=file]:disabled") &&
    !window.confirm(
      "漫画を送信中です。移動すると送信を中断します（同じ置き場とファイルを選ぶと続きから送信できます）。移動しますか？",
    )
  ) {
    e.preventDefault();
    return;
  }
  closeMediaList();
}

/** The dock reports whether its list is open, so the menu can show where the user is. */
export function reportMediaList(open: boolean) {
  dockRequests.dispatchEvent(new CustomEvent("catalogShown", { detail: open }));
}

type Section = "home" | "manga" | "tags" | "admin" | "settings" | "more";

export function sectionOf(route: Route): Section | null {
  switch (route.name) {
    case "reader":
      return null;
    case "series":
    case "book":
    case "spreads":
      return "manga";
    default:
      return route.name;
  }
}

/**
 * The menu shared by every screen except the reader. Wide screens show it at the
 * top; narrow ones at the bottom with administration and settings under 「その他」.
 */
export function Nav({ route }: { route: Route }) {
  const [media, setMedia] = useState(false);
  const mediaButton = useRef<HTMLButtonElement>(null);
  // Set while the list opened from here is shown, so closing it returns focus here.
  const opener = useRef(false);
  useLayoutEffect(() => {
    const shown = (e: Event) => {
      const open = e instanceof CustomEvent && e.detail === true;
      setMedia(open);
      if (!open && opener.current) {
        opener.current = false;
        const active = document.activeElement;
        if (!active || active === document.body || !active.isConnected)
          mediaButton.current?.focus();
      }
    };
    dockRequests.addEventListener("catalogShown", shown);
    return () => dockRequests.removeEventListener("catalogShown", shown);
  }, []);
  const section = sectionOf(route);
  if (!section) return null;
  const link = (to: Section, label: string, extra = "") => (
    <a
      class={`nav-item ${extra}`}
      href={href({ name: to })}
      onClick={confirmLeave}
      aria-current={!media && section === to ? "page" : undefined}
    >
      {label}
    </a>
  );
  const more = section === "more" || section === "admin" || section === "settings";
  return (
    <nav class="app-nav" aria-label="メニュー">
      <a class="nav-brand wide-only" href={href({ name: "home" })} onClick={confirmLeave}>
        media-mix-viewer
      </a>
      {link("home", "ホーム")}
      {link("manga", "漫画")}
      <a
        class="nav-item"
        href={href({ name: "tags" })}
        onClick={confirmLeave}
        aria-current={!media && section === "tags" ? "page" : undefined}
      >
        <span class="wide-only">タグ・コレクション</span>
        <span class="narrow-only">タグ</span>
      </a>
      <button
        type="button"
        class="nav-item"
        ref={mediaButton}
        aria-expanded={media}
        aria-controls={MEDIA_LIST_ID}
        onClick={() => {
          if (media) {
            closeMediaList();
            return;
          }
          opener.current = true;
          openMediaList();
        }}
      >
        音声・動画
      </button>
      {link("admin", "管理", "wide-only")}
      <span class="nav-gap wide-only" />
      {link("settings", "設定", "wide-only")}
      <a
        class="nav-item narrow-only"
        href={href({ name: "more" })}
        onClick={confirmLeave}
        aria-current={!media && more ? "page" : undefined}
      >
        その他
      </a>
    </nav>
  );
}
