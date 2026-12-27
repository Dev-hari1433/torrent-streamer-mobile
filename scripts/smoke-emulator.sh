#!/usr/bin/env bash
# Starts an emulator with 16 KB pages, installs an APK, and waits for the engine check
# in MainActivity to report PASS. Needs KVM.
#
# Usage: smoke-emulator.sh <app.apk>
set -euo pipefail

apk=${1:?usage: $0 <app.apk>}
image='system-images;android-36;google_apis_ps16k;x86_64'
app=io.github.devhari1433.torrentstreamer
tools="${ANDROID_HOME:?}/cmdline-tools/latest/bin"
adb="$ANDROID_HOME/platform-tools/adb"

work=$(mktemp -d)
emulator=
finish() {
  status=$?
  if [ $status -ne 0 ]; then
    echo "--- end of the emulator log" >&2
    tail -40 "$work/emulator.log" >&2 || true
  fi
  [ -z "$emulator" ] || kill "$emulator" 2>/dev/null || true
  rm -rf "$work"
  exit $status
}
trap finish EXIT
# avdmanager and the emulator do not agree on a default directory.
export ANDROID_AVD_HOME="$work/avd"
mkdir "$ANDROID_AVD_HOME"

(yes || true) | "$tools/sdkmanager" --install emulator platform-tools "$image" >/dev/null
echo no | "$tools/avdmanager" create avd --force --name smoke --package "$image" --device pixel_6 >/dev/null
"$ANDROID_HOME/emulator/emulator" -avd smoke -no-window -no-audio -no-boot-anim -no-snapshot \
  -gpu swiftshader_indirect -memory 4096 >"$work/emulator.log" 2>&1 &
emulator=$!

"$adb" start-server
SECONDS=0
until [ "$("$adb" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
  kill -0 "$emulator" 2>/dev/null || { echo "error: the emulator stopped" >&2; exit 1; }
  [ $SECONDS -lt 600 ] || { echo "error: no boot within 10 minutes" >&2; exit 1; }
  sleep 2
done
echo "booted in $SECONDS s"
echo "page size: $("$adb" shell getconf PAGE_SIZE)"
[ "$("$adb" shell getconf PAGE_SIZE | tr -d '\r')" = 16384 ]

"$adb" install "$apk"
"$adb" logcat -c
"$adb" shell am start -W -n "$app/.MainActivity"
for _ in $(seq 60); do
  line=$("$adb" logcat -d -s EngineCheck:I | grep -E 'PASS|FAIL' || true)
  if [ -n "$line" ]; then
    echo "$line"
    [[ $line == *PASS* ]]
    exit
  fi
  sleep 1
done
echo "error: no result from the app" >&2
"$adb" logcat -d | grep -E "AndroidRuntime|DEBUG|linker|$app" | tail -100 >&2
exit 1
