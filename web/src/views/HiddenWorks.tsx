// The works hidden on one connection.
import type { HttpClient } from "../api/http";
import { AwayWorks } from "./AwayWorks";
import { refused } from "./HideWorks";

export function HiddenWorks(props: {
  client: HttpClient;
  serverId: string;
  find: string;
  page: number;
}) {
  const { client } = props;
  return (
    <AwayWorks
      {...props}
      focus="hidden"
      title="隠した作品"
      did="隠した"
      source={client}
      why={refused}
      load={async (find, window) => {
        const { items, ...rest } = await client.listHidden(find, window);
        return {
          ...rest,
          items: items.map((b) => ({
            key: b.id,
            title: b.title,
            detail: `${b.seriesTitle} · ${b.mountName}`,
            at: b.hiddenAt,
            batch: b.batch,
            batchBooks: b.batchBooks,
          })),
        };
      }}
      restore={async (which) => {
        try {
          const count = await client.restoreHidden("keys" in which ? { books: which.keys } : which);
          return {
            text: count > 0 ? `${count.toLocaleString()} 冊を戻しました。` : "もう戻っています。",
          };
        } catch (e) {
          return {
            text:
              refused(e) ?? "戻せたか分かりません。通信状態を確認して、もう一度押してください。",
            failed: true,
          };
        }
      }}
    >
      <p class="muted">
        ここにある作品は、管理者にも、ほかの画面では見えません。戻すと、読書の位置やタグも元どおりになります。
      </p>
    </AwayWorks>
  );
}
