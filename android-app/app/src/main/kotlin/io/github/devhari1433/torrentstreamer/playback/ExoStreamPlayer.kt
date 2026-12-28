package io.github.devhari1433.torrentstreamer.playback

import android.content.Context
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlaybackException
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.ForwardingRenderer
import androidx.media3.exoplayer.Renderer
import androidx.media3.exoplayer.mediacodec.MediaCodecUtil
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.text.TextOutput
import androidx.media3.exoplayer.upstream.DefaultLoadErrorHandlingPolicy
import androidx.media3.exoplayer.upstream.LoadErrorHandlingPolicy.LoadErrorInfo
import androidx.media3.extractor.DefaultExtractorsFactory
import io.github.devhari1433.torrentstreamer.engine.StreamInfo
import kotlinx.coroutines.flow.MutableStateFlow

/** ExoPlayer, set up for a loopback stream that can be slow but is not broken. */
@OptIn(UnstableApi::class)
class ExoStreamPlayer(context: Context, isStreaming: () -> Boolean) : StreamPlayer, Player.Listener {
    /** Shows external subtitles later, or earlier if it is negative. */
    val subtitleDelayMs = MutableStateFlow(0L)

    // The token is a header, so it does not appear in URLs or logs.
    private val http = DefaultHttpDataSource.Factory()
        .setConnectTimeoutMs(CONNECT_TIMEOUT_MS)
        .setReadTimeoutMs(READ_TIMEOUT_MS)

    val exo: ExoPlayer = ExoPlayer.Builder(context)
        .setRenderersFactory(
            // The phone's decoders come first, then FFmpeg for AC3, E-AC3, DTS and TrueHD.
            StreamRenderersFactory(context) { subtitleDelayMs.value }
                .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
                .setEnableDecoderFallback(true),
        )
        .setMediaSourceFactory(
            // External subtitles are loaded only when the user selects them.
            DefaultMediaSourceFactory(
                http,
                FixingExtractorsFactory(DefaultExtractorsFactory()) { phoneCanDecode(context, it) },
            ).setLoadErrorHandlingPolicy(StreamRetryPolicy(isStreaming)),
        )
        .setLoadControl(loadControl(DeviceMemory(context).read().totalBytes))
        .setAudioAttributes(
            AudioAttributes.Builder()
                .setUsage(C.USAGE_MEDIA)
                .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
                .build(),
            /* handleAudioFocus = */ true,
        )
        .setHandleAudioBecomingNoisy(true)
        .setWakeMode(C.WAKE_MODE_NETWORK)
        .setSeekBackIncrementMs(SEEK_STEP_MS)
        .setSeekForwardIncrementMs(SEEK_STEP_MS)
        // A quiet swarm is not an error. The screen offers to stop.
        .setStuckBufferingDetectionTimeoutMs(Int.MAX_VALUE)
        .build()

    private val recovery = RecoveryPolicy()
    private val hangs = HangDetector()
    private val seeks = SeekTimer()

    /** The current film has played, so its file is not broken. */
    private var worked = false
    private val handler = Handler(Looper.getMainLooper())
    private val hangCheck = object : Runnable {
        override fun run() {
            val waiting = exo.playWhenReady && exo.playbackState == Player.STATE_BUFFERING
            if (hangs.check(waiting, exo.totalBufferedDuration, exo.currentPosition, SystemClock.elapsedRealtime())) {
                // Only the sound can be switched off. FFmpeg decodes nothing else.
                recover(sound = true, lasting = true) { listener?.onFailed(FailureReason.PLAYBACK, null) }
            }
            if (exo.playbackState == Player.STATE_BUFFERING) handler.postDelayed(this, HANG_CHECK_MS)
        }
    }

    override var listener: StreamPlayer.Listener? = null
    override val positionMs get() = exo.currentPosition
    override val durationMs get() = exo.duration.coerceAtLeast(0)
    override var playWhenReady by exo::playWhenReady

    init {
        exo.addListener(this)
    }

    override fun load(stream: StreamInfo, title: String, positionMs: Long) {
        http.setDefaultRequestProperties(mapOf("Authorization" to "Bearer ${stream.authToken}"))
        val subtitles = stream.subtitles.map {
            MediaItem.SubtitleConfiguration.Builder(Uri.parse(it.url))
                .setId(EXTERNAL_SUBTITLE + it.fileIndex)
                .setMimeType(subtitleMimeType(it.name))
                .setLanguage(it.language.ifEmpty { null })
                .setLabel(it.name.substringAfterLast('/'))
                .build()
        }
        val item = MediaItem.Builder()
            .setUri(stream.url)
            .setSubtitleConfigurations(subtitles)
            .setMediaMetadata(MediaMetadata.Builder().setTitle(title).build())
            .build()
        exo.playWhenReady = false
        exo.trackSelectionParameters = exo.trackSelectionParameters.buildUpon()
            .clearOverrides()
            // Left over from a film that had to go on without sound.
            .setTrackTypeDisabled(C.TRACK_TYPE_AUDIO, false)
            .build()
        subtitleDelayMs.value = 0
        recovery.reset()
        seeks.finish(0)
        worked = false
        exo.setMediaItem(item, positionMs)
        exo.prepare()
    }

