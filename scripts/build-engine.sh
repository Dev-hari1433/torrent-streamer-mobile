#!/usr/bin/env bash
# Builds android-app/engine/build/torrentengine.aar from go-engine.
#
# Needs ANDROID_HOME with the pinned NDK, a JDK, and Go.
set -euo pipefail

ndk_version=28.2.13676358
root=$(cd "$(dirname "$0")/.." && pwd)
out="$root/android-app/engine/build/torrentengine.aar"

: "${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}"
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/$ndk_version"
if ! grep -qs "Pkg.Revision = $ndk_version\$" "$ANDROID_NDK_HOME/source.properties"; then
  echo "error: NDK $ndk_version is not installed; run: sdkmanager 'ndk;$ndk_version'" >&2
  exit 1
fi

tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
cd "$root/go-engine"
export GOTOOLCHAIN="go$(sed -n 's/^go //p' go.mod)"
# gomobile looks for gobind on PATH. Both versions come from go.mod.
GOBIN="$tools" go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
export PATH="$tools:$PATH"

mkdir -p "$(dirname "$out")"
# The tags are explained in docs/TECH_DECISIONS_AND_RISKS.md, decision D3. The uTP library
# is C++, and the AAR does not include libc++_shared.so, so libc++ is linked statically.
gomobile bind \
  -target=android/arm64,android/amd64 -androidapi 26 \
  -tags=nosqlite,noboltdb,nowebtorrent \
  -trimpath -ldflags="-s -w -extldflags=-static-libstdc++" \
  -o "$out" ./torrentengine
ls -l "$out"

# A library that is neither in the AAR nor on every device fails only when the app starts.
unzip -q "$out" 'jni/*' -d "$tools"
for lib in "$tools"/jni/*/libgojni.so; do
  extra=$(readelf -dW "$lib" | sed -n 's/.*(NEEDED).*\[\(.*\)\]/\1/p' | grep -vxE 'lib(android|c|dl|log|m)\.so' || true)
  if [ -n "$extra" ]; then
    echo "error: $lib needs" $extra >&2
    exit 1
  fi
done
