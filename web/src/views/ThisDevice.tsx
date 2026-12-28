import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { HttpClient } from "../api/http";
import type { OwnDevice } from "../api/types";
import { roleName, setConnected } from "../deviceState";
import { type Replaced, replaceConnection } from "../replaceConnection";
import type { ServerConfig } from "../servers";
import { NumberRequest } from "./NumberRequest";
import "./devices.css";

/** Tells the outcome above every screen: this one is rebuilt when the token changes. */
export function tellReplaced(outcome: Replaced | undefined) {
  if (outcome?.result === "done")
    setConnected({ role: "viewer", ...outcome.device, replaced: true });
  else if (outcome?.result === "refused" || outcome?.result === "changed")
    setConnected({ kept: outcome.result });
}

/** The connection of this device, and exchanging it for one of its own or with more rights. */
export function ThisDevice({ server, self }: { server: ServerConfig; self: OwnDevice }) {
  const [got, setGot] = useState<{ token: string; role: "viewer" | "admin" }>();
  const [busy, setBusy] = useState(false);
  const [said, say] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const alive = useRef(true);
  const own = self.id !== undefined;
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  useLayoutEffect(() => {
    if (got) heading.current?.focus();
  }, [got]);
  const drop = (token: string, text: string) => {
    setGot(undefined);
    say(text);
    // Unused it would end by itself after a while.
    void new HttpClient(server.baseUrl, token).leaveDevice().catch(() => {});
  };
  const present = `${own ? "" : "共用の、"}${roleName(self.role)}`;
  const replace = async (token: string) => {
    setBusy(true);
    const outcome = await replaceConnection(server, token);
    tellReplaced(outcome);
    if (!alive.current) return;
    setBusy(false);
    setGot(undefined);
    say(
      outcome.result === "later"
        ? "まだ替わっていません。今の接続のまま使えます。次にこの画面を開き直したときに、続きを行います。"
        : "",
    );
  };
  return (
    <section class="this-device" aria-labelledby="this-device-title">
      <h3 id="this-device-title">この端末</h3>
      <p>
        {own ? (
          <>
            「{self.name}」（{roleName(self.role)}）として登録されています。
          </>
        ) : (
          <>
            共用のトークン（{roleName(self.role)}
            ）でつながっています。この端末だけを取り消すことはできません。
          </>
        )}
      </p>
      {said && <p role="status">{said}</p>}
      {got ? (
        <div class="number-approve">
          <h3 ref={heading} tabIndex={-1}>
            この端末を{roleName(got.role)}に替えます
          </h3>
          <p>
            今の接続（{present}）と置き換わります。替わるまで、今の接続はそのまま使えます。
            {own && "前の接続は、10分ほどしてから一覧から消えます。"}
          </p>
          {self.role === "admin" && got.role === "viewer" && (
            <p class="notice">
              許可されたのは閲覧用です。替えると、この端末では管理ができなくなります。管理を続けるなら「今のまま使う」を押し、番号を出し直して「管理者用」で許可します。
            </p>
          )}
          <div class="actions">
            <button
              type="button"
              class="primary"
              disabled={busy}
              onClick={() => void replace(got.token)}
            >
              {busy ? "替えています…" : "替える"}
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => drop(got.token, "今の接続のまま使います。")}
            >
              今のまま使う
            </button>
          </div>
        </div>
      ) : (
        !(own && self.role === "admin") && (
          <>
            <p class="muted">
              {own
                ? "管理者用にするには、番号を出し、管理者の画面で「管理者用」を選んで許可します。"
                : "番号を出し、管理者の画面で許可すると、この端末だけを取り消せる接続に替えられます。"}
            </p>
            <NumberRequest
              label="番号を出して替える"
              onApproved={(token, role) => {
                say("");
                if (own && role === self.role)
                  drop(token, `許可されたのは${roleName(role)}です。${roleName(role)}のままです。`);
                else setGot({ token, role });
              }}
            />
          </>
        )
      )}
    </section>
  );
}
