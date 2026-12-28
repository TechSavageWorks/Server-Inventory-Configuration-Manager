#!/usr/bin/env bash
# Presses every button of Drive Toolkit on every page it can get to (rule 469),
# with nothing but an example behind the window. Each start of the window is a
# process of its own, as many at a time as there are processors.
set -euo pipefail
cd "$(dirname "$0")/.."
export DRIVE_TOOLKIT_FULL=1
out=$(mktemp -d)
go test -c -tags drivetoolkit -o "$out/buttons.test" ./src/app
cd src/app
sed -n 's/^\t\t"\([a-z ]*\)": *{engine(.*/\1/p' drive_move_every_test.go | tr ' ' _ >"$out/starts"
[ "$(wc -l <"$out/starts")" -ge 10 ]
failed=0
xargs -P"$(nproc)" -I{} sh -c '"$0/buttons.test" -test.v -test.run "^TestMoveEveryButton\$/^{}\$" >"$0/{}.txt" 2>&1' "$out" <"$out/starts" || failed=1
while read -r start; do
  echo "== ${start//_/ }"
  if ! grep -E 'controls on|^ +drive_move|^            |^panic' "$out/$start.txt" | cut -c1-400; then failed=1; fi
done <"$out/starts"
exit $failed
