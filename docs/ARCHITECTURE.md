# Architecture

Status: approved on 27 December 2026. Phase 2 implements it.
Companion documents: [CONTRACTS.md](CONTRACTS.md), [TECH_DECISIONS_AND_RISKS.md](TECH_DECISIONS_AND_RISKS.md), [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md).

Statements marked **[verified]** were checked in Phase 1 against the pinned library source or with a throwaway test. Performance numbers are targets unless marked that way.

## 1. Goals and boundaries

The app plays a video from a magnet link or `.torrent` file on an Android phone, with no backend and without keeping the file.

| Requirement | How the design meets it |
|---|---|
| Zero backend | Peer discovery, download, verification and HTTP serving run in the app process |
| 2 MB to 80 GB+ | A fixed-size ring of whole torrent pieces, sized from file size, piece size and free RAM |
| No permanent storage | RAM ring by default; an unlinked, fixed-size cache file on low-RAM devices |
| Fast start and seek | Priority bands around the playhead, bounded head and tail prefetch, immediate cancellation of superseded requests |
| Android 8 to 16 | `minSdk 26`, `compileSdk 36`, `targetSdk 36`, `mediaPlayback` foreground service, 16 KB pages |

Out of scope: content search or indexing, a download-to-keep mode, casting, playback in third-party players, 32-bit devices, and more than one active stream.

## 2. System context

```mermaid
flowchart LR
    User([User]) -->|magnet or .torrent| UI
    subgraph APP["Single app process"]
        UI["Compose UI + ViewModel"]
        SVC["PlaybackService<br/>MediaSessionService"]
        EXO["Media3 ExoPlayer<br/>+ FFmpeg audio"]
        CTRL["EngineController (Kotlin)"]
        subgraph GO["torrentengine.aar (Go)"]
            FAC["gomobile facade"]
            TOR["anacrolix/torrent client"]
            SCH["Window scheduler"]
            RING["Ring store<br/>RAM or DISK"]
            HTTP["HTTP server<br/>127.0.0.1:ephemeral"]
        end
    end
    UI <--> SVC
    SVC --> EXO
    SVC --> CTRL
    CTRL <-->|calls and JSON events| FAC
    FAC --> TOR
    FAC --> SCH
    EXO <-->|GET with Range, 206| HTTP
    HTTP --> SCH
    HTTP --> RING
    SCH -->|piece priorities| TOR
    TOR <-->|verified pieces| RING
    TOR <-->|TCP, uTP, DHT, PEX, LSD, trackers| SWARM[(BitTorrent swarm)]
```

Everything runs in **one process**. The Go engine is owned by `PlaybackService`, not by an Activity, so rotation or closing the player screen does not affect it. A separate `:engine` process was rejected: it would need its own foreground service and add IPC, while Android would still account the memory to the app.

## 3. Data flow

```mermaid
sequenceDiagram
    autonumber
    participant UI as Compose UI
    participant K as EngineController
    participant G as Go engine
    participant R as Ring store
    participant H as HTTP server
    participant X as ExoPlayer
    UI->>K: open(magnet)
    K->>G: OpenMagnet
    G->>G: DHT + PEX + LSD + trackers
    G-->>K: METADATA_READY with file list
    K->>G: SelectFile(index, memory policy)
    G->>R: allocate slots
    G-->>K: stream URL and token
    K->>X: setMediaItem, prepare, playWhenReady
    X->>H: GET Range bytes=0-
    H-->>X: 206 headers at once
    H->>G: move window to byte 0
    G->>R: verified pieces
    R-->>H: bytes
    H-->>X: body
    Note over X,H: MKV Cues or a trailing MP4 moov cause a jump to the tail, then back
    loop while playing
        G->>R: evict pieces behind the trailing window
        G-->>K: telemetry at 1 Hz
    end
```

Metadata comes from the swarm or a `.torrent` file. The info dictionary is accepted only if its hash equals the infohash.

## 4. Component responsibilities

