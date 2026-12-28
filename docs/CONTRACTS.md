# Contracts

Status: Phase 1 specification. Contract version **1**. A breaking change to any section raises `contractVersion`.

Four boundaries are specified here:

1. Go to Kotlin, through `gomobile`
2. ExoPlayer to Go, over loopback HTTP
3. Telemetry and event JSON

## 1. Go and Kotlin API

### 1.1 Rules for this boundary

`gomobile bind` supports signed integers, floats, booleans, strings, byte slices, `error`, exported structs by pointer, and interfaces whose methods use those types. Channels, maps, generics, other slices, and functions returning more than one value plus `error` cannot cross.

| Rule | Reason |
|---|---|
| Go package `torrentengine`, main type `Engine` | If a type has the same name as its package, gomobile renames the Java class with a trailing underscore. **[verified]** |
| Only `int32`, `int64`, `bool`, `string`, `[]byte`, `error` in signatures | Go `int` becomes Java `long`, which is easy to misread |
| Structured data crosses as JSON strings | Fields can be added without changing the binding |
| Video bytes never cross | They are copied on each call. Video uses HTTP |
| Every method may block and must run on `Dispatchers.IO` | Calls enter Go synchronously |
| Kotlin callbacks must return quickly and never throw | They run on a Go-owned thread. An uncaught exception ends the process |
| Only one gomobile library may be in the app | Each ships its own `libgojni.so` and `go.*` classes |

### 1.2 Go surface

```go
// Package torrentengine is the only package passed to gomobile bind.
package torrentengine

// EventListener receives every asynchronous event as one JSON object (section 3).
// Calls are serialised and in order. No engine lock is held during a call.
type EventListener interface {
	OnEvent(eventJSON string)
}

// BuildInfo returns {"contractVersion":1,"engine":"...","go":"...","torrent":"..."}.
func BuildInfo() string

// CleanStaleCache deletes everything under cacheDir/torrent_stream.
// Call at cold start, before NewEngine. Safe if the directory is missing.
func CleanStaleCache(cacheDir string) error

// NewEngine starts the engine. No network activity happens until a torrent is opened.
// At most one Engine may exist per process.
func NewEngine(configJSON string, listener EventListener) (*Engine, error)

type Engine struct{ /* unexported */ }

// OpenMagnet and OpenTorrentFile start a session and return its sessionId.
// They return before metadata resolves; METADATA_READY or ERROR follows.
// E_BUSY if a session is already active.
func (e *Engine) OpenMagnet(uri string) (string, error)
func (e *Engine) OpenTorrentFile(torrent []byte) (string, error)

// SelectFile allocates the ring and starts prebuffering. Returns StreamInfo JSON.
// Calling it again in the same session replaces the current stream.
func (e *Engine) SelectFile(sessionID string, fileIndex int32, policyJSON string) (string, error)

// SetNetwork reports the current default network (NetworkState JSON).
// Until the first call the engine downloads nothing.
func (e *Engine) SetNetwork(networkJSON string) error

// SetFastSeek chooses whether the player gets data before its hash check, except at the start.
// It applies at once, also to the current stream.
func (e *Engine) SetFastSeek(on bool) error

// SetUploadLimit changes the upload cap at once, also for the current stream.
// 0 removes it. Otherwise the minimum is 16384.
func (e *Engine) SetUploadLimit(bytesPerSec int64) error

// SetMemoryPressure applies level 0 (normal) to 3 (critical).
func (e *Engine) SetMemoryPressure(level int32) error

// Snapshot returns the latest TELEMETRY object, or "{}" when idle.
func (e *Engine) Snapshot() string

// Stop ends the session and returns when CLEANED_UP or after timeoutMs.
// Stopping an unknown or finished session succeeds and does nothing.
func (e *Engine) Stop(sessionID string, timeoutMs int32) error

// Close stops any session and releases the engine. Idempotent.
// Other methods then return E_CLOSED.
func (e *Engine) Close(timeoutMs int32) error
```

