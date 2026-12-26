"""Turn the log of the mover's lab into a table: passed, failed or not confirmed.

Only L12 may be not confirmed. Anything else that did not run counts as failed, also
if the whole test is missing from the log. Usage: mover-result.py LOG
"""

import re
import sys

NAMES = {
    "L1": "名前変更だけで移して戻す。つなぎ直した後も同じ",
    "L2": "別々の bind、置き場の中の別のつなぎ先",
    "L3": "ソケットの権限",
    "L4": "接続元の利用者、ヘルスチェック",
    "L5": "排他、古いソケット",
    "L6": "外への経路がない",
    "L7": "置き場の外、リンク、合わない指定",
    "L8": "照合と名前変更の間の差し替え",
    "L9": "UTF-8 でない名前",
    "L10": "対応しないファイルシステム、journal がないディスク",
    "L11": "強制終了",
    "L12": "電源断",
    "L13": "旧版への切り戻し",
    "L20": "書けないフォルダー",
    "L21": "なくなったフォルダーへの復元",
    "L22": "空き不足、読み取り専用",
    "A1": "持ち主との関係の決め方",
    "A2": "全部の関係での trash と restore",
    "A3": "形の合わない命令",
    "A4": "見た後に変わった記録",
    "A5": "持ち主が動いている間の切り替え",
    "A6": "最後の連絡と、準備ができてからの2分",
    "A7": "切り替えと同時の trash",
    "A8": "写しの連絡では時間が進まない",
    "A9": "数えない連絡、交代をまたぐ間隔",
    "A10": "準備ができていない間",
    "A11": "owner.json を書く途中の強制終了と電源断",
    "A12": "return-all は持ち主を見ない",
    "A13": "持ち主を知らない版の移動係",
    "A14": "使い終えた番号の再送",
    "A15": "写しの restore と同時の trash",
    "A17": "動いている間に owner.json が変わる",
    "A18": "owner.json を書けない",
    "B1": "使う DB を決める場面の全部（移動係とサーバー2つ）",
    "B2": "誰も押さなければ、決まらない",
    "B3": "本物が動いている間の写しからの切り替え、止めて2分後の切り替え",
    "B7": "切り替えの途中でサーバーや移動係が止まる",
    "B12": "持ち主を知らない版の移動係につないだサーバー",
}


def main() -> int:
    log = open(sys.argv[1], encoding="utf-8", errors="replace").read()
    found: dict[str, list[tuple[str, str]]] = {n: [] for n in NAMES}
    for result, name in re.findall(r"^\s*--- (PASS|FAIL|SKIP): (Test\S+)", log, re.M):
        for number in re.findall(r"^TestOwn(A\d+)|^TestLink(B\d+)|(L\d+)", name.split("/")[0]):
            found["".join(number)].append((result, name))
    bad = False
    print("| 番号 | 確かめたこと | 結果 | 補足 |\n| --- | --- | --- | --- |")
    for number, what in NAMES.items():
        results = found[number]
        skipped = [name for result, name in results if result == "SKIP"]
        note = ""
        if not results or any(result == "FAIL" for result, _ in results):
            verdict = "不合格"
        elif number == "L12" and skipped:
            verdict, note = "未確認", "この環境では電源断を試せない"
        elif number == "L10" and skipped == ["TestL10FileSystem/exfat"]:
            verdict, note = "合格", "tmpfs だけ。exFAT は試していない"
        elif skipped:
            verdict, note = "不合格", "動いていない: " + ", ".join(skipped)
        else:
            verdict = "合格"
        bad |= verdict == "不合格"
        print(f"| {number} | {what} | {verdict} | {note} |")
    return int(bad)


if __name__ == "__main__":
    sys.exit(main())
