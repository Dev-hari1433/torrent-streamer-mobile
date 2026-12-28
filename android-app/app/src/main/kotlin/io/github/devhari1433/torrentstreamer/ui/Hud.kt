package io.github.devhari1433.torrentstreamer.ui

import androidx.annotation.DrawableRes
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.GenericShape
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.github.devhari1433.torrentstreamer.R
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlinx.coroutines.delay

/** What a gesture has just changed. */
sealed interface HudContent {
    data class Seek(val seconds: Int) : HudContent
    data class Brightness(val level: Float) : HudContent
    data class Volume(val level: Float) : HudContent
    data class Scrub(val targetMs: Long, val deltaMs: Long, val durationMs: Long) : HudContent
    data class Size(val picture: Picture) : HudContent
    data object Speed : HudContent
}

/** Shows one [HudContent] for a moment, or for as long as a finger holds it. */
class HudState {
    var content by mutableStateOf<HudContent?>(null)
        private set
    internal var changes by mutableIntStateOf(0)
        private set
    internal var held by mutableStateOf(false)
        private set

    /** True while the controls would be in the way. */
    val busy get() = content != null && content !is HudContent.Seek

    fun show(next: HudContent) = set(next, false)
    fun hold(next: HudContent) = set(next, true)

    /** The finger has gone. */
    fun release() {
        if (held) clear()
    }

    internal fun clear() {
        content = null
        held = false
    }

    private fun set(next: HudContent, hold: Boolean) {
        content = next
        held = hold
        changes++
    }
}

@Composable
fun Hud(state: HudState) {
    LaunchedEffect(state.changes, state.held) {
        if (state.content != null && !state.held) {
            delay(if (state.content is HudContent.Seek) 800 else 700)
            state.clear()
        }
    }
    // The last content fades out after the state is empty.
    var last by remember { mutableStateOf<HudContent?>(null) }
    state.content?.let { last = it }
    AnimatedVisibility(state.content != null, enter = fadeIn(tween(80)), exit = fadeOut(tween(250))) {
        Box(Modifier.fillMaxSize().testTag("hud")) {
            when (val c = last) {
                null -> Unit
                is HudContent.Seek -> SeekRipple(c.seconds, state.changes)
                is HudContent.Brightness -> LevelPill(R.drawable.ic_brightness, R.string.brightness, c.level)
                is HudContent.Volume ->
                    LevelPill(if (c.level * 100 < 1) R.drawable.ic_mute else R.drawable.ic_volume, R.string.volume, c.level)
                is HudContent.Scrub -> ScrubPreview(c)
                is HudContent.Size -> Pill {
                    val name = stringResource(c.picture.aspect.label)
                    Text(
                        if (c.picture.aspect == Aspect.ZOOM) "$name ${(c.picture.zoom * 100).roundToInt()}%" else name,
                        color = Color.White, style = MaterialTheme.typography.titleMedium.tabular(),
                    )
                }
                HudContent.Speed -> Pill {
                    Text(stringResource(R.string.hold_speed), color = Color.White, style = MaterialTheme.typography.titleMedium)
                }
            }
        }
    }
}

@Composable
private fun BoxScope.Pill(content: @Composable () -> Unit) = Row(
    Modifier.align(Alignment.TopCenter).safeDrawingPadding().padding(top = 24.dp)
        .background(Color.Black.copy(alpha = 0.7f), CircleShape).padding(horizontal = 20.dp, vertical = 12.dp)
        .testTag("pill").semantics { liveRegion = LiveRegionMode.Polite },
    Arrangement.spacedBy(12.dp),
    Alignment.CenterVertically,
) { content() }

@Composable
private fun BoxScope.LevelPill(@DrawableRes icon: Int, label: Int, level: Float) = Pill {
    Icon(painterResource(icon), stringResource(label), Modifier.size(24.dp), tint = Color.White)
    LinearProgressIndicator(
        { level }, Modifier.width(140.dp), color = Color.White, trackColor = Color.White.copy(alpha = 0.25f),
        gapSize = 0.dp, drawStopIndicator = {},
    )
    Text(
        "${(level * 100).roundToInt()}%", Modifier.width(48.dp), Color.White,
        style = MaterialTheme.typography.titleMedium.tabular(),
    )
}

@Composable
private fun BoxScope.ScrubPreview(c: HudContent.Scrub) {
    Column(
        Modifier.align(Alignment.Center).background(Color.Black.copy(alpha = 0.6f), MaterialTheme.shapes.large)
            .padding(horizontal = 28.dp, vertical = 16.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(
            formatTime(c.targetMs), Modifier.testTag("scrub"), Color.White,
            style = MaterialTheme.typography.displaySmall.tabular(),
        )
        Text(
            formatDelta(c.deltaMs), color = MaterialTheme.colorScheme.primary,
            style = MaterialTheme.typography.titleMedium.tabular(),
        )
    }
    if (c.durationMs > 0) {
        LinearProgressIndicator(
            { c.targetMs.toFloat() / c.durationMs },
            Modifier.align(Alignment.BottomCenter).safeDrawingPadding().padding(horizontal = 24.dp, vertical = 32.dp).fillMaxWidth(),
            trackColor = Color.White.copy(alpha = 0.25f), gapSize = 0.dp, drawStopIndicator = {},
        )
    }
}

/** A half circle on the side of the double tap, which lights up again with each further tap. */
@Composable
private fun BoxScope.SeekRipple(seconds: Int, change: Int) {
    val forward = seconds > 0
    val light = remember { Animatable(0f) }
    LaunchedEffect(change) {
        light.snapTo(0.35f)
        light.animateTo(0.12f, tween(450))
    }
    val shape = remember(forward) {
        GenericShape { size, _ ->
            // An ellipse that is mostly outside the screen.
            val left = if (forward) 0f else -size.width
            addOval(androidx.compose.ui.geometry.Rect(left, -size.height * 0.2f, left + size.width * 2, size.height * 1.2f))
        }
    }
    Box(
        Modifier.align(if (forward) Alignment.CenterEnd else Alignment.CenterStart).fillMaxHeight().fillMaxWidth(0.36f),
        Alignment.Center,
    ) {
        Box(Modifier.fillMaxSize().graphicsLayer { alpha = light.value }.background(Color.White, shape))
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(
                painterResource(if (forward) R.drawable.ic_forward else R.drawable.ic_rewind), null,
                Modifier.size(40.dp), tint = Color.White,
            )
            Text(
                stringResource(if (forward) R.string.seek_forward else R.string.seek_back, abs(seconds)),
                Modifier.testTag("seconds").semantics { liveRegion = LiveRegionMode.Polite }, Color.White,
                style = MaterialTheme.typography.titleMedium.tabular(),
            )
        }
    }
}
