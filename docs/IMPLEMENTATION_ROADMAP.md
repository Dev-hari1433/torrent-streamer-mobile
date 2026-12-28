# Implementation Roadmap

Status: Phase 2 is complete. Phase 3 is done except for the physical devices in P3.1 and P3.3; section 3 has the details.

## 1. Repository layout

The milestone that creates each part is in brackets.

```text
/
├── LICENSE
├── docs/
│   ├── ARCHITECTURE.md
│   ├── CONTRACTS.md
│   ├── TECH_DECISIONS_AND_RISKS.md
│   ├── IMPLEMENTATION_ROADMAP.md
│   └── RELEASING.md                    How to make a release [P3.5]
├── licences/                           Licence texts that the build does not contain [P3.5]
├── go-engine/
│   ├── go.mod, go.sum                  [M0]
│   ├── third_party/                    The torrent library with our patch [P3.2]
│   ├── torrentengine/                  Package bound by gomobile: facade, events, errors [M0, M4]
│   ├── internal/
│   │   ├── ringstore/                  Slots, presence bitmap, RAM and disk backing [M1]
│   │   ├── scheduler/                  Window, priority bands, slow-peer handling [M2]
│   │   ├── session/                    State machine, metadata, file selection, teardown [M2]
│   │   ├── streamserver/               HTTP Range server [M3]
│   │   └── telemetry/                  Rates, snapshots, piece map [M4]
│   └── testkit/                        Loopback swarm, fault injection, leak checks, and seed, a small sharer [M1, M9]
├── android-app/
│   ├── settings.gradle.kts, build.gradle.kts, gradle.properties, gradlew   [M0]
│   ├── gradle/                         libs.versions.toml, wrapper, verification metadata [M0]
│   ├── engine/                         Receives torrentengine.aar in build/ [M0]
│   ├── e2e/                            Drives the finished APK on a device, from its own process [M9]
│   └── app/src/
│       ├── main/
│       │   ├── kotlin/                 Subpackages: engine, playback, data, ui [M5 to M7]
│       │   └── res/                    Network security config, strings, icons [M5]
│       └── test/                       JVM tests with a fake engine [M5]
├── scripts/
│   ├── build-engine.sh                 gomobile bind with pinned flags [M0]
│   ├── check-16kb.sh                   ELF and ZIP alignment of every .so [M0]
│   ├── test-check-16kb.sh              Proves that check-16kb.sh catches bad libraries [M0]
│   ├── smoke-emulator.sh               Streams to the release APK on an emulator [M0, M9]
│   ├── make-test-media.sh              Videos for that, with add_dolby_vision_box.py [M9]
│   ├── check-needed-libs.sh            No native library depends on a missing one [M9]
│   ├── check-media3-abi.sh             Decision D1 link check, with media3_abi.py [M0]
│   ├── torrent-library.sh              Copies, patches and checks the torrent library [P3.2]
│   ├── fuzz.sh                         Every fuzz test for a given time [P3.4]
│   ├── audit-dependencies.py           Known vulnerabilities in the Android libraries [P3.4]
│   ├── licences.py                     Data of the licence screen [P3.5]
│   ├── release-key.sh                  Checks the signing secrets [P3.5]
│   └── source-archive.sh               Complete source for the GPL [P3.5]
└── .github/workflows/
    ├── ci.yml                          Every pull request [M0]
    └── release.yml                     Signed build on a version tag [P3.5]
```

The AAR is produced at `android-app/engine/build/torrentengine.aar` and is never committed.

### Engine build command

`scripts/build-engine.sh` runs this with the pinned tools:

```bash
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/28.2.13676358"
gomobile bind \
  -target=android/arm64,android/amd64 -androidapi 26 \
  -tags=nosqlite,noboltdb,nowebtorrent \
  -trimpath -ldflags="-s -w -extldflags=-static-libstdc++" \
  -o ../android-app/engine/build/torrentengine.aar ./torrentengine
```

Two builds of one commit give identical libraries if the repository has the same path, even with an empty build cache. The path matters because gomobile writes it into the library's Go build information. Release builds therefore come from CI, where the path is fixed.

## 2. Phase 2: development

```mermaid
flowchart LR
    M0[M0 Build pipeline] --> M1[M1 Ring store]
    M1 --> M2[M2 Scheduler and session]
    M2 --> M3[M3 HTTP server]
    M3 --> M4[M4 Go facade]
    M0 --> M5[M5 Playback service]
    M4 --> M6[M6 Memory, network, lifecycle]
    M5 --> M6
    M5 --> M7[M7 UI]
    M6 --> M9[M9 Integration]
    M7 --> M9
```

