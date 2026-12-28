package io.github.devhari1433.torrentstreamer

import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.playback.playerBufferBytes
import io.github.devhari1433.torrentstreamer.ui.Aspect
import io.github.devhari1433.torrentstreamer.ui.Picture
import io.github.devhari1433.torrentstreamer.ui.TapCounter
import io.github.devhari1433.torrentstreamer.ui.TapCounter.Result.Seek
import io.github.devhari1433.torrentstreamer.ui.TapCounter.Result.Toggle
import io.github.devhari1433.torrentstreamer.ui.cropZoom
import io.github.devhari1433.torrentstreamer.ui.formatDelta
import io.github.devhari1433.torrentstreamer.ui.readyFraction
import io.github.devhari1433.torrentstreamer.ui.scrubTarget
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PlayerGesturesTest {
    private val taps = TapCounter()

    @Test
    fun `one tap shows or hides the controls at once`() {
        for ((i, x) in listOf(0.1f, 0.5f, 0.9f).withIndex()) assertEquals(Toggle, taps.onTap(x, i * 1_000L))
    }

    @Test
    fun `taps after a double tap add up`() {
        assertEquals(Toggle, taps.onTap(0.9f, 0))
        assertEquals(Seek(10, first = true), taps.onTap(0.9f, 250))
        assertEquals(Seek(20, first = false), taps.onTap(0.8f, 900))
        assertEquals(Seek(30, first = false), taps.onTap(0.9f, 1_700))
        // The series is over.
        assertEquals(Toggle, taps.onTap(0.9f, 2_600))
    }

    @Test
    fun `the left side goes back, and a change of side starts again`() {
        taps.onTap(0.1f, 0)
        assertEquals(Seek(-10, first = true), taps.onTap(0.1f, 200))
        assertEquals(Toggle, taps.onTap(0.9f, 400))
        assertEquals(Seek(10, first = true), taps.onTap(0.9f, 600))
    }

    @Test
    fun `slow taps and taps in the middle do not seek`() {
        taps.onTap(0.9f, 0)
        assertEquals(Toggle, taps.onTap(0.9f, 301))
        val middle = TapCounter()
        middle.onTap(0.5f, 0)
        assertEquals(Toggle, middle.onTap(0.5f, 100))
    }

    @Test
    fun `a swipe moves by a part of the film and stays inside it`() {
        val hour = 3_600_000L
        assertEquals(hour / 2 + 180_000, scrubTarget(hour / 2, 0.5f, hour))
        assertEquals(0L, scrubTarget(10_000, -0.5f, hour))
        assertEquals(hour, scrubTarget(hour - 1_000, 1f, hour))
        // Short clips still move by seconds, and marathons do not jump by an hour.
        assertEquals(45_000L, scrubTarget(0, 0.5f, 60_000 * 5))
        assertEquals(600_000L, scrubTarget(0, 1f, hour * 10))
        assertEquals(0L, scrubTarget(5_000, 1f, 0))
    }

    @Test
    fun `a pinch settles on whole picture, full screen or a free zoom`() {
        val crop = cropZoom(video = 2.39f, screen = 2f)
        assertEquals(1.195f, crop, 0.001f)
        assertEquals(crop, cropZoom(2f, 2.39f), 0.001f)
        assertEquals(1f, cropZoom(0f, 2f), 0f)
        fun pinch(from: Picture, factor: Float) = from.pinched(factor, crop).settled(crop)
        assertEquals(Picture(Aspect.FIT), pinch(Picture(), 0.7f))
        assertEquals(Picture(Aspect.FIT), pinch(Picture(), 1.05f))
        assertEquals(Picture(Aspect.FILL), pinch(Picture(), 1.15f))
        assertEquals(Aspect.ZOOM, pinch(Picture(), 1.6f).aspect)
        assertEquals(Picture(Aspect.FIT), pinch(Picture(Aspect.FILL), 0.8f))
        // Many small steps are the same as a large one, and there is a limit.
        val steps = generateSequence(Picture()) { it.pinched(1.1f, crop) }.take(30).last()
        assertEquals(Picture(Aspect.ZOOM, 3f), steps.settled(crop))
        assertEquals(Picture(Aspect.STRETCH), Picture(Aspect.STRETCH).settled(crop))
    }

    @Test
    fun `a video with the shape of the screen can still be zoomed`() {
        assertEquals(Picture(Aspect.FIT), Picture().pinched(1.03f, 1f).settled(1f))
        assertEquals(Aspect.ZOOM, Picture().pinched(1.3f, 1f).settled(1f).aspect)
    }

    @Test
    fun `labels and the buffer of the seek bar`() {
        assertEquals("+01:25", formatDelta(85_000))
        assertEquals("-00:10", formatDelta(-10_400))
        assertEquals("+75:00", formatDelta(4_500_000))
        assertEquals(0f, Telemetry().readyFraction(), 0f)
        assertEquals(0.6f, Telemetry(playheadByte = 500_000_000, bufferedAheadMB = 100.0, fileBytes = 1_000_000_000).readyFraction(), 0.001f)
    }

    @Test
    fun `phones with more memory get a larger buffer`() {
        val sizes = listOf(3_700_000_000, 5_500_000_000, 7_300_000_000, 15_000_000_000).map { playerBufferBytes(it) shr 20 }
        assertEquals(listOf(32, 64, 64, 64), sizes)
        assertTrue(sizes == sizes.sorted())
    }
}
