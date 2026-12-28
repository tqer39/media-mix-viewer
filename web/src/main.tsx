import { render } from "preact";
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import {
  enterPageFullscreen,
  exitFullscreen,
  fullscreenElement,
  pageFullscreenAvailable,
} from "./fullscreen";
import "./pairing"; // first: takes a one-time code out of the URL before anything is drawn
import { replaceHere, screenHash } from "./media";
import { watchConnection } from "./progress";
import { resumeReplacing } from "./replaceConnection";
import { guardLinks, href, parseRoute, type Route, useRoute } from "./router";
import { ActiveScreen } from "./screen";
import { contentKey, endpointTagOf, findServer, loadServers, serversChanged } from "./servers";
import { leaveSettings, openSettings, useShortcut } from "./shortcuts";
import { Dock } from "./views/Dock";
import { takeStart } from "./volumes";
import "./style.css";
import { applyLayout } from "./layout";
import { Admin } from "./views/Admin";
import { Book } from "./views/Book";
import { BulkGroups } from "./views/BulkGroups";
import { screenRetry, WorkServer } from "./views/common";
import { DeviceNotice } from "./views/DeviceNotice";
import { Home } from "./views/Home";
import { More } from "./views/More";
import { Nav } from "./views/Nav";
import { NotFound } from "./views/NotFound";
import { PairClaim } from "./views/PairClaim";
import { type CurrentPage, Reader } from "./views/Reader";
import { Series } from "./views/Series";
import { Settings } from "./views/Settings";
import { ShortcutHelp } from "./views/ShortcutHelp";
import { SpreadCheck } from "./views/SpreadCheck";
import { StorageNotice } from "./views/StorageNotice";
import { Tags } from "./views/Tags";
import { tellReplaced } from "./views/ThisDevice";
import "./address"; // after ./pairing: corrects the address before anything is drawn

function App(props: {
  route: Route;
  page: CurrentPage;
  opened: number;
  writePage: (page: number, at: string) => boolean;
}) {
  const { route, page } = props;
  switch (route.name) {
    case "settings":
      return null;
    case "manga":
      return <Home key="manga" shelf={false} params={route.params} />;
    case "tags":
      return <Tags params={route.params} />;
    case "admin":
      return (
        <Admin server={route.server} focus={route.focus} find={route.find} page={route.page} />
      );
    case "more":
      return <More />;
    case "pair":
      return <PairClaim />;
    case "series":
      return <Series serverId={route.serverId} seriesId={route.seriesId} />;
    case "book":
      return (
        <Book
          editPages={route.editPages}
          serverId={route.serverId}
          bookId={route.bookId}
          atPage={route.atPage}
        />
      );
    case "spreads":
      return <SpreadCheck serverId={route.serverId} bookId={route.bookId} page={route.page} />;
    case "reader":
      return (
        <WorkServer.Provider value={route.serverId}>
          <Reader
            key={props.opened}
            serverId={route.serverId}
            bookId={route.bookId}
            startAt={page.current}
            list={route.list}
            currentPage={page}
            writePage={props.writePage}
          />
        </WorkServer.Provider>
      );
    case "unknown":
      return <NotFound />;
    default:
      return <Home params={route.params} />;
  }
}

