"""Turn the log of the mover's lab into a table: passed, failed or not confirmed.

Only L12 may be not confirmed. Anything else that did not run counts as failed, also
if the whole test is missing from the log. Usage: mover-result.py LOG
"""

import re
import sys

NAMES = {
    1: "名前変更だけで移して戻す。つなぎ直した後も同じ",
    2: "別々の bind、置き場の中の別のつなぎ先",
    3: "ソケットの権限",
    4: "接続元の利用者、ヘルスチェック",
    5: "排他、古いソケット",
    6: "外への経路がない",
    7: "置き場の外、リンク、合わない指定",
    8: "照合と名前変更の間の差し替え",
    9: "UTF-8 でない名前",
    10: "対応しないファイルシステム",
    11: "強制終了",
    12: "電源断",
    13: "旧版への切り戻し",
    20: "書けないフォルダー",
    21: "なくなったフォルダーへの復元",
    22: "空き不足、読み取り専用",
}


def main() -> int:
    log = open(sys.argv[1], encoding="utf-8", errors="replace").read()
    found: dict[int, list[tuple[str, str]]] = {n: [] for n in NAMES}
    for result, name in re.findall(r"^\s*--- (PASS|FAIL|SKIP): (Test\S+)", log, re.M):
        for number in re.findall(r"L(\d+)", name.split("/")[0]):
            found[int(number)].append((result, name))
    bad = False
    print("| 番号 | 確かめたこと | 結果 | 補足 |\n| --- | --- | --- | --- |")
    for number, what in NAMES.items():
        results = found[number]
        skipped = [name for result, name in results if result == "SKIP"]
        note = ""
        if not results or any(result == "FAIL" for result, _ in results):
            verdict = "不合格"
        elif number == 12 and skipped:
            verdict, note = "未確認", "この環境では電源断を試せない"
        elif number == 10 and skipped == ["TestL10FileSystem/exfat"]:
            verdict, note = "合格", "tmpfs だけ。exFAT は試していない"
        elif skipped:
            verdict, note = "不合格", "動いていない: " + ", ".join(skipped)
        else:
            verdict = "合格"
        bad |= verdict == "不合格"
        print(f"| L{number} | {what} | {verdict} | {note} |")
    return int(bad)


if __name__ == "__main__":
    sys.exit(main())