The resulting Java types are `torrentengine.Torrentengine` (static functions), `torrentengine.Engine` and `torrentengine.EventListener`. R8 must keep `go.**` and `torrentengine.**`.

### 1.3 Kotlin wrapper

Only `EngineController` touches the generated classes. The rest of the app depends on this interface, which can be faked in tests.

```kotlin
interface TorrentEngine {
    val state: StateFlow<EngineState>
    val telemetry: StateFlow<Telemetry?>

    suspend fun open(source: TorrentSource): Flow<EngineEvent>
    suspend fun select(fileIndex: Int, policy: MemoryPolicy): StreamInfo
    suspend fun setNetwork(state: NetworkState)
    suspend fun setMemoryPressure(level: Int)
    suspend fun setUploadLimit(bytesPerSec: Long)
    suspend fun setFastSeek(on: Boolean)
    suspend fun stop()
}
```

- There is one stream at a time. `open` ends the earlier session, and creates a new Go engine with the current settings.
- `open` returns the events of its own session: metadata, notices and errors, in order and without loss. `state` and `telemetry` keep only the latest value.
- Events whose `sessionId` is not current are ignored. This prevents late events from a stopped stream from affecting a new one.
- All calls run on one background thread, so they cannot overlap. `onEvent` only parses and hands over.
- Network state, pressure level and upload limit may be set at any time and also apply to later sessions.
- Kotlin holds a strong reference to the listener for as long as the engine lives.
- `stop` runs in `NonCancellable`, so closing a screen cannot interrupt cleanup.

### 1.4 JSON inputs

**EngineConfig**

```json
{
  "contractVersion": 1,
  "cacheDir": "/data/user/0/<applicationId>/cache",
  "listenPort": 0,
  "bundledTrackers": ["udp://tracker.example:1337/announce"],
  "enableDht": true,
  "enablePex": true,
  "enableLsd": true,
  "transport": "AUTO",
  "fastSeek": true,
  "uploadLimitBytesPerSec": 4194304,
  "maxPeers": 200,
  "telemetryIntervalMs": 1000,
  "logLevel": "warn"
}
```

`uploadLimitBytesPerSec: 0` means no limit. The values above are also the defaults for missing fields.

`transport` is `AUTO` (TCP first), `TCP` (uTP only as a last resort) or `UTP` (uTP first). `"enableUtp": false` switches uTP off altogether, which the app does not use.

`listenPort: 0` chooses a random BitTorrent port. The library default of 42069 is not used, as a fixed port can clash and identifies the app.

**MemoryPolicy** (Kotlin measures, Go decides sizes using ARCHITECTURE section 5.2)

```json
{
  "mode": "AUTO",
  "availMemBytes": 3221225472,
  "totalMemBytes": 8589934592,
  "lowMemory": false,
  "lowRamDevice": false,
  "lastExitWasMemory": false,
  "freeDiskBytes": 21474836480
}
```

`mode` is `AUTO`, `RAM` or `DISK`. `DISK` is used by the level 3 fallback.

**NetworkState**

```json
{
  "connected": true,
  "downloadsAllowed": true,
  "uploadPaused": false,
  "interfaceName": "wlan0",
  "generation": 7
}
```

`uploadPaused` stops all seeding while downloads go on. The app sets it on mobile data and metered Wi-Fi if the user has turned seeding off there.

`generation` increases whenever the default network changes, which tells Go to move its connections. Kotlin supplies `interfaceName` for LSD because listing network interfaces from Go is restricted on recent Android versions.

### 1.5 SelectFile result