export function RoutedViews() {
  const route = useRoute();
  const settings = route.name === "settings";
  // Settings is shown over the reader it was opened from, which stays mounted but hidden
  // and inert (screen.ts). Coming back (Esc, Back) shows that same reader again, so its
  // page and state need no restoring. Other screens are left as usual and open again from
  // their URL (lists keep their scroll position, listing.ts). Any other route replaces it.
  const content = useRef<Route | undefined>(undefined);
  // The address of that screen. The reader writes its page there while it stays the same
  // reader; any other address opens a new one, also of the same book (Back, a bookmark).
  const address = useRef("");
  const opened = useRef(0);
  if (!settings && (!content.current || address.current !== href(route))) {
    content.current = route;
    address.current = href(route);
    opened.current++;
  }
  if (settings && content.current?.name !== "reader") content.current = undefined;
  const shown = content.current;
  const page = useMemo((): CurrentPage => {
    if (shown?.name !== "reader") return { current: undefined };
    // A volume change asks for its start page once (volumes.ts).
    const server = findServer(shown.serverId);
    const start = takeStart(server ? contentKey(server, shown.bookId) : null);
    // A page in the URL applies only on the endpoint it was chosen on (see endpointTag).
    // Any other tag may name the edition of the pages as well: the reader looks at it.
    const tag = shown.at === endpointTagOf(shown.serverId) ? undefined : shown.at;
    if (start) return { current: start.page, revisit: start.back, back: start.back, tag };
    return { current: shown.page, revisit: shown.page !== undefined, tag };
  }, [shown]);
  // False when the browser did not take it (it limits how often an address may change).
  const writePage = useCallback((n: number, at: string) => {
    const route = parseRoute(location.hash);
    // Settings, or another screen that is about to be drawn, has its own address.
    if (route.name !== "reader" || href(route) !== address.current) return true;
    const to = href({ ...route, page: n, at });
    if (to === address.current) return true;
    // Before it is announced: this is still the same reader.
    address.current = to;
    const written = replaceHere(to) && screenHash(location.hash) === to;
    if (!written) address.current = screenHash(location.hash);
    return written;
  }, []);
  const [revision, setRevision] = useState(0);
  useLayoutEffect(() => {
    const rebuild = () => setRevision((n) => n + 1);
    addEventListener(screenRetry, rebuild);
    return () => removeEventListener(screenRetry, rebuild);
  }, []);
  useShortcut("settings", () => {
    if (route.name !== "settings") openSettings();
  });
  // Set once the reader under settings is gone: Esc then no longer leads back to it, also
  // from an entry of settings below the list of audio and video.
  const dropped = useRef(false);
  if (!settings) dropped.current = false;
  useShortcut(
    "back",
    () => {
      if (dropped.current) location.hash = href({ name: "home" });
      else leaveSettings();
    },
    { enabled: settings },
  );
  // Mark only entries reached inside this app. Volume switches replace the
  // current entry, while Back from settings restores its original state.
  const previous = useRef<Route | undefined>(undefined);
  const canReturn = useRef(false);
  useLayoutEffect(() => {
    if (route.name === "reader") {
      if (history.state?.mmvReaderReturn === undefined) {
        const from = previous.current;
        const back = from?.name === "reader" ? canReturn.current : !!from;
        history.replaceState({ ...history.state, mmvReaderReturn: back }, "");
      }
      canReturn.current = history.state.mmvReaderReturn === true;
    }
    previous.current = route;
  }, [route]);
  useShortcut(
    "back",
    () => {
      if (route.name !== "reader") return false;
      if (canReturn.current) history.back();
      else location.replace(href({ ...route, name: "book" }));
    },
    { enabled: route.name === "reader", priority: -1 },
  );
  useShortcut("fullscreen", () => {
    if (fullscreenElement()) {
      void exitFullscreen();
      return;
    }
    if (route.name !== "reader" || !pageFullscreenAvailable()) return false;
    void enterPageFullscreen().catch(() => {});
  });
  useLayoutEffect(() => {
    // Pairing reports its own result, so saving the token must not rebuild it.
    if (!shown || shown.name === "admin" || shown.name === "pair") return;
    if (settings) {
      // An endpoint added, changed or removed in settings drops the hidden reader (it
      // saves only to its own endpoint, and only an unsaved page). Esc then goes home:
      // the same book ID on another server need not be the same book.
      const before = JSON.stringify(loadServers());
      const drop = () => {
        if (JSON.stringify(loadServers()) === before) return;
        content.current = undefined;
        dropped.current = true;
        history.replaceState(null, "");
        setRevision((n) => n + 1);
      };
      addEventListener(serversChanged, drop);
      return () => removeEventListener(serversChanged, drop);
    }
    // Home shows all servers. Other screens follow their endpoint.
    let active = "serverId" in shown ? findServer(shown.serverId) : undefined;
    const refresh = () => {
      if ("serverId" in shown) {
        const next = findServer(shown.serverId);
        if (active?.baseUrl === next?.baseUrl && active?.token === next?.token) return;
        // Keep the live page for credential changes, never across endpoints.
        if (shown.name === "reader") {
          const previousKey = active && contentKey(active, shown.bookId);
          if (!previousKey || !next || previousKey !== contentKey(next, shown.bookId)) {
            page.current = undefined;
            page.revisit = false;
            page.tag = undefined;
          }
        }
        active = next;
      }
      setRevision((n) => n + 1);
    };
    addEventListener(serversChanged, refresh);
    return () => removeEventListener(serversChanged, refresh);
  }, [shown, page, settings]);
  return (
    <>
      <Nav route={route} />
      <StorageNotice route={route} />
      <DeviceNotice />
      {shown && (
        <div style={{ display: settings ? "none" : "contents" }}>
          <ActiveScreen.Provider value={!settings}>
            <App
              key={revision}
              route={shown}
              page={page}
              opened={opened.current}
              writePage={writePage}
            />
          </ActiveScreen.Provider>
        </div>
      )}
      {route.name === "settings" && <Settings section={route.section} />}
      {/* The choice outlives its list, so its count is on every screen but the reader. */}
      <BulkGroups hidden={route.name === "reader"} route={route} />
    </>
  );
}
applyLayout();
guardLinks();
watchConnection();
void resumeReplacing().then(tellReplaced, () => {});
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
