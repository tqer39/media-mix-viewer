import { useEffect, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { ComicInfoJob } from "../api/types";
import { ErrorNote } from "./common";
import "./search.css";

/**
 * Administrator progress row for reading ComicInfo.xml of books catalogued
 * before automatic metadata. Titles, authors, circles and tags from file and
 * folder names are applied without it. It can be stopped and resumed and does
 * not need a scan.
 */
export function ComicInfoPanel(props: { client: HttpClient; pollMs?: number }) {
  const { client, pollMs = 2000 } = props;
  const [job, setJob] = useState<ComicInfoJob | null>(null);
  const [error, setError] = useState<unknown>();
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    client.comicInfoJob().then(
      (j) => {
        if (!live) return;
        setJob(j);
        if (j.running) timer = setTimeout(() => setTick((n) => n + 1), pollMs);
      },
      (e: unknown) => live && setError(e),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [client, tick, pollMs]);
  const control = async (start: boolean) => {
    setError(undefined);
    try {
      await client.controlComicInfoJob(start);
    } catch (e) {
      setError(e);
    }
    setTick((n) => n + 1);
  };
  const read = job ? job.total - job.pending : 0;
  return (
    <section>
      <h3>ComicInfo.xml の読み取り</h3>
      {error !== undefined && <ErrorNote error={error} />}
      {job && (
        <div class="meta-job">
          作者・サークル・タイトルとタグ　{read} / {job.total} 冊
          <progress value={read} max={Math.max(job.total, 1)} />
          <small>
            未確認 {job.pending} 冊
            {job.unreadable > 0 &&
              `（うち読めなかった本 ${job.unreadable} 冊。もう一度調べると試し直します）`}
            {job.error && `・${job.error}`}
          </small>{" "}
          {job.running ? (
            <button type="button" onClick={() => control(false)}>
              止める
            </button>
          ) : (
            job.pending > 0 && (
              <button type="button" onClick={() => control(true)}>
                {job.startedAt ? "続きから調べる" : "ComicInfo.xml を調べる"}
              </button>
            )
          )}
        </div>
      )}
    </section>
  );
}
