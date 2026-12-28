package io.github.devhari1433.torrentstreamer.ui

import androidx.annotation.DrawableRes
import androidx.annotation.StringRes
import androidx.compose.animation.Crossfade
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.media3.common.Player
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.engine.TorrentFile
import io.github.devhari1433.torrentstreamer.playback.PlaybackService
import io.github.devhari1433.torrentstreamer.playback.Stage
import io.github.devhari1433.torrentstreamer.playback.StreamState
import io.github.devhari1433.torrentstreamer.playback.Waiting
import io.github.devhari1433.torrentstreamer.playback.nextEpisode
import kotlinx.coroutines.delay

private val SPEEDS = listOf(0.5f, 0.75f, 1f, 1.25f, 1.5f, 1.75f, 2f)
private const val OFFER_NEXT_MS = 40_000L
private const val START_NEXT_AFTER_S = 10

@Composable
fun Controls(
    service: PlaybackService.LocalBinder,
    state: StreamState,
    stage: Stage.Playing,
    ui: PlayerUi,
    telemetry: Telemetry?,
    aspect: Aspect,
    menu: MutableState<Int?>,
    canShrink: Boolean,
    onAspect: (Aspect) -> Unit,
    onPanel: (Panel) -> Unit,
    onLock: () -> Unit,
    onShrink: () -> Unit,
    onTouch: () -> Unit,
) {
    val controller = service.controller
    val player = service.player
    val next = remember(state.metadata, stage.file) { state.metadata?.nextEpisode(stage.file) }
    Box(Modifier.fillMaxSize().testTag("controls")) {
        Scrim(Modifier.align(Alignment.TopCenter).height(140.dp), 0.8f, 0f)
        Scrim(Modifier.align(Alignment.BottomCenter).height(180.dp), 0f, 0.85f)
        Row(
            Modifier.align(Alignment.TopCenter).safeDrawingPadding().fillMaxWidth().padding(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ControlButton(R.drawable.ic_back, R.string.stop, onClick = controller::stop)
            Title(stage.file, Modifier.weight(1f).padding(horizontal = 8.dp))
            SwarmPill(telemetry) { onPanel(Panel.STATS) }
            if (canShrink && !stage.ended) ControlButton(R.drawable.ic_pip, R.string.shrink, onClick = onShrink)
        }

        Transport(
            player, ui, stage.ended, telemetry, state.waiting, controller::allowMobileData, onTouch,
            Modifier.align(Alignment.Center),
        )

        Column(
            Modifier.align(Alignment.BottomCenter).safeDrawingPadding().fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 4.dp),
        ) {
            SeekBar(player, ui.durationMs, telemetry, service.setScrubbing, onTouch)
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val named = maxWidth >= 640.dp
                Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween, Alignment.CenterVertically) {
                    SpeedMenu(player, ui.speed, menu)
                    BarButton(R.drawable.ic_lock, stringResource(R.string.lock), named, onClick = onLock)
                    if ((state.metadata?.videos?.size ?: 0) > 1) {
                        val name = if (stage.file.episode > 0) R.string.episodes else R.string.other_files
                        BarButton(R.drawable.ic_files, stringResource(name), named, onClick = controller::chooseAnother)
                    }
                    BarButton(R.drawable.ic_subtitles, stringResource(R.string.tracks), named) { onPanel(Panel.TRACKS) }
                    AspectMenu(aspect, menu, named, onAspect)
                    if (next != null) {
                        BarButton(R.drawable.ic_next, stringResource(R.string.next_episode), named) { controller.select(next) }
                    }
                }
            }
        }
    }
}

/** Keeps white text readable over a bright picture, and leaves the middle of it alone. */
@Composable
private fun Scrim(modifier: Modifier, top: Float, bottom: Float) = Box(
    modifier.fillMaxWidth().background(
        Brush.verticalGradient(listOf(Color.Black.copy(alpha = top), Color.Black.copy(alpha = bottom))),
    ),
)

@Composable
private fun Title(file: TorrentFile, modifier: Modifier) = Column(modifier) {
    Text(
        file.name.substringBeforeLast('.'), color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis,
        style = MaterialTheme.typography.titleMedium,
    )
    if (file.episode > 0) {
        Text(
            stringResource(R.string.episode_line, file.season, file.episode),
            color = Color.White.copy(alpha = 0.75f), style = MaterialTheme.typography.bodySmall,
        )
    }
}

