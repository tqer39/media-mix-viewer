// Tags and collections can change from the selection bar while a list or a work is on
// screen. Whatever shows them loads again; the screen itself stays as it is.
import { useLayoutEffect, useState } from "preact/hooks";

const changes = new EventTarget();

export function groupsChanged() {
  changes.dispatchEvent(new Event("changed"));
}

/** A number that grows with every change, to be used as a dependency of a load. */
export function useGroupChanges(): number {
  const [count, setCount] = useState(0);
  useLayoutEffect(() => {
    const changed = () => setCount((n) => n + 1);
    changes.addEventListener("changed", changed);
    return () => changes.removeEventListener("changed", changed);
  }, []);
  return count;
}