| Component | Owns | Must not do |
|---|---|---|
| `EngineController` | The only caller of the Go API; state machine; memory and network policy | Run Go calls on the main thread |
| `PlaybackService` | Player, `MediaSession`, engine lifetime, teardown | Outlive its stream |
| Go facade | Input validation, session identity, event ordering, panic recovery | Expose Go types other than strings, bytes and numbers |
| Window scheduler | **All** piece priorities; one goroutine | Hold the store mutex while calling the torrent client |
| Ring store | Slots, chunk presence, eviction | Call back into the torrent client |
| HTTP server | Range parsing, auth, supersede and cancel | Decide priorities itself |

## 5. Ring-buffer storage backend (Go)

### 5.1 The unit is a whole piece

BitTorrent v1 can verify data only after a whole piece has arrived, so the smallest safe unit to store, evict and serve is a piece. The ring is an array of **slots**, each exactly one piece long, plus a map from piece index to slot. "Ring" describes the sliding window; slots are reused in any order.

One consequence cannot be engineered away: with 32 MiB pieces, the first frame needs at least one full 32 MiB piece. At 10 MB/s that is about 3.4 seconds before any tail prefetch. Large remuxes will not start instantly. The UI shows prebuffer progress instead of a bare spinner.

Serving unverified chunks (`Reader.SetResponsive`) is rejected, because a malicious peer could then feed arbitrary bytes to native media parsers.

### 5.2 Sizing

Inputs: file size `S`, piece length `P`, `availMem`, `lowMemory`, `isLowRamDevice()`, and the reason for the previous process exit.

**Mode**

```text
RAM  if availMem >= 1.5 GiB
     and not lowMemory and not isLowRamDevice()
     and the previous exit was not LOW_MEMORY or a memory-limiter kill
DISK otherwise
```

**Ring bytes in RAM mode**

```text
target = 64 MiB                             S <  1 GiB
         64 -> 96 MiB, linear                1 GiB <= S <  4 GiB
         96 -> 250 MiB, linear               4 GiB <= S < 20 GiB
         250 -> 350 MiB, linear             20 GiB <= S <= 80 GiB
         350 MiB                             S > 80 GiB
         512 MiB                             S >= 25 GB, on a phone with 8 GB of memory
                                             (7 GB reported) and 3 GiB of it free
ring   = max(target, 5 * P)     # five slots is the working minimum
```

There is no limit on the size of a file. Torrents of 100 GB and more can have pieces of 64 or 128 MiB, and `5 * P` can then exceed 350 MiB. Such a ring stays in RAM if four of them would fit into the free memory, and goes to DISK otherwise. Only pieces above 819 MiB give `E_PIECE_TOO_LARGE`. The 1.5 GiB threshold keeps the ring under a quarter of free memory. A file smaller than the ring gets `ceil(S / P) + 1` slots and is never evicted during playback, still without touching disk.

**Ring bytes in DISK mode**: 200 MiB for `S < 20 GiB`, otherwise 250 MiB, or `5 * P` if that is more. The file is reserved before the start, so too little space gives `E_NO_SPACE` at once.

**Division of slots**, for `N = floor(ring / P)`:

| Region | Slots | Purpose |
|---|---|---|
| Trailing `T` | `max(1, round(0.125 * N))` | Short rewinds. This is 10 to 15% **of the ring**, not of the file |
| Anchor `A` | `clamp(2% of S in pieces, 1, N / 8)`, at least 1, while starting; then 0 | Holds the tail (Cues or `moov`) until the player has started. Afterwards one slot is lent to subtitle fetches |
| Index | 1, once the player has read the tail | Keeps the piece with the Cues or `moov` for the whole session, unless the ring has only five slots |
| Spare `E` | 1 | Absorbs chunks still in flight when the window moves |
| Forward `F` | `N - T - A - E` | Current piece plus read-ahead |