M5 and M7 can run beside M1 to M4 by using a fake engine and a local test file.

### M0. Build pipeline

Go module, Gradle project, version catalogue, scripts, and `ci.yml` on `ubuntu-latest` with JDK 21, Go 1.26.12 and NDK r28c.

- A pull request builds the AAR and debug and release APKs, runs tests, and uploads artifacts.
- `check-16kb.sh` passes on the APK and **fails** on a deliberately misaligned library.
- The trial app calls `BuildInfo()` through R8-minified code on an emulator.
- The version set builds on JDK 21 with bytecode target 17.
- Two clean builds of the same commit at the same path produce identical `libgojni.so` files.

### M1. Ring store

`storage.ClientImpl` with RAM and DISK backings and the loopback test kit.

- DISK mode reserves its file with `fallocate`, falling back to `ftruncate`, and never writes zeros at startup.
- Rules S1 to S6 each have a test that fails when the rule is removed. S7 to S9 belong to M2 and M3.
- Never more than `N` slots used, for 32 KiB, 1 MiB, 16 MiB and 32 MiB pieces.
- DISK mode: the directory listing is empty while streaming, occupied space never exceeds 250 MiB, and killing the process frees it.
- The race detector is clean and memory is never unmapped while in use.
- All sizing examples in ARCHITECTURE 5.2 are reproduced by a table test.

### M2. Scheduler and session

Priority bands, eviction, slow-peer handling, bootstrap, metadata, file selection, state machine.

- Pieces complete in playhead order within the first three bands when peers are equal.
- With one of four peers stalled, the blocking piece completes within 5 seconds.
- 500 random seeks on a loopback swarm: no stall over 2 seconds, no wrong bytes, no goroutine growth.
- State machine test covers each allowed transition and rejects the others.
- File-selection tests cover single film, film with sample, season pack, and no video.

### M3. HTTP server

- All contract tests in CONTRACTS 2.7 pass.
- `curl` with a Range above 4 GiB returns the correct bytes from a generated large torrent.
- A disconnected client's handler returns within 100 ms.

### M4. Go facade

- `gomobile bind` output matches the interface in CONTRACTS 1.2.
- Invalid JSON, bad magnets and calls in the wrong state return documented codes and never panic. Input parsers are fuzzed for 10 minutes.
- `Stop` returns within 3 seconds from every state.

### M5. Playback service

`MediaSessionService`, ExoPlayer with FFmpeg audio, HTTP data source, load control, retry policy, Dolby Vision wrapper.

- Plays H.264 and HEVC in MP4 and MKV, and AC3, E-AC3, DTS and TrueHD samples.
- A profile 7 sample shows the HDR10 picture on a phone without a profile 7 decoder.
- Notification and lock-screen controls work with notification permission denied.
- Embedded and external subtitles can be selected.

### M6. Memory, network and lifecycle

- Mode selection and pressure levels follow ARCHITECTURE 5.2 and 8.3, driven by faked memory readings.
- After swipe-away: process sockets closed and directory empty within 3 seconds.
- After `am kill` or a crash: next start leaves the directory empty.
- Wi-Fi to mobile, with mobile allowed: playback continues after at most one rebuffer.
- Rotation does not interrupt playback.

### M7. UI

Home (paste magnet, open `.torrent`, handle `magnet:` links), file picker, player, statistics panel, settings, first-run notice.

- Every engine state and error code has a designed screen or message.
- TalkBack can operate the full path from paste to playback. Touch targets are at least 48 dp.
- Statistics show the fields in CONTRACTS 3.3.
- Starting on mobile data while it is off shows a one-tap "Allow mobile data for this stream?" dialog.
- Settings has the upload cap.
- Playback starts only after the engine leaves `PREBUFFERING`.

### M9. Integration

- CI streams generated videos to the release APK on emulators with Android 16 (16 KB pages) and Android 8: all four FFmpeg sound formats, subtitles, seeks, rotation, background play, Dolby Vision profiles 7 and 5, a switch to mobile data, swipe-away, leaving the app while it loads, and a crash. The engine tests run on x86-64 and ARM64.
- Legally shareable test torrents play from paste to picture on two physical phones and a 16 KB emulator.
- No open defect that loses playback, leaks storage or crashes.

## 3. Phase 3: testing, hardening and shipping

Performance numbers below are targets to measure. If the first measurements show one is unrealistic, it is changed openly in this file.

### Status

| Part | State |
|---|---|
| P3.1 | Emulators with Android 8 and 16, and both page sizes. **Open:** physical phones |
| P3.2 | Measured on simulated lines, see `TestThroughput` and D7. **Open:** real swarms on a phone |
| P3.3 | 500 cycles and all listed faults are tests. **Open:** the 7-hour and 60-minute sessions on a phone |
| P3.4 | Done |
| P3.5 | Done. The first release waits for the phone test |

