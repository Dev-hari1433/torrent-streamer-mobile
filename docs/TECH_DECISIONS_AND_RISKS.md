# Technology Decisions and Risks

Status: approved on 27 December 2026. Versions checked on 27 December 2026 against Maven Central, Google Maven, the Go module proxy and the Android SDK repository.

## 1. Locked versions

"Built" means the version was part of a throwaway release APK made in Phase 1 with R8, `compileSdk 36`, `targetSdk 36`, `minSdk 26` and the real Go engine library. That APK was built but not run on a device.

### Engine

| Component | Version | Checked | Rationale |
|---|---|---|---|
| Go | **1.26.12** | Built | `anacrolix/torrent` v1.66.2 requires at least 1.26.12, so this is the only release that fits both the library and the requested 1.24 to 1.26 range |
| `anacrolix/torrent` | **v1.66.2**, patched copy | Built, prototyped | The ring-store rules were checked against this exact source. See decision D7 |
| `golang.org/x/mobile` | **v0.0.0-20261210021432-8278c22f72ca** | Built | It has no tagged releases, so the commit is pinned as a Go tool dependency |
| Android NDK | **r28c (28.2.13676358)** | Built | Last r28 release; 16 KB alignment by default |
| Go build tags | `nosqlite,noboltdb,nowebtorrent` | Built | See decision D3 |

### Android

| Component | Version | Checked | Rationale |
|---|---|---|---|
| Android Gradle Plugin | **9.5.3** | Built | Current stable |
| Gradle | **9.9.4** | Built | Current stable |
| JDK | **21** | Built | Approved change from 17, for CI and local builds. Java and Kotlin bytecode target stays at 17 |
| Kotlin and Compose compiler plugin | **2.3.21** | Built | Mature line that works with every library here. 2.5.0 is available but brand new |
| Compose BOM | **2026.06.01** | Built | Newest BOM checked that accepts `compileSdk 36`. The 2026.09.00 BOM needs 37 |
| Material 3 | **1.4.0**, from the BOM | Built | |
| `androidx.media3` (all modules) | **1.9.5** | Built | See decision D1 |
| `org.jellyfin.media3:media3-ffmpeg-decoder` | **1.9.0+1** | Built | Newest published |
| `core-ktx` | **1.18.0** | Built | 1.19 and later need 37 |
| `activity-compose` | **1.13.1** | Built | |
| `lifecycle-*-compose` | **2.10.0** | Built | 2.11.1 needs 37 |
| `datastore-preferences` | **1.2.1** | Built | |
| Coroutines | **1.11.0** | Built | |
| `kotlinx-serialization-json` | **1.11.0** | Built | |
| Guava | **33.8.0-android** | Built | Raised from the 33.3.1 that Media3 asks for, because of GHSA-xxph-c9ww-hj94 |
| Tests: `junit`, `kotlinx-coroutines-test` | **4.13.2**, **1.11.0** | Built | |
| Emulator tests: `androidx.test:runner`, `androidx.test.ext:junit`, `uiautomator` | **1.7.0**, **1.3.0**, **2.3.0** | Built | |

Not used: OkHttp, as Media3's own HTTP source reaches the loopback server, and Navigation, as the screen follows from the stream state.

`compileSdk 36` is what holds several libraries back. Raising only `compileSdk` to 37 would unlock newer versions without changing runtime behaviour, but it was specified as 36 and nothing here needs more.

**Pinning rules.** Versions live only in `gradle/libs.versions.toml` and `go.mod`. No version ranges. Gradle dependency verification and `go.sum` are committed. A Media3 update must repeat the check in D1.

## 2. Decisions

### D1. Media3 1.9.5 with Jellyfin FFmpeg 1.9.0+1

The Jellyfin artifact declares Media3 1.9.0, and the newest Media3 is 1.11.2.

Phase 1 extracted all 97 references the Jellyfin classes make to Media3 or to themselves and resolved them against four versions:

| Media3 | Missing references |
|---|---|
| 1.9.0 | 0 |
| **1.9.5** | **0** |
| 1.10.2 | 0 |
| 1.11.2 | 0 |

**Decision: 1.9.5.** It has the same minor version Jellyfin compiled against, plus bug fixes. Gradle raises Jellyfin's 1.9.0 dependency to 1.9.5. The table shows that 1.11.2 also links, but linking does not prove identical renderer behaviour. Move up when Jellyfin publishes a matching build. `scripts/check-media3-abi.sh` repeats the check in CI. It also counts class references, so its total is 155.

