package io.github.devhari1433.torrentstreamer.ui

import android.content.pm.ActivityInfo
import android.graphics.Rect
import android.view.ViewGroup
import android.view.accessibility.AccessibilityManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.LocalActivity
import androidx.annotation.OptIn
import androidx.annotation.StringRes
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.PlayerView
import androidx.media3.ui.SubtitleView
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.playback.Notice
import io.github.devhari1433.torrentstreamer.playback.PlaybackService
import io.github.devhari1433.torrentstreamer.playback.Stage
import io.github.devhari1433.torrentstreamer.playback.StreamState
import io.github.devhari1433.torrentstreamer.playback.Waiting
import io.github.devhari1433.torrentstreamer.playback.nextEpisode
import kotlinx.coroutines.delay

private const val HIDE_AFTER_MS = 3_000L
private const val SHOW_BUFFERING_AFTER_MS = 500L
private const val HOLD_SPEED = 2f

@OptIn(UnstableApi::class)
enum class Aspect(@param:StringRes val label: Int, val mode: Int) {
    FIT(R.string.aspect_fit, AspectRatioFrameLayout.RESIZE_MODE_FIT),
    FILL(R.string.aspect_zoom, AspectRatioFrameLayout.RESIZE_MODE_ZOOM),
    STRETCH(R.string.aspect_stretch, AspectRatioFrameLayout.RESIZE_MODE_FILL),

    /** Any size, chosen with two fingers. */
    ZOOM(R.string.aspect_free, AspectRatioFrameLayout.RESIZE_MODE_FIT),
}

/** What covers the video. Only one of them is open at a time. */
enum class Panel { NONE, STATS, TRACKS }

@Composable
fun PlayerScreen(
    service: PlaybackService.LocalBinder,
    state: StreamState,
    stage: Stage.Playing,
    subtitleScale: Float,
    onSubtitleScale: (Float) -> Unit,
) {
    val controller = service.controller
    val player = service.player
    val activity = LocalActivity.current as ComponentActivity
    val ui = rememberPlayerUi(player).let { it.copy(buffering = lasting(it.buffering)) }
    val telemetry by controller.telemetry.collectAsStateWithLifecycle()
    var aspect by rememberSaveable { mutableStateOf(Aspect.FIT) }
    var zoom by rememberSaveable { mutableFloatStateOf(1f) }
    var controls by rememberSaveable { mutableStateOf(true) }
    var locked by rememberSaveable { mutableStateOf(false) }
    var panel by rememberSaveable { mutableStateOf(Panel.NONE) }
    // Counts touches, so that the controls stay while they are in use.
    var touches by remember { mutableIntStateOf(0) }
    val menu = remember { mutableStateOf<Int?>(null) }
    var bounds by remember { mutableStateOf<Rect?>(null) }
    val hud = remember { HudState() }
    val playing = stage.started && ui.playWhenReady && !stage.ended
    val pip = rememberPictureInPicture(activity, playing, if (ui.aspect > 0) ui.aspect else 16 / 9f, bounds)

    BackHandler {
        // A locked screen is there so that nothing happens by accident.
        if (locked) controls = true else controller.stop()
    }
    FullScreen(landscape = stage.started && ui.aspect > 1)
    val accessibility = LocalContext.current.getSystemService(AccessibilityManager::class.java)
    LaunchedEffect(controls, touches, menu.value, panel, playing) {
        val inUse = menu.value != null || panel != Panel.NONE || accessibility.isTouchExplorationEnabled
        if (controls && !inUse && (playing || locked)) {
            delay(HIDE_AFTER_MS)
            controls = false
        }
    }
    LaunchedEffect(pip.active) {
        if (pip.active) {
            controls = false
            panel = Panel.NONE
            menu.value = null
        }
    }

    Box(
        Modifier.fillMaxSize().background(Color.Black).onGloballyPositioned {
            val r = it.boundsInWindow()
            bounds = Rect(r.left.toInt(), r.top.toInt(), r.right.toInt(), r.bottom.toInt())
        },
    ) {
        val picture = Picture(aspect, zoom)
        Video(player, picture, subtitleScale, keepScreenOn = if (stage.started) playing else state.waiting == Waiting.NONE, keepPicture = stage.started)
        when {
            pip.active -> if (!stage.started || ui.buffering) {
                Box(Modifier.fillMaxSize(), Alignment.Center) { BufferRing(telemetry, small = true) }
            }
            !stage.started ->
                StartOverlay(state, stage, telemetry, controller::stop, controller::retry, controller::allowMobileData) {
                    panel = Panel.STATS
                }
            locked -> {
                val label = stringResource(R.string.show_unlock)
                Box(
                    Modifier.fillMaxSize().testTag("video").playerGestures(remember { TapOnly { controls = !controls } })
                        .semantics {
                            contentDescription = label
                            onClick { controls = true; true }
                        },
                )
                if (ui.buffering) WaitingFor(ui, state, telemetry, controller::allowMobileData, aboveBar = false)
                AnimatedVisibility(controls, enter = fadeIn(tween(150)), exit = fadeOut(tween(250))) {
                    LockedOverlay {
                        locked = false
                        touches++
                    }
                }
            }
            else -> {
                val shownControls = controls || stage.ended
                GestureLayer(
                    player, ui, hud, picture, shownControls, enabled = !stage.ended,
                    onControls = { controls = it },
                    onPicture = {
                        aspect = it.aspect
                        zoom = it.zoom
                    },
                    activity = activity,
                )
                if (ui.buffering && !stage.ended && (ui.quietSeek(state) || !shownControls)) {
                    WaitingFor(ui, state, telemetry, controller::allowMobileData, aboveBar = shownControls)
                }
                AnimatedVisibility(
                    // The new position and the pills need the space during a gesture.
                    shownControls && !hud.busy, enter = fadeIn(tween(150)), exit = fadeOut(tween(250)),
                ) {
                    Controls(
                        service, state, stage, ui, telemetry, aspect, menu,
                        canShrink = pip.supported,
                        onAspect = {
                            aspect = it
                            zoom = 1f
                        },
                        onPanel = { panel = it },
                        onLock = {
                            locked = true
                            controls = true
                            touches++
                        },
                        onShrink = { pip.enter(if (ui.aspect > 0) ui.aspect else 16 / 9f) },
                        onTouch = { touches++ },
                    )
                }
                Hud(hud)
                state.notice?.let { NoticeBanner(it, stage, Modifier.align(Alignment.TopCenter)) }
                val next = remember(state.metadata, stage.file) { state.metadata?.nextEpisode(stage.file) }
                if (next != null) {
                    NextEpisode(
                        next, player, ui.durationMs, stage.ended,
                        // The seek bar is there.
                        Modifier.align(Alignment.BottomEnd).padding(bottom = if (shownControls) 96.dp else 0.dp),
                    ) { controller.select(next) }
                }
            }
        }
    }
    when (panel) {
        Panel.NONE -> Unit
        Panel.STATS -> StatsSheet(telemetry, state.lastSeekMs) { panel = Panel.NONE }
        Panel.TRACKS -> TracksSheet(player, ui, service.subtitleDelayMs, subtitleScale, onSubtitleScale) { panel = Panel.NONE }
    }
}

