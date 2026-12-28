import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { HttpClient } from "../api/http";
import { ApiError, type NumberFound } from "../api/types";
import { roleName } from "../deviceState";
import { spaced } from "./NumberRequest";
import "./devices.css";

/** The digits of what was typed, also full-width ones and with a space between. */
export const digits = (text: string) => text.normalize("NFKC").replace(/\D/g, "");

const GONE = "この番号は使えなくなりました。新しい端末で番号を出し直して、もう一度入れてください。";
function approveError(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 401 || error.status === 403)
      return "この端末では許可できません。管理者の接続が切れていないかを確かめてください。";
    if (error.status === 429)
      return "つなげる端末がいっぱいです。使わない端末を「つないだ端末」で取り消してください。";
    if (error.status === 503)
      return "サーバーの端末の一覧に書けませんでした。つないでいません。サーバーを確かめてから、もう一度押してください。";
    return `うまくいきませんでした（HTTP ${error.status}）。`;
  }
  return "サーバーと通信できませんでした。「つないだ端末」に出ていなければ、もう一度押してください。";
}

const ago = (seconds: number) =>
  seconds < 60 ? `${seconds}秒前` : `${Math.floor(seconds / 60)}分前`;

type Step =
  | { name: "enter" }
  | { name: "ask" | "admin"; number: string; found: NumberFound }
  | { name: "done"; text: string };

/** The administrator's side: type the number, look at the device, allow it. */
export function ApproveNumber({
  client,
  onConnected,
}: {
  client: HttpClient;
  onConnected: () => void;
}) {
  const [number, setNumber] = useState("");
  const [step, setStep] = useState<Step>({ name: "enter" });
  const [name, setName] = useState("");
  const [role, setRole] = useState<"viewer" | "admin">("viewer");
  const [busy, setBusy] = useState(false);
  const [failure, fail] = useState("");
  const alive = useRef(true);
  const focus = useRef<HTMLElement>(null);
  const moved = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  // The control just used is gone. Not at first, when the settings open.
  useLayoutEffect(() => {
    if (moved.current) focus.current?.focus();
  }, [step.name]);
  /** Every way to a step starts with the viewer: an administrator is always chosen anew. */
  const go = (next: Step) => {
    moved.current = true;
    if (next.name !== "admin") setRole("viewer");
    setStep(next);
  };
  const run = async (work: () => Promise<Step>) => {
    if (busy) return;
    setBusy(true);
    fail("");
    try {
      const next = await work();
      if (alive.current) go(next);
    } catch (error) {
      if (!alive.current) return;
      if (error instanceof ApiError && error.status === 409) {
        go({ name: "enter" });
        fail(GONE);
      } else fail(approveError(error));
    } finally {
      if (alive.current) setBusy(false);
    }
  };
  const error = failure && (
    <p class="error" role="alert">
      {failure}
    </p>
  );
  if (step.name === "enter" || step.name === "done")
    return (
      <form
        class="number-approve"
        onSubmit={(e) => {
          e.preventDefault();
          const wanted = digits(number);
          if (wanted.length !== 6) {
            fail(`番号は6桁です。${wanted.length}桁入っています。`);
            return;
          }
          void run(async () => {
            const found = await client.lookupNumber(wanted);
            if (!found) {
              fail(
                "この番号の端末は見つかりません。番号を確かめるか、新しい端末で出し直してください。",
              );
              return step.name === "done" ? { name: "enter" } : step;
            }
            setName(found.name);
            setNumber("");
            return { name: "ask", number: wanted, found };
          });
        }}
      >
        {step.name === "done" && <p role="status">{step.text}</p>}
        <label>
          新しい端末に出ている番号
          <input
            class="number"
            ref={(el) => {
              focus.current = el;
            }}
            inputMode="numeric"
            autoComplete="off"
            placeholder="000 000"
            value={number}
            onInput={(e) => {
              setNumber(e.currentTarget.value);
              fail("");
            }}
          />
        </label>
        {error}
        <div class="actions">
          <button type="submit" class="primary" disabled={busy || !digits(number)}>
            確かめる
          </button>
        </div>
      </form>
    );
  const { found } = step;
  const approve = (as: "viewer" | "admin") =>
    void run(async () => {
      const added = await client.approveNumber(found.id, { number: step.number, name, role: as });
      onConnected();
      return {
        name: "done",
        text: `「${added.name}」を許可しました（${roleName(added.role)}）。新しい端末の画面が替わるのを確かめてください。`,
      };
    });
  if (step.name === "admin")
    return (
      <section class="number-approve" aria-labelledby="approve-title">
        <h3
          id="approve-title"
          tabIndex={-1}
          ref={(el) => {
            focus.current = el;
          }}
        >
          管理者としてつなぎますか
        </h3>
        <dl>
          <dt>端末</dt>
          <dd>{name.trim() || found.name}</dd>
          <dt>番号</dt>
          <dd>{spaced(step.number)}</dd>
        </dl>
        <p>この端末で、次のことができるようになります。</p>
        <ul>
          <li>作品を隠す、削除する</li>
          <li>作品の情報を直す</li>
          <li>ほかの端末をつなぐ、取り消す</li>
        </ul>
        {error}
        <div class="actions">
          <button
            type="button"
            class="primary"
            disabled={busy}
            onClick={() => {
              fail("");
              go({ ...step, name: "ask" });
            }}
          >
            戻る
          </button>
          <button type="button" class="danger" disabled={busy} onClick={() => approve("admin")}>
            管理者としてつなぐ
          </button>
        </div>
      </section>
    );
  return (
    <section class="number-approve" aria-labelledby="approve-title">
      <h3
        id="approve-title"
        tabIndex={-1}
        ref={(el) => {
          focus.current = el;
        }}
      >
        この端末をつなぎますか
      </h3>
      <p class="notice">
        いま手元の端末に <strong>{spaced(step.number)}</strong>{" "}
        と出ていますか。ほかの人から頼まれた番号なら、許可しないでください。
      </p>
      <dl>
        <dt>端末の自称</dt>
        <dd>{found.name}</dd>
        <dt>申し込み</dt>
        <dd>{ago(found.age)}</dd>
      </dl>
      <label>
        名前
        <input maxLength={40} value={name} onInput={(e) => setName(e.currentTarget.value)} />
      </label>
      <fieldset>
        <legend>渡す権限</legend>
        {(["viewer", "admin"] as const).map((r) => (
          <label key={r} class="pick">
            <input type="radio" name="role" checked={role === r} onChange={() => setRole(r)} />
            {r === "viewer" ? "閲覧用" : "管理者用（次の画面で確かめます）"}
          </label>
        ))}
      </fieldset>
      {error}
      <div class="actions">
        <button
          type="button"
          class="primary"
          disabled={busy}
          onClick={() => (role === "admin" ? go({ ...step, name: "admin" }) : approve("viewer"))}
        >
          {role === "admin" ? "次へ" : "許可する"}
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            void run(async () => {
              await client.denyNumber(found.id);
              return { name: "done", text: "断りました。その端末はつながりません。" };
            })
          }
        >
          断る
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            fail("");
            go({ name: "enter" });
          }}
        >
          番号を打ち直す
        </button>
      </div>
    </section>
  );
}
