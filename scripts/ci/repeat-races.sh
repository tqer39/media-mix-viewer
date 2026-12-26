#!/usr/bin/env bash
# Temporary: how often two tests fail, before and after the change.
set -uo pipefail
out=/tmp/repeat; root=$PWD; mkdir -p $out/lab $out/old $out/slow $out/slownew; chmod 755 $out $out/lab
export CGO_ENABLED=0
base=b3a3f5d630a22ed4432f642981356445371d1f1e
for d in old slow; do git archive $base server | tar -x -C $out/$d; done
git archive HEAD server | tar -x -C $out/slownew
busy='i=0; while [ $i -lt 400000 ]; do i=$((i+1)); done'
sed -i "s/echo held; exec sleep 60/echo held; $busy; exec sleep 60/" $out/slow/server/internal/mover/lab_linux_test.go
sed -i "s/\"private\", \"cat\")/\"private\", \"sh\", \"-c\", \"$busy; exec cat\")/" $out/slownew/server/internal/mover/lab_linux_test.go
grep -h 'holder := ' $out/slow*/server/internal/mover/lab_linux_test.go
(cd server && go build -tags nodynamic -o $out/viewer ./cmd/media-mix-viewer)
for d in old slow slownew; do (cd $out/$d/server && go test -c -vet=off -tags nodynamic -o $out/$d.test ./internal/mover); done
(cd server && go test -c -vet=off -tags nodynamic -o $out/new.test ./internal/mover)
run() { (cd $root/server/internal/mover && sudo env MMV_LAB=1 MMV_LAB_DIR=$out/lab MMV_LAB_VIEWER=$out/viewer MMV_LAB_DOC=$root/docs/mover.md "$out/$1.test" -test.v -test.parallel 4 -test.timeout 6m -test.count "$3" -test.run "$2") >"$out/$4.log" 2>&1; }
tell() { # name, line of one result
  cat $out/$1*.log > $out/sum.txt
  echo "REPEAT $1: pass $(grep -c -- "--- PASS: $2" $out/sum.txt), fail $(grep -c -- "--- FAIL: $2" $out/sum.txt), port in use $(grep -c 'address already in use' $out/sum.txt)"
  grep '_test.go:' $out/sum.txt | sed 's/[0-9]\{4,\}/N/g' | cut -c1-200 | sort | uniq -c | sort -rn | head -6
}
kill14() { local a b; run $1 '^TestL14Kill$' $3 $2-a & a=$!; run $1 '^TestL14Kill$' $3 $2-b & b=$!; wait $a $b; tell $2 'TestL14Kill/'; }
held() { run $1 '^TestL10DiskStillHeld$' $3 $2; tell $2 'TestL10DiskStillHeld'; }
held slow held-old-late-exec 20; held slownew held-new-late-exec 20
held old held-old 100; held new held-new 100
cat > $out/taker.py <<'PY'
# Like the other tests: asks the system for ports, listens, and lets go again.
import collections, os, socket
held = collections.deque()
while os.path.exists("/tmp/repeat/on"):
    s = socket.socket(); s.bind(("127.0.0.1", 0)); s.listen(1); held.append(s)
    if len(held) > 900: held.popleft().close()
PY
touch $out/on; python3 $out/taker.py & sleep 1
kill14 old kill-old 4; kill14 new kill-new 8
rm $out/on; wait
grep -h 'bind: address' $out/kill-old-*.log | sed 's/:[0-9]*: bind/:PORT: bind/;s/^.*msg=/msg=/' | sort | uniq -c
exit 0
