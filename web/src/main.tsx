import { render } from "preact";
import { useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { href, type Route, useRoute } from "./router";
import { contentKey, findServer, serversChanged } from "./servers";
import { leaveSettings, openSettings, useShortcut } from "./shortcuts";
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
      return <Settings />;
    case "series":
      return <Series serverId={route.serverId} seriesId={route.seriesId} />;
    case "book":
      return <Book serverId={route.serverId} bookId={route.bookId} />;
    case "spreads":
      return <SpreadCheck serverId={route.serverId} bookId={route.bookId} />;
    case "reader":
      return (
        <Reader
          key={JSON.stringify([route.serverId, route.bookId])}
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
  const previous = useRef<Route | undefined>(undefined);
  // Coming back from settings (Esc or the browser's Back), the reader opens at the newest
  // saved position, never at a page carried over or written in the URL. Settings may have
  // changed the endpoint, and another tab may have read further in the meantime.
  const fromSettings = previous.current?.name === "settings";
  const page = useMemo(
    () => ({ current: route.name === "reader" && !fromSettings ? route.page : undefined }),
    [route],
  );
  useLayoutEffect(() => {
    previous.current = route;
    // Drop the page from the URL too, so a reload resumes from the saved position.
    if (fromSettings && route.name === "reader" && route.page !== undefined)
      history.replaceState(history.state, "", href({ ...route, page: undefined }));
  }, [route]);
  const [revision, setRevision] = useState(0);
  useShortcut("settings", () => {
    if (route.name !== "settings") openSettings();
  });
  useShortcut("back", leaveSettings, { enabled: route.name === "settings" });
  useLayoutEffect(() => {
    // Settings refreshes its individual forms. Home shows all servers.
    if (route.name === "settings") return;
    let active = "serverId" in route ? findServer(route.serverId) : undefined;
    const refresh = () => {
      if ("serverId" in route) {
        const next = findServer(route.serverId);
        if (active?.baseUrl === next?.baseUrl && active?.token === next?.token) return;
        // Keep the live page for credential changes, never across endpoints.
        if (route.name === "reader") {
          const previousKey = active && contentKey(active, route.bookId);
          if (!previousKey || !next || previousKey !== contentKey(next, route.bookId))
            page.current = undefined;
        }
        active = next;
      }
      setRevision((n) => n + 1);
    };
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, [route, page]);
  return <App key={revision} route={route} page={page} />;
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
