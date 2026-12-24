import { HttpClient } from "../api/http";
import { href, navigate } from "../router";
import { clientFor, loadServers } from "../servers";
import { Groups } from "./Groups";
import "./tags.css";

export function Tags({ params = {} }: { params?: Record<string, string> }) {
  const servers = loadServers();
  const server = params.server ? servers.find((s) => s.id === params.server) : servers[0];
  const client = server && clientFor(server);
  const kind = params.kind === "collection" ? "collection" : "tag";
  const group = params.server ? (params.group ?? "") : "";
  const page = Number(params.page);
  const route = (id: string, n = 1) => ({
    name: "tags" as const,
    params: {
      server: server?.id ?? "",
      kind,
      ...(id ? { group: id } : {}),
      ...(n > 1 ? { page: String(n) } : {}),
    },
  });
  function change(id: string, n: number, replace = false) {
    const to = route(id, n);
    if (replace) {
      if (location.hash === href({ name: "tags", params })) location.replace(href(to));
    } else navigate(to);
  }
  return (
    <main class="page organized">
      <h1>整理した作品</h1>
      {servers.length > 1 && (
        <nav class="section-links" aria-label="接続先">
          {servers.map((s) => (
            <a
              key={s.id}
              href={href({ name: "tags", params: { server: s.id, kind } })}
              aria-current={server === s ? "page" : undefined}
            >
              {s.name}
            </a>
          ))}
        </nav>
      )}
      {!server ? (
        <p role="alert">
          接続先を読み込めません。<a href={href({ name: "settings" })}>設定</a>で確認してください。
        </p>
      ) : (
        <>
          <nav class="section-links" aria-label="分類">
            {(["tag", "collection"] as const).map((k) => (
              <a
                key={k}
                aria-current={kind === k ? "page" : undefined}
                href={href({ name: "tags", params: { server: server.id, kind: k } })}
              >
                {k === "tag" ? "タグ" : "コレクション"}
              </a>
            ))}
          </nav>
          <p class="muted">
            {kind === "tag"
              ? "タグで漫画・音声・動画をまとめて探せます。"
              : "コレクションは自分で選んだ漫画を好きな順番に並べたものです。条件に合う作品を自動で集めるには、ホームで絞り込んで「棚に保存」を使います。"}
          </p>
          {client instanceof HttpClient ? (
            <Groups
              key={JSON.stringify([server.id, kind])}
              client={client}
              serverId={server.id}
              browse={kind}
              selected={group}
              onSelect={(id, replace) => change(id, 1, replace)}
              list={{
                page: Number.isSafeInteger(page) && page > 0 && page <= 1000000 ? page : 1,
                size: 48,
                onPage: (n, replace) => change(group, n, replace),
              }}
            />
          ) : (
            <p class="muted">この接続先ではタグとコレクションを使えません。</p>
          )}
        </>
      )}
    </main>
  );
}
