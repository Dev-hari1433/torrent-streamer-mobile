#!/usr/bin/env bash
# Runs every fuzz test for the given time. The seeds in testdata/fuzz also run as normal tests.
#
# Usage: fuzz.sh TIME, for example 30s
set -euo pipefail

time=${1:?usage: fuzz.sh TIME}
cd "$(dirname "$0")/../go-engine"
grep -rHoP '^func \KFuzz\w+' --include='*_test.go' internal torrentengine | while IFS=: read -r file name; do
  echo "== $name"
  go test -tags=nosqlite,noboltdb,nowebtorrent "./$(dirname "$file")" -run '^$' -fuzz "^$name\$" -fuzztime "$time" </dev/null | tail -n 25
done
