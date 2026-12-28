package io.github.devhari1433.torrentstreamer.playback

import io.github.devhari1433.torrentstreamer.engine.StreamInfo

/** What [StreamController] needs from ExoPlayer. Used on the main thread only. */
interface StreamPlayer {
    var listener: Listener?
    val positionMs: Long

    /** Zero until the player knows it. */
    val durationMs: Long
    var playWhenReady: Boolean

    /** Loads a stream without starting playback, so that the player can read its index. */
    fun load(stream: StreamInfo, title: String, positionMs: Long)
    fun clear()

    /** Fetches again what the player holds, and goes on at the same position. */
    fun reload()

    interface Listener {
        fun onPlayWhenReadyChanged(playWhenReady: Boolean)
        fun onEndedChanged(ended: Boolean)
        fun onUnsupportedAudio()

        /** The film goes on after a jump that took [ms]. */
        fun onSeekFinished(ms: Long)
        fun onFailed(reason: FailureReason, codec: String?)
    }
}
