#!/usr/bin/env bash
# Streams generated videos from this computer to an app on an emulator.
# The e2e APK drives the screens; the checks that need root run from here. Needs KVM, Go,
# and ffmpeg.
#
# Usage: smoke-emulator.sh <app.apk> <e2e.apk> <output directory for pictures and logs> [system image]
# The default image has 16 KB pages.
set -euo pipefail

usage="usage: $0 <app.apk> <e2e.apk> <output directory> [system image]"
apk=${1:?$usage}
e2e=${2:?$usage}
out=${3:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
image=${4:-system-images;android-36;google_apis_ps16k;x86_64}
app=io.github.devhari1433.torrentstreamer
data=/data/data/$app
tools="${ANDROID_HOME:?}/cmdline-tools/latest/bin"
adb="$ANDROID_HOME/platform-tools/adb"

work=$(mktemp -d)
pids=()
finish() {
  status=$?
  "$adb" logcat -d >"$out/logcat.txt" 2>/dev/null || true
  "$adb" pull "/sdcard/Android/data/$app.e2e/files/shots" "$out" >/dev/null 2>&1 || true
  if [ $status -ne 0 ]; then
    echo "--- end of the emulator log" >&2
    tail -20 "$work/emulator.log" >&2 || true
    echo "--- the app's log" >&2
    grep -E "AndroidRuntime|DEBUG  |linker|ExoPlayer|TestRunner" "$out/logcat.txt" | grep -v s_gl | tail -80 >&2 || true
  fi
  # The emulator saves its state on the way out, so its directory has to wait for it.
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do
    for _ in $(seq 60); do kill -0 "$pid" 2>/dev/null || break; sleep 0.5; done
    kill -KILL "$pid" 2>/dev/null || true
  done
  # What the tests found is the result, whatever becomes of the temporary files.
  rm -rf "$work" || true
  exit $status
}
trap finish EXIT
mkdir -p "$out"
# avdmanager and the emulator do not agree on a default directory.
export ANDROID_AVD_HOME="$work/avd"
mkdir "$ANDROID_AVD_HOME"

(yes || true) | "$tools/sdkmanager" --install emulator platform-tools "$image" >/dev/null
echo no | "$tools/avdmanager" create avd --force --name smoke --package "$image" --device pixel_6 >/dev/null
"$ANDROID_HOME/emulator/emulator" -avd smoke -no-window -no-audio -no-boot-anim -no-snapshot \
  -gpu swiftshader_indirect -memory 4096 >"$work/emulator.log" 2>&1 &
emulator=$!
pids+=("$emulator")

# While it boots.
"$here/make-test-media.sh" "$work/media"
(cd "$here/../go-engine" && go build -tags=nosqlite,noboltdb,nowebtorrent -o "$work/seed" ./testkit/seed)
declare -A magnet
for name in Film Show Evening; do
  "$work/seed" "$work/media/$name" >"$work/$name.magnet" &
  pids+=($!)
  for _ in $(seq 100); do [ -s "$work/$name.magnet" ] && break; sleep 0.2; done
  magnet[$name]=$(cat "$work/$name.magnet")
  [ -n "${magnet[$name]}" ] || { echo "error: no magnet link for $name" >&2; exit 1; }
done

"$adb" start-server
SECONDS=0
until [ "$("$adb" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
  kill -0 "$emulator" 2>/dev/null || { echo "error: the emulator stopped" >&2; exit 1; }
  [ $SECONDS -lt 600 ] || { echo "error: no boot within 10 minutes" >&2; exit 1; }
  sleep 2
done
echo "booted in $SECONDS s"
if [[ $image == *ps16k* ]]; then
  [ "$("$adb" shell getconf PAGE_SIZE | tr -d '\r')" = 16384 ] || { echo 'error: no 16 KB pages' >&2; exit 1; }
fi
sdk=$("$adb" shell getprop ro.build.version.sdk | tr -d '\r')
echo "API level $sdk"

sh() { "$adb" shell "$1" | tr -d '\r'; }
until_ok() { # <seconds> <what> <command>
  local end=$((SECONDS + $1))
  until eval "$3"; do
    [ $SECONDS -lt $end ] || { echo "error: $2" >&2; return 1; }
    sleep 0.5
  done
}

"$adb" install "$apk"
"$adb" install "$e2e"
for scale in window_animation_scale transition_animation_scale animator_duration_scale; do
  sh "settings put global $scale 0"
done
sh 'wm dismiss-keyguard'
# The system's own message about full screen would cover the first video.
sh 'settings put secure immersive_mode_confirmations confirmed'
# Nor may messages about other apps cover ours. That ours stops responding is checked in the log.
sh 'settings put global hide_error_dialogs 1'
# Google's own apps start again and again, and take the processor from the film. On Android 16 this
# once stopped a thread of the system for so long that Android itself crashed.
for package in gms googlequicksearchbox dialer apps.photos apps.messaging apps.safetyhub apps.wellbeing \
  apps.maps apps.youtube.music youtube gm calendar; do
  sh "pm disable-user --user 0 com.google.android.$package" >/dev/null 2>&1 || true
done
echo "processors: $(sh nproc)"
# Android goes on starting for a while, in which even its own screens may not respond.
settled() {
  local total idle before_total before_idle
  read -r before_total before_idle < <(cpu)
  sleep 5
  read -r total idle < <(cpu)
  [ $(((idle - before_idle) * 100)) -ge $(((total - before_total) * 60)) ]
}
cpu() { sh 'cat /proc/stat' | awk '$1 == "cpu" { for (i = 2; i <= 9; i++) t += $i; print t, $5 }'; }
# A slow machine is no fault of the app, so the tests start in any case.
until_ok 240 'Android is still busy, the tests start anyway' 'settled && settled' || true
echo "ready after $SECONDS s"
# Android 8 cannot clear the log, which only makes it longer.
"$adb" logcat -c || true

# Before Android 10 only root may switch Wi-Fi from a command, which the test of mobile data does.
if [ "$sdk" -lt 29 ]; then
  "$adb" root >/dev/null
  "$adb" wait-for-device
fi

echo '--- screens and playback'
sh "am instrument -w -r -e film '${magnet[Film]}' -e show '${magnet[Show]}' -e evening '${magnet[Evening]}' $app.e2e/androidx.test.runner.AndroidJUnitRunner" \
  | tee "$out/instrumentation.txt" | grep -E '^(INSTRUMENTATION_STATUS: (test|stack)=|INSTRUMENTATION_(RESULT|CODE)|OK|FAILURES|Tests run)|AssertionError|StreamingTest\.kt' || true
# The checks below run anyway, to report everything in one go.
screens=0
grep -q '^OK (7 tests)' "$out/instrumentation.txt" || screens=1

echo '--- nothing is left behind'
"$adb" root >/dev/null
"$adb" wait-for-device
uid=$(sh "stat -c %u $data")
playing() { sh 'dumpsys media_session' | grep -A8 "package=$app" | grep -qE 'state=(PLAYING\()?3'; }
start_film() {
  sh "am start -W -a android.intent.action.VIEW -d '${magnet[Film]}' $app/.MainActivity" >/dev/null
  until_ok 60 'playback did not start' playing
}
# Inode 0 means that the app has closed it, and only the kernel is still saying goodbye.
sockets() { sh 'cat /proc/net/tcp /proc/net/tcp6 /proc/net/udp /proc/net/udp6' | awk -v uid="$uid" '$8 == uid && $10 != 0'; }
# Android's resolver, another process, looks up names on behalf of the app. It marks its sockets
# to the name server as the app's, and nobody can end a lookup before it times out.
own_sockets() { sockets | awk '$3 !~ /:0035$/'; }
services() { sh "dumpsys activity services $app" | grep ServiceRecord || true; }
leftovers() { sh "ls -A $data/cache/torrent_stream 2>/dev/null"; }

# Each check runs whatever became of the others, so that one run reports every problem.
stop_command() {
  start_film || return 1
  # Android itself sends this after a notification goes away.
  if [ "$sdk" -ge 29 ]; then sh 'cmd media_session dispatch stop'; else sh 'media dispatch stop'; fi
  sleep 2
  playing || { echo 'another app could stop the player' >&2; return 1; }
}

swipe_away() {
  # The order in which Android ends the activity and the service differs from time to time.
  for _ in 1 2 3; do swipe_away_once || return 1; done
}

swipe_away_once() {
  local ok=0
  start_film || return 1
  [ -n "$(own_sockets)" ] || { echo 'the socket check sees nothing while streaming' >&2; return 1; }
  [ -n "$(services)" ] || { echo 'the service check sees nothing while streaming' >&2; return 1; }
  remove_task || return 1
  # It takes 2 seconds on the busy emulator, and asking for it takes another one.
  until_ok 10 'the service survived the removal of the task' '[ -z "$(services)" ]' ||
    { sh "dumpsys activity services $app; dumpsys activity processes $app" | head -120 >&2; ok=1; }
  until_ok 3 'sockets survived the removal of the task' '[ -z "$(own_sockets)" ]' || { own_sockets >&2; ok=1; }
  until_ok 60 'name lookups go on after the removal of the task' '[ -z "$(sockets)" ]' || { sockets >&2; ok=1; }
  [ -z "$(leftovers)" ] || { echo "left in the cache: $(leftovers)" >&2; ok=1; }
  return $ok
}

remove_task() {
  local task
  if [ "$sdk" -ge 31 ]; then
    task=$(sh 'dumpsys activity activities' | grep -oE "Task\{[^}]*$app[^}]*" | grep -oE '#[0-9]+' | head -1 | tr -d '#')
  else
    task=$(sh 'am stack list' | awk -v app="$app/" '/^Stack id=/ { sub("id=", "", $2); id = $2 } index($0, app) { print id; exit }')
  fi
  [ -n "$task" ] || { echo 'the task was not found' >&2; return 1; }
  sh "am stack remove $task"
}

ready() { sh 'dumpsys media_session' | grep -A8 "package=$app" | grep -qE 'state=([A-Z]+\()?[23]'; }
leave_while_loading() {
  sh "am force-stop $app"
  sh "am start -W -a android.intent.action.VIEW -d '${magnet[Film]}' $app/.MainActivity" >/dev/null
  sh 'input keyevent KEYCODE_HOME'
  local pid
  pid=$(sh "pidof $app")
  sleep 10
  sh "am start -W -n $app/.MainActivity" >/dev/null
  until_ok 60 'the stream was lost after leaving the app' ready || return 1
  [ "$(sh "pidof $app")" = "$pid" ] || { echo 'the app crashed in the background' >&2; return 1; }
}

crash() {
  start_film || return 1
  sh "kill -9 \$(pidof $app)"
  # What a crash in DISK mode can leave.
  sh "mkdir -p $data/cache/torrent_stream/s-old && echo x >$data/cache/torrent_stream/s-old/ring.bin && chown -R $uid:$uid $data/cache/torrent_stream && restorecon -RF $data/cache"
  [ -n "$(leftovers)" ] || { echo 'the leftovers were not created' >&2; return 1; }
  sh "am start -W -n $app/.MainActivity" >/dev/null
  until_ok 10 'the start did not clean the old cache' '[ -z "$(leftovers)" ]'
}

no_large_files() {
  local files
  files=$(sh "find $data /sdcard/Android/data/$app -type f -size +1024k 2>/dev/null | grep -v profile || true")
  [ -z "$files" ] || { echo "$files" >&2; return 1; }
}

# Android itself logs the links that this script opens, so only the lines of the app count.
private_log() {
  "$adb" logcat -d -v threadtime >"$out/logcat.txt"
  local pids hashes found
  pids=$(grep -oE "Start proc [0-9]+:$app/" "$out/logcat.txt" | grep -oE '[0-9]+' | sort -u | tr '\n' ' ')
  [ -n "$pids" ] || { echo 'the app has no line in the log' >&2; return 1; }
  hashes=$(printf '%s\n' "${magnet[@]}" | grep -oE 'btih:[0-9a-zA-Z]+' | cut -d: -f2 | paste -sd'|')
  found=$(awk -v pids="$pids" 'BEGIN { split(pids, p, " "); for (i in p) own[p[i]] } $3 in own' "$out/logcat.txt" |
    tee "$out/app-log.txt" | grep -iE "magnet:|bearer [a-z0-9]|btih|$hashes|Film\.|Show\.S|/stream/" || true)
  echo "the app wrote $(wc -l <"$out/app-log.txt") lines"
  [ -z "$found" ] || { echo "$found" | head >&2; return 1; }
}

# Five films and five ways out, and then not one byte more than before.
stored() { sh "find $data /sdcard/Android/data/$app -type f -not -path '*/code_cache/*' -not -name '*prof*' -exec stat -c '%s %n' {} + 2>/dev/null" | sort -k2; }
zero_trace() {
  local before after
  start_film && sh "input keyevent KEYCODE_BACK" || return 1
  sleep 3
  before=$(stored)
  for i in 1 2 3 4 5; do
    start_film || return 1
    if [ $((i % 2)) = 0 ]; then sh 'input keyevent KEYCODE_BACK'; else remove_task || return 1; fi
    until_ok 10 'the film did not end' '! playing' || return 1
  done
  sleep 2
  after=$(stored)
  echo 'stored after all films:'
  sed "s|$data/||; s|^|  |" <<<"$after"
  [ "$before" = "$after" ] || { diff <(echo "$before") <(echo "$after") >&2; return 1; }
}

# The signals of Android for memory that runs out. The film has to go on.
memory_pressure() {
  start_film || return 1
  for level in RUNNING_LOW RUNNING_CRITICAL; do
    sh "am send-trim-memory $app $level" || true
    sleep 4
    playing || { echo "the film ended at $level" >&2; return 1; }
  done
}

wifi() { sh "svc wifi $1"; }
changing_network() {
  start_film || return 1
  for _ in 1 2 3; do wifi disable; sleep 2; wifi enable; sleep 3; done
  if [ "$sdk" -ge 30 ]; then
    sh 'cmd connectivity airplane-mode enable'; sleep 3; sh 'cmd connectivity airplane-mode disable'
  fi
  # Android needs a while to be back. The far end of the film is not in the buffer.
  sleep 15
  sh 'input keyevent KEYCODE_MEDIA_FAST_FORWARD'
  until_ok 60 'the film did not go on after the changes' playing
}

no_app_crash() {
  ! grep -A3 'FATAL EXCEPTION' "$out/logcat.txt" | grep "Process: $app," &&
    ! grep -E "ANR in $app( |\$)" "$out/logcat.txt"
}

failed=$screens
check() { # <function> <what it shows>
  if "$1"; then echo "ok: $2"; else echo "error: not true: $2" >&2; failed=1; fi
}
check stop_command 'a stop from another app does not end the film'
check swipe_away 'swiping the app away ends the service, the sockets and the cache'
check leave_while_loading 'a stream survives leaving the app while it loads'
check crash 'the first start after a crash cleans the cache'
check no_large_files 'no large file is left'
check memory_pressure 'a film survives a shortage of memory'
check changing_network 'a film survives quick changes of the network and flight mode'
check zero_trace 'repeated films leave nothing behind'
check private_log 'no link, token, address or title is in the log'
check no_app_crash 'the app did not crash and always responded'
[ $screens = 0 ] || echo 'error: the tests of the screens failed, see above' >&2
[ $failed = 0 ] || exit 1
echo PASS