/** A jump that only has to wait for data, which leaves the picture and the buttons alone. */
fun PlayerUi.quietSeek(state: StreamState) = seeking && state.waiting == Waiting.NONE

@Composable
private fun BoxScope.WaitingFor(ui: PlayerUi, state: StreamState, t: Telemetry?, onAllow: () -> Unit, aboveBar: Boolean) {
    if (ui.quietSeek(state)) {
        SeekingPill(t, Modifier.align(Alignment.BottomCenter).padding(bottom = if (aboveBar) 128.dp else 48.dp))
    } else {
        Rebuffering(state, t, onAllow, Modifier.align(Alignment.Center))
    }
}

/** A locked screen knows only one gesture. */
private class TapOnly(private val tapped: () -> Unit) : PlayerGestures {
    override fun onTap(x: Float, timeMs: Long) = tapped()
    override fun onHold() = Unit
    override fun onHoldEnd() = Unit
    override fun onScrub(moved: Float) = Unit
    override fun onScrubEnd(commit: Boolean) = Unit
    override fun onBrightness(up: Float) = Unit
    override fun onVolume(up: Float) = Unit
    override fun onPinch(zoom: Float) = Unit
    override fun onPinchEnd() = Unit
}

/** Turns gestures into changes of the player, the window and the phone, and shows them in [hud]. */
@Composable
private fun GestureLayer(
    player: Player,
    ui: PlayerUi,
    hud: HudState,
    picture: Picture,
    controls: Boolean,
    enabled: Boolean,
    onControls: (Boolean) -> Unit,
    onPicture: (Picture) -> Unit,
    activity: ComponentActivity,
) {
    val brightness = remember(activity) { WindowBrightness(activity) }
    val volume = remember(activity) { MediaVolume(activity) }
    val haptics = LocalHapticFeedback.current
    var screen by remember { mutableFloatStateOf(0f) }
    val now by rememberUpdatedState(GestureInput(ui, picture, controls, enabled, screen))
    DisposableEffect(brightness) { onDispose(brightness::restore) }
    val gestures = remember(player, hud) {
        object : PlayerGestures {
            private val taps = TapCounter()
            private var before = true
            private var scrubFrom = 0L
            private var scrubTo = 0L
            private var normalSpeed: Float? = null

            // Several moves can come between two frames, so the state above would be too old.
            private var pinched: Picture? = null

            override fun onTap(x: Float, timeMs: Long) {
                if (!now.enabled) return
                when (val result = taps.onTap(x, timeMs)) {
                    TapCounter.Result.Toggle -> {
                        before = now.controls
                        onControls(!before)
                    }
                    is TapCounter.Result.Seek -> {
                        // The first tap has already changed the controls.
                        if (result.first) onControls(before)
                        if (result.seconds < 0) player.seekBack() else player.seekForward()
                        hud.show(HudContent.Seek(result.seconds))
                    }
                }
            }

            override fun onHold() {
                if (!now.enabled || !player.playWhenReady) return
                normalSpeed = player.playbackParameters.speed
                player.setPlaybackSpeed(HOLD_SPEED)
                haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                hud.hold(HudContent.Speed)
            }

            override fun onHoldEnd() {
                player.setPlaybackSpeed(normalSpeed ?: return)
                normalSpeed = null
                hud.release()
            }

            override fun onScrub(moved: Float) {
                if (!now.enabled || now.ui.durationMs <= 0) return
                if (moved == 0f) scrubFrom = player.currentPosition
                scrubTo = scrubTarget(scrubFrom, moved, now.ui.durationMs)
                hud.hold(HudContent.Scrub(scrubTo, scrubTo - scrubFrom, now.ui.durationMs))
            }

            override fun onScrubEnd(commit: Boolean) {
                // One seek for the whole swipe, as each may cost a download.
                if (hud.content is HudContent.Scrub && commit && scrubTo != scrubFrom) player.seekTo(scrubTo)
                hud.release()
            }

            override fun onBrightness(up: Float) = hud.show(HudContent.Brightness(brightness.change(up)))
            override fun onVolume(up: Float) = hud.show(HudContent.Volume(volume.change(up)))

            override fun onPinch(zoom: Float) {
                val next = (pinched ?: now.picture).pinched(zoom, crop())
                pinched = next
                onPicture(next)
                hud.show(HudContent.Size(next.settled(crop())))
            }

            override fun onPinchEnd() {
                val next = (pinched ?: return).settled(crop())
                pinched = null
                onPicture(next)
                hud.show(HudContent.Size(next))
            }

            private fun crop() = cropZoom(now.ui.aspect, now.screen)
        }
    }
    val label = stringResource(if (controls) R.string.hide_controls else R.string.show_controls)
    Box(
        Modifier.fillMaxSize().testTag("video")
            .onGloballyPositioned { screen = it.size.width.toFloat() / it.size.height.coerceAtLeast(1) }
            .playerGestures(gestures)
            .semantics {
                contentDescription = label
                onClick(label) {
                    onControls(!controls)
                    true
                }
            },
    )
}

