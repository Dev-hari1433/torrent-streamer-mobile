package io.github.devhari1433.torrentstreamer.playback

import io.github.devhari1433.torrentstreamer.engine.EngineEvent.Metadata
import io.github.devhari1433.torrentstreamer.engine.ErrorCode
import io.github.devhari1433.torrentstreamer.engine.TorrentFile
import io.github.devhari1433.torrentstreamer.engine.TorrentSource

/** Everything that the screens show, apart from player controls and live statistics. */
data class StreamState(
    val stage: Stage = Stage.Idle,
    val metadata: Metadata? = null,
    val waiting: Waiting = Waiting.NONE,
    val notice: Notice? = null,
    /** Offered on the home screen after a pause of ten minutes. Kept in memory only. */
    val resume: ResumePoint? = null,
    /** How long the last jump took until the film went on. */
    val lastSeekMs: Long? = null,
)

sealed interface Stage {
    data object Idle : Stage

    /** Looking up the torrent. */
    data object Opening : Stage

    /** The user picks a file. [current] is set if one was playing. */
    data class Choosing(val current: TorrentFile?) : Stage

    /** [started] is false while the first pieces are fetched and the player is held back. */
    data class Playing(val file: TorrentFile, val started: Boolean = false, val ended: Boolean = false) : Stage

    data class Failed(
        val reason: FailureReason,
        val codec: String? = null,
        val files: List<TorrentFile> = emptyList(),
    ) : Stage
}

enum class Waiting {
    NONE, CONNECTION,

    /** The user has to decide about mobile data. */
    PERMISSION,

    /** The user chose to wait for a network without a data limit. */
    WIFI,
}

enum class Notice { NO_PEERS, SLOWER_THAN_BITRATE, MODE_CHANGED, RING_SHRUNK, LOW_STORAGE, LARGE_ON_DISK, UNSUPPORTED_AUDIO }

enum class FailureReason(val canRetry: Boolean) {
    BAD_INPUT(false),
    NO_METADATA(true),
    TORRENT_TOO_LARGE(false),
    NO_VIDEO(false),
    PIECES_TOO_LARGE(false),
    NO_MEMORY(true),
    NO_SPACE(true),
    ENGINE(true),
    UNSUPPORTED_VIDEO(false),
    DOLBY_VISION_5(false),
    UNSUPPORTED_FILE(false),
    PLAYBACK(true);

    companion object {
        fun of(code: ErrorCode) = when (code) {
            ErrorCode.E_BAD_INPUT -> BAD_INPUT
            ErrorCode.E_META_TIMEOUT -> NO_METADATA
            ErrorCode.E_META_TOO_LARGE -> TORRENT_TOO_LARGE
            ErrorCode.E_NO_VIDEO -> NO_VIDEO
            ErrorCode.E_PIECE_TOO_LARGE -> PIECES_TOO_LARGE
            ErrorCode.E_NO_MEMORY -> NO_MEMORY
            ErrorCode.E_NO_SPACE -> NO_SPACE
            ErrorCode.E_BUSY, ErrorCode.E_CLOSED, ErrorCode.E_NO_SESSION, ErrorCode.E_BAD_STATE,
            ErrorCode.E_BIND, ErrorCode.E_STOP_TIMEOUT, ErrorCode.E_INTERNAL -> ENGINE
        }
    }
}

class ResumePoint(val source: TorrentSource, val fileIndex: Int, val positionMs: Long, val title: String)

/** The episode after [current], or null for films and at the end of a season pack. */
fun Metadata.nextEpisode(current: TorrentFile): TorrentFile? {
    if (current.episode == 0) return null
    val order = compareBy<TorrentFile>({ it.season }, { it.episode })
    return videos.filter { it.episode > 0 && order.compare(it, current) > 0 }.minWithOrNull(order)
}
