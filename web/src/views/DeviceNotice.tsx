import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { deviceState, deviceStateChanged, roleName, setConnected } from "../deviceState";
import { href } from "../router";
import { loadServers, serversChanged } from "../servers";

/** What happened to this device's own connection. The screen below is rebuilt meanwhile. */
export function DeviceNotice() {
  const [{ stopped, connected }, setState] = useState(deviceState);
  useLayoutEffect(() => {
    const refresh = () => setState(deviceState());
    addEventListener(deviceStateChanged, refresh);
    refresh();
    return () => removeEventListener(deviceStateChanged, refresh);
  }, []);
  const ended = connected && "ended" in connected ? connected : undefined;
  const text = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    if (!ended) return;
    // The list with the button just used goes away.
    text.current?.focus();
    const connectedAgain = () => {
      if (!loadServers().some((s) => s.token === ended.ended)) setConnected(undefined);
    };
    addEventListener(serversChanged, connectedAgain);
    return () => removeEventListener(serversChanged, connectedAgain);
  }, [ended]);
  if (stopped)
    return (
      <div class="storage-notice" role="alert">
        端末ごとの接続が止まっています。サーバーの管理者に伝えてください。この端末の接続は消していません。直れば、そのまま使えます。
      </div>
    );
  if (ended)
    return (
      <div class="storage-notice" role="status">
        <span ref={text} tabIndex={-1}>
          {ended.text}
        </span>
        <a href={href({ name: "home" })}>つなぎ直す</a>
        <button type="button" onClick={() => setConnected(undefined)}>
          閉じる
        </button>
      </div>
    );
  if (connected && !("ended" in connected))
    return (
      <div class="storage-notice" role="status">
        {"kept" in connected ? (
          connected.kept === "refused" ? (
            "この端末の接続は替わっていません。許可が切れたか、この端末に保存できませんでした。前の接続のまま使えます。"
          ) : (
            "この端末の接続は替わっていません。ほかのタブで接続が変わったため、そちらを残しました。"
          )
        ) : (
          <>
            {connected.replaced ? "この端末の接続を替えました" : "つながりました"}（
            {roleName(connected.role)}）。
            {connected.name && <>この端末は「{connected.name}」として登録されています。</>}
          </>
        )}
        <button type="button" onClick={() => setConnected(undefined)}>
          閉じる
        </button>
      </div>
    );
  return null;
}
