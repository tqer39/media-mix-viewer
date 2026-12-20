import { useLayoutEffect, useState } from "preact/hooks";
import type { Route } from "../router";
import { type ServerState, saveServers, serverState, serversChanged } from "../servers";

// Saving connections can fail or be overtaken by another tab. The screens below
// are rebuilt when connections change, so the outcome is kept here, outside them,
// until the user has seen it and retried.
const noticeChanged = "mmv:storage-notice";
let conflict = false;

/** A token entered on the connect screen was not saved because another tab changed the list. */
export function reportConflict() {
  conflict = true;
  dispatchEvent(new Event(noticeChanged));
}

/** A later successful save makes an earlier conflict notice obsolete. */
export function clearConflict() {
  if (!conflict) return;
  conflict = false;
  dispatchEvent(new Event(noticeChanged));
}

export function StorageNotice({ route }: { route: Route }) {
  const [state, setState] = useState<ServerState>(serverState);
  const [shownConflict, setShownConflict] = useState(conflict);
  useLayoutEffect(() => {
    const refresh = () => {
      setState(serverState());
      setShownConflict(conflict);
    };
    addEventListener(serversChanged, refresh);
    addEventListener(noticeChanged, refresh);
    return () => {
      removeEventListener(serversChanged, refresh);
      removeEventListener(noticeChanged, refresh);
    };
  }, []);
  // The settings screen shows the same states next to its forms.
  if (route.name === "settings") return null;
  if (state.status === "unsaved")
    return (
      <div class="storage-notice" role="alert">
        接続先をこの端末に保存できませんでした。このタブを閉じたり再読み込みしたりすると、入力したトークンは消えます。
        <button type="button" onClick={() => setState(saveServers(state.servers, state.servers))}>
          保存を再試行
        </button>
      </div>
    );
  if (shownConflict)
    return (
      <div class="storage-notice" role="alert">
        接続先がほかのタブで変更されたため、入力したトークンは保存していません。表示を確かめてから、もう一度入力してください。
        <button
          type="button"
          onClick={() => {
            conflict = false;
            setShownConflict(false);
          }}
        >
          閉じる
        </button>
      </div>
    );
  return null;
}