```json
{
  "sessionId": "s-4f0c",
  "url": "http://127.0.0.1:41873/stream/<infohash>/3",
  "authToken": "<32 hex characters>",
  "contentType": "video/x-matroska",
  "lengthBytes": 80530636800,
  "mode": "RAM",
  "ringBytes": 335544320,
  "slotCount": 10,
  "pieceLength": 33554432,
  "subtitles": [
    {"fileIndex": 5, "url": "http://127.0.0.1:41873/stream/<infohash>/5",
     "contentType": "application/x-subrip", "name": "Film.en.srt", "language": "en"}
  ]
}
```

### 1.6 Errors

gomobile turns a Go `error` into a Java exception carrying only its message. Every message therefore starts with a stable code: `E_CODE: human-readable detail`. Kotlin parses the code and never shows the detail to users.

| Code | Meaning | Retry |
|---|---|---|
| `E_BAD_INPUT` | Malformed magnet, torrent or JSON | No |
| `E_BUSY` | A session is active | After stop |
| `E_CLOSED` | Engine closed | New engine |
| `E_NO_SESSION` | Unknown or finished session | No |
| `E_BAD_STATE` | Call not valid in this state | No |
| `E_META_TIMEOUT` | No metadata within 60 seconds | Yes |
| `E_META_TOO_LARGE` | Info dictionary over 16 MiB | No |
| `E_NO_VIDEO` | No playable file | No |
| `E_PIECE_TOO_LARGE` | Fewer than five pieces fit | No |
| `E_NO_MEMORY` | Mapping the ring failed | Once, with `DISK` |
| `E_NO_SPACE` | The disk ring could not be reserved | After freeing space |
| `E_BIND` | Loopback server could not listen | Once |
| `E_STOP_TIMEOUT` | Teardown exceeded its limit | No; report |
| `E_INTERNAL` | Recovered panic or broken invariant | New engine |

### 1.7 Threading and lifetime

- Methods are safe to call from any thread. State-changing calls are serialised inside Go.
- `Stop` may be called while `SelectFile` or `OpenMagnet` is running and cancels it.
- `Stop` and `Close` must not be called from inside `onEvent`, which would deadlock on event delivery. The wrapper hands events to a coroutine first.
- The facade recovers panics in goroutines it starts and reports `E_INTERNAL`.

## 2. Local HTTP streaming endpoint

### 2.1 Server

| Property | Value |
|---|---|
| Address | `127.0.0.1`, port chosen by the kernel. Never `0.0.0.0` or `localhost`, which can resolve to IPv6 |
| Lifetime | From `SelectFile` until `STOPPING`. New port and token for each session |
| Protocol | HTTP/1.1, no TLS |
| Android side | Network security config allows cleartext for `127.0.0.1` only |

### 2.2 Request

```http
GET /stream/{infohash}/{fileIndex} HTTP/1.1
Host: 127.0.0.1:{port}
Authorization: Bearer {authToken}
Range: bytes={start}-{end?}
```

- `infohash`: 40 lowercase hex characters for v1 and hybrid torrents, 64 for v2-only.
- `fileIndex`: zero-based index in the torrent's file list, decimal, no leading zeros.
- Methods: `GET` and `HEAD`.
- ExoPlayer sends the token through `DefaultHttpDataSource.Factory.setDefaultRequestProperties`. It is not in the URL, so it stays out of logs.

### 2.3 Range behaviour

`L` is the file length.

| `Range` header | Response |
|---|---|
| Absent | `200`, full body, `Accept-Ranges: bytes` |
| `bytes=a-b`, `a <= b`, `a < L` | `206`, bytes `a` to `min(b, L-1)` |
| `bytes=a-`, `a < L` | `206`, bytes `a` to `L-1` |
| `bytes=-n`, `n > 0` | `206`, the last `min(n, L)` bytes |
| `a >= L`, or `bytes=-0` | `416`, `Content-Range: bytes */L` |
| Malformed, unknown unit, or `a > b` | Header ignored, `200` |
| Several ranges | Header ignored, `200`. Permitted by RFC 9110, and ExoPlayer never sends this |
| `If-Range` not equal to the ETag | Header ignored, `200` |

