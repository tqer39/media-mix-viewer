// What each server of the chosen works says this device may do. The bar has no buttons
// before that is known, so a question that got no answer is asked again, not only with the
// next choice.
import { useEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type ScanStatus } from "../api/types";
import type { ChosenWorks } from "../selection";
import { clientFor, serversChanged } from "../servers";

/**
 * Milliseconds between a failure and the next question, and until a question is given up,
 * which is longer each time: a server at work may be slow. The last of each repeats.
 */
export const patience = { again: [1000, 3000, 10_000, 30_000], answer: [10_000, 30_000, 60_000] };
const nth = (list: number[], n: number) => list[Math.min(n, list.length - 1)];

interface Question {
  /** Failures so far. */
  failed: number;
  /** The request, unless it failed. */
  open?: AbortController;
  timer?: ReturnType<typeof setTimeout>;
}

/** The status of each server in `chosen`, or undefined while it is not known. */
export function useStatuses(chosen: ChosenWorks[]): (ScanStatus | undefined)[] {
  const known = useRef(new WeakMap<object, ScanStatus>()).current;
  const questions = useRef(new Map<HttpClient, Question>()).current;
  const [turn, update] = useState(0);
  const clients = chosen.map((c) => clientFor(c.server));

  function forget(client: HttpClient) {
    const question = questions.get(client);
    clearTimeout(question?.timer);
    question?.open?.abort();
    questions.delete(client);
  }
  function ask(client: HttpClient, failed: number) {
    forget(client);
    const open = new AbortController();
    const question: Question = { failed, open };
    questions.set(client, question);
    const current = () => questions.get(client) === question;
    const next = () => ask(client, failed + 1);
    question.timer = setTimeout(next, nth(patience.answer, failed));
    client.getScanStatus(open.signal).then(
      (status) => {
        if (!current()) return;
        known.set(client, status);
        forget(client);
        update((n) => n + 1);
      },
      (e) => {
        if (!current()) return;
        clearTimeout(question.timer);
        // The server refused. That is for the next choice to try again.
        if (e instanceof ApiError && e.status < 500 && e.status !== 429) return forget(client);
        question.open = undefined;
        question.timer = setTimeout(next, nth(patience.again, failed));
      },
    );
  }

  useEffect(() => {
    for (const client of [...questions.keys()]) if (!clients.includes(client)) forget(client);
    for (const client of clients) {
      if (!(client instanceof HttpClient) || known.has(client)) continue;
      const question = questions.get(client);
      if (!question?.open) ask(client, question?.failed ?? 0);
    }
  }, [chosen, turn]);
  useEffect(() => {
    // A connection written in another way is a new client for the same choice.
    const look = () => update((n) => n + 1);
    addEventListener(serversChanged, look);
    addEventListener("online", look);
    return () => {
      removeEventListener(serversChanged, look);
      removeEventListener("online", look);
      for (const client of [...questions.keys()]) forget(client);
    };
  }, []);
  return clients.map((client) => known.get(client));
}
