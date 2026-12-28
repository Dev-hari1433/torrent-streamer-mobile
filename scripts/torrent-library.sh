#!/usr/bin/env bash
# The engine uses a patched copy of github.com/anacrolix/torrent (MPL-2.0), kept in
# go-engine/third_party/torrent. See PATCHES.md there.
#
#   scripts/torrent-library.sh check   fail unless the copy is upstream plus the patch file
#   scripts/torrent-library.sh patch   write the patch file after changing the copy
#   scripts/torrent-library.sh copy    replace the copy with upstream plus the patch file
set -euo pipefail

version=v1.66.2
cd "$(dirname "$0")/../go-engine/third_party"
patch=$PWD/torrent.patch

upstream=$(cd / && GOFLAGS=-mod=mod go mod download -json "github.com/anacrolix/torrent@$version" | sed -n 's/^\t"Dir": "\(.*\)",\{0,1\}$/\1/p')
[ -d "$upstream" ] || { echo "cannot download the library" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/a"
# Only what the engine compiles: no commands, tests or test data.
(cd "$upstream" && find . \( -path ./cmd -o -path ./fs -o -path ./analysis -o -name testdata \) -prune -o \
  -type f \( -name '*.go' -o -name '*.c' -o -name '*.h' -o -name LICENSE -o -name go.mod -o -name go.sum \) \
  ! -name '*_test.go' -print0 | tar -c --null -T -) | tar -x -C "$work/a"
chmod -R u+w "$work/a"

case ${1:-} in
  patch)
    cp -r torrent "$work/b"
    rm -f "$work/b/PATCHES.md"
    (cd "$work" && diff -ruN a b >"$patch") || [ $? = 1 ]
    ;;
  check | copy)
    [ ! -s "$patch" ] || patch -s -d "$work/a" -p1 <"$patch"
    if [ "$1" = copy ]; then
      [ ! -f torrent/PATCHES.md ] || cp torrent/PATCHES.md "$work/a/"
      rm -rf torrent
      cp -r "$work/a" torrent
    else
      diff -r -x PATCHES.md "$work/a" torrent
      echo "third_party/torrent is $version plus torrent.patch"
    fi
    ;;
  *)
    sed -n '2,8p' "$0" >&2
    exit 2
    ;;
esac
