#!/usr/bin/env bash
# Decision D1: checks that the Jellyfin FFmpeg decoder links against our Media3 version.
# Versions come from the catalogue. The same check against the Media3 version Jellyfin
# compiled with is the baseline.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
catalog="$root/android-app/gradle/libs.versions.toml"
version() { sed -n "s/^$1 = \"\(.*\)\"/\1/p" "$catalog"; }
media3=$(version media3)
jellyfin=$(version jellyfin-ffmpeg)
baseline=${jellyfin%%+*}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fetch() { # base-url group-path artifact version
  curl -fsSL --retry 3 -o "$work/$3-$4.aar" "$1/$2/$3/$4/$3-$4.aar"
}
fetch https://repo1.maven.org/maven2 org/jellyfin/media3 media3-ffmpeg-decoder "$jellyfin"
for v in $(printf '%s\n' "$media3" "$baseline" | sort -u); do
  for m in common container database datasource decoder exoplayer extractor; do
    fetch https://dl.google.com/dl/android/maven2 androidx/media3 "media3-$m" "$v"
  done
done
python3 -I "$root/scripts/media3_abi.py" "$work/media3-ffmpeg-decoder-$jellyfin.aar" \
  "$media3" "$work"/media3-{common,container,database,datasource,decoder,exoplayer,extractor}-"$media3".aar \
  -- "$baseline" "$work"/media3-{common,container,database,datasource,decoder,exoplayer,extractor}-"$baseline".aar