| Example | Ring | N | T | F while playing |
|---|---|---|---|---|
| 2 MB clip, 32 KiB pieces | whole file | 63 | n/a | whole file |
| 700 MB, 1 MiB pieces | 64 MiB | 64 | 8 | 55 |
| 4 GiB, 4 MiB pieces | 96 MiB | 24 | 3 | 20 |
| 20 GiB, 16 MiB pieces | 250 MiB | 15 | 2 | 12 |
| 80 GiB, 16 MiB pieces | 350 MiB | 21 | 3 | 17 |
| 80 GiB, 32 MiB pieces | 350 MiB | 10 | 1 | 8 |
| 30 GB, 16 MiB pieces, 8 GB phone | 512 MiB | 32 | 4 | 27 |
| 200 GiB, 128 MiB pieces, 8 GB phone | 640 MiB | 5 | 1 | 3 |
| Low-RAM phone, 32 MiB pieces | 250 MiB disk | 7 | 1 | 5 |

For an 80 GB, two-hour film the average rate is about 11 MB/s (89 Mbit/s). The 32 MiB row therefore holds roughly 24 seconds ahead. If the swarm cannot sustain the film's bitrate, no buffer of this size prevents rebuffering. The UI compares the two rates and says so.

### 5.3 Memory placement

- **RAM mode** maps the ring with anonymous `mmap`, outside the Go heap. A 350 MiB Go allocation would count toward garbage-collector pacing and could let the heap grow to about twice its live size.
- **DISK mode** creates one file in `cacheDir/torrent_stream`, **unlinks it immediately**, reserves its full size with `fallocate`, and works through the open descriptor. If the file system does not support `fallocate` (`EOPNOTSUPP`), it uses a sparse `ftruncate` after checking free space. It never writes zeros at startup. The kernel frees the space when the process dies for any reason, so even a crash leaves no video data. The directory wipe remains as a second line of defence.
- The Go heap gets `debug.SetMemoryLimit(160 MiB)` and `GOGC=50`. This limit does not cover the mapped ring.
- ExoPlayer's default video buffer target is 125 MiB on the Java heap **[verified: `DefaultLoadControl.DEFAULT_VIDEO_BUFFER_SIZE = 131072000`]**. The Go ring is the real buffer, so ExoPlayer is configured with a 32 MiB target, or 64 MiB on phones with 6 GB of memory or more, where it reads ahead 15 to 50 seconds.

| Budget, 80 GB stream | Upper bound |
|---|---|
| Ring, below 8 GB of memory | 350 MiB |
| Go heap, 200 peers | 160 MiB |
| ExoPlayer sample buffer | 64 MiB |
| Java heap and UI | 80 MiB |
| Native FFmpeg and other | 40 MiB |
| **Total, excluding codec memory** | **about 690 MiB** |

### 5.4 Slot lifecycle

```mermaid
stateDiagram-v2
    [*] --> FREE
    FREE --> FILLING: first wanted chunk
    FILLING --> VERIFIED: hash passes, MarkComplete
    FILLING --> FREE: hash fails, or window moved away
    VERIFIED --> EVICTING: outside trailing and forward windows
    EVICTING --> FREE: reader count reaches 0
```

Each slot holds its piece index, a state, a **chunk-presence bitmap** (one bit per 16 KiB), and a reader count. Reads increase the count under the mutex, copy outside it, then decrease it. A slot with readers is never reused or unmapped.

### 5.5 Rules that prevent corrupt hashes and stalls

These come from reading `anacrolix/torrent` v1.66.2 and testing a prototype against a real loopback swarm.

