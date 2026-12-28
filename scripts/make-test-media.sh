#!/usr/bin/env bash
# Generates the videos for the emulator test. The picture is a moving test card with a
# clock, and a landscape for the pictures in the README. Needs ffmpeg with libx264 and libx265.
#
# Usage: make-test-media.sh <output directory>
set -euo pipefail

out=${1:?usage: $0 <output directory>}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out/Film" "$out/Show" "$out/Evening"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
ff() { ffmpeg -nostdin -hide_banner -loglevel error -y "$@"; }
card() { echo "testsrc2=size=$1:rate=24:duration=$2,format=yuv420p"; }

subtitles() { # seconds
  for ((i = 0; i < $1; i += 5)); do
    printf '%d\n00:%02d:%02d,000 --> 00:%02d:%02d,000\n%s at %d s\n\n' \
      $((i / 5 + 1)) $((i / 60)) $((i % 60)) $(((i + 4) / 60)) $(((i + 4) % 60)) "$2" "$i"
  done
}
subtitles 240 'External subtitle' >"$out/Film/Film.en.srt"
subtitles 240 'Embedded subtitle' >"$work/embedded.srt"

# 240 s at about 6 Mbit/s, so that the file is larger than the 64 MiB ring. One track for
# each sound format that needs FFmpeg, and one that Media3 cannot decode.
ff -f lavfi -i "$(card 640x360 240)" -f lavfi -i 'sine=frequency=440:sample_rate=48000:duration=240' -i "$work/embedded.srt" \
  -map 0 -map 1 -map 1 -map 1 -map 1 -map 1 -map 2 -c:v libx264 -preset ultrafast -b:v 6M -minrate 6M -maxrate 6M -bufsize 6M \
  -x264-params nal-hrd=cbr:force-cfr=1 -g 48 -ac 2 -ac:a:3 6 \
  -c:a:0 ac3 -c:a:1 eac3 -c:a:2 dca -c:a:3 truehd -c:a:4 truehd -strict -2 -c:s srt \
  -metadata:s:a:0 title=Track-AC3 -metadata:s:a:1 title=Track-EAC3 -metadata:s:a:2 title=Track-DTS -metadata:s:a:3 title=Track-TrueHD -metadata:s:a:4 title=Track-Stereo-TrueHD \
  -metadata:s:s:0 title=Embedded "$out/Film/Film.mkv"

ff -f lavfi -i "$(card 640x360 30)" -f lavfi -i 'sine=frequency=660:sample_rate=48000:duration=30' \
  -c:v libx265 -preset ultrafast -x265-params log-level=error -tag:v hvc1 -c:a aac "$out/Show/Show.S01E01.mp4"
ff -f lavfi -i "$(card 640x360 30)" -f lavfi -i 'sine=frequency=880:sample_rate=48000:duration=30' \
  -c:v libx264 -preset ultrafast -c:a aac "$out/Show/Show.S01E02.mkv"

# The base layer has 8 bits, as the emulator has no 10-bit decoder.
ff -f lavfi -i "$(card 640x360 30)" -c:v libx265 -preset ultrafast \
  -x265-params log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc -tag:v hvc1 "$work/base.mp4"
python3 -I "$here/add_dolby_vision_box.py" "$work/base.mp4" "$out/Show/Show.S02E01.Profile7.mp4" 7
python3 -I "$here/add_dolby_vision_box.py" "$work/base.mp4" "$out/Show/Show.S02E02.Profile5.mp4" 5
# The landscape is ours, and passes by slowly.
ff -loop 1 -framerate 24 -t 180 -i "$here/evening.jpg" -f lavfi -i 'sine=frequency=220:sample_rate=48000:duration=180' \
  -vf 'scroll=horizontal=0.0002,crop=1280:720:900:0,format=yuv420p' -c:v libx264 -preset ultrafast -crf 20 -c:a aac \
  "$out/Evening/Evening in the Hills.mp4"
ls -lR "$out"
