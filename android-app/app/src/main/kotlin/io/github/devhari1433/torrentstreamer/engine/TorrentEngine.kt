package io.github.devhari1433.torrentstreamer.engine

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.StateFlow

sealed interface TorrentSource {
    data class Magnet(val uri: String) : TorrentSource {
        override fun toString() = "Magnet"
    }

    class File(val bytes: ByteArray) : TorrentSource
}

/** One stream at a time. Failed calls throw [EngineException]. */
interface TorrentEngine {
    val state: StateFlow<EngineState>
    val telemetry: StateFlow<Telemetry?>

    /**
     * Ends any earlier session and starts to look up metadata. The result has the events of
     * this session only, in order and without loss. It is for one collector.
     */
    suspend fun open(source: TorrentSource): Flow<EngineEvent>

    /** Starts streaming a file. A second call replaces the current stream. */
    suspend fun select(fileIndex: Int, policy: MemoryPolicy): StreamInfo

    /** Device state may be set at any time and also applies to later sessions. */
    suspend fun setNetwork(state: NetworkState)
    suspend fun setMemoryPressure(level: Int)
    suspend fun setUploadLimit(bytesPerSec: Long)
    suspend fun setFastSeek(on: Boolean)

    /** Ends the session and releases everything. It cannot be cancelled. */
    suspend fun stop()
}
