import { render } from "preact";
import { useLayoutEffect, useMemo, useState } from "preact/hooks";

import { type Route, useRoute } from "./router";
import { contentKey, findServer, serversChanged } from "./servers";
import { leaveSettings, openSettings, takeReturn, useShortcut } from "./shortcuts";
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
  const page = useMemo(() => {
    // The first screen after settings takes the page Ctrl + , left from, for the same
    // endpoint and book only.
    if (route.name === "settings") return { current: undefined };
    const server = "serverId" in route ? findServer(route.serverId) : undefined;
    const back = takeReturn(
      route.name === "reader" && server ? contentKey(server, route.bookId) : null,
    );
    return { current: route.name === "reader" ? (back ?? route.page) : undefined };
  }, [route]);
  const [revision, setRevision] = useState(0);
  useShortcut("settings", () => {
    if (route.name === "settings") return;
    const server = route.name === "reader" ? findServer(route.serverId) : undefined;
    const key = route.name === "reader" && server ? contentKey(server, route.bookId) : null;
    openSettings(key && page.current !== undefined ? { key, page: page.current } : undefined);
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