| # | Rule | What happens otherwise |
|---|---|---|
| S1 | Reading any chunk not marked present returns `errEvicted`, never zero-filled bytes | The piece fails its hash with no I/O error, so the library treats the peer as malicious. **[verified]** The prototype without the bitmap lost its only peer and stalled; with it, all seeks passed |
| S2 | `WriteAt` for an unwanted piece discards the chunk and returns success | **[verified]** A write error makes the library disable downloading for the whole torrent |
| S3 | After eviction, the scheduler calls `Piece.UpdateCompletion()` | The library believes it still has the piece. It recovers only after failed reads |
| S4 | `MarkComplete` returns an error if the slot has gone | The piece would be recorded as complete with no data behind it |
| S5 | `Completion()` always answers `Ok: true` from the slot table | Unknown completion triggers hash checks of empty storage |
| S6 | Torrents are added with `DisableInitialPieceCheck` | 5,000 pointless hash checks at start on an 80 GB torrent. S5 alone also prevents them, so this is a second safeguard |
| S7 | `Capacity` reports `N - T` slots, read from an atomic | It is called under the client lock. Pieces wanted at any priority consume it, even when complete **[verified]**, while trailing slots have priority none and are not counted |
| S8 | The number of pieces above priority none never exceeds `Capacity` | Requesting stops part-way through the priority order |
| S9 | HTTP requests read the ring themselves, not through the library's `Reader` | `Reader` gives out only checked pieces, and its read-ahead would fight the scheduler |
| S10 | Before a piece is wanted again after its slot has gone, the scheduler calls `Torrent.ForgetPiece` | The library would count the lost blocks as present, fetch only the others, fail the check, and load the whole piece again |

### 5.6 Locking and deadlock avoidance

Lock order is **torrent client lock, then store mutex**. The library calls the store, and may hold its own lock while doing so. Therefore:

1. The store mutex is a leaf lock. No code holding it calls the library, logs through a callback, or blocks on a channel.
2. Evicted piece indexes go into a small set guarded by the store mutex, and a non-blocking signal wakes the scheduler. A bounded channel would be able to block or drop an entry.
3. The scheduler is the only goroutine that calls `SetPriority` and `UpdateCompletion`.
4. HTTP handlers send the scheduler a "latest position" value that overwrites the previous one, so fast scrubbing cannot build a queue.
5. Telemetry is a copied snapshot. Kotlin callbacks run on a dedicated goroutine with no locks held.

### 5.7 Eviction

When the playhead enters piece `c`, the scheduler:

1. Computes `keep = [c - T, c + F)` plus the anchor.
2. Sets priority none for pieces leaving the set, so no new requests are issued for them.
3. Asks the store to release slots outside `keep`. Slots with readers are released when the last reader finishes.
4. Calls `UpdateCompletion()` for each evicted piece.
5. Raises priorities for pieces entering the window.

Playback advances in whole pieces, so the trailing window is between `T - 1` and `T` pieces of already-played data. ExoPlayer also has decoded-ahead samples, so the byte position served by HTTP is slightly ahead of the picture. A rewind beyond the trailing window is a normal seek.

A peer may ask for a piece that was announced and has since been evicted. The library rejects such requests when storage is capped **[verified]**. Seeding is limited to verified pieces in the ring. A request that crosses with the eviction is rejected; the unmodified library closed the connection, which cost us peers all the time.

### 5.8 Prototype results

A temporary Go prototype streamed a 160 MiB torrent (1 MiB pieces) through a 10-slot ring from a loopback peer, with the race detector on.

| Case | Result |
|---|---|
| Sequential read of all 160 pieces | Byte-identical; never more than 10 slots used; 150 evictions |
| 80 random seeks, half cancelled within 30 ms, following S1 to S4 | 40 of 40 uncancelled seeks completed; slowest 208 ms; no wrong bytes; goroutine count returned to baseline |
| Same, without S3 | Completed; slowest 260 ms; 78 failed piece checks against 42 |
| Same, without S1 | **Stalled** with no peers left |
| Storage returning a write error (against S2) | **Download disabled** by the library |

The prototype used the library's own read-ahead, not the scheduler from section 6. It shows the storage approach works with this library version. It does not show behaviour on a real swarm, on a phone, with 16 to 32 MiB pieces, or in DISK mode. Those are Phase 2 and 3 acceptance tests.

## 6. Priority scheduling

At equal priority the library prefers partially downloaded pieces, then rarer pieces, and only then lower indexes **[verified]**. One large "read-ahead" band would therefore not download in order. The scheduler uses the library's levels as ordered bands:

