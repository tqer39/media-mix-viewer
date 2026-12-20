// The one place that talks to the browser's fullscreen API. A desktop or mobile wrapper
// can replace these functions without touching the screens.

type VideoWithWebkit = HTMLVideoElement & { webkitEnterFullscreen?: () => void };

/** The whole page can go fullscreen (not on an iPhone, for example). */
export function pageFullscreenAvailable(): boolean {
  return typeof document !== "undefined" && document.fullscreenEnabled === true;
}

export function fullscreenElement(): Element | null {
  return typeof document === "undefined" ? null : document.fullscreenElement;
}

/** True while the whole page, rather than a single video, is fullscreen. */
export function pageIsFullscreen(): boolean {
  return fullscreenElement() === document.documentElement;
}

/** Shows the whole page fullscreen: the reader together with the playback dock. */
export async function enterPageFullscreen(): Promise<void> {
  if (!pageFullscreenAvailable()) throw new Error("unsupported");
  await document.documentElement.requestFullscreen();
}

/**
 * Shows one video fullscreen. On an iPhone, where elements cannot go fullscreen, the
 * video's own player is used; `onEnd` runs when it closes.
 */
export async function enterVideoFullscreen(el: HTMLVideoElement, onEnd: () => void) {
  const video = el as VideoWithWebkit;
  if (video.requestFullscreen) await video.requestFullscreen();
  else if (video.webkitEnterFullscreen) {
    video.addEventListener("webkitendfullscreen", onEnd, { once: true });
    video.webkitEnterFullscreen();
  } else throw new Error("unsupported");
}

export async function exitFullscreen(): Promise<void> {
  if (fullscreenElement()) await document.exitFullscreen();
}