Offsets are 64-bit throughout.

### 2.4 Response headers

```http
HTTP/1.1 206 Partial Content
Accept-Ranges: bytes
Content-Type: video/x-matroska
Content-Length: 80530635776
Content-Range: bytes 1024-80530636799/80530636800
ETag: "<infohash>-3"
Cache-Control: no-store
X-Content-Type-Options: nosniff
```

Headers are flushed **before** the first byte is available, so a slow swarm does not look like a failed connection. `Content-Type` comes from the extension: `.mkv` is `video/x-matroska`, `.mp4` and `.m4v` are `video/mp4`, `.webm` is `video/webm`, `.ts` and `.m2ts` are `video/mp2t`, `.avi` is `video/x-msvideo`, and anything else is `application/octet-stream`.

### 2.5 Status codes

| Status | When |
|---|---|
| `200`, `206`, `416` | As above |
| `401` | Missing or wrong token (constant-time comparison) |
| `404` | Wrong infohash, or a file that is not the selected video or one of its subtitles |
| `405` | Method other than `GET` or `HEAD`, with `Allow` |
| `421` | `Host` is not `127.0.0.1:{port}` |
| `503` | Session stopping |

Errors have an empty body.

### 2.6 Timeouts, disconnects and superseding

| Situation | Behaviour |
|---|---|
| Client sends headers slowly | Closed after 5 s (`ReadHeaderTimeout`) |
| Waiting for a piece | No server timeout. The body waits until data, cancel or stop |
| Client stops reading because it is paused or full | No write timeout. TCP flow control holds the handler. It keeps only its own copy buffer, so no slot stays referenced |
| Client closes the connection | Request context cancelled; handler returns within 100 ms (target) |
| New `GET` for the same video file | The older request is cancelled, then the new one is served |
| `HEAD`, or a subtitle request | Never supersedes anything. A subtitle body waits until that file has been fetched, without affecting video |
| Session stops during a body | Connection aborted. The client sees an unexpected end, not a clean one, because fewer bytes than `Content-Length` arrived |
| End of a response | Connection closed. Android would otherwise keep its end open for minutes after the stream |

Player settings that match: connect timeout 5 s, read timeout 60 s, and a `LoadErrorHandlingPolicy` that keeps retrying with 0.5 to 5 s back-off while the engine state is `PREBUFFERING`, `STREAMING` or `SEEKING`. With Media3's default 8-second read timeout, a short swarm stall would appear as a playback error.

### 2.7 Contract tests

The Phase 2 server must pass: each row of 2.3 and 2.5; offsets above 4 GiB; the final byte of a file; a file starting in the middle of a piece; 200 rapid superseding requests with no goroutine growth; and disconnect while blocked on a missing piece.

## 3. Events and telemetry

### 3.1 Envelope

```json
{"v": 1, "type": "STATE", "sessionId": "s-4f0c", "seq": 42, "tsMs": 1798374000000, "data": {}}
```

`seq` increases by one per session. Unknown types and fields must be ignored.

| `type` | `data` |
|---|---|
| `STATE` | `{"from": "PREBUFFERING", "to": "STREAMING", "reason": "PLAYHEAD_READY"}` |
| `METADATA_READY` | Section 3.2 |
| `TELEMETRY` | Section 3.3 |
| `NOTICE` | `{"code": "SLOWER_THAN_BITRATE"}`, also `NO_PEERS`, `MODE_CHANGED`, `RING_SHRUNK`, `BAD_DATA`. Go sends `BAD_DATA` (a piece failed its hash check after the player had got bytes of it; Kotlin makes the player read again), `NO_PEERS` (none for 20 seconds, while a part of the file from the playhead to its end is missing) and `RING_SHRUNK`; Kotlin adds the other two, as only it knows the duration and restarts the stream in another mode. Kotlin also has its own notices for low storage, a large file in DISK mode, and an unsupported sound format |
| `ERROR` | `{"code": "E_META_TIMEOUT", "fatal": true}` |

