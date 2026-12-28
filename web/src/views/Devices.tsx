import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import { ApiError, type Device, type DeviceList, type OwnDevice } from "../api/types";
import { secureConnection } from "../connection";
import { roleName, setConnected } from "../deviceState";
import { ownServer } from "../pairing";
import { clientFor, type ServerConfig } from "../servers";
import "./devices.css";

export type DeviceAccess = {
  server: ServerConfig;
  client: HttpClient;
  list: DeviceList;
  reload: () => void;
};

/**
 * What this device may do with devices at the server of this page. `access` is for an
 * administrator at an address where they can be managed. `self` is there for everybody
 * who could ask for another connection. Neither is on servers without the setting.
 */
export function useDevices(servers: ServerConfig[]): {
  access?: DeviceAccess;
  self?: { server: ServerConfig; device: OwnDevice };
} {
  const own = ownServer(servers);
  const key = own?.token && secureConnection(own.baseUrl) ? `${own.id}\n${own.token}` : "";
  const [got, setGot] = useState<{ key: string; list: DeviceList }>();
  const [self, setSelf] = useState<{ key: string; device: OwnDevice }>();
  const [turn, setTurn] = useState(0);
  const reload = useCallback(() => setTurn((n) => n + 1), []);
  useEffect(() => {
    const client = key && own ? clientFor(own) : undefined;
    if (!(client instanceof HttpClient)) return;
    let live = true;
    client
      .devices()
      .then(
        (list) => {
          if (!live) return;
          const good = Array.isArray(list?.devices);
          setGot(good ? { key, list } : undefined);
          const mine = list?.devices?.find?.((d) => d.id === list.self);
          setSelf(good && !list.stopped ? { key, device: mine ?? { role: "admin" } } : undefined);
        },
        async (error: unknown) => {
          // What was shown stays when only the connection failed.
          if (!live || !(error instanceof ApiError)) return;
          setGot(undefined);
          setSelf(undefined);
          // Refused by a server that knows the question: a viewer, or another address.
          if (error.status !== 403) return;
          const numbers = await client.numbersAvailable();
          if (!numbers?.available) return;
          const device = await client.ownDevice();
          if (live && device?.role) setSelf({ key, device });
        },
      )
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [key, turn]);
  const client = own && clientFor(own);
  if (!own || !key || !(client instanceof HttpClient)) return {};
  return {
    ...(got?.key === key ? { access: { server: own, client, list: got.list, reload } } : {}),
    ...(self?.key === key ? { self: { server: own, device: self.device } } : {}),
  };
}

const DAY = 24 * 60 * 60 * 1000;
export function day(seconds: number, now = new Date()) {
  const date = new Date(seconds * 1000);
  const start = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((start(now) - start(date)) / DAY);
  if (days <= 0) return "今日";
  if (days === 1) return "昨日";
  const text = `${date.getMonth() + 1}月${date.getDate()}日`;
  return date.getFullYear() === now.getFullYear() ? text : `${date.getFullYear()}年${text}`;
}

/** The devices below this one that are in use, however far down. */
export function below(list: Device[], id: string) {
  const byId = new Map(list.map((d) => [d.id, d]));
  return list.filter((d) => {
    if (d.retired) return false;
    for (let p = d.parent, n = 0; p && n <= list.length; p = byId.get(p)?.parent, n++)
      if (p === id) return true;
    return false;
  });
}

function revokeError(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 404) return "この端末は、もう一覧にありません。";
    if (error.status === 401 || error.status === 403)
      return "この端末では取り消せません。管理者の接続が切れていないかを確かめてください。";
    if (error.status === 503)
      return "取り消せませんでした。サーバーの端末の一覧に書けません。端末は、まだつながります。";
    return `取り消せませんでした（HTTP ${error.status}）。`;
  }
  return "取り消せたかどうかを確かめられません。通信を確認し、一覧を見直してください。";
}

function Names({ devices, self }: { devices: Device[]; self?: string }) {
  return (
    <ul class="devices">
      {devices.map((d) => (
        <li key={d.id}>
          <div>
            {d.name} {d.id === self && <span class="device-tag">この端末</span>}
            <small>{roleName(d.role)}</small>
          </div>
        </li>
      ))}
    </ul>
  );
}

