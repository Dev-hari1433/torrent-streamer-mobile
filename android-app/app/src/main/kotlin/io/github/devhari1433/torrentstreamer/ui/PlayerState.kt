package io.github.devhari1433.torrentstreamer.ui

import androidx.annotation.OptIn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import io.github.devhari1433.torrentstreamer.playback.AUDIO_STEREO_TRUEHD
import io.github.devhari1433.torrentstreamer.playback.EXTERNAL_SUBTITLE
import java.util.Locale
import kotlinx.coroutines.delay

data class PlayerUi(
    val playWhenReady: Boolean = false,
    val buffering: Boolean = false,
    /** The user has jumped, and the film has not gone on since. */
    val seeking: Boolean = false,
    val durationMs: Long = 0,
    val speed: Float = 1f,
    /** Width divided by height, or zero before the first picture. */
    val aspect: Float = 0f,
    val tracks: Tracks = Tracks.EMPTY,
)

private fun Player.snapshot(seeking: Boolean) = PlayerUi(
    seeking = seeking && playbackState == Player.STATE_BUFFERING,
    playWhenReady = playWhenReady,
    buffering = playbackState == Player.STATE_BUFFERING,
    durationMs = duration.coerceAtLeast(0),
    speed = playbackParameters.speed,
    aspect = videoSize.run { if (height == 0) 0f else width * pixelWidthHeightRatio / height },
    tracks = currentTracks,
)

@Composable
fun rememberPlayerUi(player: Player): PlayerUi {
    var ui by remember(player) { mutableStateOf(player.snapshot(false)) }
    DisposableEffect(player) {
        val listener = object : Player.Listener {
            private var jumped = false

            override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
                if (reason == Player.DISCONTINUITY_REASON_SEEK) jumped = true
            }

            override fun onEvents(player: Player, events: Player.Events) {
                ui = player.snapshot(jumped)
                if (player.playbackState != Player.STATE_BUFFERING) jumped = false
            }
        }
        player.addListener(listener)
        ui = player.snapshot(false)
        onDispose { player.removeListener(listener) }
    }
    return ui
}

/** The film can be ready up to [bufferedMs] in the player, and further in the engine. */
data class Position(val ms: Long = 0, val bufferedMs: Long = 0)

/** The position, read twice a second while the controls are visible. */
@Composable
fun rememberPosition(player: Player): State<Position> {
    fun read() = Position(player.currentPosition, player.bufferedPosition)
    val position = remember(player) { mutableStateOf(read()) }
    LaunchedEffect(player) {
        while (true) {
            position.value = read()
            delay(500)
        }
    }
    return position
}

/** One entry of the audio or subtitle menu. */
class TrackChoice(val label: String, val supported: Boolean, val selected: Boolean, val external: Boolean, val apply: (Player) -> Unit)

@OptIn(UnstableApi::class)
fun trackChoices(tracks: Tracks, type: Int): List<TrackChoice> =
    tracks.groups.filter { it.type == type }.flatMap { group ->
        (0 until group.length).map { i ->
            TrackChoice(
                label = trackLabel(group.getTrackFormat(i)),
                supported = group.isTrackSupported(i, true),
                selected = group.isTrackSelected(i),
                external = group.getTrackFormat(i).id.orEmpty().contains(EXTERNAL_SUBTITLE),
            ) { player ->
                player.trackSelectionParameters = player.trackSelectionParameters.buildUpon()
                    .setTrackTypeDisabled(type, false)
                    .setOverrideForType(TrackSelectionOverride(group.mediaTrackGroup, i))
                    .build()
            }
        }
    }

fun Player.hideSubtitles() {
    trackSelectionParameters = trackSelectionParameters.buildUpon()
        .clearOverridesOfType(C.TRACK_TYPE_TEXT)
        .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
        .build()
}

/** For example "English, Commentary, DTS, 5.1". */
@OptIn(UnstableApi::class)
fun trackLabel(format: Format): String {
    val language = format.language?.takeIf { it != C.LANGUAGE_UNDETERMINED }
        ?.let { Locale.forLanguageTag(it).displayLanguage }
    val channels = when (format.channelCount) {
        Format.NO_VALUE -> null
        1 -> "Mono"
        2 -> "Stereo"
        6 -> "5.1"
        8 -> "7.1"
        else -> "${format.channelCount} ch"
    }
    val codec = AUDIO_CODECS[format.sampleMimeType]
    return listOfNotNull(language, format.label, codec, channels).distinct()
        .joinToString(", ").ifEmpty { "Track ${format.id ?: ""}".trim() }
}

private val AUDIO_CODECS = mapOf(
    "audio/ac3" to "Dolby Digital",
    "audio/eac3" to "Dolby Digital Plus",
    "audio/eac3-joc" to "Dolby Digital Plus Atmos",
    "audio/true-hd" to "Dolby TrueHD",
    AUDIO_STEREO_TRUEHD to "Dolby TrueHD",
    "audio/vnd.dts" to "DTS",
    "audio/vnd.dts.hd" to "DTS-HD",
    "audio/vnd.dts.hd;profile=lbr" to "DTS Express",
    "audio/vnd.dts.uhd;profile=p2" to "DTS:X",
    "audio/mp4a-latm" to "AAC",
    "audio/opus" to "Opus",
    "audio/vorbis" to "Vorbis",
    "audio/flac" to "FLAC",
    "audio/mpeg" to "MP3",
    "audio/raw" to "PCM",
)
