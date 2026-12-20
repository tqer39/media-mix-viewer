import { useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import type { Person } from "../api/types";

type Frequency = Person["frequency"];
export function useFrequency(clients: HttpClient[], reload: () => void) {
  const [popular, setPopular] = useState(false);
  const [decay, setDecay] = useState(() => {
    try {
      return localStorage.getItem("frequency.decay") !== "off";
    } catch {
      return true;
    }
  });
  const [message, setMessage] = useState("");
  const score = (f: Frequency) => (f ? (decay ? f.recent : f.opens + f.pages / 10) : 0);
  const size = (f: Frequency) => {
    const n = score(f);
    return n >= 10 ? "1.45rem" : n >= 3 ? "1.28rem" : n >= 0.5 ? "1.12rem" : undefined;
  };
  async function clear() {
    if (
      !window.confirm(
        `対象の接続先（${clients.length}件）で、この利用者のタグ・メタ情報の参照記録をすべて消去しますか？ 読書位置は残ります。`,
      )
    )
      return;
    const results = await Promise.allSettled(clients.map((c) => c.clearFrequency()));
    setMessage(
      results.some((r) => r.status === "rejected")
        ? "消去できない接続先があります。"
        : "参照記録を消去しました。",
    );
    reload();
  }
  const [forgetting, setForgetting] = useState(false);
  async function forget(client: HttpClient, field: string, value: string, name: string) {
    if (!window.confirm(`「${name}」の参照記録を消去しますか？`)) return;
    try {
      await client.forgetFrequency(field, value);
      setMessage("参照記録を消去しました。");
      reload();
    } catch {
      setMessage("消去できませんでした。");
    }
  }
  const controls = (
    <div class="frequency-controls">
      <label>
        並び順{" "}
        <select
          value={popular ? "popular" : "default"}
          onChange={(e) => setPopular(e.currentTarget.value === "popular")}
        >
          <option value="default">標準</option>
          <option value="popular">よく使う順</option>
        </select>
      </label>
      <label>
        <input
          type="checkbox"
          checked={decay}
          onChange={(e) => {
            const on = e.currentTarget.checked;
            setDecay(on);
            try {
              localStorage.setItem("frequency.decay", on ? "on" : "off");
            } catch {
              /* Session only. */
            }
          }}
        />{" "}
        最近を重視（半減期30日）
      </label>
      <button type="button" aria-pressed={forgetting} onClick={() => setForgetting(!forgetting)}>
        {forgetting ? "個別消去を終了" : "個別消去"}
      </button>
      <button type="button" onClick={clear}>
        参照記録を全消去
      </button>
      {message && <span role="status">{message}</span>}
    </div>
  );
  return {
    rank: popular ? (decay ? ("recent" as const) : ("total" as const)) : undefined,
    controls,
    forgetting,
    forget,
    size,
    compare: (a: Frequency, b: Frequency) => (popular ? score(b) - score(a) : 0),
  };
}
export function ReadingCount({ value }: { value: Frequency }) {
  return value ? (
    <small class="reading-count">
      閲覧 {value.opens}回・{value.pages}ページ
    </small>
  ) : null;
}
