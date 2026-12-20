import { render } from "preact";
import { useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { href, type Route, useRoute } from "./router";
import { contentKey, findServer, serversChanged } from "./servers";
import { leaveSettings, openSettings, ShortcutScope, useShortcut } from "./shortcuts";
import { Dock } from "./views/Dock";
import "./style.css";
import { applyLayout } from "./layout";
import { Book } from "./views/Book";
import { Home } from "./views/Home";
import { Reader } from "./views/Reader";
import { Series } from "./views/Series";
import { Settings } from "./views/Settings";
import { ShortcutHelp } from "./views/ShortcutHelp";
import { SpreadCheck } from "./views/SpreadCheck";

function App({ route, page }: { route: Route; page: { current: number | undefined } }) {
  switch (route.name) {
    case "settings":
      return null;
    case "series":
      return <Series serverId={route.serverId} seriesId={route.seriesId} />;
    case "book":
      return <Book serverId={route.serverId} bookId={route.bookId} />;
    case "spreads":
      return <SpreadCheck serverId={route.serverId} bookId={route.bookId} />;
    case "reader":
      return (
        <Reader
          key={JSON.stringify([route.serverId, route.bookId, route.page ?? null])}
          serverId={route.serverId}
          bookId={route.bookId}
          startAt={page.current}
          currentPage={page}
        />
      );
    default:
      return <Home params={route.params} />;
  }
}

function RoutedViews() {
  const route = useRoute();
  const settings = route.name === "settings";
  // Settings is shown over the screen it was opened from, which stays mounted but hidden.
  // Coming back (Esc, Back) shows that same screen again: the reader keeps its page and
  // state, so nothing is restored or saved on the way back. Any other route replaces it.
  const content = useRef<Route | undefined>(undefined);
  if (!settings && (!content.current || href(content.current) !== href(route)))
    content.current = route;
  const shown = content.current;
  const page = useMemo(
    () => ({ current: shown?.name === "reader" ? shown.page : undefined }),
    [shown],
  );
  const [revision, setRevision] = useState(0);
  useShortcut("settings", () => {
    if (route.name !== "settings") openSettings();
  });
  useShortcut("back", leaveSettings, { enabled: route.name === "settings" });
  useLayoutEffect(() => {
    // Settings refreshes its own forms. The screen under it follows endpoint changes made
    // there, as it does on its own. Home shows all servers.
    if (!shown) return;
    let active = "serverId" in shown ? findServer(shown.serverId) : undefined;
    const refresh = () => {
      if ("serverId" in shown) {
        const next = findServer(shown.serverId);
        if (active?.baseUrl === next?.baseUrl && active?.token === next?.token) return;
        // Keep the live page for credential changes, never across endpoints.
        if (shown.name === "reader") {
          const previousKey = active && contentKey(active, shown.bookId);
          if (!previousKey || !next || previousKey !== contentKey(next, shown.bookId))
            page.current = undefined;
        }
        active = next;
      }
      setRevision((n) => n + 1);
    };
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, [shown, page]);
  return (
    <>
      {shown && (
        <div style={{ display: settings ? "none" : "contents" }}>
          <ShortcutScope.Provider value={!settings}>
            <App key={revision} route={shown} page={page} />
          </ShortcutScope.Provider>
        </div>
      )}
      {settings && <Settings />}
    </>
  );
}
applyLayout();
const root = document.getElementById("app");
if (root)
  render(
    <>
      <RoutedViews />
      <Dock />
      <ShortcutHelp />
    </>,
    root,
  );
