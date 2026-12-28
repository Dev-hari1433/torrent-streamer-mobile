package io.github.devhari1433.torrentstreamer.ui

import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.pointer.AwaitPointerEventScope
import androidx.compose.ui.input.pointer.PointerId
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import kotlin.math.max

/** What the fingers do on the video. All fractions are parts of the width or the height. */
interface PlayerGestures {
    /** [x] is 0 at the left edge and 1 at the right edge. */
    fun onTap(x: Float, timeMs: Long)

    /** A finger rests on the video, until [onHoldEnd]. */
    fun onHold()
    fun onHoldEnd()

    /** [moved] is measured from where the drag began. */
    fun onScrub(moved: Float)

    /** [commit] is false if the gesture was interrupted. */
    fun onScrubEnd(commit: Boolean)

    /** [up] is what has been added since the last call. */
    fun onBrightness(up: Float)
    fun onVolume(up: Float)
    fun onPinch(zoom: Float)
    fun onPinchEnd()
}

private enum class Kind { TAP, SCRUB, BRIGHTNESS, VOLUME, PINCH, NONE }

/** Reports the gestures of [PlayerGestures]. Buttons above the video take their touches first. */
fun Modifier.playerGestures(gestures: PlayerGestures): Modifier = pointerInput(gestures) {
    awaitEachGesture {
        val down = awaitFirstDown()
        when (withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) { kindOf(down) }) {
            null -> hold(down.id, gestures)
            Kind.TAP -> gestures.onTap(down.position.x / size.width, down.uptimeMillis)
            Kind.SCRUB -> scrub(down.id, gestures)
            Kind.BRIGHTNESS -> slide(down.id, gestures::onBrightness)
            Kind.VOLUME -> slide(down.id, gestures::onVolume)
            Kind.PINCH -> pinch(gestures)
            Kind.NONE -> Unit
        }
    }
}

private suspend fun AwaitPointerEventScope.kindOf(down: PointerInputChange): Kind {
    // A swipe from the edge belongs to Android: back, home and the notifications.
    val edge = EDGE.toPx()
    val atEdge = down.position.x < edge || down.position.x > size.width - edge ||
        down.position.y < edge || down.position.y > size.height - edge
    while (true) {
        val event = awaitPointerEvent()
        if (event.changes.count { it.pressed } > 1) return Kind.PINCH
        val change = event.changes.find { it.id == down.id } ?: return Kind.NONE
        if (change.isConsumed) return Kind.NONE
        if (!change.pressed) {
            change.consume()
            return Kind.TAP
        }
        val moved = change.position - down.position
        if (moved.getDistance() < viewConfiguration.touchSlop) continue
        return when {
            atEdge -> Kind.NONE
            abs(moved.x) > abs(moved.y) -> Kind.SCRUB
            down.position.x < size.width / 2 -> Kind.BRIGHTNESS
            else -> Kind.VOLUME
        }
    }
}

/** Follows one finger, and returns true once it has been lifted. */
private suspend fun AwaitPointerEventScope.follow(id: PointerId, onMove: (Offset) -> Unit): Boolean {
    while (true) {
        val change = awaitPointerEvent().changes.find { it.id == id } ?: return false
        if (change.isConsumed) return false
        val moved = change.position - change.previousPosition
        change.consume()
        if (!change.pressed) return true
        if (moved != Offset.Zero) onMove(moved)
    }
}

private suspend fun AwaitPointerEventScope.hold(id: PointerId, gestures: PlayerGestures) {
    gestures.onHold()
    // The screen may go away while the finger is still down.
    try {
        follow(id) {}
    } finally {
        gestures.onHoldEnd()
    }
}

private suspend fun AwaitPointerEventScope.scrub(id: PointerId, gestures: PlayerGestures) {
    var moved = 0f
    var lifted = false
    gestures.onScrub(0f)
    try {
        lifted = follow(id) {
            moved += it.x / size.width
            gestures.onScrub(moved)
        }
    } finally {
        gestures.onScrubEnd(lifted)
    }
}

private suspend fun AwaitPointerEventScope.slide(id: PointerId, onSlide: (Float) -> Unit) {
    // Two thirds of the height are the whole range, so that one swipe is enough.
    follow(id) { onSlide(-it.y / size.height * 1.5f) }
}

private suspend fun AwaitPointerEventScope.pinch(gestures: PlayerGestures) {
    try {
        do {
            val event = awaitPointerEvent()
            val zoom = event.calculateZoom()
            if (zoom != 1f) gestures.onPinch(zoom)
            event.changes.forEach { it.consume() }
        } while (event.changes.any { it.pressed })
    } finally {
        gestures.onPinchEnd()
    }
}

private val EDGE = 24.dp

/** Tells single taps from double taps, and counts the taps that follow a double tap. */
class TapCounter {
    sealed interface Result {
        /** Shows or hides the controls. */
        data object Toggle : Result

        /**
         * Goes on by 10 seconds. [seconds] is the sum of this series, negative to the left.
         * [first] means that the tap before it was the first half of a double tap.
         */
        data class Seek(val seconds: Int, val first: Boolean) : Result
    }

    private var side = 0
    private var count = 0
    private var lastMs = 0L

    fun onTap(x: Float, timeMs: Long): Result {
        val now = if (x < SIDE) -1 else if (x > 1 - SIDE) 1 else 0
        val window = if (count > 0) SERIES_MS else DOUBLE_TAP_MS
        val continues = now != 0 && now == side && timeMs - lastMs <= window
        side = now
        lastMs = timeMs
        count = if (continues) count + 1 else 0
        return if (count == 0) Result.Toggle else Result.Seek(count * now * STEP_SECONDS, first = count == 1)
    }

    companion object {
        const val STEP_SECONDS = 10
        private const val SIDE = 0.4f
        private const val DOUBLE_TAP_MS = 300L
        private const val SERIES_MS = 800L
    }
}

/** Where a swipe over [moved] of the width leads. Long films move faster under the finger. */
fun scrubTarget(startMs: Long, moved: Float, durationMs: Long): Long {
    val span = (durationMs / 10).coerceIn(90_000, 600_000)
    return (startMs + (moved * span).toLong()).coerceIn(0, max(0, durationMs))
}

/** How the picture fits the screen. [zoom] counts from the whole picture, and only for [Aspect.ZOOM]. */
data class Picture(val aspect: Aspect = Aspect.FIT, val zoom: Float = 1f) {
    /** The size while fingers pinch. [crop] is the zoom at which no black bars are left. */
    fun pinched(factor: Float, crop: Float): Picture {
        val from = when (aspect) {
            Aspect.FIT, Aspect.STRETCH -> 1f
            Aspect.FILL -> crop
            Aspect.ZOOM -> zoom
        }
        return Picture(Aspect.ZOOM, (from * factor).coerceIn(MIN_ZOOM, MAX_ZOOM))
    }

    /** Close to the whole picture or to a full screen, it takes that size when the fingers lift. */
    fun settled(crop: Float): Picture = when {
        aspect != Aspect.ZOOM -> this
        zoom < 1 + (crop - 1).coerceIn(0.1f, 0.3f) / 2 -> Picture(Aspect.FIT)
        zoom <= crop * 1.08f -> Picture(Aspect.FILL)
        else -> this
    }

    private companion object {
        const val MIN_ZOOM = 0.8f
        const val MAX_ZOOM = 3f
    }
}

/** The zoom at which a video fills the screen. Both are width divided by height. */
fun cropZoom(video: Float, screen: Float): Float =
    if (video <= 0 || screen <= 0) 1f else max(video / screen, screen / video)
