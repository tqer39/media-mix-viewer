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

admin=ci-admin-0123456789
imports=${RUNNER_TEMP:-$PWD/.smoke}/imports

trap 'docker ps -a; docker logs mmv || true; docker logs mmv-copy || true; docker rm -f mmv mmv-second mmv-copy >/dev/null 2>&1 || true; docker volume rm mmv-state mmv-cache mmv-state-copy mmv-devices >/dev/null 2>&1 || true' EXIT

mkdir -p "$lib/series"
python3 "$(dirname "$0")/sample-cbz.py" "$lib/series/book.cbz"
mkdir -p "$imports"
chmod 777 "$imports" # the server runs as another user

settings=(--read-only -e MMV_API_TOKEN=$token -e MMV_ADMIN_TOKEN=$admin
  -e 'MMV_MOUNTS=[{"id":"extra","name":"Imports","path":"/data/imports","writable":true}]'
  -v "$lib:/data/comics:ro" -v "$imports:/data/imports" -v mmv-cache:/cache)
up() {
  for _ in $(seq 1 30); do
    curl -fsS "$1/healthz" && break
    sleep 1
  done
  curl -fsS "$1/healthz"
  echo
}

docker run -d --name mmv -p 18080:8080 "${settings[@]}" -v mmv-state:/state "$image"
up $base

auth=(-H "Authorization: Bearer $token")
scan=
for _ in $(seq 1 30); do
  scan=$(curl -fsS -H "Authorization: Bearer $admin" "$base/api/v1/scan")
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
second=$(timeout 60 docker run --name mmv-second "${settings[@]}" -v mmv-state:/state "$image" 2>&1) || code=$?
echo "second server: exit $code: $second"
[ "$code" = 75 ]
grep -q '別のサーバーが使っています' <<<"$second"
curl -fsS "$base/healthz"

# The writable mount gets a tag naming the database. It must still fit after a kill
# and in a new container, and a copy of the volume must be told apart.
owner() {
  curl -fsS -H "Authorization: Bearer $admin" "$1/api/v1/admin/library-owner" | tee /dev/stderr |
    python3 -c 'import json, sys; r = json.load(sys.stdin); print(r["state"], *(p["state"] for p in r["places"]))'
}
curl -fsS -H "Authorization: Bearer $admin" -X PUT -H 'Content-Type: application/json' \
  -d '{"enabled":true}' "$base/api/v1/admin/mounts/extra"
[ "$(owner $base)" = "ok own" ]
tag=$(cat "$imports/.mmv-owner")

docker kill mmv >/dev/null
docker cp mmv:/state/library.db.lock - >/dev/null
docker start mmv >/dev/null
up $base
curl -fsS "${auth[@]}" "$base/api/v1/continue" | grep -q "$book"
[ "$(owner $base)" = "ok own" ]

docker stop mmv >/dev/null
docker rm mmv >/dev/null
docker run -d --name mmv -p 18080:8080 "${settings[@]}" -v mmv-state:/state "$image"
up $base
[ "$(owner $base)" = "ok own" ]

docker stop mmv >/dev/null
# This one also keeps a list of devices, on a new volume.
listed=(-e MMV_DEVICES_DIR=/devices -v mmv-devices:/devices)
docker run --rm "${settings[@]}" "${listed[@]}" "$image" devices-reset
docker create --name mmv-copy -p 18081:8080 "${settings[@]}" "${listed[@]}" -v mmv-state-copy:/state "$image" >/dev/null
docker cp mmv:/state/. - | docker cp -a - mmv-copy:/state
docker start mmv-copy >/dev/null
up http://127.0.0.1:18081
[ "$(owner http://127.0.0.1:18081)" = "stopped other" ]
[ "$(cat "$imports/.mmv-owner")" = "$tag" ]
[ "$(curl -fsS -H "Authorization: Bearer $admin" http://127.0.0.1:18081/api/v1/admin/devices)" = '{"devices":[]}' ]
echo "smoke test passed"