/** The state of the swarm at a glance. */
@Composable
private fun SwarmPill(t: Telemetry?, onClick: () -> Unit) {
    val mode = t?.mode ?: CacheMode.AUTO
    val modeName = stringResource(if (mode == CacheMode.DISK) R.string.mode_disk else R.string.mode_ram)
    val rate = formatRate(t?.downMBps ?: 0.0)
    val peers = t?.peersConnected ?: 0
    val description = stringResource(R.string.swarm, rate, peers, modeName)
    // The touch area is as high as the buttons next to it.
    Box(
        Modifier.heightIn(min = 48.dp).clickable(role = Role.Button, onClick = onClick).testTag("swarm")
            .clearAndSetSemantics {
                contentDescription = description
                onClick { onClick(); true }
            },
        Alignment.Center,
    ) {
        Row(
            Modifier.clip(CircleShape).background(Color.White.copy(alpha = 0.16f)).padding(horizontal = 12.dp, vertical = 6.dp),
            Arrangement.spacedBy(6.dp),
            Alignment.CenterVertically,
        ) {
            val style = MaterialTheme.typography.labelLarge.tabular()
            Text(rate, color = MaterialTheme.colorScheme.secondary, style = style)
            Icon(painterResource(R.drawable.ic_people), null, Modifier.size(16.dp), tint = Color.White)
            Text(peers.toString(), color = Color.White, style = style)
            Icon(
                painterResource(if (mode == CacheMode.DISK) R.drawable.ic_storage else R.drawable.ic_memory), null,
                Modifier.size(16.dp), tint = Color.White,
            )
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

/** A button of the bottom bar, with its name if the screen is wide enough. */
@Composable
private fun BarButton(@DrawableRes icon: Int, name: String, named: Boolean, onClick: () -> Unit) = Row(
    Modifier.heightIn(min = 48.dp).widthIn(min = 48.dp).clip(RoundedCornerShape(8.dp))
        .clickable(role = Role.Button, onClick = onClick).padding(horizontal = 8.dp)
        .clearAndSetSemantics {
            contentDescription = name
            onClick { onClick(); true }
        },
    Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
    Alignment.CenterVertically,
) {
    Icon(painterResource(icon), null, Modifier.size(24.dp), tint = Color.White)
    if (named) Text(name, color = Color.White, style = MaterialTheme.typography.labelLarge, maxLines = 1)
}

@Composable
private fun Transport(
    player: Player,
    ui: PlayerUi,
    ended: Boolean,
    telemetry: Telemetry?,
    waiting: Waiting,
    onAllow: () -> Unit,
    onTouch: () -> Unit,
    modifier: Modifier,
) = Column(modifier, horizontalAlignment = Alignment.CenterHorizontally) {
    Row(horizontalArrangement = Arrangement.spacedBy(40.dp), verticalAlignment = Alignment.CenterVertically) {
        ControlButton(R.drawable.ic_rewind, R.string.rewind, 40) {
            player.seekBack()
            onTouch()
        }
        val loading = ui.buffering && !ended && ui.playWhenReady && !(ui.seeking && waiting == Waiting.NONE)
        // The ring takes the place of the button, and pauses like the button.
        Crossfade(loading, Modifier.size(96.dp), label = "play") { ring ->
            Box(Modifier.fillMaxSize(), Alignment.Center) {
                when {
                    ring -> Box(Modifier.clip(CircleShape).clickable(role = Role.Button, onClick = player::pause)) {
                        BufferRing(telemetry)
                    }
                    ended -> ControlButton(R.drawable.ic_play, R.string.replay, 64) {
                        player.seekTo(0)
                        player.play()
                    }
                    ui.playWhenReady -> ControlButton(R.drawable.ic_pause, R.string.pause, 64, player::pause)
                    else -> ControlButton(R.drawable.ic_play, R.string.play, 64, player::play)
                }
            }
        }
        ControlButton(R.drawable.ic_forward, R.string.forward, 40) {
            player.seekForward()
            onTouch()
        }
    }
    if (ui.buffering && !ended && waiting != Waiting.NONE) WaitingText(waiting, onAllow)
}

/** How much of the start buffer is there. It turns without a number if that is not known. */
@Composable
fun BufferRing(telemetry: Telemetry?, small: Boolean = false) {
    val percent = telemetry?.prebufferPct ?: 0
    val size = Modifier.size(if (small) 40.dp else 80.dp)
    val track = Color.White.copy(alpha = 0.2f)
    Box(contentAlignment = Alignment.Center) {
        if (percent in 1..99) {
            CircularProgressIndicator({ percent / 100f }, size, trackColor = track)
        } else {
            CircularProgressIndicator(size, trackColor = track)
        }
        if (percent in 1..99 && !small) {
            Text("$percent%", color = Color.White, style = MaterialTheme.typography.titleMedium.tabular())
        }
    }
}

/** Shown while the controls are hidden. */
@Composable
fun Rebuffering(state: StreamState, telemetry: Telemetry?, onAllow: () -> Unit, modifier: Modifier) {
    val label = stringResource(R.string.buffering)
    Column(
        modifier.background(Color.Black.copy(alpha = 0.55f), RoundedCornerShape(20.dp)).padding(20.dp)
            .widthIn(max = 280.dp).semantics {
                liveRegion = LiveRegionMode.Polite
                contentDescription = label
            },
        Arrangement.spacedBy(12.dp),
        Alignment.CenterHorizontally,
    ) {
        BufferRing(telemetry)
        if (state.waiting == Waiting.NONE) {
            Text(rateText(telemetry), color = Color.White, style = MaterialTheme.typography.bodyMedium.tabular())
        } else {
            WaitingText(state.waiting, onAllow)
        }
    }
}

/** Says how far a jump is, for example "Seeking… 18.4 MB/s · 68%". It takes no touches. */
@Composable
fun SeekingPill(t: Telemetry?, modifier: Modifier) {
    val rate = formatRate(t?.downMBps ?: 0.0)
    val percent = t?.seekPct ?: 0
    val label = stringResource(R.string.seeking_label)
    Text(
        if (percent in 1..99) stringResource(R.string.seeking_percent, rate, percent) else stringResource(R.string.seeking, rate),
        modifier.background(Color.Black.copy(alpha = 0.6f), CircleShape).padding(horizontal = 16.dp, vertical = 8.dp)
            .testTag("seeking").semantics {
                liveRegion = LiveRegionMode.Polite
                contentDescription = label
            },
        color = Color.White,
        style = MaterialTheme.typography.labelLarge.tabular(),
    )
}

@Composable
fun rateText(t: Telemetry?): String {
    val down = formatRate(t?.downMBps ?: 0.0)
    val needed = t?.requiredMBps ?: return stringResource(R.string.rate_line, down)
    return stringResource(R.string.rate_line_needed, down, formatRate(needed))
}

/** Seeks once, when the finger lifts, as each seek may cost a download. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SeekBar(
    player: Player,
    durationMs: Long,
    telemetry: Telemetry?,
    setScrubbing: (Boolean) -> Unit,
    onTouch: () -> Unit,
) {
    val position by rememberPosition(player)
    var dragging by remember { mutableStateOf(false) }
    var target by remember { mutableFloatStateOf(0f) }
    val shown = if (dragging) target.toLong() else position.ms
    val label = stringResource(R.string.position)
    val value = stringResource(R.string.position_of, formatTime(shown), formatTime(durationMs))
    val total = durationMs.coerceAtLeast(1).toFloat()
    val inPlayer = position.bufferedMs / total
    val inEngine = telemetry?.readyFraction() ?: 0f
    DisposableEffect(Unit) { onDispose { if (dragging) setScrubbing(false) } }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        val style = MaterialTheme.typography.labelLarge.tabular()
        Text(formatTime(shown), Modifier.testTag("position"), Color.White, style = style)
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
            valueRange = 0f..total,
            enabled = durationMs > 0,
            thumb = { Box(Modifier.size(18.dp).background(MaterialTheme.colorScheme.primary, CircleShape)) },
            track = { SeekTrack(shown / total, inPlayer, inEngine) },
            modifier = Modifier.weight(1f).testTag("seek").semantics {
                contentDescription = label
                stateDescription = value
            },
        )
        Text(formatTime(durationMs), color = Color.White, style = style)
    }
}

/** The part of the file that can play without a download, taking bytes for time. */
internal fun Telemetry.readyFraction(): Float =
    if (fileBytes <= 0) 0f else ((playheadByte + bufferedAheadMB * 1e6) / fileBytes).toFloat()

/** Three layers: played, ready in the player, and ready in the cache of the engine. */
@Composable
private fun SeekTrack(played: Float, inPlayer: Float, inEngine: Float) {
    val teal = MaterialTheme.colorScheme.secondary
    val amber = MaterialTheme.colorScheme.primary
    Canvas(Modifier.fillMaxWidth().height(4.dp)) {
        fun bar(fraction: Float, color: Color) = drawRoundRect(
            color, Offset.Zero, Size(size.width * fraction.coerceIn(0f, 1f), size.height), CornerRadius(size.height / 2),
        )
        bar(1f, Color.White.copy(alpha = 0.22f))
        bar(maxOf(inEngine, inPlayer), teal.copy(alpha = 0.55f))
        bar(inPlayer, Color.White.copy(alpha = 0.65f))
        bar(played, amber)
    }
}

@Composable
private fun SpeedMenu(player: Player, speed: Float, menu: MutableState<Int?>) = Box {
    @Composable
    fun name(value: Float) = stringResource(R.string.speed_value, value.toString().removeSuffix(".0"))
    val label = stringResource(R.string.speed) + " " + name(speed)
    Box(
        Modifier.size(width = 64.dp, height = 48.dp).clip(RoundedCornerShape(8.dp))
            .clickable(role = Role.Button) { menu.value = R.string.speed }
            .semantics { contentDescription = label },
        Alignment.Center,
    ) { Text(name(speed), color = Color.White, style = MaterialTheme.typography.titleMedium) }
    DropdownMenu(menu.value == R.string.speed, { menu.value = null }) {
        for (value in SPEEDS) {
            Choice(name(value), value == speed) {
                player.setPlaybackSpeed(value)
                menu.value = null
            }
        }
    }
}

@Composable
private fun AspectMenu(aspect: Aspect, menu: MutableState<Int?>, named: Boolean, onAspect: (Aspect) -> Unit) = Box {
    BarButton(R.drawable.ic_aspect, stringResource(R.string.aspect), named) { menu.value = R.string.aspect }
    DropdownMenu(menu.value == R.string.aspect, { menu.value = null }) {
        // Two fingers choose the free zoom.
        for (value in Aspect.entries - Aspect.ZOOM) {
            Choice(stringResource(value.label), value == aspect) {
                onAspect(value)
                menu.value = null
            }
        }
    }
}

@Composable
private fun Choice(label: String, chosen: Boolean, onClick: () -> Unit) = DropdownMenuItem(
    text = { Text(label, color = if (chosen) MaterialTheme.colorScheme.primary else Color.Unspecified) },
    onClick = onClick,
    modifier = Modifier.semantics { selected = chosen },
)

@Composable
fun LockedOverlay(onUnlock: () -> Unit) = Box(Modifier.fillMaxSize().safeDrawingPadding()) {
    Column(
        Modifier.align(Alignment.BottomCenter).padding(32.dp),
        Arrangement.spacedBy(8.dp),
        Alignment.CenterHorizontally,
    ) {
        Button(onUnlock, Modifier.testTag("unlock")) {
            Icon(painterResource(R.drawable.ic_unlock), null, Modifier.size(20.dp))
            Text(stringResource(R.string.unlock), Modifier.padding(start = 8.dp))
        }
        Text(stringResource(R.string.locked), color = Color.White, style = MaterialTheme.typography.bodyMedium)
    }
}

/** Offers the next episode during the end titles, and starts it after the end. */
@Composable
fun NextEpisode(next: TorrentFile, player: Player, durationMs: Long, ended: Boolean, modifier: Modifier, onPlay: () -> Unit) {
    val position by rememberPosition(player)
    var dismissed by remember(next) { mutableStateOf(false) }
    val nearEnd = durationMs > OFFER_NEXT_MS * 3 && durationMs - position.ms < OFFER_NEXT_MS
    if (dismissed || !(ended || nearEnd)) return
    var left by remember(next) { mutableIntStateOf(START_NEXT_AFTER_S) }
    LaunchedEffect(ended) {
        left = START_NEXT_AFTER_S
        if (!ended) return@LaunchedEffect
        while (left > 0) {
            delay(1_000)
            left--
        }
        onPlay()
    }
    Surface(
        modifier.safeDrawingPadding().padding(16.dp).widthIn(max = 340.dp).testTag("next"),
        shape = RoundedCornerShape(16.dp),
        color = MaterialTheme.colorScheme.surfaceContainerHigh.copy(alpha = 0.95f),
    ) {
        Column(Modifier.padding(16.dp), Arrangement.spacedBy(8.dp)) {
            Text(
                if (ended) stringResource(R.string.next_in, left) else stringResource(R.string.next_title),
                style = MaterialTheme.typography.labelLarge.tabular(), color = MaterialTheme.colorScheme.secondary,
            )
            Text(
                next.name.substringBeforeLast('.'), maxLines = 2, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.titleMedium,
            )
            Row(Modifier.fillMaxWidth(), Arrangement.spacedBy(8.dp, Alignment.End)) {
                TextButton({ dismissed = true }) { Text(stringResource(R.string.next_dismiss)) }
                Button(onPlay) { Text(stringResource(R.string.next_play)) }
            }
        }
    }
}
