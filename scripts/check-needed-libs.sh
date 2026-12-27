#!/usr/bin/env bash
# Checks that every library which a native library in an APK or AAR needs is either in
# the same file or part of Android. Anything else fails only when the app starts.
#
# Usage: check-needed-libs.sh <file.apk|file.aar>...
set -euo pipefail

[ $# -gt 0 ] || { echo "usage: $0 <file.apk|file.aar>..." >&2; exit 2; }
command -v readelf >/dev/null || { echo "error: readelf not found" >&2; exit 2; }

# From https://developer.android.com/ndk/guides/stable_apis, at API 26.
public='lib(aaudio|android|c|camera2ndk|dl|EGL|GLESv1_CM|GLESv2|GLESv3|jnigraphics|log|m|mediandk|OpenMAXAL|OpenSLES|vulkan|z)\.so'

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bad=0
n=0
for file in "$@"; do
  dir="$work/$((n += 1))"
  mkdir "$dir"
  unzip -q "$file" '*.so' -d "$dir"
  for abi in arm64-v8a x86_64; do
    libs=$(find "$dir" -path "*/$abi/*.so" | sort)
    if [ -z "$libs" ]; then
      echo "FAIL $file: no libraries for $abi"
      bad=1
    fi
    for lib in $libs; do
      extra=
      for need in $(readelf -dW "$lib" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p'); do
        [[ $need =~ ^$public$ || -e $(dirname "$lib")/$need ]] || extra+=" $need"
      done
      if [ -n "$extra" ]; then
        echo "FAIL $abi/$(basename "$lib") needs$extra"
        bad=1
      else
        echo "ok   $abi/$(basename "$lib")"
      fi
    done
  done
done
exit $bad