| Band | Library priority | Pieces |
|---|---|---|
| Blocking | `Now` | Piece the player is waiting for |
| Next | `Next` | `c + 1` |
| Near | `Readahead` | The rest of the next 16 MiB, at least `c + 2` and at most a quarter of the window; the tail anchor while starting |
| Middle | `High` | The next quarter of the forward window |
| Far | `Normal` | The rest |
| Everything else | `None` | |

Bands move forward as pieces complete, so ordering is strict where it matters and allows parallelism further out. Requests already queued at a peer cannot be reordered, so a piece can finish later than its successors by about one peer queue, or roughly a second of data.

**Head and tail prefetch.** The requested "first 2 to 5% and last 2%" works for small files. For 80 GB it would mean 1.6 to 4 GB of head and 1.6 GB of tail, several times the whole ring. The rule becomes:

```text
head = clamp(3% of S, 1 piece, F pieces)      # simply the first window
tail = clamp(2% of S, 1 piece, A pieces)      # pinned until first frame
```

If the player asks for metadata outside those ranges, its own Range request moves the window there. Prefetch is an optimisation and never a correctness requirement. For large MP4 files whose `moov` spans several pieces, that jump streams `moov` sequentially through the ring.

**Keeping every line full.** Our copy of the library ([PATCHES.md](../go-engine/third_party/torrent/PATCHES.md)) keeps 0.25 seconds of requests, and at least two round trips, outstanding with each peer at its measured speed. It was 0.4 seconds in version 1.0. What a peer has already sent cannot be called back after a jump, so a shorter queue makes jumps faster, and the throughput test reaches the speed of the line with it. Upstream asked again only when a peer had nothing left to send, so each connection idled for a round trip per batch. With 50 ms to a peer that alone cost most of a 300 Mbit/s line.

**Fast lane.** While the player's piece `c` is incomplete, the engine tells the library which byte the player needs (`Torrent.SetFocus`), at once after a jump and then every 50 ms:

- Only the fastest peers that have `c` may work on it: those that together make three quarters of the speed of all, and at least four. The speed of each is measured every 0.25 seconds. A peer that owes blocks and sends nothing for its latency plus 0.5 seconds is out until it delivers again. The other peers go on with `c + 1` and later. If the byte is in the last quarter of `c`, then `c + 1` is for the lane too.
- Blocks are requested from the player's byte onwards. The fastest peers share the first 4 MiB in turns of 128 KiB, so these arrive at the speed of all together.
- The first 128 KiB after a jump are requested from up to three peers at once, because nobody knows how much of the old scene is still on its way from each.
- Once three quarters of `c` are here, or a block is 0.4 seconds old, up to three of the five fastest peers get a request for the same block, if that is expected to help. The first answer cancels the other requests.

**Old requests.** When a piece leaves the window, all requests for it are cancelled at once. Upstream lets them run, so after a jump the line was busy with the old scene. All changes of one pass take effect together (`HoldRequests`, `ReleaseRequests`), or the room made by dropping one old piece would go to the next old piece.

**Late blocks.** Every 150 ms, and every 50 ms while the player's piece is missing, blocks of the bands up to Near that are later than they should be move to a peer that will deliver them sooner. Pieces further out are never requested twice, which keeps waste low.

**Slow peers.** Five times a second the scheduler checks the blocking piece. A connection that has owed blocks of that piece for 0.7 seconds (or three times its latency) and delivered nothing in that time is closed, if others did deliver. When everything stops, as during a change of network, nobody is closed for that. A connection is also closed (`PeerConn.Close`) if it has owed blocks of that piece for 1.5 seconds and in that time delivered nothing, or less than a quarter of what the best connection did. Its requests then go to the other peers. The engine learns who owes what from the library's request callbacks. At most two are closed per interval, and a connection that is known to work is always kept.

**Peer limits.** 200 connections, up to 250 while the player is stalled, on every kind of network. On memory pressure: 45, then 25. Up to 100 dials run at once, 60 new ones per second, and each has 6 seconds. Connections are made while the user still picks a file, so the swarm is warm when playback begins.

