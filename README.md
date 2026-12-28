<p align="center">
  <img src="docs/images/banner.jpg" alt="Torrent Streamer. Press play while it downloads. No server, no account, nothing kept.">
</p>

<p align="center">
  <a href="https://github.com/Dev-hari1433/torrent-streamer-mobile/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/Dev-hari1433/torrent-streamer-mobile?color=F5B84C&label=release"></a>
  <a href="https://github.com/Dev-hari1433/torrent-streamer-mobile/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/Dev-hari1433/torrent-streamer-mobile/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <img alt="Android 8 or later" src="https://img.shields.io/badge/Android-8%2B-7FD1C0?logo=android&logoColor=white">
  <a href="#licence"><img alt="Source: MIT, APK: GPL-3.0" src="https://img.shields.io/badge/source-MIT%20%C2%B7%20APK%20GPL--3.0-45505C"></a>
</p>

Torrent Streamer plays a video from a magnet link or a `.torrent` file while it is still downloading. The torrent engine runs on the phone itself, and the video passes through a small temporary cache that is emptied when you stop.

<p align="center">
  <a href="https://github.com/Dev-hari1433/torrent-streamer-mobile/releases/latest"><b>Download the APK</b></a>
  &nbsp;·&nbsp; <a href="#how-it-works">How it works</a>
  &nbsp;·&nbsp; <a href="#build-it-yourself">Build it yourself</a>
</p>

<p align="center">
  <img src="docs/images/player.jpg" width="100%" alt="The player with its controls: speed and number of peers at the top, seek bar, lock, sound and subtitles, picture size">
</p>

<table>
  <tr>
    <td width="33%"><img src="docs/images/home.jpg" alt="Home screen: paste a magnet link or open a .torrent file"></td>
    <td width="33%"><img src="docs/images/picker.jpg" alt="List of episodes, sorted by season"></td>
    <td width="33%"><img src="docs/images/settings.jpg" alt="Settings: Fast seek, mobile data, upload limit, connection type"></td>
  </tr>
  <tr>
    <td align="center">Paste a link</td>
    <td align="center">Pick an episode</td>
    <td align="center">Make it yours</td>
  </tr>
</table>

## Features

**Streaming**
- Starts as soon as the first pieces are there, and fetches what the player needs next first.
- Files from a few megabytes to 100 GB and more, in the same small cache: 64 to 512 MB, in memory on most phones.
- **Fast seek**: after a jump, the fastest peers fetch the new place first and the film goes on with the first data that arrives. The last picture stays until then.
- Up to 200 peers over TCP and uTP, on every network, found through trackers, DHT, peer exchange and the local network.
- The same speed on mobile data as on Wi-Fi, and films go on when the phone changes between them.

**Player**
- Gestures: double tap to jump, swipe for brightness, volume and position, hold for double speed, pinch to fill the screen, lock.
- AC3, E-AC3, DTS and TrueHD sound on phones that cannot decode them.
- Subtitles from the file or beside it, with size and timing.
- Picture-in-picture, sound in the background, next episode, and continuing where you stopped until you close the app.
- Live statistics of the swarm, with the time of the last jump, the fast peers and a map of the pieces.

<img src="docs/images/gestures.jpg" width="100%" alt="Swiping sideways over the picture shows the new position before the film jumps there">

**Private by design**
- No server, no account, no ads and no analytics.
- Only your settings are stored. A test checks after every change that no video, link or title stays behind, not even in the log.

## Install

