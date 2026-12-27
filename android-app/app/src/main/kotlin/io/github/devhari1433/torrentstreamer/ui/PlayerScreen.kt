package io.github.devhari1433.torrentstreamer.ui

import android.content.pm.ActivityInfo
import android.view.ViewGroup
import android.view.accessibility.AccessibilityManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.LocalActivity
import androidx.annotation.DrawableRes
import androidx.annotation.OptIn
import androidx.annotation.StringRes
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.media3.common.C
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.PlayerView
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.playback.Notice
import io.github.devhari1433.torrentstreamer.playback.PlaybackService
import io.github.devhari1433.torrentstreamer.playback.Stage
import io.github.devhari1433.torrentstreamer.playback.StreamState
import io.github.devhari1433.torrentstreamer.playback.Waiting
import io.github.devhari1433.torrentstreamer.playback.nextEpisode
import kotlinx.coroutines.delay

private const val HIDE_AFTER_MS = 4_000L
private const val SHOW_BUFFERING_AFTER_MS = 500L

@OptIn(UnstableApi::class)
private enum class Aspect(@param:StringRes val label: Int, val mode: Int) {
    FIT(R.string.aspect_fit, AspectRatioFrameLayout.RESIZE_MODE_FIT),
    ZOOM(R.string.aspect_zoom, AspectRatioFrameLayout.RESIZE_MODE_ZOOM),
    STRETCH(R.string.aspect_stretch, AspectRatioFrameLayout.RESIZE_MODE_FILL),
}

private val SPEEDS = listOf(0.5f, 0.75f, 1f, 1.25f, 1.5f, 1.75f, 2f)

@Composable
fun PlayerScreen(service: PlaybackService.LocalBinder, state: StreamState, stage: Stage.Playing) {
    val controller = service.controller
    val player = service.player
    val ui = rememberPlayerUi(player).let { it.copy(buffering = lasting(it.buffering)) }
    val telemetry by controller.telemetry.collectAsStateWithLifecycle()
    var aspect by rememberSaveable { mutableStateOf(Aspect.FIT) }
    var controls by rememberSaveable { mutableStateOf(true) }
    var stats by rememberSaveable { mutableStateOf(false) }
    // Counts touches, so that the controls stay while they are in use.
    var touches by remember { mutableIntStateOf(0) }
    val menu = remember { mutableStateOf<Int?>(null) }

    BackHandler(onBack = controller::stop)
    FullScreen(landscape = stage.started && ui.landscape)
    val accessibility = LocalContext.current.getSystemService(AccessibilityManager::class.java)
    LaunchedEffect(controls, touches, menu.value, ui.playWhenReady, stage) {
        if (controls && menu.value == null && ui.playWhenReady && !stage.ended && !accessibility.isTouchExplorationEnabled) {
            delay(HIDE_AFTER_MS)
            controls = false
        }
    }

    Box(Modifier.fillMaxSize().background(Color.Black)) {
        Video(player, aspect, keepScreenOn = if (stage.started) ui.playWhenReady && !stage.ended else state.waiting == Waiting.NONE)
        if (!stage.started) {
            StartOverlay(state, stage, telemetry, controller::stop, controller::retry, controller::allowMobileData) {
                stats = true
            }
        } else {
            val label = stringResource(if (controls) R.string.hide_controls else R.string.show_controls)
            Box(
                Modifier.fillMaxSize().testTag("video")
                    .clickable(remember { MutableInteractionSource() }, null, onClickLabel = label) { controls = !controls }
                    .semantics { contentDescription = label },
            )
            if (ui.buffering && !stage.ended) Rebuffering(state, telemetry, controller::allowMobileData, Modifier.align(Alignment.Center))
            AnimatedVisibility(controls || stage.ended, enter = fadeIn(), exit = fadeOut()) {
                Controls(
                    service, state, stage, ui, aspect, menu,
                    onAspect = { aspect = it },
                    onStats = { stats = true },
                    onTouch = { touches++ },
                )
            }
            state.notice?.let { NoticeBanner(it, stage, Modifier.align(Alignment.TopCenter)) }
        }
    }
    if (stats) StatsSheet(telemetry) { stats = false }
}