**Transport.** TCP starts first and uTP one second later, so uTP is used where TCP does not get through. If the uTP connections deliver less than half of what the TCP connections do, uTP waits three seconds. A setting can also choose that always (prefer TCP), or let uTP go first. The kernel sizes TCP buffers itself, beyond what an app may set, and stops doing so once an app sets one, so we leave them alone. The UDP socket asks for 4 MiB.

**Seeding.** Most peers are downloaders that serve those who serve them. The limited upload therefore goes to six peers at a time: the five that send us the most, and one other that changes every 30 seconds, so that new peers get a chance to show their speed. The limit is 4 MB/s by default and can be set from 256 KB/s to unlimited. It is the same on mobile data, where a setting can turn seeding off.

**No limit on unverified bytes.** `MaxUnverifiedBytes` stays 0, which means unlimited. The window already bounds what is in flight, and a second limit could only stop requests early.

**Bootstrap.** DHT, PEX, trackers and LSD start together. Trackers come from the magnet, then a bundled list of at most 20 entries that the user can edit. The default list has UDP, HTTP and HTTPS trackers, as some networks block one kind. The DHT starts from the eight public nodes that the library knows. Private torrents use only their own trackers, with DHT, PEX and LSD off. Web seeds and the `xs` and `as` sources of a magnet are not used.

## 7. Seeking and cancellation

```mermaid
sequenceDiagram
    participant X as ExoPlayer
    participant H as HTTP server
    participant S as Scheduler
    participant R as Ring
    X->>H: closes connection A (seek)
    X->>H: GET Range bytes=Y- (request B)
    H->>H: cancel A's context, same file, older request
    H->>S: position = Y (overwrites pending)
    H-->>X: 206 headers
    alt Y inside the ring
        R-->>H: bytes immediately
    else Y outside
        S->>S: drop priorities, evict, re-band around Y
        R-->>H: bytes when the piece verifies, or with Fast Seek as blocks arrive
    end
```

- A newer body request for the same file **supersedes** the older one. Two readers far apart would otherwise compete for slots neither could keep.
- Cancellation reaches a blocked read through the request context.
- Chunks arriving for the old position fall under S2 and are discarded.
- **Fast Seek** (a setting, on by default) sends the player each block as soon as it is here, while the rest of the piece is still loading. With 16 MiB pieces that is the difference between 0.2 and 0.9 seconds, and more with larger ones. The hash check follows in the background. The start of a stream always waits for the check, so the player reads the film's structure from good data.
- If a piece fails its check after the player got bytes of it, the library bans whoever sent the wrong data as soon as it can tell, the engine sends `BAD_DATA`, and the app makes the player read again from the same position. That piece then waits for its check, and after a second such piece the whole stream does.
- `go-engine/testkit/climax_test.go` measures jumps to 85% of a film with 15 peers (3 fast, 10 medium, 2 that stop) and 50 ms round trips.
- During a scrub gesture the app uses ExoPlayer's scrubbing mode and seeks to the final position only when the finger lifts.

## 8. Lifecycle state machine

```mermaid
stateDiagram-v2
    [*] --> IDLE
    IDLE --> RESOLVING_META: open
    RESOLVING_META --> SELECTING_FILE: info verified
    SELECTING_FILE --> PREBUFFERING: file chosen, ring allocated
    PREBUFFERING --> STREAMING: playhead and next piece ready
    STREAMING --> SEEKING: new range outside ring
    SEEKING --> STREAMING: first byte of the target
    PREBUFFERING --> SELECTING_FILE: another file
    STREAMING --> SELECTING_FILE: another file
    SEEKING --> SELECTING_FILE: another file
    RESOLVING_META --> STOPPING: cancel, timeout, error
    SELECTING_FILE --> STOPPING: cancel, error
    PREBUFFERING --> STOPPING: stop, error
    STREAMING --> STOPPING: stop, end, error
    SEEKING --> STOPPING: stop, error
    STOPPING --> CLEANED_UP: resources released
    CLEANED_UP --> IDLE
```