States: `IDLE`, `RESOLVING_META`, `SELECTING_FILE`, `PREBUFFERING`, `STREAMING`, `SEEKING`, `STOPPING`, `CLEANED_UP`.

### 3.2 METADATA_READY

```json
{
  "infohash": "<40 hex>",
  "name": "Show.S01",
  "totalBytes": 42949672960,
  "pieceLength": 16777216,
  "pieceCount": 2560,
  "private": false,
  "suggestedFileIndex": 0,
  "needsPicker": true,
  "files": [
    {"index": 0, "path": "Show.S01/E01.mkv", "bytes": 4294967296,
     "kind": "VIDEO", "season": 1, "episode": 1}
  ]
}
```

`kind` is `VIDEO`, `SUBTITLE` or `OTHER`. At most 2,000 files are listed, videos first, with `"truncated": true` if there are more.

### 3.3 TELEMETRY

Sent every `telemetryIntervalMs` while a session is active.

```json
{
  "state": "STREAMING",
  "mode": "RAM",
  "stalled": false,
  "downMBps": 14.2,
  "upMBps": 0.2,
  "requiredMBps": 11.1,
  "peersConnected": 87,
  "seedersConnected": 61,
  "peersKnown": 412,
  "peersTcp": 64,
  "peersUtp": 23,
  "peersActive": 31,
  "peersChoked": 40,
  "peersFast": 6,
  "prebufferPct": 100,
  "seekPct": 100,
  "lastSeekMs": 240,
  "cacheUsedMB": 302.0,
  "cacheCapMB": 335.5,
  "bufferedAheadMB": 234.9,
  "bufferedAheadSec": 21,
  "playheadByte": 40265318400,
  "fileBytes": 80530636800,
  "downloadedMB": 40590.1,
  "wastedMB": 12.4,
  "hashFailures": 0,
  "ringFillMBps": 14.0,
  "blockingWaitMs": 0,
  "pieceMap": {"first": 1199, "states": "VPVVVVVVF"}
}
```

| Field | Definition |
|---|---|
| `downMBps`, `upMBps` | Payload rate, 3-second moving average, 1 MB = 1,000,000 bytes |
| `requiredMBps` | File bytes divided by duration. `null` until Kotlin knows the duration, which it then fills in itself |
| `seedersConnected` | Connected peers that have the whole torrent |
| `peersTcp`, `peersUtp` | Connected peers by transport |
| `peersActive` | Peers that we await data from |
| `peersChoked` | Peers that refuse us data for now |
| `ringFillMBps` | Rate at which verified pieces enter the ring, 3-second moving average |
| `peersFast` | Peers with at least a quarter of the speed of the fastest one, which get the piece that the player waits for |
| `seekPct` | How much of the next 2 MiB from the target of the last jump is here, 0 to 100. With `fastSeek` off, of the piece instead. While the player's piece is missing, telemetry comes every 250 ms |
| `lastSeekMs` | The time from the last jump outside the ring to its first byte. The app shows the longer time until the film goes on |
| `blockingWaitMs` | The longest time the player waited for a piece since the last sample |
| `prebufferPct` | Verified share of the pieces that end `PREBUFFERING` (playhead and next, or one piece of 32 MiB or more), 0 to 100. Fixed at 100 once streaming |
| `bufferedAheadMB` | Verified bytes contiguous from the playhead |
| `cacheUsedMB` | Occupied slots times piece length |
| `playheadByte` | Next byte to be sent to the player. It runs slightly ahead of the picture |
| `stalled` | The player is waiting on a piece and nothing was sent for 2 seconds |
| `pieceMap` | One character per piece in the window, at most 256; larger windows are averaged into 256 groups |

Piece map characters: `V` verified, `P` playhead, `F` partly downloaded, `W` wanted, `.` not wanted.
