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
  abis=$(find "$dir" -name '*.so' -printf '%h\n' | xargs -rn1 basename | sort -u)
  # Every phone has this one.
  [[ $abis == *arm64-v8a* ]] || { echo "FAIL $file: no libraries for arm64-v8a"; bad=1; }
  all=$(find "$dir" -name '*.so' -printf '%f\n' | sort -u)
  for abi in $abis; do
    libs=$(find "$dir" -path "*/$abi/*.so" | sort)
    # Android installs the file wherever one library fits, and the others would be missing.
    missing=$(comm -23 <(echo "$all") <(xargs -n1 basename <<<"$libs" | sort))
    [ -z "$missing" ] || { echo "FAIL $abi has no" $missing; bad=1; }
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
