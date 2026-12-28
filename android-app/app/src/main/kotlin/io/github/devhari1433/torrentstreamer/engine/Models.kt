package io.github.devhari1433.torrentstreamer.engine

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/** The JSON formats of docs/CONTRACTS.md. Unknown fields are ignored. */
internal val json = Json {
    ignoreUnknownKeys = true
    encodeDefaults = true
    coerceInputValues = true
}

@Serializable
data class EngineConfig(
    val cacheDir: String,
    val bundledTrackers: List<String>,
    val uploadLimitBytesPerSec: Long,
    val contractVersion: Int = 1,
    val listenPort: Int = 0,
    val enableDht: Boolean = true,
    val enablePex: Boolean = true,
    val enableLsd: Boolean = true,
    val transport: String = "AUTO",
    val fastSeek: Boolean = true,
    val maxPeers: Int = 200,
    val telemetryIntervalMs: Int = 1000,
    // The library logs infohashes.
    val logLevel: String = "off",
)

@Serializable
enum class CacheMode { AUTO, RAM, DISK }

@Serializable
data class MemoryPolicy(
    val mode: CacheMode = CacheMode.AUTO,
    val availMemBytes: Long = 0,
    val totalMemBytes: Long = 0,
    val lowMemory: Boolean = false,
    val lowRamDevice: Boolean = false,
    val lastExitWasMemory: Boolean = false,
    val freeDiskBytes: Long = 0,
)

@Serializable
data class NetworkState(
    val connected: Boolean,
    val downloadsAllowed: Boolean,
    val uploadPaused: Boolean,
    val interfaceName: String,
    val generation: Long,
)

@Serializable
data class StreamInfo(
    val sessionId: String,
    val url: String,
    val authToken: String,
    val contentType: String,
    val lengthBytes: Long,
    val mode: CacheMode,
    val pieceLength: Long,
    val subtitles: List<Subtitle> = emptyList(),
) {
    @Serializable
    data class Subtitle(
        val fileIndex: Int,
        val url: String,
        val contentType: String,
        val name: String,
        val language: String = "",
    )

    // The token must not reach a log.
    override fun toString() = "StreamInfo($sessionId)"
}

enum class EngineState {
    IDLE, RESOLVING_META, SELECTING_FILE, PREBUFFERING, STREAMING, SEEKING, STOPPING, CLEANED_UP;

    val isStreaming get() = this == PREBUFFERING || this == STREAMING || this == SEEKING
}

@Serializable
data class TorrentFile(
    val index: Int,
    val path: String,
    val bytes: Long,
    val kind: Kind = Kind.OTHER,
    val season: Int = 0,
    val episode: Int = 0,
) {
    enum class Kind { VIDEO, SUBTITLE, OTHER }

    val name get() = path.substringAfterLast('/')
}

@Serializable
data class Telemetry(
    val mode: CacheMode = CacheMode.AUTO,
    val stalled: Boolean = false,
    val downMBps: Double = 0.0,
    val upMBps: Double = 0.0,
    val requiredMBps: Double? = null,
    val peersConnected: Int = 0,
    val seedersConnected: Int = 0,
    val peersKnown: Int = 0,
    val peersTcp: Int = 0,
    val peersUtp: Int = 0,
    /** Peers that send data now, and peers that refuse to for the moment. */
    val peersActive: Int = 0,
    val peersChoked: Int = 0,
    /** The fastest peers, which get the piece that the player waits for. */
    val peersFast: Int = 0,
    val prebufferPct: Int = 0,
    /** How much of what the player needs after a jump has arrived. */
    val seekPct: Int = 0,
    /** How long the engine took to deliver the first byte after the last jump. */
    val lastSeekMs: Long = 0,
    val cacheUsedMB: Double = 0.0,
    val cacheCapMB: Double = 0.0,
    val bufferedAheadMB: Double = 0.0,
    val playheadByte: Long = 0,
    val fileBytes: Long = 0,
    val downloadedMB: Double = 0.0,
    val wastedMB: Double = 0.0,
    val hashFailures: Long = 0,
    /** The speed at which checked pieces arrive in the cache. */
    val ringFillMBps: Double = 0.0,
    /** The longest time that the player waited for one piece since the last report. */
    val blockingWaitMs: Long = 0,
    val pieceMap: PieceMap = PieceMap(),
) {
    @Serializable
    data class PieceMap(val first: Int = 0, val states: String = "")
}

sealed interface EngineEvent {
    @Serializable
    data class Metadata(
        val name: String,
        val totalBytes: Long,
        val pieceLength: Long = 0,
        @SerialName("private") val isPrivate: Boolean = false,
        val suggestedFileIndex: Int = -1,
        val needsPicker: Boolean = false,
        val files: List<TorrentFile> = emptyList(),
        val truncated: Boolean = false,
    ) : EngineEvent {
        val videos get() = files.filter { it.kind == TorrentFile.Kind.VIDEO }
    }

    data class Notice(val code: String) : EngineEvent

    data class Failure(val code: ErrorCode) : EngineEvent
}

enum class ErrorCode {
    E_BAD_INPUT, E_BUSY, E_CLOSED, E_NO_SESSION, E_BAD_STATE, E_META_TIMEOUT, E_META_TOO_LARGE,
    E_NO_VIDEO, E_PIECE_TOO_LARGE, E_NO_MEMORY, E_NO_SPACE, E_BIND, E_STOP_TIMEOUT, E_INTERNAL;

    companion object {
        /** Reads the code in front of "E_CODE: detail". */
        fun of(message: String?): ErrorCode =
            entries.find { it.name == message?.substringBefore(':')?.trim() } ?: E_INTERNAL
    }
}

class EngineException(val code: ErrorCode, cause: Throwable? = null) : Exception(code.name, cause)
