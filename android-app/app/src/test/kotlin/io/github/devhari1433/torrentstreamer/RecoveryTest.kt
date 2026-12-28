package io.github.devhari1433.torrentstreamer

import io.github.devhari1433.torrentstreamer.playback.HangDetector
import io.github.devhari1433.torrentstreamer.playback.Recovery
import io.github.devhari1433.torrentstreamer.playback.RecoveryPolicy
import io.github.devhari1433.torrentstreamer.playback.SeekTimer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RecoveryTest {
    private val policy = RecoveryPolicy()
    private val hangs = HangDetector()

    @Test
    fun `one error is tried again, a second one soon after is not`() {
        assertEquals(Recovery.TRY_AGAIN, policy.next(sound = false, lasting = false, nowMs = 0))
        assertEquals(Recovery.GIVE_UP, policy.next(sound = false, lasting = false, nowMs = 5_000))
        assertEquals(Recovery.TRY_AGAIN, policy.next(sound = false, lasting = false, nowMs = 100_000))
    }

    @Test
    fun `a decoder that other apps take is asked for again several times`() {
        repeat(5) { assertEquals(Recovery.TRY_AGAIN, policy.next(false, false, it * 1_000L, taken = true)) }
        assertEquals(Recovery.GIVE_UP, policy.next(false, false, 6_000, taken = true))
        assertEquals(Recovery.TRY_AGAIN, policy.next(false, false, 70_000, taken = true))
        assertEquals(Recovery.GIVE_UP, policy.next(false, false, 71_000))
    }

    @Test
    fun `sound that keeps failing is switched off instead of ending the film`() {
        assertEquals(Recovery.TRY_AGAIN, policy.next(sound = true, lasting = false, nowMs = 0))
        assertEquals(Recovery.WITHOUT_SOUND, policy.next(sound = true, lasting = false, nowMs = 1_000))
        assertEquals(Recovery.WITHOUT_SOUND, RecoveryPolicy().next(sound = true, lasting = true, nowMs = 0))
    }

    @Test
    fun `an error that is certain to return is not tried again`() =
        assertEquals(Recovery.GIVE_UP, policy.next(sound = false, lasting = true, nowMs = 0))

    @Test
    fun `a jump is timed from the last wish of the user`() {
        val timer = SeekTimer()
        assertEquals(null, timer.finish(5))
        timer.start(1_000)
        timer.start(3_000)
        assertEquals(1_800L, timer.finish(4_800))
        assertEquals(null, timer.finish(9_000))
    }

    @Test
    fun `waiting with a full buffer is a hang after eight seconds`() {
        for (t in listOf(0L, 2_000, 4_000, 6_000, 7_999)) assertFalse("$t", hangs.check(true, 20_000, 500, t))
        assertTrue(hangs.check(true, 20_000, 500, 8_000))
    }

    @Test
    fun `a slow swarm, a pause and a seek are not hangs`() {
        for (t in 0L..60_000L step 2_000) {
            assertFalse(hangs.check(true, 1_000, 500, t))
            assertFalse(HangDetector().check(false, 20_000, 500, t))
        }
        val moving = HangDetector()
        for (t in 0L..60_000L step 2_000) assertFalse(moving.check(true, 20_000, t, t))
    }
}
