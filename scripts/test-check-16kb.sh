#!/usr/bin/env bash
# Proves that check-16kb.sh rejects a library linked for 4 KB pages, one stored at the
# wrong ZIP offset, and a file without libraries, and accepts a correct one.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cc=$(ls "${ANDROID_HOME:?}"/ndk/28.2.13676358/toolchains/llvm/prebuilt/*/bin/aarch64-linux-android26-clang)
zipalign=$(ls "$ANDROID_HOME"/build-tools/*/zipalign | sort -V | tail -1)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
mkdir -p lib/arm64-v8a
echo 'int answer(void) { return 42; }' >a.c

package() { # name page-size zip-alignment
  "$cc" -shared -o lib/arm64-v8a/liba.so -Wl,-z,max-page-size="$2" a.c
  rm -f raw.apk
  zip -q0 raw.apk a.c lib/arm64-v8a/liba.so
  "$zipalign" -f $3 4 raw.apk "$1"
}
expect() { # wanted-status file
  local status=0
  "$root/scripts/check-16kb.sh" "$2" >log 2>&1 || status=$?
  if [ $status -ne "$1" ]; then
    echo "FAIL $2: status $status, want $1" >&2
    cat log >&2
    exit 1
  fi
  echo "ok   $2: status $status"
}

package good.apk 16384 "-P 16"
package elf-4kb.apk 4096 "-P 16"
package zip-4kb.apk 16384 "-P 4"
zip -q empty.apk a.c
expect 0 good.apk
expect 1 elf-4kb.apk
expect 1 zip-4kb.apk
expect 1 empty.apk
