import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { listParams } from "../listing";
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

/** The dock reports whether its list is open, so the menu can show where the user is. */
export function reportMediaList(open: boolean) {
  dockRequests.dispatchEvent(new CustomEvent("catalogShown", { detail: open }));
}

type Section = "home" | "manga" | "tags" | "admin" | "settings" | "more" | "unknown";

export function sectionOf(route: Route): Section | null {
  switch (route.name) {
    case "reader":
    case "pair":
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
      href={
        to === "home" || to === "manga"
          ? href({ name: to, params: listParams(route) })
          : href({ name: to })
      }
      onClick={closeMediaList}
      aria-current={!media && section === to ? "page" : undefined}
    >
      {label}
    </a>
  );
  const more = section === "more" || section === "admin" || section === "settings";
  return (
    <nav class="app-nav" aria-label="メニュー">
      <a
        class="nav-brand wide-only"
        href={href({ name: "home", params: listParams(route) })}
        onClick={closeMediaList}
      >
        media-mix-viewer
      </a>
      {link("home", "ホーム")}
      {link("manga", "漫画")}
      <a
        class="nav-item"
        aria-label="タグ・コレクション"
        href={href({ name: "tags" })}
        onClick={closeMediaList}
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
        onClick={closeMediaList}
        aria-current={!media && more ? "page" : undefined}
      >
        その他
      </a>
    </nav>
  );
}
