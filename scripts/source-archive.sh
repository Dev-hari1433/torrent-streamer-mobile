#!/usr/bin/env bash
# Packs the complete source of a release, which the GPL asks for next to the APKs: this
# repository, the Go modules, and the FFmpeg decoder with the FFmpeg it was built from.
#
# Usage: source-archive.sh COMMIT OUT.tar.gz
set -euo pipefail

[[ $# == 2 ]] || { sed -n '2,/^set/{/^#/s/^# \{0,1\}//p}' "$0" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
commit=$(git -C "$root" rev-parse --verify "$1^{commit}")
out=$(realpath -m "$2")
name=$(basename "$out" .tar.gz)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
src="$work/$name"

mkdir -p "$src"
git -C "$root" archive "$commit" | tar -x -C "$src"
(cd "$src/go-engine" && GOFLAGS= go mod vendor)

# The version in the catalogue is the tag of the decoder's repository. Its submodules name
# the commits of Media3 and FFmpeg.
tag=v$(sed -n 's/^jellyfin-ffmpeg = "\(.*\)"/\1/p' "$src/android-app/gradle/libs.versions.toml")
decoder="$src/third-party/jellyfin-androidx-media"
git -c advice.detachedHead=false clone -q --depth 1 --branch "$tag" \
  https://github.com/jellyfin/jellyfin-androidx-media "$decoder"
fetch() { # fetch SUBMODULE REPOSITORY [PATH]
  local sha
  sha=$(git -C "$decoder" rev-parse "HEAD:$1")
  curl -fsSL --retry 5 --retry-all-errors -o "$work/part.tar.gz" "https://github.com/$2/archive/$sha.tar.gz"
  mkdir -p "$decoder/$1"
  tar -xzf "$work/part.tar.gz" --strip-components=1 -C "$decoder/$1" ${3:+"${2#*/}-$sha/$3"}
}
fetch ffmpeg FFmpeg/FFmpeg
fetch media androidx/media libraries/decoder_ffmpeg
rm -rf "$decoder/.git"

# Lose a part, and the archive is not what it says it is.
for part in go-engine/third_party/torrent/go.mod go-engine/vendor/modules.txt scripts/build-engine.sh LICENSE \
  third-party/jellyfin-androidx-media/{build.sh,ffmpeg/configure,ffmpeg/libavcodec/truehd_core_bsf.c} \
  third-party/jellyfin-androidx-media/media/libraries/decoder_ffmpeg/src/main/jni/ffmpeg_jni.cc; do
  [[ -s "$src/$part" ]] || { echo "error: $part is missing" >&2; exit 1; }
done

mkdir -p "$(dirname "$out")"
tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$(git -C "$root" log -1 --format=%ct "$commit")" \
  -C "$work" -c "$name" | gzip -n9 >"$out"
echo "$out: $(du -h "$out" | cut -f1)"
