import { href } from "../router";
import { useAdminHidden } from "./adminMenu";

/** Narrow screens keep administration and settings one tap away from the menu. */
export function More() {
  return (
    <main class="page">
      <h1>その他</h1>
      <ul class="more-list">
        {!useAdminHidden() && (
          <li>
            <a href={href({ name: "admin" })}>
              <strong>管理</strong>
              <span>置き場・走査と進捗・取り込み</span>
            </a>
          </li>
        )}
        <li>
          <a href={href({ name: "settings" })}>
            <strong>設定</strong>
            <span>接続先とトークン・再生</span>
          </a>
        </li>
      </ul>
    </main>
  );
}
