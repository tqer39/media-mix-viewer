import { href } from "../router";

/** For an address no screen answers to. address.ts has dropped it: it may have held a code. */
export function NotFound() {
  return (
    <main class="page">
      <h1>この URL の画面はありません</h1>
      <p>
        URL が途中で切れたか、変わった可能性があります。スマホをつなぐリンクだったときは、PC の QR
        コードをもう一度読み取ってください。
      </p>
      <a class="button" href={href({ name: "home" })}>
        ホームへ
      </a>
    </main>
  );
}