/** [value], but true only once it has lasted. Short waits would make the overlay flash. */
@Composable
private fun lasting(value: Boolean): Boolean {
    var lasted by remember { mutableStateOf(false) }
    LaunchedEffect(value) {
        if (value) delay(SHOW_BUFFERING_AFTER_MS)
        lasted = value
    }
    return value && lasted
}

/** Hides the system bars, and turns the screen for wide video. */
@Composable
private fun FullScreen(landscape: Boolean) {
    val activity = LocalActivity.current ?: return
    DisposableEffect(activity) {
        val bars = WindowCompat.getInsetsController(activity.window, activity.window.decorView)
        bars.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        bars.hide(WindowInsetsCompat.Type.systemBars())
        onDispose {
            bars.show(WindowInsetsCompat.Type.systemBars())
            // While the activity is being recreated the video goes on in the new one.
            if (!activity.isChangingConfigurations) {
                activity.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
            }
        }
    }
    LaunchedEffect(landscape) {
        if (landscape) activity.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
    }
}

@OptIn(UnstableApi::class)
@Composable
private fun Video(player: Player, aspect: Aspect, keepScreenOn: Boolean) = AndroidView(
    factory = { context ->
        PlayerView(context).apply {
            useController = false
            setShowBuffering(PlayerView.SHOW_BUFFERING_NEVER)
            isFocusable = false
        }
    },
    modifier = Modifier.fillMaxSize(),
    update = {
        it.player = player
        it.resizeMode = aspect.mode
        it.keepSubtitlesOnScreen(cropped = aspect == Aspect.ZOOM)
        it.keepScreenOn = keepScreenOn
    },
    onRelease = { it.player = null },
)

/** Subtitles belong to the picture, but a cropped picture would cut them off. */
@OptIn(UnstableApi::class)
private fun PlayerView.keepSubtitlesOnScreen(cropped: Boolean) {
    val subtitles = subtitleView ?: return
    val parent = if (cropped) this else findViewById<ViewGroup>(androidx.media3.ui.R.id.exo_content_frame)
    if (subtitles.parent === parent) return
    (subtitles.parent as ViewGroup).removeView(subtitles)
    parent.addView(subtitles)
}

