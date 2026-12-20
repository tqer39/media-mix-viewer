import { render } from "preact";
import { useLayoutEffect, useMemo, useState } from "preact/hooks";

import { guardLinks, type Route, useRoute } from "./router";
import { contentKey, findServer, readerStart, serversChanged } from "./servers";
import { Dock } from "./views/Dock";
import "./style.css";
import { applyLayout } from "./layout";
import { Admin } from "./views/Admin";
import { Book } from "./views/Book";
import { Home } from "./views/Home";
import { More } from "./views/More";
import { Nav } from "./views/Nav";
import { Reader } from "./views/Reader";
import { Series } from "./views/Series";
import { Settings } from "./views/Settings";
import { SpreadCheck } from "./views/SpreadCheck";
import { StorageNotice } from "./views/StorageNotice";
import { Tags } from "./views/Tags";

function App({ route, page }: { route: Route; page: { current: number | undefined } }) {
  switch (route.name) {
    case "settings":
      return <Settings />;
    case "manga":
      return <Home key="manga" shelf={false} params={route.params} />;
    case "tags":
      return <Tags />;
    case "admin":
      return <Admin server={route.server} focus={route.focus} />;
    case "more":
      return <More />;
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

export function RoutedViews() {
  const route = useRoute();
  const page = useMemo(
    () => ({ current: route.name === "reader" ? readerStart(route) : undefined }),
    [route],
  );
  const [revision, setRevision] = useState(0);
  useLayoutEffect(() => {
    // Settings and administration refresh each connection on their own, so an
    // upload in progress on one connection survives edits to another.
    if (route.name === "settings" || route.name === "admin") return;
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
  return (
    <>
      <Nav route={route} />
      <StorageNotice route={route} />
      <App key={revision} route={route} page={page} />
    </>
  );
}
applyLayout();
guardLinks();
const root = document.getElementById("app");
if (root)
  render(
    <>
      <RoutedViews />
      <Dock />
    </>,
    root,
  );
