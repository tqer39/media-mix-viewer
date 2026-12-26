// Tags and collections, and which works are hidden, can change from the selection bar while
// a list or a work is on screen. Whatever shows them loads again; the screen itself stays
// as it is.
import { useLayoutEffect, useState } from "preact/hooks";

const changes = new EventTarget();

export function groupsChanged() {
  changes.dispatchEvent(new Event("groups"));
}
/** Works were hidden or are back: lists of works load again, and those of groups for their counts. */
export function booksChanged() {
  changes.dispatchEvent(new Event("books"));
  groupsChanged();
}

/** A number that grows with every change, to be used as a dependency of a load. */
function useChanges(kind: "groups" | "books"): number {
  const [count, setCount] = useState(0);
  useLayoutEffect(() => {
    const changed = () => setCount((n) => n + 1);
    changes.addEventListener(kind, changed);
    return () => changes.removeEventListener(kind, changed);
  }, []);
  return count;
}
/** Also counts changes of works: what shows a group shows how many works are in it. */
export const useGroupChanges = () => useChanges("groups");
export const useBookChanges = () => useChanges("books");
