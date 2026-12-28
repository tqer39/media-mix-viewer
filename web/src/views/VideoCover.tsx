// Covers of videos. A device asks for them only after someone turned them on there.
import { useEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { coverQueue } from "../images";
import { useVisible } from "./common";
import { readPreference, type Work, writePreference } from "./playback";
import { titleOf } from "./workLabels";
import "./video-info.css";

const KEY = "videoCovers";
export const coversOn = () => readPreference(KEY, false);

/**
 * Shows the frame with `text` until the picture is there, and when there is none. The picture
 * is kept no longer than it is on the screen. `version` changes with it.
 */
export function VideoCover(props: {
  version: string | undefined;
  text: string;
  source: unknown;
  load: (signal: AbortSignal) => Promise<Blob>;
}) {
  const { version, text, source } = props;
  const box = useRef<HTMLSpanElement>(null);
  const visible = useVisible(box);
  const [src, setSrc] = useState<string>();
  useEffect(() => {
    if (!visible || !version) return;
    const gone = new AbortController();
    let url: string | undefined;
    coverQueue
      .run(
        () => props.load(gone.signal),
        () => gone.signal.aborted,
      )
      .then(
        (blob) => {
          if (gone.signal.aborted) return;
          url = URL.createObjectURL(blob);
          setSrc(url);
        },
        () => {}, // the frame stays
      );
    return () => {
      gone.abort();
      setSrc(undefined);
      if (url) URL.revokeObjectURL(url);
    };
  }, [visible, version, source]);
  return (
    <span class="video-cover" ref={box}>
      {src ? <img src={src} alt="" /> : <span aria-hidden="true">{text}</span>}
    </span>
  );
}

/** The accepted cover of a work. */
export function WorkCover({ client, work }: { client: HttpClient; work: Work }) {
  return (
    <VideoCover
      version={work.info?.cover}
      text={work.code || titleOf(work)}
      source={client}
      load={(signal) => client.playbackCover(work.id, signal)}
    />
  );
}

export function CoverSetting({ onChange }: { onChange?: (on: boolean) => void }) {
  return (
    <label class="video-cover-setting">
      <input
        style={{ width: "auto" }}
        type="checkbox"
        defaultChecked={coversOn()}
        onChange={(e) => {
          writePreference(KEY, e.currentTarget.checked);
          onChange?.(e.currentTarget.checked);
        }}
      />{" "}
      この端末で、動画の表紙を出す
    </label>
  );
}