### D2. GPL consequence of the Jellyfin decoder: option A approved

Jellyfin publishes its decoder under **GPL-3.0**. This repository is MIT. MIT source may be combined with GPL code, but an APK containing both has to be distributed under GPL-3.0 terms, including offering the complete corresponding source.

| Option | Effect |
|---|---|
| **A. Keep Jellyfin; distribute the APK under GPL-3.0 (approved 27 December 2026)** | No extra work. Repository source can stay MIT. The app cannot be distributed as closed source |
| B. Build Media3's own FFmpeg extension with an LGPL configuration | Avoids GPL. Adds an FFmpeg cross-compile to CI and its upkeep, about one extra milestone |
| C. Drop software audio decoding | TrueHD and DTS tracks are silent on most phones |

`anacrolix/torrent` is MPL-2.0: changes to its files must be shared, and it can be combined with any option. Dolby and DTS formats may also carry patent obligations for commercial distribution. This section is an engineering reading, not legal advice.

### D3. Engine build tags

`gomobile bind` with default tags **fails to link** on Go 1.26: `github.com/wlynxg/anet: invalid reference to net.zoneCache`. The package comes in through WebTorrent's WebRTC stack. Two fixes exist:

- **`nowebtorrent` (chosen).** Removes the WebRTC stack. Cost: browser-based WebTorrent peers are unreachable; TCP and uTP peers are unaffected.
- `-ldflags=-checklinkname=0`. Keeps WebRTC but turns off a linker safety check.

The uTP library contains C++, which made `libgojni.so` need `libc++_shared.so`. gomobile does not package that file, and the app crashed at start on the emulator. The engine therefore links libc++ statically, and `build-engine.sh` rejects any library that Android does not provide.

`nosqlite` and `noboltdb` remove piece-completion databases, which would write to disk and are meaningless for a ring. The resulting engine was 13.4 MB for `arm64-v8a` and 14.5 MB for `x86_64`, uncompressed, in Phase 1; static libc++ and the full engine add under 1 MB.

### D4. Whole-piece ring outside the Go heap

See ARCHITECTURE sections 5.1 and 5.3. Rejected: a chunk-level ring that serves unverified data, and the library's file storage with deletion afterwards, which would allocate up to the full file.

### D5. One process and one HTTP server

A custom Media3 `DataSource` calling Go directly would avoid the local port but would copy every byte across the gomobile boundary. HTTP also gives standard Range and cancellation behaviour, and can be tested with `curl`.

### D6. Bounded prefetch replaces fixed percentages

ARCHITECTURE section 6. Literal 2 to 5% plus 2% of an 80 GB file is 3.2 to 5.6 GB, which cannot fit a 350 MB ring.

### D7. A patched copy of the torrent library

In the first phone test films stopped again and again on a 300 Mbit/s line. The cause was in the library: it asked a peer for more only once everything it had asked for before had arrived. At 50 ms and 1 MiB pieces, one peer gave 17 MB/s in a simulation; with the change it gives 146 MB/s. No setting changes that.

The engine therefore builds from a copy in `go-engine/third_party/torrent` with the changes that `PATCHES.md` there lists. `scripts/torrent-library.sh check` runs in CI and proves that the copy is upstream plus `torrent.patch`, and nothing else. Cost: an update of the library means applying the patch again. The licence (MPL-2.0) asks for the changed files to be public, which they are here.

### D8. One small and one universal APK

Phones get an APK with only `arm64-v8a` (18.6 MB); the universal one adds `x86_64` for emulators and Chromebooks (35.5 MB). 32-bit phones are not supported by the engine, so the 32-bit decoder is left out, and Android refuses the installation there instead of letting the app crash.

## 3. Risk register

Likelihood and impact are rated Low, Medium or High before mitigation.

### R1. Android kills the app during a 50 GB stream on a 4 GB phone

Likelihood **High**, impact **High**.

File size does not drive memory use here; the ring does. The danger is ring, codecs, Go heap and Java heap together on a phone with little to spare. Android 17 adds a second mechanism: **per-app memory limits based on device RAM**, applied to all apps whatever their target SDK. Google does not publish the thresholds in the documentation reviewed, and the exit description names anonymous memory, which is what a RAM ring is.