    override fun clear() {
        exo.playWhenReady = false
        exo.stop()
        exo.clearMediaItems()
    }

    override fun reload() {
        if (exo.playbackState != Player.STATE_BUFFERING && exo.playbackState != Player.STATE_READY) return
        // A seek would go on with what is buffered.
        exo.stop()
        exo.prepare()
    }

    fun release() {
        listener = null
        handler.removeCallbacks(hangCheck)
        exo.release()
    }

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
        listener?.onPlayWhenReadyChanged(playWhenReady)
    }

    override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
        if (reason == Player.DISCONTINUITY_REASON_SEEK) seeks.start(SystemClock.elapsedRealtime())
    }

    private fun seekFinished() {
        seeks.finish(SystemClock.elapsedRealtime())?.let { listener?.onSeekFinished(it) }
    }

    override fun onPlaybackStateChanged(playbackState: Int) {
        if (playbackState == Player.STATE_READY) {
            worked = true
            seekFinished()
        }
        handler.removeCallbacks(hangCheck)
        if (playbackState == Player.STATE_BUFFERING) handler.postDelayed(hangCheck, HANG_CHECK_MS)
        if (playbackState == Player.STATE_ENDED || playbackState == Player.STATE_READY) {
            listener?.onEndedChanged(playbackState == Player.STATE_ENDED)
        }
    }

    override fun onTracksChanged(tracks: Tracks) {
        if (tracks.isEmpty) return
        if (tracks.containsType(C.TRACK_TYPE_VIDEO) && !tracks.isTypeSupported(C.TRACK_TYPE_VIDEO, true)) {
            val format = tracks.groups.first { it.type == C.TRACK_TYPE_VIDEO }.getTrackFormat(0)
            listener?.onFailed(videoFailure(format), codecName(format))
        } else if (tracks.containsType(C.TRACK_TYPE_AUDIO) && !tracks.isTypeSupported(C.TRACK_TYPE_AUDIO, true)) {
            listener?.onUnsupportedAudio()
        }
    }

    override fun onPlayerError(error: PlaybackException) {
        val format = (error as? ExoPlaybackException)?.rendererFormat
        val sound = MimeTypes.isAudio(format?.sampleMimeType) || error.errorCode in SOUND_OUTPUT_ERRORS
        val taken = error.errorCode == PlaybackException.ERROR_CODE_DECODING_RESOURCES_RECLAIMED
        // After a jump the player may get data before it has been checked.
        val corrupt = worked && error.errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED
        val lasting = error.errorCode in LASTING_ERRORS && !corrupt
        recover(sound, lasting, taken || corrupt) { report(error, format) }
    }

    private fun recover(sound: Boolean, lasting: Boolean, taken: Boolean = false, giveUp: () -> Unit) {
        val hasSound = C.TRACK_TYPE_AUDIO !in exo.trackSelectionParameters.disabledTrackTypes
        when (recovery.next(sound && hasSound, lasting, SystemClock.elapsedRealtime(), taken)) {
            // Continues at the same position.
            Recovery.TRY_AGAIN -> exo.prepare()
            Recovery.WITHOUT_SOUND -> {
                exo.trackSelectionParameters = exo.trackSelectionParameters.buildUpon()
                    .setTrackTypeDisabled(C.TRACK_TYPE_AUDIO, true)
                    .build()
                exo.prepare()
                listener?.onUnsupportedAudio()
            }
            Recovery.GIVE_UP -> giveUp()
        }
    }

    private fun report(error: PlaybackException, format: Format?) {
        when {
            format != null && MimeTypes.isVideo(format.sampleMimeType) ->
                listener?.onFailed(videoFailure(format), codecName(format))
            error.errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED ||
                error.errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED ->
                listener?.onFailed(FailureReason.UNSUPPORTED_FILE, null)
            else -> listener?.onFailed(FailureReason.PLAYBACK, null)
        }
    }

    private companion object {
        const val CONNECT_TIMEOUT_MS = 5_000
        const val READ_TIMEOUT_MS = 60_000
        const val SEEK_STEP_MS = 10_000L
        const val HANG_CHECK_MS = 2_000L

        val SOUND_OUTPUT_ERRORS = setOf(
            PlaybackException.ERROR_CODE_AUDIO_TRACK_INIT_FAILED,
            PlaybackException.ERROR_CODE_AUDIO_TRACK_WRITE_FAILED,
        )
        val LASTING_ERRORS = setOf(
            PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED,
            PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED,
            PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED,
            PlaybackException.ERROR_CODE_DECODING_FORMAT_EXCEEDS_CAPABILITIES,
        )
    }
}

/** Marks the tracks that come from subtitle files, inside the ids that Media3 makes. */
const val EXTERNAL_SUBTITLE = "external-"

/**
 * How much of the film the player takes out of the engine's cache. A larger share survives a
 * short stall of the engine, but it is memory of the app itself, so small phones get less.
 */