`PREBUFFERING` ends when the playhead piece **and the next one** are verified, or the playhead piece alone when pieces are 32 MiB or larger. The app keeps `playWhenReady` off behind the buffering overlay until then, so playback does not show one frame and stall. `SEEKING` ends when the first byte of the new position goes to the player, or when the target piece is verified. Jumps to the tail or to a resume point during the start stay in `PREBUFFERING`, and another seek stays in `SEEKING`. While the player reads the tail during the start, the first pieces stay in the ring.

Pausing is a player state, not an engine state. A swarm stall keeps the state `STREAMING` with `stalled: true` in telemetry. `STOPPING` accepts no input except a repeated stop, which has no effect.

| State | Limit | On expiry |
|---|---|---|
| `RESOLVING_META` | 60 s | `E_META_TIMEOUT`, with retry |
| `SELECTING_FILE` | none | Swarm stays connected, no data downloaded |
| `PREBUFFERING`, `SEEKING` | none | After 20 s without progress, "waiting for peers" with stop and retry |
| `STOPPING` | 3 s | Force-close, log, continue to `CLEANED_UP` |

### 8.1 Teardown order

The order matters because unmapping memory another goroutine is reading would crash the process.

1. Reject new calls and cancel the session's root context. This also ends dials and handshakes with peers, which the library itself would continue for up to 20 seconds. HTTP trackers get one more second to hear that we have stopped.
2. Close the HTTP server and all its connections, without graceful draining.
3. Wait for handlers and the scheduler.
4. Drop the torrent and close the client, which closes peers, DHT and listeners.
5. Wait for storage operations to reach zero, then unmap the ring or close its file. If the 3-second limit has passed, **leave the mapping in place** and report a leak; that is safer than a crash.
6. Wipe `cacheDir/torrent_stream`.
7. Return freed memory to the system and emit `CLEANED_UP`.

### 8.2 System events

| Event | Behaviour |
|---|---|
| User stops or leaves the player | Player released, then teardown |
| Home while a film plays | The film goes on in a small window (picture-in-picture). Closing that window stops and deletes the stream. Where Android does not offer it, sound goes on in the background |
| Activity `onDestroy()` | Nothing by itself, since rotation also triggers it. The service decides |
| Service `onDestroy()` | Teardown if not already done |
| `onTaskRemoved()` | Overridden: `pauseAllPlayersAndStopSelf()` and teardown. By default Media3 keeps playing after swipe-away |
| Screen off while playing | Continues as a foreground media service |
| Paused for 10 minutes | Media3 leaves the foreground state. We stop the stream and keep only the source and position in memory, for "Continue watching" |
| Home or screen off while the start buffer fills | Continues as a foreground media service, which Android allows because the app was visible a moment ago. If it refuses, playback waits, paused, for the user |
| Nothing plays 30 minutes after a file was chosen | As after a long pause |
| Player error | Tried once more at the same position, as many are over at once. If the sound fails again, or a decoder hangs for 8 seconds with a full buffer, playback goes on without sound and says so. Otherwise a message with the reason. A decoder that Android took away for another app is opened again without counting as an error, up to five times |
| App backgrounded while resolving metadata | No foreground service is allowed yet as nothing is playing. The process may be frozen; the timeout is paused and resolving continues on return |
| Cold start | Wipe `cacheDir/torrent_stream` before the engine can be created |
| Process killed | No callback runs. RAM is gone, the disk ring was already unlinked, and cold start clears the directory |

### 8.3 Memory pressure

`onTrimMemory()` alone is not enough. On Android 14 to 17 (API 34 to 37) apps receive none of the `RUNNING_*` levels, so a playing app gets no warning of low memory. From API 38, `RUNNING_LOW` and `RUNNING_CRITICAL` return with a new meaning: pressure against the app's own limit. The controller therefore also polls `getMemoryInfo()` every 5 seconds while streaming.

