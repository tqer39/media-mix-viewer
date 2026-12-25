#!/usr/bin/env bash
# Start the image as the README does, on new named volumes, with a read-only root
# filesystem and no writable /tmp, then use it:
# scan a sample library, render a page, save progress. The server may only write to
# /state and /cache, so this fails if anything tries to write elsewhere.
# Usage: smoke.sh IMAGE
set -euo pipefail

image=$1
token=ci-token-0123456789
base=http://127.0.0.1:18080
lib=${RUNNER_TEMP:-$PWD/.smoke}/lib

trap 'docker ps -a; docker logs mmv || true; docker rm -f mmv mmv-second >/dev/null 2>&1 || true; docker volume rm mmv-state mmv-cache >/dev/null 2>&1 || true' EXIT

mkdir -p "$lib/series"
python3 "$(dirname "$0")/sample-cbz.py" "$lib/series/book.cbz"

docker run -d --name mmv -p 18080:8080 --read-only \
  -e MMV_API_TOKEN=$token \
  -v "$lib:/data/comics:ro" \
  -v mmv-state:/state \
  -v mmv-cache:/cache \
  "$image"

for _ in $(seq 1 30); do
  curl -fsS "$base/healthz" && break
  sleep 1
done
curl -fsS "$base/healthz"
echo

auth=(-H "Authorization: Bearer $token")
scan=
for _ in $(seq 1 30); do
  scan=$(curl -fsS "${auth[@]}" "$base/api/v1/scan")
  if grep -q '"running":false' <<<"$scan" && grep -q '"added":1' <<<"$scan"; then
    break
  fi
  sleep 1
done
echo "scan: $scan"
grep -q '"added":1' <<<"$scan"

book=$(curl -fsS "${auth[@]}" "$base/api/v1/series" |
  python3 -c 'import json, sys; print(json.load(sys.stdin)[0]["coverBookId"])')
curl -fsS "${auth[@]}" -o /dev/null -w 'page: %{http_code} %{content_type} %{size_download}\n' \
  "$base/api/v1/books/$book/pages/1"
# The page is served even when it cannot be cached, so look for the file.
docker cp mmv:/cache - | tar -t | grep -E '\.(webp|avif)$' ||
  { echo "nothing was written to /cache"; exit 1; }
curl -fsS "${auth[@]}" -X PUT -H 'Content-Type: application/json' \
  -d '{"page":1,"completed":false}' "$base/api/v1/books/$book/progress"
curl -fsS "${auth[@]}" "$base/api/v1/continue" | grep -q "$book"
curl -fsS "$base/" | grep -q '<div id="app">'

# A second container on the same volume must end without serving, and one that was
# killed must start again although its lock file is still there.
code=0
second=$(timeout 60 docker run --name mmv-second --read-only -e MMV_API_TOKEN=$token \
  -v "$lib:/data/comics:ro" -v mmv-state:/state -v mmv-cache:/cache "$image" 2>&1) || code=$?
echo "second server: exit $code: $second"
[ "$code" = 75 ]
grep -q '別のサーバーが使っています' <<<"$second"
curl -fsS "$base/healthz"
docker kill mmv >/dev/null
docker cp mmv:/state/library.db.lock - >/dev/null
docker start mmv >/dev/null
for _ in $(seq 1 30); do
  curl -fsS "$base/healthz" && break
  sleep 1
done
curl -fsS "${auth[@]}" "$base/api/v1/continue" | grep -q "$book"
echo "smoke test passed"
