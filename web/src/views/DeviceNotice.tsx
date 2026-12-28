import { useLayoutEffect, useState } from "preact/hooks";
import { deviceState, deviceStateChanged, roleName, setConnected } from "../deviceState";

/** What happened to this device's own connection. The screen below is rebuilt meanwhile. */
export function DeviceNotice() {
  const [{ stopped, connected }, setState] = useState(deviceState);
  useLayoutEffect(() => {
    const refresh = () => setState(deviceState());
    addEventListener(deviceStateChanged, refresh);
    refresh();
    return () => removeEventListener(deviceStateChanged, refresh);
  }, []);
  if (stopped)
    return (
      <div class="storage-notice" role="alert">
        端末ごとの接続が止まっています。サーバーの管理者に伝えてください。この端末の接続は消していません。直れば、そのまま使えます。
      </div>
    );
  if (connected)
    return (
      <div class="storage-notice" role="status">
        つながりました（{roleName(connected.role)}）。
        {connected.name && <>この端末は「{connected.name}」として登録されています。</>}
        <button type="button" onClick={() => setConnected(undefined)}>
          閉じる
        </button>
      </div>
    );
  return null;
}
