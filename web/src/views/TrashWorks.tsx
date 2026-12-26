// The deleted works of one connection.
import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type TrashList, type TrashOperation } from "../api/types";
import { carryOut, fileSize, outcome, turnedDown } from "../trash";
import { AwayWorks } from "./AwayWorks";

/** The server's limit for one operation (library.MaxTrashBatch). */
const MAX = 100;

export function TrashWorks(props: {
  client: HttpClient;
  serverId: string;
  find: string;
  page: number;
}) {
  const { client } = props;
  const [now, setNow] = useState<Omit<TrashList, "items">>();
  const other = now?.state === "other" && now.canRestore;
  return (
    <AwayWorks
      {...props}
      focus="trash"
      title="ゴミ箱"
      did="削除した"
      source={client}
      why={turnedDown}
      stopped={now?.canRestore === false}
      load={async (find, window) => {
        const { items, ...rest } = await client.listTrash(find, window);
        setNow(rest);
        return {
          total: rest.total,
          items: items.map((b) => ({
            key: b.number,
            title: b.title || "題名が分からない本",
            detail: [b.seriesTitle, fileSize(b.size)].filter(Boolean).join(" · "),
            at: b.movedAt,
            batch: b.batch,
            batchBooks: b.batchBooks,
            problem: b.reason,
          })),
        };
      }}
      restore={async (which, tell) => {
        const chunks: ({ batch: string } | { numbers: string[] })[] = [];
        if ("batch" in which) chunks.push(which);
        else
          for (let i = 0; i < which.keys.length; i += MAX)
            chunks.push({ numbers: which.keys.slice(i, i + MAX) });
        let sum: TrashOperation | undefined;
        try {
          for (const chunk of chunks) {
            const op = await carryOut(
              client,
              () => client.restoreTrash(chunk),
              tell,
              () => true,
            );
            sum = {
              ...op,
              total: op.total + (sum?.total ?? 0),
              done: op.done + (sum?.done ?? 0),
              failed: [...(sum?.failed ?? []), ...op.failed],
            };
            if (op.stopped) break;
          }
        } catch (e) {
          const before = sum && sum.done > 0 ? outcome(sum) : "";
          if (e instanceof ApiError && e.code === "gone")
            return { text: before || "もうゴミ箱にはありません。" };
          const why =
            turnedDown(e) ?? "戻せたか分かりません。通信状態を確認して、もう一度確かめてください。";
          return { text: `${before}${why}`, failed: true };
        }
        if (!sum) return { text: "" };
        return { text: outcome(sum), failed: sum.done < sum.total };
      }}
    >
      <p class="muted">
        ここにある作品のファイルは、ゴミ箱にあります。戻すと、読書の位置やタグも元どおりになります。まだ自動では消えません。空き容量も増えません。
      </p>
      {now && !now.canRestore && (
        <p class="notice" role="status">
          {now.checkedAt
            ? `${new Date(now.checkedAt).toLocaleString()} 時点の一覧です。`
            : "ゴミ箱の中を、まだ確かめられていません。"}
          移動係が答えないため、今は戻せません。
        </p>
      )}
      {other && (
        <p class="notice">
          このゴミ箱は、別の DB が使っています。戻すと、本物の置き場に本が戻ります。
        </p>
      )}
      {now?.canRestore && (
        <p class="muted">
          ゴミ箱に {now.inTrash.toLocaleString()} 冊あります（{now.totalLimit.toLocaleString()}{" "}
          冊まで）。
        </p>
      )}
    </AwayWorks>
  );
}