| Signal | Action |
|---|---|
| `UI_HIDDEN` | None while playing |
| `BACKGROUND`, or `availMem` below 1.5 times the system threshold | Level 1: 45 peers, trailing window to one piece |
| `RUNNING_LOW` where delivered, or `availMem` below 1.2 times the threshold | Level 2: 25 peers, trailing window to zero, return Go memory |
| `RUNNING_CRITICAL` where delivered, or `lowMemory == true` | Level 3: also shrink the ring to five slots and release the pages |
| Level 3 persists for 15 s in RAM mode | Reopen the stream at the same position in DISK mode, costing one rebuffer |

Levels relax one step after 60 quiet seconds.

### 8.4 Network changes

| Change | Behaviour |
|---|---|
| Wi-Fi to cellular or to metered Wi-Fi, or starting on one | Pause downloading unless the user allows mobile data (off by default) and show a one-tap "Allow mobile data for this stream?" dialog. The answer holds for that stream, or for good with "Always allow". Speed and peer limits are the same as on Wi-Fi. Nothing is opened before the answer, as even the metadata lookup uses data |
| Any change of default network | Move the peer connections (`handover.go`). Those that deliver nothing close at once. The others go on for up to 5 seconds, the fastest for the longest, as Android keeps a working old network for up to 30 seconds and new peers need time before they send. One that delivers nothing for 0.75 seconds is taken for dead and closes. Each peer is added again when its connection closes, because the library forgets it. Call `Reannounce()` and re-announce to DHT. LSD keeps the interface it had when the stream opened, which the library cannot change later |
| Network lost | Keep the ring; playback continues from it; show "offline" when it runs dry |
| VPN on or off | Treated as a network change |

The loopback server is unaffected, so the player keeps its connection and only waits. Its read timeout is therefore longer than a normal handover (see CONTRACTS section 2.6).

## 9. Multi-file torrents

1. Keep files with a video extension. Ignore names containing `sample` and anything under 5% of the largest video, unless that leaves nothing.
2. One candidate: play it.
3. Several, with the largest at least three times the next: play it and offer "Other files".
4. Several of similar size, or names with `S01E02`, `1x02` or "Episode 2" patterns: show the picker, grouped by season and in natural order. After an episode, offer the next one; it is a new stream in the same torrent.
5. No playable file: `E_NO_VIDEO`, listing the contents.

**Shared boundary pieces.** In v1 torrents a piece may contain the end of one file and the start of the next. The ring stores pieces, and HTTP serves only the selected file's bytes from them.

**External subtitles.** Matching `.srt`, `.ass`, `.ssa` and `.vtt` files up to 4 MiB are fetched **after streaming begins**, a requested one first, one piece at a time through the lent anchor slot. They never delay the first frame. Once complete they are held in memory outside the ring (16 MiB in total). Archive files (`.rar`, `.zip`) are not supported.

## 10. Failure handling

| Failure | User sees | Engine does |
|---|---|---|
| The storage fills up in DISK mode | "Not enough storage" | Stops and frees the ring |
| No peers | "No one is sharing this right now" with retry | Keeps announcing until stopped |
| Slower than bitrate | "Connection is slower than this video needs" with both rates | Raises the peer limit while the player is stalled |
| Piece fails its hash | Nothing | Refetches; the library deals with the peer |
| Unsupported video codec | Codec name and explanation | Stops |
| Unsupported audio track | Switches to another track, or plays muted with a notice | Continues |
| Free space under 500 MB in DISK mode | Warning before start | Refuses if the ring cannot be reserved |
| Go panic | Error card | Facade recovers its own goroutines. A panic inside a library goroutine still ends the process |

## 11. Security and privacy

- The server listens on `127.0.0.1` only. Other apps on the phone can reach loopback ports, so each stream needs a random 128-bit token.
- `Host` is checked and no CORS headers are sent, which blocks web pages from reading the stream.
- File names from torrents are display text only and never become file paths.
- Magnet links, infohashes, titles and tokens are never logged in release builds. CI streams to the release APK, reads the whole log for them, and checks that no video data is left in storage. Android backup is off for the app.
- BitTorrent exposes the user's IP address to peers. The first-run screen says this plainly.