### P3.1. Device and format matrix

| Dimension | Coverage |
|---|---|
| RAM | 4, 6 or 8, and 12 or 16 GB |
| Android | 8, 12, 14, 16, and 17 for memory limits |
| Pages | 4 KB and 16 KB |
| File size | 2 MB, 700 MB, 4 GB, 20 GB, 50 GB, 80 GB |
| Piece size | 32 KiB, 1, 4, 16, 32 and 64 MiB |

*Accept:* each cell plays or shows its documented message.

### P3.2. Performance

Measured on a controlled swarm that supplies twice the video bitrate.

| Measure | Target |
|---|---|
| First frame after metadata, pieces up to 4 MiB | 3 s or less |
| First frame after metadata, 16 to 32 MiB pieces | Time to download two pieces, plus 2 s |
| Seek inside the ring | 500 ms or less |
| Seek outside the ring | Time to download one piece, plus 1 s |
| Rebuffers in 60 minutes | 0 |
| Memory, 80 GB stream in RAM mode | 700 MiB or less, excluding codecs |

### P3.3. Endurance and faults

- 7-hour background session, past the 6-hour limit that applies to other service types.
- 60-minute 50 GB stream on a 4 GB phone without being killed.
- 500 start, seek and stop cycles: goroutines, file descriptors and memory return to within 5% of baseline.
- Faults: lying peers, peers that stop sending, full storage, repeated network changes, airplane mode, incoming call.

### P3.4. Security and privacy

- Another installed app cannot read the stream without the token.
- Hostile torrents: path traversal names, huge file counts, overlapping sizes, oversized metadata.
- Release logs contain no infohash, title or magnet.
- After 20 streams, app storage contains only settings.
- Parser fuzzing: 30 seconds per target on every pull request, and the seed cases with every test run.
- Known-vulnerability scan of Go and Gradle dependencies.

### P3.5. Release

- `release.yml` runs all tests and then builds signed APKs from a version tag, using a key held in GitHub Secrets. RELEASING.md has the steps.
- Licence notices and the GPL-3.0 text ship with the app, and the complete source with every release (D2, option A).
- Staged release: internal, then a small beta, then public. Each APK has a published SHA-256.

## 4. Definition of done for each milestone

1. Acceptance criteria pass in CI, or on the named device with a recorded result.
2. Go tests run with the race detector and leak checks.
3. Contract changes update CONTRACTS.md in the same pull request.
4. No new dependency without a row in the version table.

## 5. Architecture review checklist

**Decided**

- [x] **Licence.** Keep Jellyfin's GPL-3.0 decoder and distribute the APK under GPL-3.0 (D2, option A).

**Approved changes from the brief**

- [x] **Prefetch is bounded.** 2 to 5% plus 2% of an 80 GB file is 3.2 to 5.6 GB and cannot fit the ring. Prefetch becomes the first window plus the tail piece (ARCHITECTURE 6).
- [x] **Trailing 10 to 15% means of the ring**, not of the file (ARCHITECTURE 5.2).
- [x] **Large-piece torrents do not start instantly.** At least one whole 16 to 32 MiB piece must arrive first (ARCHITECTURE 5.1).
- [x] **Memory polling is added**, because Android 14 to 17 send a playing app no low-memory `onTrimMemory` levels (ARCHITECTURE 8.3).
- [x] **Activity `onDestroy()` does not stop the stream**, as rotation triggers it. The service's does (ARCHITECTURE 8.2).
- [x] **Stream requests need a token header**, since other apps can reach loopback ports (CONTRACTS 2.2).
- [x] **WebTorrent peers are left out**, which also fixes a build failure (D3).

**Approved versions**

- [x] Media3 **1.9.5**, not 1.11.2, to match Jellyfin 1.9.0+1 (D1).
- [x] Go **1.26.12** exactly.
- [x] Compose, Lifecycle and Core held below their newest releases by `compileSdk 36`.
- [x] JDK 21 for builds, with bytecode target 17.

**Approved defaults**

- [x] Mobile data off until the user allows it, for one stream or for good. Once allowed, it has the same limits as Wi-Fi.
- [x] Upload limited to 4 MB/s, also on mobile data. It was 256 KB/s, and off on mobile data, until Phase 3.
- [x] Stream stops after 10 paused minutes.
- [x] Pieces of any usual size can be streamed. Until v1.1, torrents with pieces over 64 MiB were refused.
- [x] GitHub Releases as the assumed channel; Google Play policy not yet researched.