function Revoke(props: {
  access: DeviceAccess;
  device: Device;
  onClose: (result?: { cut: Device[]; kept: Device[] }) => void;
}) {
  const { access, device } = props;
  const { devices, self } = access.list;
  const [reason, setReason] = useState<"lost" | "retired">("lost");
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const alive = useRef(true);
  useLayoutEffect(() => {
    alive.current = true;
    heading.current?.focus();
    return () => {
      alive.current = false;
    };
  }, []);
  const others = below(devices, device.id);
  const choice = others.length > 0 && !device.retired;
  const cut = [...(device.retired ? [] : [device]), ...(reason === "lost" ? others : [])];
  const kept = reason === "lost" ? [] : others;
  const ownToo = cut.some((d) => d.id === self);
  const revoke = async () => {
    setBusy(true);
    fail("");
    try {
      const result = await access.client.revokeDevice(device.id, reason);
      if (alive.current) props.onClose(result);
    } catch (error) {
      if (!alive.current) return;
      setBusy(false);
      fail(revokeError(error));
    }
  };
  return (
    <section class="revoke" aria-labelledby="revoke-title">
      <h3 id="revoke-title" ref={heading} tabIndex={-1}>
        {device.retired
          ? `${device.name} が足した端末も切りますか`
          : `${device.name} を取り消しますか`}
      </h3>
      {choice && (
        <>
          <fieldset>
            <legend>理由</legend>
            <label class="pick">
              <input
                type="radio"
                name="reason"
                checked={reason === "lost"}
                onChange={() => setReason("lost")}
              />
              なくした端末（この端末でつないだ端末も全部切る）
            </label>
            <label class="pick">
              <input
                type="radio"
                name="reason"
                checked={reason === "retired"}
                onChange={() => setReason("retired")}
              />
              使わなくなった端末（この端末だけ切る）
            </label>
          </fieldset>
          <p class="muted">迷ったら「なくした端末」を選んでください。</p>
        </>
      )}
      {ownToo && (
        <p class="notice">
          <strong>今使っているこの端末も切れます。</strong>
          続けるには、もう一度つなぎ直しが要ります。
          {choice &&
            device.id !== self &&
            "買い替えただけなら「使わなくなった端末」を選んでください。"}
        </p>
      )}
      <p>切れる端末（{cut.length}台）</p>
      <Names devices={cut} self={self} />
      {kept.length > 0 && (
        <>
          <p>残る端末（{kept.length}台）</p>
          <Names devices={kept} self={self} />
          <p class="muted">後でなくしたとわかったら、一覧の「使わなくなった端末」から切れます。</p>
        </>
      )}
      {failure && (
        <p class="error" role="alert">
          {failure}
        </p>
      )}
      <div class="actions">
        <button type="button" class="primary" disabled={busy} onClick={() => props.onClose()}>
          やめる
        </button>
        <button type="button" class="danger" disabled={busy} onClick={() => void revoke()}>
          {cut.length}台を取り消す
        </button>
      </div>
    </section>
  );
}

const names = (devices: Device[]) => devices.map((d) => `「${d.name}」`).join("");

/** 「つないだ端末」: the devices with a token of their own. */
export function Devices({ access }: { access: DeviceAccess }) {
  const { devices, self, stopped } = access.list;
  const [chosen, choose] = useState<string>();
  const [result, setResult] = useState("");
  const status = useRef<HTMLParagraphElement>(null);
  const device = devices.find((d) => d.id === chosen);
  const parent = (d: Device) => {
    if (!d.parent) return "共用の管理者";
    const p = devices.find((o) => o.id === d.parent);
    return p ? `${p.name}${p.retired ? "（使わなくなった端末）" : ""}` : "不明";
  };
  const close = (done?: { cut: Device[]; kept: Device[] }) => {
    choose(undefined);
    if (!done) return;
    // What the server has done, which may be more than what was shown before.
    const text = `${done.cut.length}台を取り消しました: ${names(done.cut)}。${
      done.kept.length ? `残した端末: ${names(done.kept)}。` : ""
    }`;
    if (done.cut.some((d) => d.id === self)) {
      // This list goes away with the connection.
      setConnected({
        ended: access.server.token,
        text: `${text}この端末の接続も切れました。使うには、もう一度つないでください。`,
      });
    } else setResult(text);
    access.reload();
  };
  useLayoutEffect(() => {
    if (result) status.current?.focus();
  }, [result]);
  const active = devices.filter((d) => !d.retired);
  const retired = devices.filter((d) => d.retired);
  return (
    <section aria-labelledby="devices-title">
      <h2 id="devices-title">つないだ端末</h2>
      {result && (
        <p role="status" ref={status} tabIndex={-1}>
          {result}
        </p>
      )}
      {stopped ? (
        <p class="notice">
          端末ごとの接続が止まっています。共用のトークンの端末だけがつながります。理由: {stopped}
        </p>
      ) : device ? (
        <Revoke access={access} device={device} onClose={close} />
      ) : (
        <>
          <ul class="devices">
            {active.map((d) => (
              <li key={d.id}>
                <div>
                  {d.name} {d.id === self && <span class="device-tag">この端末</span>}
                  {d.role === "admin" &&
                    d.id !== self &&
                    Date.now() - d.created * 1000 < 7 * DAY && (
                      <span class="device-tag">新しい管理者</span>
                    )}
                  <small>
                    {roleName(d.role)}・{day(d.created)}に追加・
                    {d.lastUsed ? `${day(d.lastUsed)}使用` : "まだ使っていません"}・足した人:{" "}
                    {parent(d)}
                  </small>
                </div>
                <button
                  type="button"
                  aria-label={`${d.name} を取り消す`}
                  onClick={() => {
                    setResult("");
                    choose(d.id);
                  }}
                >
                  取り消す
                </button>
              </li>
            ))}
            <li>
              <div>
                共用のトークンの端末<small>ここでは取り消せません</small>
              </div>
            </li>
          </ul>
          {retired.length > 0 && (
            <>
              <h3>使わなくなった端末</h3>
              <ul class="devices">
                {retired.map((d) => (
                  <li key={d.id}>
                    <div>
                      {d.name}
                      <small>
                        {day(d.retired ?? 0)}まで・もう入れません・つながっている、足した端末:{" "}
                        {below(devices, d.id).length}台
                      </small>
                    </div>
                    <button
                      type="button"
                      aria-label={`${d.name} が足した端末も切る`}
                      onClick={() => {
                        setResult("");
                        choose(d.id);
                      }}
                    >
                      足した端末も切る
                    </button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </>
      )}
    </section>
  );
}