@Composable
private fun StartOverlay(
    state: StreamState,
    stage: Stage.Playing,
    telemetry: Telemetry?,
    onStop: () -> Unit,
    onRetry: () -> Unit,
    onAllow: () -> Unit,
    onStats: () -> Unit,
) = Surface(Modifier.fillMaxSize().testTag("buffering")) {
    CenteredColumn {
        Text(
            stringResource(R.string.buffering_title),
            Modifier.semantics { heading() },
            style = MaterialTheme.typography.headlineMedium,
        )
        Text(
            stage.file.name,
            style = MaterialTheme.typography.bodyLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        val percent = telemetry?.prebufferPct ?: 0
        ProgressLine(percent / 100f)
        Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween) {
            Text(stringResource(R.string.prebuffer, percent), style = MaterialTheme.typography.titleMedium.tabular())
            Text(rateText(telemetry), style = MaterialTheme.typography.bodyLarge.tabular())
        }
        Text(
            stringResource(R.string.peers_line, telemetry?.peersConnected ?: 0, telemetry?.seedersConnected ?: 0),
            style = MaterialTheme.typography.bodyMedium.tabular(),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        telemetry?.let { PieceMap(it.pieceMap) }
        WaitingText(state.waiting, onAllow)
        state.notice?.let {
            Text(noticeText(it, stage), Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        }
        Row(Modifier.fillMaxWidth(), Arrangement.spacedBy(12.dp)) {
            OutlinedButton(onStop, Modifier.weight(1f).testTag("stop")) { Text(stringResource(R.string.stop)) }
            if (state.notice == Notice.NO_PEERS) {
                Button(onRetry, Modifier.weight(1f)) { Text(stringResource(R.string.retry)) }
            } else {
                OutlinedButton(onStats, Modifier.weight(1f)) { Text(stringResource(R.string.stats)) }
            }
        }
    }
}

@Composable
private fun rateText(t: Telemetry?): String {
    val down = formatRate(t?.downMBps ?: 0.0)
    val needed = t?.requiredMBps ?: return stringResource(R.string.rate_line, down)
    return stringResource(R.string.rate_line_needed, down, formatRate(needed))
}

@Composable
private fun Rebuffering(state: StreamState, telemetry: Telemetry?, onAllow: () -> Unit, modifier: Modifier) = Column(
    modifier.background(Color.Black.copy(alpha = 0.6f), RoundedCornerShape(16.dp)).padding(20.dp)
        .widthIn(max = 280.dp).semantics { liveRegion = LiveRegionMode.Polite },
    Arrangement.spacedBy(12.dp),
    Alignment.CenterHorizontally,
) {
    CircularProgressIndicator()
    Text(stringResource(R.string.buffering), style = MaterialTheme.typography.titleMedium)
    if (state.waiting == Waiting.NONE) {
        Text(rateText(telemetry), style = MaterialTheme.typography.bodyMedium.tabular())
    } else {
        WaitingText(state.waiting, onAllow)
    }
}

@Composable
private fun noticeText(notice: Notice, stage: Stage.Playing): String = when (notice) {
    Notice.NO_PEERS -> stringResource(R.string.notice_no_peers)
    Notice.SLOWER_THAN_BITRATE -> stringResource(R.string.notice_slow)
    Notice.MODE_CHANGED -> stringResource(R.string.notice_mode_changed)
    Notice.RING_SHRUNK -> stringResource(R.string.notice_ring_shrunk)
    Notice.LOW_STORAGE -> stringResource(R.string.notice_low_storage)
    Notice.LARGE_ON_DISK -> stringResource(R.string.notice_large_on_disk, formatBytes(stage.file.bytes))
    Notice.UNSUPPORTED_AUDIO -> stringResource(R.string.notice_audio)
}

@Composable
private fun NoticeBanner(notice: Notice, stage: Stage.Playing, modifier: Modifier) = Surface(
    modifier.safeDrawingPadding().padding(top = 72.dp, start = 24.dp, end = 24.dp).widthIn(max = 560.dp)
        .semantics { liveRegion = LiveRegionMode.Polite },
    shape = RoundedCornerShape(12.dp),
    color = MaterialTheme.colorScheme.surfaceContainerHigh,
) {
    Text(noticeText(notice, stage), Modifier.padding(16.dp, 10.dp), style = MaterialTheme.typography.bodyMedium)
}

@Composable
private fun Controls(
    service: PlaybackService.LocalBinder,
    state: StreamState,
    stage: Stage.Playing,
    ui: PlayerUi,
    aspect: Aspect,
    menu: MutableState<Int?>,
    onAspect: (Aspect) -> Unit,
    onStats: () -> Unit,
    onTouch: () -> Unit,
) {
    val controller = service.controller
    val player = service.player
    val next = remember(state.metadata, stage.file) { state.metadata?.nextEpisode(stage.file) }
    val shade = Brush.verticalGradient(
        0f to Color.Black.copy(alpha = 0.75f), 0.3f to Color.Black.copy(alpha = 0.25f),
        0.6f to Color.Black.copy(alpha = 0.25f), 1f to Color.Black.copy(alpha = 0.85f),
    )
    Box(Modifier.fillMaxSize().background(shade).safeDrawingPadding().testTag("controls")) {
        Row(
            Modifier.fillMaxWidth().align(Alignment.TopCenter).padding(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ControlButton(R.drawable.ic_back, R.string.stop, onClick = controller::stop)
            Text(
                stage.file.name,
                Modifier.weight(1f).padding(horizontal = 8.dp),
                style = MaterialTheme.typography.titleMedium,
                color = Color.White,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if ((state.metadata?.videos?.size ?: 0) > 1) {
                ControlButton(R.drawable.ic_files, R.string.other_files, onClick = controller::chooseAnother)
            }
            ControlButton(R.drawable.ic_stats, R.string.stats, onClick = onStats)
        }

        Column(Modifier.align(Alignment.Center), horizontalAlignment = Alignment.CenterHorizontally) {
            if (stage.ended && next != null) {
                Button({ controller.select(next) }) {
                    Text(stringResource(R.string.next_episode_name, next.name), maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                Spacer(Modifier.size(16.dp))
            }
            if (!ui.buffering || stage.ended) {
                TransportButtons(player, ui.playWhenReady && !stage.ended, stage.ended, next?.let { { controller.select(it) } }, onTouch)
            }
        }

        Column(Modifier.align(Alignment.BottomCenter).fillMaxWidth().padding(horizontal = 16.dp)) {
            SeekBar(player, ui.durationMs, service.setScrubbing, onTouch)
            Row(Modifier.fillMaxWidth(), Arrangement.End) {
                AudioMenu(player, ui, menu)
                SubtitleMenu(player, ui, menu)
                SpeedMenu(player, ui.speed, menu)
                AspectMenu(aspect, menu, onAspect)
            }
        }
    }
}

@Composable
private fun ControlButton(
    @DrawableRes icon: Int,
    @StringRes label: Int,
    size: Int = 24,
    onClick: () -> Unit,
) = IconButton(onClick, Modifier.size(maxOf(48, size + 24).dp)) {
    Icon(painterResource(icon), stringResource(label), Modifier.size(size.dp), tint = Color.White)
}

@Composable
private fun TransportButtons(
    player: Player,
    playing: Boolean,
    ended: Boolean,
    onNext: (() -> Unit)?,
    onTouch: () -> Unit,
) = Row(
    horizontalArrangement = Arrangement.spacedBy(24.dp),
    verticalAlignment = Alignment.CenterVertically,
) {
    ControlButton(R.drawable.ic_rewind, R.string.rewind, 36) {
        player.seekBack()
        onTouch()
    }
    when {
        ended -> ControlButton(R.drawable.ic_play, R.string.replay, 56) {
            player.seekTo(0)
            player.play()
        }
        playing -> ControlButton(R.drawable.ic_pause, R.string.pause, 56, player::pause)
        else -> ControlButton(R.drawable.ic_play, R.string.play, 56, player::play)
    }
    ControlButton(R.drawable.ic_forward, R.string.forward, 36) {
        player.seekForward()
        onTouch()
    }
    if (onNext != null) ControlButton(R.drawable.ic_next, R.string.next_episode, 36, onNext)
}

/** Seeks once, when the finger lifts, as each seek may cost a download. */
@Composable
private fun SeekBar(player: Player, durationMs: Long, setScrubbing: (Boolean) -> Unit, onTouch: () -> Unit) {
    val position by rememberPosition(player)
    var dragging by remember { mutableStateOf(false) }
    var target by remember { mutableFloatStateOf(0f) }
    val shown = if (dragging) target.toLong() else position
    val label = stringResource(R.string.position)
    val value = stringResource(R.string.position_of, formatTime(shown), formatTime(durationMs))
    DisposableEffect(Unit) { onDispose { if (dragging) setScrubbing(false) } }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(formatTime(shown), Modifier.testTag("position"), Color.White, style = MaterialTheme.typography.labelLarge.tabular())
        Slider(
            value = shown.coerceIn(0, durationMs).toFloat(),
            onValueChange = {
                if (!dragging) setScrubbing(true)
                dragging = true
                target = it
                onTouch()
            },
            onValueChangeFinished = {
                player.seekTo(target.toLong())
                setScrubbing(false)
                dragging = false
            },
            valueRange = 0f..durationMs.coerceAtLeast(1).toFloat(),
            enabled = durationMs > 0,
            modifier = Modifier.weight(1f).testTag("seek").semantics {
                contentDescription = label
                stateDescription = value
            },
        )
        Text(formatTime(durationMs), color = Color.White, style = MaterialTheme.typography.labelLarge.tabular())
    }
}

@Composable
private fun RowScope.Menu(
    @DrawableRes icon: Int?,
    @StringRes label: Int,
    menu: MutableState<Int?>,
    text: String? = null,
    content: @Composable (close: () -> Unit) -> Unit,
) = Box {
    if (icon != null) {
        ControlButton(icon, label) { menu.value = label }
    } else {
        val name = stringResource(label)
        Box(
            Modifier.size(width = 64.dp, height = 48.dp).clickable(role = Role.Button) { menu.value = label }
                .semantics { contentDescription = "$name $text" },
            Alignment.Center,
        ) { Text(text.orEmpty(), color = Color.White, style = MaterialTheme.typography.titleMedium) }
    }
    DropdownMenu(menu.value == label, { menu.value = null }) { content { menu.value = null } }
}

@Composable
private fun Choice(label: String, chosen: Boolean, enabled: Boolean = true, onClick: () -> Unit) = DropdownMenuItem(
    text = {
        Text(
            label,
            color = if (chosen) MaterialTheme.colorScheme.primary else Color.Unspecified,
        )
    },
    onClick = onClick,
    enabled = enabled,
    modifier = Modifier.semantics { selected = chosen },
)

@Composable
private fun TrackChoices(ui: PlayerUi, player: Player, type: Int, close: () -> Unit) {
    for (track in trackChoices(ui.tracks, type)) {
        val label = if (track.supported) track.label else stringResource(R.string.track_unsupported, track.label)
        Choice(label, track.selected, track.supported) {
            track.apply(player)
            close()
        }
    }
}

@Composable
private fun RowScope.AudioMenu(player: Player, ui: PlayerUi, menu: MutableState<Int?>) = Menu(R.drawable.ic_audio, R.string.audio, menu) { close ->
    if (!ui.tracks.containsType(C.TRACK_TYPE_AUDIO)) Choice(stringResource(R.string.audio_off), false, false) {}
    TrackChoices(ui, player, C.TRACK_TYPE_AUDIO, close)
}

@Composable
private fun RowScope.SubtitleMenu(player: Player, ui: PlayerUi, menu: MutableState<Int?>) =
    Menu(R.drawable.ic_subtitles, R.string.subtitles, menu) { close ->
        Choice(stringResource(R.string.subtitles_off), !ui.tracks.isTypeSelected(C.TRACK_TYPE_TEXT)) {
            player.hideSubtitles()
            close()
        }
        TrackChoices(ui, player, C.TRACK_TYPE_TEXT, close)
    }

@Composable
private fun RowScope.SpeedMenu(player: Player, speed: Float, menu: MutableState<Int?>) {
    @Composable
    fun name(value: Float) = stringResource(R.string.speed_value, value.toString().removeSuffix(".0"))
    Menu(null, R.string.speed, menu, name(speed)) { close ->
        for (value in SPEEDS) {
            Choice(name(value), value == speed) {
                player.setPlaybackSpeed(value)
                close()
            }
        }
    }
}

@Composable
private fun RowScope.AspectMenu(aspect: Aspect, menu: MutableState<Int?>, onAspect: (Aspect) -> Unit) =
    Menu(R.drawable.ic_aspect, R.string.aspect, menu) { close ->
        for (value in Aspect.entries) {
            Choice(stringResource(value.label), value == aspect) {
                onAspect(value)
                close()
            }
        }
    }
