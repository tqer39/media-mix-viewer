#!/usr/bin/env bash
# Build what the lab of the mover needs, without root: the viewer of this commit, the
# last one without a mover, the test program, and an image like the real one that also
# has the test program.
# Usage: mover-build.sh OUT_DIR
set -euo pipefail

out=$(realpath -m "$1")
root=$(cd "$(dirname "$0")/../.." && pwd)
# The version to go back to in L13: the last one before the mover.
previous=919ff78116b50c41a90d2881a91de81c4b34fc36
export CGO_ENABLED=0

mkdir -p "$out/context" "$out/previous"
git -C "$root" archive "$previous" server | tar -x -C "$out/previous"
(cd "$root/server" && go build -tags nodynamic -o "$out/context/media-mix-viewer" ./cmd/media-mix-viewer)
(cd "$root/server" && go test -c -tags nodynamic -o "$out/context/mover.test" ./internal/mover)
(cd "$out/previous/server" && go build -tags nodynamic -o "$out/previous-viewer" ./cmd/media-mix-viewer)

base=$(grep '^FROM ' "$root/Dockerfile" | tail -n 1)
printf '%s\n' "$base" \
  'COPY media-mix-viewer /usr/local/bin/media-mix-viewer' \
  'COPY mover.test /mover.test' \
  'ENTRYPOINT ["/usr/local/bin/media-mix-viewer"]' >"$out/context/Dockerfile"
docker build --quiet -t media-mix-viewer:mover-lab "$out/context"
