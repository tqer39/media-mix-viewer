import { render } from "preact";
import { useRoute } from "./router";
import { Dock } from "./views/Dock";
import "./style.css";
import { Book } from "./views/Book";
import { Home } from "./views/Home";
import { Reader } from "./views/Reader";
import { Series } from "./views/Series";
import { Settings } from "./views/Settings";
import { SpreadCheck } from "./views/SpreadCheck";

function App() {
  const route = useRoute();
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
      return <Reader serverId={route.serverId} bookId={route.bookId} startAt={route.page} />;
    default:
      return <Home />;
  }
}

const root = document.getElementById("app");
if (root)
  render(
    <>
      <App />
      <Dock />
    </>,
    root,
  );
