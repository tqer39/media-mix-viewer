#!/usr/bin/env bash
# Temporary: how often the preparation of L10 fails, before and after the change.
set -uo pipefail
out=/tmp/repeat; root=$PWD; mkdir -p $out/lab $out/old $out/mix; chmod 755 $out $out/lab
export CGO_ENABLED=0
git archive 4b30c014a39c530483f52c2b38dc01d04c46d123 server | tar -x -C $out/old
git archive HEAD server | tar -x -C $out/mix
# mix: the new wait, and the old test that keeps copies of the mounts
sed -i 's/"--propagation", "slave", //' $out/mix/server/internal/mover/lab_linux_test.go
(cd $out/old/server && go test -c -vet=off -tags nodynamic -o $out/old.test ./internal/mover) &
(cd $out/mix/server && go test -c -vet=off -tags nodynamic -o $out/mix.test ./internal/mover) &
(cd server && go test -c -vet=off -tags nodynamic -o $out/new.test ./internal/mover) &
wait
run() { (cd $root/server/internal/mover && sudo env MMV_LAB=1 MMV_LAB_DIR=$out/lab MMV_LAB_DOC=$root/docs/mover.md "$out/$1.test" -test.v -test.timeout 5m -test.count "$3" -test.run "$2") >"$out/$4.log" 2>&1; }
phase() { # name program beside
  local on=$out/on beside=; touch $on
  if [ "$3" = yes ]; then (while [ -e $on ]; do run "$2" '^TestL10HiddenSys$' 5 "beside-$1"; done) & beside=$!; fi
  run "$2" '^TestL10ReturnAllWithoutJournal$' 200 "all-$1" & local a=$!
  run "$2" '^TestL10PowerCutWithoutJournal$' 100 "cut-$1" & local b=$!
  wait $a $b; rm $on; [ -z "$beside" ] || wait $beside
  for t in all cut; do
    echo "REPEAT $1 $t: pass $(grep -c '^ *--- PASS: .*/ext\|^--- PASS: TestL10PowerCut' $out/$t-$1.log), fail $(grep -c '^ *--- FAIL: .*/ext\|^--- FAIL: TestL10PowerCut' $out/$t-$1.log), needs_recovery $(grep -c 'needs_recovery flag' $out/$t-$1.log), in use $(grep -c 'is in use' $out/$t-$1.log)"
    grep '_test.go:' $out/$t-$1.log | sed 's/loop[0-9]*/loopN/' | sort | uniq -c | head -5
  done
}
phase "old-alone" old no
phase "old-beside-HiddenSys" old yes
phase "new-wait-only-beside-HiddenSys" mix yes
phase "new-beside-HiddenSys" new yes
run new '^TestL10DiskStillHeld$' 20 held; echo "REPEAT held: pass $(grep -c '^--- PASS' $out/held.log), fail $(grep -c '^--- FAIL' $out/held.log)"; grep _test.go: $out/held.log | head