| Mitigation | Detail |
|---|---|
| Automatic DISK mode | Under 1.5 GiB available, low-RAM devices, or after a previous memory kill |
| Learn from exits | At start, read `ApplicationExitInfo`. `REASON_LOW_MEMORY`, `REASON_MEMORY_LIMITER`, or `REASON_OTHER` with a description containing `MemoryLimiter` forces DISK for the next streams. Only kills in the last 7 days while the app was in use count, as Android kills cached apps for memory all the time |
| Ring outside the Go heap | No garbage-collector over-allocation |
| Small ExoPlayer buffer | 32 MiB, or 64 MiB with 6 GB of memory or more, instead of 125 MiB |
| Pressure levels 1 to 3 | ARCHITECTURE section 8.3, using polling because Android 14 to 17 do not deliver the running-app `onTrimMemory` levels |
| Foreground media service | Lowers kill priority while playing |

*Residual:* a kill is still possible with heavy apps in the background. The user returns to the start screen and nothing is left on disk.
*Verify:* 60-minute 50 GB stream on a 4 GB device, and with `am memory-limiter manual` on Android 17.

**Related flash-wear cost.** In DISK mode every streamed byte is written once. An 80 GB film writes 80 GB to flash even though only 250 MB is occupied. The app shows this for files over 20 GB in DISK mode.

### R2. 16 KB alignment regressions

Likelihood **Medium**, impact **High**: the library fails to load on 16 KB devices, and Google Play requires support.

Phase 1 results: `libgojni.so` and `libffmpegJNI.so` have `0x4000` LOAD alignment on both ABIs, and all eight libraries in the trial APK passed `zipalign -c -P 16`.

| Pitfall | Mitigation |
|---|---|
| Building with an older NDK found on the runner | Workflow sets `ANDROID_NDK_HOME` to 28.2.13676358 and fails if it is missing |
| A dependency adds an unaligned library | CI checks **every** `.so` in the final APK, not only ours |
| ELF aligned but ZIP not | `zipalign -c -P 16 -v 4` on the APK |
| `mmap` offsets assuming 4 KB pages | Use `os.Getpagesize()`; slots rounded up to page size |
| Passing checks but crashing | Smoke test on a 16 KB emulator image |

### R3. Dolby Vision profile 7, TrueHD and DTS

Likelihood **High** for remuxes, impact **Medium**.

**Video.** Media3 1.9.5 falls back to HEVC for Dolby Vision profiles 4 and 8, but **not for profile 7**, the format used on UHD Blu-ray **[verified in the 1.9.5 bytecode]**. On phones without a profile 7 decoder, playback fails or uses an unsuitable decoder. Media3 1.12 (release candidate) adds a profile 7 fallback.

| Case | Behaviour |
|---|---|
| Profile 7, decoder present | Use it |
| Profile 7, no decoder | Wrap the extractor output so the track is presented as `video/hevc` with its HDR10 colour information. The HDR10 base layer plays; the enhancement layer is ignored |
| Profile 8.1 and 8.4 | Media3's own fallback |
| Profile 5, no decoder | No compatible base layer exists. Show "not supported on this phone" rather than green and purple video |
| HDR10 on an SDR screen | Rely on the platform's tone mapping and test per device |
| No HEVC 10-bit hardware decoder | Not supported. Software 4K HEVC decoding is too slow |

Remove the wrapper once Media3 1.12 or later is adopted.

**Audio.** The Jellyfin library contains AC3, E-AC3, TrueHD, MLP and DTS (`dca`) decoders **[verified in the binary]**. `EXTENSION_RENDERER_MODE_ON` prefers the phone's decoder and falls back to FFmpeg.

