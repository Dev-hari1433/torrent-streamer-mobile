package io.github.devhari1433.torrentstreamer

import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.EngineEvent
import io.github.devhari1433.torrentstreamer.engine.EngineException
import io.github.devhari1433.torrentstreamer.engine.EngineState
import io.github.devhari1433.torrentstreamer.engine.MemoryPolicy
import io.github.devhari1433.torrentstreamer.engine.NetworkState
import io.github.devhari1433.torrentstreamer.engine.StreamInfo
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.engine.TorrentEngine
import io.github.devhari1433.torrentstreamer.engine.TorrentFile
import io.github.devhari1433.torrentstreamer.engine.TorrentFile.Kind
import io.github.devhari1433.torrentstreamer.engine.TorrentSource
import io.github.devhari1433.torrentstreamer.playback.MemoryReading
import io.github.devhari1433.torrentstreamer.playback.MemorySource
import io.github.devhari1433.torrentstreamer.playback.StreamPlayer
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.receiveAsFlow

const val GIB = 1L shl 30

class FakeEngine : TorrentEngine {
    override val state = MutableStateFlow(EngineState.IDLE)
    override val telemetry = MutableStateFlow<Telemetry?>(null)
    val calls = mutableListOf<String>()
    val networks = mutableListOf<NetworkState>()
    val policies = mutableListOf<MemoryPolicy>()
    val pressures = mutableListOf<Int>()
    var uploadLimit = 0L
    val fastSeeks = mutableListOf<Boolean>()
    var events = Channel<EngineEvent>(Channel.UNLIMITED)

    /** Errors for the next calls to select. */
    val selectErrors = ArrayDeque<EngineException>()
    var mode = CacheMode.RAM

    override suspend fun open(source: TorrentSource): Flow<EngineEvent> {
        calls += "open"
        state.value = EngineState.RESOLVING_META
        events = Channel(Channel.UNLIMITED)
        return events.receiveAsFlow()
    }

    override suspend fun select(fileIndex: Int, policy: MemoryPolicy): StreamInfo {
        calls += "select $fileIndex ${policy.mode}"
        policies += policy
        selectErrors.removeFirstOrNull()?.let { throw it }
        state.value = EngineState.PREBUFFERING
        val used = if (policy.mode == CacheMode.DISK) CacheMode.DISK else mode
        return StreamInfo("s-1", "http://127.0.0.1:1/stream/aa/$fileIndex", "token", "video/mp4", 1000, used, 1 shl 20)
    }

    override suspend fun setNetwork(state: NetworkState) { networks += state }
    override suspend fun setMemoryPressure(level: Int) { pressures += level }
    override suspend fun setUploadLimit(bytesPerSec: Long) { uploadLimit = bytesPerSec }
    override suspend fun setFastSeek(on: Boolean) { fastSeeks += on }
    override suspend fun stop() {
        calls += "stop"
        state.value = EngineState.IDLE
        telemetry.value = null
    }
}

class FakePlayer : StreamPlayer {
    override var listener: StreamPlayer.Listener? = null
    override var positionMs = 0L
    override var durationMs = 0L
    var loaded: String? = null
    var reloads = 0
    override var playWhenReady = false
        set(value) {
            if (field == value) return
            field = value
            listener?.onPlayWhenReadyChanged(value)
        }

    override fun load(stream: StreamInfo, title: String, positionMs: Long) {
        playWhenReady = false
        loaded = title
        this.positionMs = positionMs
    }

    override fun reload() { reloads++ }

    override fun clear() {
        playWhenReady = false
        loaded = null
        positionMs = 0
    }
}

class FakeMemory : MemorySource {
    var reading = MemoryReading(4 * GIB, 8 * GIB, GIB / 4, false)
    override fun read() = reading
    override var lowRamDevice = false
    override var killedForMemory = false
    var freeDisk = 100 * GIB
    override fun freeDiskBytes() = freeDisk
}

fun video(index: Int, name: String, season: Int = 0, episode: Int = 0, bytes: Long = 1000) =
    TorrentFile(index, name, bytes, Kind.VIDEO, season, episode)

fun metadata(vararg files: TorrentFile, suggested: Int = 0, picker: Boolean = false) =
    EngineEvent.Metadata("Torrent", 1000, suggestedFileIndex = suggested, needsPicker = picker, files = files.toList())