private data class GestureInput(
    val ui: PlayerUi, val picture: Picture, val controls: Boolean, val enabled: Boolean, val screen: Float,
)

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
private fun Video(
    player: Player, picture: Picture, subtitleScale: Float, keepScreenOn: Boolean, keepPicture: Boolean,
) = AndroidView(
    factory = { context ->
        PlayerView(context).apply {
            useController = false
            setShowBuffering(PlayerView.SHOW_BUFFERING_NEVER)
            isFocusable = false
        }
    },
    modifier = Modifier.fillMaxSize(),
    update = {
        // The last picture stays while the player starts again, instead of a black screen.
        it.setKeepContentOnPlayerReset(keepPicture)
        it.player = player
        it.resizeMode = picture.aspect.mode
        it.findViewById<ViewGroup>(androidx.media3.ui.R.id.exo_content_frame).run {
            val zoom = if (picture.aspect == Aspect.ZOOM) picture.zoom else 1f
            scaleX = zoom
            scaleY = zoom
        }
        it.keepSubtitlesOnScreen(cropped = picture.aspect == Aspect.FILL || picture.aspect == Aspect.ZOOM)
        it.subtitleView?.run {
            // The sizes in the file would win over the choice of the user.
            setApplyEmbeddedFontSizes(subtitleScale == 1f)
            setFractionalTextSize(SubtitleView.DEFAULT_TEXT_SIZE_FRACTION * subtitleScale)
        }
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
private fun noticeText(notice: Notice, stage: Stage.Playing): String = when (notice) {
    Notice.NO_PEERS -> stringResource(R.string.notice_no_peers)
    Notice.SLOWER_THAN_BITRATE -> stringResource(R.string.notice_slow)
    Notice.MODE_CHANGED -> stringResource(R.string.notice_mode_changed)
    Notice.RING_SHRUNK -> stringResource(R.string.notice_ring_shrunk)
    Notice.LOW_STORAGE -> stringResource(R.string.notice_low_storage)
    Notice.LARGE_ON_DISK -> stringResource(R.string.notice_large_on_disk, formatBytes(stage.file.bytes))
    Notice.UNSUPPORTED_AUDIO -> stringResource(R.string.notice_audio)
}

/** Not a Surface, which would keep touches from the picture underneath. */
@Composable
private fun NoticeBanner(notice: Notice, stage: Stage.Playing, modifier: Modifier) = Text(
    noticeText(notice, stage),
    modifier.safeDrawingPadding().padding(top = 72.dp, start = 24.dp, end = 24.dp).widthIn(max = 560.dp)
        .background(MaterialTheme.colorScheme.surfaceContainerHigh, RoundedCornerShape(12.dp))
        .padding(16.dp, 10.dp)
        .semantics { liveRegion = LiveRegionMode.Polite },
    color = MaterialTheme.colorScheme.onSurface,
    style = MaterialTheme.typography.bodyMedium,
)