1. On the phone, open the [latest release](https://github.com/Dev-hari1433/torrent-streamer-mobile/releases/latest) and download the APK that ends in `arm64-v8a`.
2. Open it, and allow your browser to install apps if Android asks.
3. Paste a magnet link, or tap one in the browser and choose Torrent Streamer.

You need Android 8 or later on a 64-bit phone. The larger `universal` APK also runs on x86_64 emulators and Chromebooks. `SHA256SUMS.txt` in each release lets you check the download.

> [!IMPORTANT]
> BitTorrent is a public network: others in the same torrent can see your IP address, and your phone uploads parts of the video to them, on mobile data too unless you turn that off. Only stream what you have the right to watch and share. The app has no search and no catalogue.

## How it works

```mermaid
flowchart LR
    SWARM[("BitTorrent<br/>swarm")] <-->|TCP, uTP| ENGINE
    subgraph PHONE["Your phone, one process"]
        direction LR
        ENGINE["Go engine<br/>chooses and checks pieces"] --> RING["Ring cache<br/>64 to 512 MB"]
        RING --> HTTP["Local stream<br/>127.0.0.1"]
        HTTP --> PLAYER["Media3 player<br/>+ FFmpeg sound"]
        PLAYER -.->|position| ENGINE
    end
```

- **The engine** is written in Go around a [patched copy](go-engine/third_party/torrent/PATCHES.md) of [anacrolix/torrent](https://github.com/anacrolix/torrent). A scheduler follows the playhead. After a jump it cancels the old requests, gives the new place to the fastest peers, and asks a second peer for blocks that are late.
- **The cache** is a ring of whole pieces. What you have watched makes room for what comes next, so even a 100 GB film needs no more than 512 MB, apart from rare torrents with pieces of more than 100 MB.
- **The player** is Media3 ExoPlayer with a Compose interface. It reads from a server that only this phone can reach, with a new secret token for each stream.

Every piece is checked against the torrent's hash. With Fast seek, which is on by default, the player may read a piece while it is still arriving. If the check then fails, the piece is thrown away and fetched again, which can show as a short glitch. With Fast seek off, the player only gets checked data, and jumps take longer.

### Speed

**Jumps.** The time until the first 2 MiB arrive after a jump to a place that is not loaded yet, in a simulated swarm (median of five jumps):

| Film | v1.0 | v1.1 with Fast seek |
|---|---|---|
| 30 GB, 16 MiB pieces | 0.95 s | **0.48 s** |
| 120 GB, 64 MiB pieces | 2.70 s | **0.46 s** |

`go test -tags=nosqlite,noboltdb,nowebtorrent -run TestClimaxSeek -v ./testkit` in `go-engine` repeats this test for the current version.

**Download.** The unpatched library let each connection stand idle between batches of requests. This is what changed on simulated lines, with 1 MiB pieces, measured for v1.0:

| Peers | Distance (round trip) | Unpatched | Patched |
|---|---|---|---|
| 1 | 50 ms | 16.8 MB/s | **145.9 MB/s** |
| 1 | 150 ms | 7.1 MB/s | **43.1 MB/s** |
| 5 | 50 ms | 29.2 MB/s | **421.9 MB/s** |
| 30, each limited to 2 MB/s | 50 ms | 28.4 MB/s | **58.5 MB/s** |

In real use the swarm and your connection set the limit.

## Build it yourself

You need JDK 21, Go 1.26.12, and the Android SDK with platform 36 and NDK 28.2.13676358.

```bash
git clone https://github.com/Dev-hari1433/torrent-streamer-mobile.git
cd torrent-streamer-mobile
export ANDROID_HOME=~/Android/Sdk

scripts/build-engine.sh                      # Go engine as an Android library
cd android-app && ./gradlew :app:assembleDebug
```

The APKs are then in `android-app/app/build/outputs/apk/debug/`.

| Tests | Command |
|---|---|
| Engine | `cd go-engine && go test -tags=nosqlite,noboltdb,nowebtorrent ./...` |
| App logic and lint | `cd android-app && ./gradlew :app:testDebugUnitTest :app:lintDebug` |

CI runs both, the engine on x86-64 and ARM64 with the race detector. It then streams generated films to the release APK on emulators with Android 8 and Android 16 (16 KB pages).

### Where things are

| Folder | What it holds |
|---|---|
| `android-app/app` | The app: Kotlin, Compose, Media3 |
| `android-app/e2e` | Screen tests for the emulators |
| `go-engine` | Engine, scheduler, ring cache, local server |
| `scripts` | Builds, checks and test media |
| `docs` | Design and decisions |

## Documentation

- [Architecture](docs/ARCHITECTURE.md): cache, scheduler, peers, network changes
- [Contracts](docs/CONTRACTS.md): what the app and the engine say to each other
- [Decisions and risks](docs/TECH_DECISIONS_AND_RISKS.md): versions and why they were chosen
- [Releasing](docs/RELEASING.md): signing and publishing a version

## Known limits

- One stream at a time, and no way to keep a download.
- Dolby Vision profile 5 needs a phone with a Dolby Vision decoder. Other phones show an explanation instead of wrong colours.
- Stereo TrueHD tracks are not supported, because [they stop the player](https://github.com/androidx/media/issues/1843).
- Torrents with very large pieces need a bigger cache, because five pieces must fit: 640 MB for pieces of 128 MiB. If memory is short, the cache moves to temporary storage. Pieces above about 800 MB cannot be streamed.

## Licence

The source code is under the [MIT licence](LICENSE). The APKs also contain Jellyfin's FFmpeg decoder, so they are distributed under the [GNU GPL 3.0](licences/GPL-3.0.txt), and each release comes with its complete source. The app lists every library and its licence under Settings.