- **Two-channel TrueHD does not decode**, a known Media3 bug ([issue 1843](https://github.com/androidx/media/issues/1843)); 5.1 and 7.1 do. The app shows such tracks as not supported and plays another one.
- Atmos and DTS:X object data is lost; the channel bed plays.
- TrueHD can cost noticeable CPU. If the file has an AC3 or E-AC3 companion track, it is offered under "Audio".
- Whether multichannel output reaches a phone's speakers correctly needs device testing.

**Large MP4 index.** Media3 loads the MP4 `moov` into the Java heap. For very long or large MP4s this may take tens of megabytes. Tested in Phase 3; MKV is unaffected.

### R4. Foreground service and notification rules

Likelihood **Medium**, impact **High**.

| Rule | Design |
|---|---|
| Android 14+: type and matching permission | Service declares `mediaPlayback`; manifest has `FOREGROUND_SERVICE` and `FOREGROUND_SERVICE_MEDIA_PLAYBACK` |
| Android 15+: 6-hour limit | Applies to `dataSync` and `mediaProcessing`. We use neither |
| Android 12+: limits on starting from background | Playback starts only from a visible screen |
| Android 13+: `POST_NOTIFICATIONS` | Media-session notifications are exempt, so playback does not depend on it. The app does not request it |
| Service only in the foreground while playing | Media3 manages this, including leaving after 10 paused minutes |
| `mediaPlayback` used for downloading alone | Not done. Metadata lookup happens only with the app open |

*Later:* targeting Android 17 (SDK 37) blocks local-network access unless `ACCESS_LOCAL_NETWORK` is granted. That would affect LSD and peers on the same Wi-Fi; loopback traffic within the same user profile is not affected. Not needed at `targetSdk 36`.

### R5. Goroutine leaks and leftover sockets

Likelihood **Medium**, impact **High**: battery drain, blocked ports, or a crash from unmapped memory.

| Mitigation | Detail |
|---|---|
| One root context per session | Everything we start derives from it |
| Newer request cancels older | Rapid seeks leave at most one video handler |
| Ordered teardown with limits | ARCHITECTURE section 8.1 |
| Reader counts on slots | Memory is unmapped only when unused, otherwise deliberately leaked and reported |
| New port for each session | A lingering socket cannot block the next stream |
| `onTaskRemoved` override | Media3's default would keep streaming after swipe-away |

The Phase 1 prototype returned to its starting goroutine count after 80 seeks, 40 of them cancelled.
*Verify:* a leak check on every Go test, plus 500 start, seek and stop cycles.

### R6. The swarm is slower than the film

Likelihood **High** for remuxes, impact **High**. An 80 GB two-hour film needs a sustained 89 Mbit/s, above what many swarms and Wi-Fi links provide. Software cannot fix this. The app compares rates before and during playback, and the ring covers only short dips.

### R7. A library panic ends the app

Likelihood **Low**, impact **High**. Go cannot recover a panic in another goroutine, so one inside the torrent library kills the process. The torrent library parses hostile input and has several internal assertions. Mitigation: pinned version, fuzzing of our own inputs, private crash logs through `ApplicationExitInfo`, and cold-start cleanup.

### R8. Upstream changes break the storage rules

Likelihood **Medium**, impact **High**. Rules S1 to S9 in ARCHITECTURE section 5.5 rely on behaviour the library does not promise. Mitigation: exact pin, and a loopback-swarm test suite that must pass before any upgrade. Since Phase 3 the library is a patched copy (D7), which adds work to an upgrade. Known vulnerabilities in it are looked up by `scripts/audit-dependencies.py`, as `govulncheck` cannot see its version.

### R9. Distribution, legal use and privacy

Likelihood **Medium**, impact **High**. App stores may review torrent apps strictly, and Google Play policy for this category was not researched in Phase 1. The app contains no search, catalogue or links. Users see that BitTorrent reveals their IP address and that they are responsible for having rights to the content. GitHub Releases is the assumed channel until you choose otherwise.

## 4. Sources

- `anacrolix/torrent` v1.66.2 source and changelog, read from the Go module proxy
- [Android 17 changes for all apps](https://developer.android.com/about/versions/17/behavior-changes-all): memory limits, loopback
- [Local network permission](https://developer.android.com/privacy-and-security/local-network-permission)
- [ComponentCallbacks2](https://developer.android.com/reference/android/content/ComponentCallbacks2): trim levels
- [Foreground service timeouts](https://developer.android.com/develop/background-work/services/fgs/timeout)
- [Notification permission exemptions](https://developer.android.com/develop/ui/compose/notifications/notification-permission#exemptions)
- [Media3 background playback](https://developer.android.com/media/media3/session/background-playback)
- [16 KB page sizes](https://developer.android.com/guide/practices/page-sizes)
- [Media3 issue 3486](https://github.com/androidx/media/issues/3486): Dolby Vision profile 7
