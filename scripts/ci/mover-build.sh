#!/usr/bin/env bash
# Build what the lab of the mover needs, without root: the viewer of this commit, the
# last one without a mover, the last mover without an owner, the test program, and an image like the real one that also
# has the test program.
# Usage: mover-build.sh OUT_DIR
set -euo pipefail

out=$(realpath -m "$1")
root=$(cd "$(dirname "$0")/../.." && pwd)
# The version to go back to in L13: the last one before the mover.
previous=919ff78116b50c41a90d2881a91de81c4b34fc36
# The mover to go back to in OwnA13: the last one that knows no owner.
before=db7629f532e78dc799bc79aefaa77dc98326d567
export CGO_ENABLED=0

mkdir -p "$out/context" "$out/previous" "$out/before"
# It may be in no branch once its pull request is merged.
git -C "$root" cat-file -e "$before^{commit}" 2>/dev/null || git -C "$root" fetch --quiet origin "$before"
git -C "$root" archive "$before" server | tar -x -C "$out/before"
git -C "$root" archive "$previous" server | tar -x -C "$out/previous"
(cd "$root/server" && go build -tags nodynamic -o "$out/context/media-mix-viewer" ./cmd/media-mix-viewer)
(cd "$root/server" && go test -c -tags nodynamic -o "$out/context/mover.test" ./internal/mover)
(cd "$out/previous/server" && go build -tags nodynamic -o "$out/previous-viewer" ./cmd/media-mix-viewer)
(cd "$out/before/server" && go build -tags nodynamic -o "$out/mover-before" ./cmd/media-mix-viewer)

base=$(grep '^FROM ' "$root/Dockerfile" | tail -n 1)
printf '%s\n' "$base" \
  'COPY media-mix-viewer /usr/local/bin/media-mix-viewer' \
  'COPY mover.test /mover.test' \
  'ENTRYPOINT ["/usr/local/bin/media-mix-viewer"]' >"$out/context/Dockerfile"
docker build --quiet -t media-mix-viewer:mover-lab "$out/context"

# Another reader of the same books, for LinkK1. This is 1.30.3.
komga=gotson/komga@sha256:3585021bc37f2a6dd4247c7501c918cf5d760f4e20aaded6cbdc02730369e115
docker pull --quiet "$komga"
echo "$komga" >"$out/komga"
