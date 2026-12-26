#!/usr/bin/env bash
# Temporary: how often two tests fail, before and after the change.
set -uo pipefail
out=/tmp/repeat; root=$PWD; mkdir -p $out/lab $out/old $out/slow; chmod 755 $out $out/lab
export CGO_ENABLED=0
base=b3a3f5d630a22ed4432f642981356445371d1f1e
for d in old slow; do git archive $base server | tar -x -C $out/$d; done
sed -i 's/echo held; exec sleep 60/echo held; sleep 0.3; exec sleep 60/' $out/slow/server/internal/mover/lab_linux_test.go
(cd server && go build -tags nodynamic -o $out/viewer ./cmd/media-mix-viewer)
for d in old slow; do (cd $out/$d/server && go test -c -vet=off -tags nodynamic -o $out/$d.test ./internal/mover); done
(cd server && go test -c -vet=off -tags nodynamic -o $out/new.test ./internal/mover)
run() { (cd $root/server/internal/mover && sudo env MMV_LAB=1 MMV_LAB_DIR=$out/lab MMV_LAB_VIEWER=$out/viewer MMV_LAB_DOC=$root/docs/mover.md "$out/$1.test" -test.v -test.parallel 4 -test.timeout 6m -test.count "$3" -test.run "$2") >"$out/$4.log" 2>&1; }
tell() { # name, line of one result
  cat $out/$1*.log > $out/sum.txt
  echo "REPEAT $1: pass $(grep -c -- "--- PASS: $2" $out/sum.txt), fail $(grep -c -- "--- FAIL: $2" $out/sum.txt), port in use $(grep -c 'address already in use' $out/sum.txt)"
  grep '_test.go:' $out/sum.txt | sed 's/[0-9]\{4,\}/N/g' | cut -c1-200 | sort | uniq -c | sort -rn | head -6
}
kill14() { run $1 '^TestL14Kill$' $3 $2-a & run $1 '^TestL14Kill$' $3 $2-b & wait; tell $2 'TestL14Kill/'; }
held() { run $1 '^TestL10DiskStillHeld$' $3 $2; tell $2 'TestL10DiskStillHeld'; }
range=$(cat /proc/sys/net/ipv4/ip_local_port_range)
held old held-old 40; held new held-new 40
held slow held-old-late-exec 5
touch $out/on; for i in 1 2 3 4 5 6 7 8; do (while [ -e $out/on ]; do :; done) & done
(while [ -e $out/on ]; do echo 3 | sudo tee /proc/sys/vm/drop_caches >/dev/null; sleep 0.02; done) &
held old held-busy-old 40 ; held new held-busy-new 40
rm $out/on; wait
kill14 old kill-old 4; kill14 new kill-new 4
sudo sysctl -qw net.ipv4.ip_local_port_range="40000 40199"
kill14 old kill-few-ports-old 4; kill14 new kill-few-ports-new 8
sudo sysctl -qw net.ipv4.ip_local_port_range="$range"
exit 0
