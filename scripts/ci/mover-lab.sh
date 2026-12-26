#!/usr/bin/env bash
# Run L1 to L22, OwnA1 to OwnA18, LinkB1 to LinkC8 and LinkK1 (Komga) on disk images of this machine, as root. Only
# for a machine that is thrown away. Usage: mover-lab.sh OUT_DIR [TEST_PATTERN]
# Other users must be able to enter OUT_DIR: the mover and the viewer run as such.
set -euo pipefail

out=$(realpath "$1")
pattern=${2:-'^Test(L|Own)'}
here=$(cd "$(dirname "$0")" && pwd)
lab=$out/lab
mkdir -p "$lab"
chmod 755 "$out" "$lab" "$out/context"

code=0
sudo env MMV_LAB=1 MMV_LAB_DIR="$lab" MMV_LAB_IMAGE=media-mix-viewer:mover-lab MMV_LAB_DOC="$here/../../docs/mover.md" \
  MMV_LAB_VIEWER="$out/context/media-mix-viewer" MMV_LAB_PREVIOUS="$out/previous-viewer" MMV_LAB_MOVER_BEFORE="$out/mover-before" \
  MMV_LAB_KOMGA="$(cat "$out/komga")" \
  "$out/context/mover.test" -test.v -test.timeout 12m -test.parallel 4 -test.run "$pattern" >"$out/lab.log" 2>&1 || code=$?
cat "$out/lab.log"
python3 "$here/mover-result.py" "$out/lab.log" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
[ "${PIPESTATUS[0]}" = 0 ] && [ "$code" = 0 ]
