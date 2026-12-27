#!/usr/bin/env bash
# Checks that every 64-bit native library in an APK or AAR loads on devices with
# 16 KB pages: ELF segments aligned to 16 KB, and stored in the APK at a 16 KB offset.
#
# Usage: check-16kb.sh <file.apk|file.aar>...
set -euo pipefail

[ $# -gt 0 ] || { echo "usage: $0 <file.apk|file.aar>..." >&2; exit 2; }
command -v readelf >/dev/null || { echo "error: readelf not found" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bad=0
for file in "$@"; do
  dir="$work/$(basename "$file")"
  mkdir "$dir"
  libs=$(unzip -Z1 "$file" | grep -E '\.so$' | grep -E '(^|/)(arm64-v8a|x86_64)/' || true)
  if [ -z "$libs" ]; then
    echo "FAIL $file: contains no 64-bit libraries"
    bad=1
    continue
  fi
  unzip -q "$file" '*.so' -d "$dir"
  while read -r lib; do
    aligns=$(readelf -lW "$dir/$lib" | awk '$1 == "LOAD" { print $NF }')
    ok=yes
    [ -n "$aligns" ] || ok=no
    for a in $aligns; do
      [ $((a)) -ge 16384 ] || ok=no
    done
    if [ $ok = yes ]; then
      echo "ok   $lib"
    else
      echo "FAIL $lib: LOAD alignment" $aligns
      bad=1
    fi
  done <<<"$libs"
  if [[ $file == *.apk ]]; then
    zipalign=$(command -v zipalign || ls "${ANDROID_HOME:?needed to find zipalign}"/build-tools/*/zipalign | sort -V | tail -1)
    if "$zipalign" -c -P 16 4 "$file" >/dev/null; then
      echo "ok   $file: ZIP alignment"
    else
      echo "FAIL $file: ZIP alignment"
      bad=1
    fi
  fi
done
exit $bad