internal fun playerBufferBytes(totalMemory: Long): Int = when {
    // A phone sold with 6 GB reports about 5.5 GB.
    totalMemory >= 5_000_000_000 -> 64 shl 20
    else -> 32 shl 20
}

@OptIn(UnstableApi::class)
private fun loadControl(totalMemory: Long) = DefaultLoadControl.Builder()
    .setBufferDurationsMs(
        /* minBufferMs = */ 15_000,
        /* maxBufferMs = */ 50_000,
        // The engine has a far larger buffer behind this one, so the film can start with little.
        /* bufferForPlaybackMs = */ 1_000,
        /* bufferForPlaybackAfterRebufferMs = */ 1_500,
    )
    // 4K at 80 Mbit/s fills this in five seconds. The limit wins over the times above.
    .setTargetBufferBytes(playerBufferBytes(totalMemory))
    .setPrioritizeTimeOverSizeThresholds(false)
    .build()

/** The usual renderers, with subtitles that can be moved in time. */
@OptIn(UnstableApi::class)
private class StreamRenderersFactory(context: Context, private val subtitleDelayMs: () -> Long) :
    DefaultRenderersFactory(context) {
    override fun buildTextRenderers(
        context: Context,
        output: TextOutput,
        outputLooper: Looper,
        extensionRendererMode: Int,
        out: ArrayList<Renderer>,
    ) {
        val usual = ArrayList<Renderer>()
        super.buildTextRenderers(context, output, outputLooper, extensionRendererMode, usual)
        usual.mapTo(out) { DelayedText(it, subtitleDelayMs) }
    }
}

@OptIn(UnstableApi::class)
private class DelayedText(renderer: Renderer, private val delayMs: () -> Long) : ForwardingRenderer(renderer) {
    override fun render(positionUs: Long, elapsedRealtimeUs: Long) =
        super.render(positionUs - delayMs() * 1000, elapsedRealtimeUs)

    // ExoPlayer tells only its own TextRenderer where the film ends. A subtitle that lasts
    // longer than the film would otherwise keep it from ending.
    override fun isEnded() = true
}

/** Retries for as long as the engine works on the stream, and otherwise as usual. */
@OptIn(UnstableApi::class)
class StreamRetryPolicy(private val isStreaming: () -> Boolean) : DefaultLoadErrorHandlingPolicy() {
    override fun getMinimumLoadableRetryCount(dataType: Int) =
        if (isStreaming()) Int.MAX_VALUE else super.getMinimumLoadableRetryCount(dataType)

    override fun getRetryDelayMsFor(info: LoadErrorInfo) =
        delayMs(super.getRetryDelayMsFor(info), info.errorCount)

    /** Files that are broken stay broken, which [usualMs] says with [C.TIME_UNSET]. */
    internal fun delayMs(usualMs: Long, errorCount: Int): Long =
        if (usualMs == C.TIME_UNSET || !isStreaming()) usualMs
        else (500L shl (errorCount - 1).coerceIn(0, 4)).coerceAtMost(5_000)
}

@OptIn(UnstableApi::class)
private fun phoneCanDecode(context: Context, format: Format): Boolean = try {
    MediaCodecUtil.getDecoderInfos(format.sampleMimeType!!, false, false)
        .any { it.isFormatSupported(context, format) }
} catch (_: MediaCodecUtil.DecoderQueryException) {
    false
}

private fun videoFailure(format: Format) =
    if (dolbyVisionProfile(format) == 5) FailureReason.DOLBY_VISION_5 else FailureReason.UNSUPPORTED_VIDEO

@OptIn(UnstableApi::class)
internal fun codecName(format: Format): String = when (format.sampleMimeType) {
    MimeTypes.VIDEO_H264 -> "H.264"
    // Main 10, as in "hvc1.2.4.L153.B0".
    MimeTypes.VIDEO_H265 -> if (format.codecs?.split('.')?.getOrNull(1) == "2") "10-bit HEVC (H.265)" else "HEVC (H.265)"
    MimeTypes.VIDEO_AV1 -> "AV1"
    MimeTypes.VIDEO_VP9 -> "VP9"
    MimeTypes.VIDEO_VC1 -> "VC-1"
    MimeTypes.VIDEO_MPEG2 -> "MPEG-2"
    MimeTypes.VIDEO_DIVX, MimeTypes.VIDEO_MP4V -> "MPEG-4 Part 2"
    MimeTypes.VIDEO_DOLBY_VISION -> "Dolby Vision profile ${dolbyVisionProfile(format) ?: "?"}"
    else -> format.sampleMimeType?.substringAfter('/').orEmpty()
}

@OptIn(UnstableApi::class)
internal fun subtitleMimeType(name: String): String = when (name.substringAfterLast('.').lowercase()) {
    "ass", "ssa" -> MimeTypes.TEXT_SSA
    "vtt" -> MimeTypes.TEXT_VTT
    else -> MimeTypes.APPLICATION_SUBRIP
}
