package io.github.devhari1433.torrentstreamer

import android.app.ActivityManager.RunningAppProcessInfo
import android.app.ApplicationExitInfo
import android.content.ComponentCallbacks2
import androidx.media3.common.C
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import io.github.devhari1433.torrentstreamer.data.DEFAULT_TRACKERS
import io.github.devhari1433.torrentstreamer.data.MAX_TRACKERS
import io.github.devhari1433.torrentstreamer.data.parseTrackers
import io.github.devhari1433.torrentstreamer.playback.AUDIO_STEREO_TRUEHD
import io.github.devhari1433.torrentstreamer.playback.ConnectionTracker
import io.github.devhari1433.torrentstreamer.playback.MemoryReading
import io.github.devhari1433.torrentstreamer.playback.PressurePolicy
import io.github.devhari1433.torrentstreamer.playback.ProcessExit
import io.github.devhari1433.torrentstreamer.playback.StreamRetryPolicy
import io.github.devhari1433.torrentstreamer.playback.dolbyVisionProfile
import io.github.devhari1433.torrentstreamer.playback.fixFormat
import io.github.devhari1433.torrentstreamer.playback.nextEpisode
import io.github.devhari1433.torrentstreamer.playback.subtitleMimeType
import io.github.devhari1433.torrentstreamer.playback.wasKilledForMemory
import io.github.devhari1433.torrentstreamer.ui.formatTime
import io.github.devhari1433.torrentstreamer.ui.groupVideos
import io.github.devhari1433.torrentstreamer.ui.magnetFrom
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PoliciesTest {
    private fun reading(availMb: Long, low: Boolean = false) = MemoryReading(availMb shl 20, 4096L shl 20, 200L shl 20, low)

    @Test
    fun `levels follow the documented thresholds`() {
        assertEquals(0, PressurePolicy.levelOf(reading(300)))
        assertEquals(1, PressurePolicy.levelOf(reading(299)))
        assertEquals(1, PressurePolicy.levelOf(reading(240)))
        assertEquals(2, PressurePolicy.levelOf(reading(239)))
        assertEquals(3, PressurePolicy.levelOf(reading(1000, low = true)))
    }

    @Test
    @Suppress("DEPRECATION")
    fun `trim signals map to levels`() {
        assertEquals(0, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN))
        assertEquals(0, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE))
        assertEquals(1, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_BACKGROUND))
        assertEquals(1, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_COMPLETE))
        assertEquals(2, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW))
        assertEquals(3, PressurePolicy.levelOfTrim(ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL))
    }

    @Test
    fun `levels rise at once and fall one step per quiet minute`() {
        val p = PressurePolicy()
        assertEquals(2, p.onReading(reading(230), 0))
        assertEquals(2, p.onReading(reading(280), 30_000))
        assertEquals(1, p.onReading(reading(900), 60_000))
        assertEquals(1, p.onReading(reading(900), 119_000))
        assertEquals(0, p.onReading(reading(900), 120_000))
        assertEquals(3, p.onReading(reading(900, low = true), 121_000))
    }

    @Test
    fun `only an unbroken shortage is persistent`() {
        val p = PressurePolicy()
        p.onReading(reading(50, low = true), 0)
        p.onReading(reading(50, low = true), 10_000)
        assertFalse(p.persistent)
        p.onReading(reading(900), 14_000)
        p.onReading(reading(50, low = true), 16_000)
        assertFalse(p.persistent)
        p.onReading(reading(50, low = true), 31_000)
        assertTrue(p.persistent)
    }

    @Test
    fun `only recent memory kills during use force disk mode`() {
        val now = 100L * 24 * 3600 * 1000
        val using = RunningAppProcessInfo.IMPORTANCE_FOREGROUND_SERVICE
        fun exit(reason: Int, importance: Int = using, text: String? = null, daysAgo: Int = 1) =
            listOf(ProcessExit(reason, importance, text, now - daysAgo * 24L * 3600 * 1000))
        assertTrue(wasKilledForMemory(exit(ApplicationExitInfo.REASON_LOW_MEMORY), now))
        assertTrue(wasKilledForMemory(exit(ApplicationExitInfo.REASON_OTHER, text = "MemoryLimiter:AnonSwap"), now))
        assertFalse(wasKilledForMemory(exit(ApplicationExitInfo.REASON_OTHER), now))
        assertFalse(wasKilledForMemory(exit(ApplicationExitInfo.REASON_USER_REQUESTED), now))
        assertFalse(wasKilledForMemory(exit(ApplicationExitInfo.REASON_LOW_MEMORY, daysAgo = 8), now))
        assertFalse(wasKilledForMemory(exit(ApplicationExitInfo.REASON_LOW_MEMORY, RunningAppProcessInfo.IMPORTANCE_CACHED), now))
        assertFalse(wasKilledForMemory(emptyList(), now))
    }

    @Test
    fun `a handover raises the generation when the new network works`() {
        val t = ConnectionTracker()
        t.available("wifi")
        t.link("wlan0")
        assertFalse(t.connection.value.connected)
        t.capabilities(cellular = false, metered = false)
        assertEquals(1L, t.connection.value.generation)
        assertEquals("wlan0", t.connection.value.interfaceName)
        // Signal strength and similar changes are not a handover.
        t.capabilities(cellular = false, metered = false)
        assertEquals(1L, t.connection.value.generation)

        // Nothing stops between the two networks.
        t.available("cell")
        assertTrue(t.connection.value.connected)
        assertFalse(t.connection.value.costly)
        assertEquals(1L, t.connection.value.generation)
        t.capabilities(cellular = true, metered = true)
        assertEquals(2L, t.connection.value.generation)
        assertTrue(t.connection.value.costly)
        t.lost()
        assertFalse(t.connection.value.connected)
        t.available("cell2")
        t.capabilities(cellular = false, metered = true)
        assertEquals(3L, t.connection.value.generation)
        assertTrue(t.connection.value.costly)
    }

    private val profile7 = Format.Builder().setSampleMimeType(MimeTypes.VIDEO_DOLBY_VISION).setCodecs("dvhe.07.06")
        .setWidth(3840).setHeight(2160).setInitializationData(listOf(byteArrayOf(1, 2))).build()

    private fun shownAs(format: Format, canDecode: Boolean): Format = fixFormat(format) { canDecode }

    @Test
    fun `profile 7 plays as HDR10 only without a Dolby Vision decoder`() {
        assertEquals(profile7, shownAs(profile7, canDecode = true))
        val base = shownAs(profile7, canDecode = false)
        assertEquals(MimeTypes.VIDEO_H265, base.sampleMimeType)
        assertEquals(C.COLOR_TRANSFER_ST2084, base.colorInfo!!.colorTransfer)
        assertEquals(C.COLOR_SPACE_BT2020, base.colorInfo!!.colorSpace)
        assertEquals(10, base.colorInfo!!.lumaBitdepth)
        assertEquals(3840, base.width)
        assertTrue(base.initializationData.single().contentEquals(byteArrayOf(1, 2)))
    }

    @Test
    fun `stereo TrueHD counts as unsupported, as FFmpeg hangs on it`() {
        fun trueHd(channels: Int) =
            Format.Builder().setSampleMimeType(MimeTypes.AUDIO_TRUEHD).setChannelCount(channels).build()
        assertEquals(AUDIO_STEREO_TRUEHD, shownAs(trueHd(2), canDecode = false).sampleMimeType)
        assertEquals(trueHd(2), shownAs(trueHd(2), canDecode = true))
        assertEquals(trueHd(6), shownAs(trueHd(6), canDecode = false))
        assertEquals(trueHd(8), shownAs(trueHd(8), canDecode = false))
    }

    @Test
    fun `other profiles and formats pass unchanged`() {
        for (codecs in listOf("dvhe.05.06", "dvh1.08.06", "dvhe")) {
            val format = profile7.buildUpon().setCodecs(codecs).build()
            assertEquals(format, shownAs(format, canDecode = false))
        }
        assertEquals(5, dolbyVisionProfile(profile7.buildUpon().setCodecs("dvh1.05.01").build()))
        val hevc = profile7.buildUpon().setSampleMimeType(MimeTypes.VIDEO_H265).build()
        assertNull(dolbyVisionProfile(hevc))
        assertEquals(hevc, shownAs(hevc, canDecode = false))
    }

    @Test
    fun `loading is retried for as long as the engine streams`() {
        var streaming = true
        val policy = StreamRetryPolicy { streaming }
        assertEquals(Int.MAX_VALUE, policy.getMinimumLoadableRetryCount(C.DATA_TYPE_MEDIA))
        val delays = (1..6).map { policy.delayMs(1000, it) }
        assertEquals(listOf(500L, 1000L, 2000L, 4000L, 5000L, 5000L), delays)
        assertEquals(C.TIME_UNSET, policy.delayMs(C.TIME_UNSET, 1))
        streaming = false
        assertEquals(3, policy.getMinimumLoadableRetryCount(C.DATA_TYPE_MEDIA))
        assertEquals(1000L, policy.delayMs(1000, 5))
    }

    @Test
    fun `files are grouped by season and in natural order`() {
        val files = listOf(
            video(0, "Extra 10.mkv"), video(1, "Extra 2.mkv"), video(2, "b", 2, 1),
            video(3, "c", 1, 10), video(4, "d", 1, 2),
        )
        val groups = groupVideos(files)
        assertEquals(listOf(1, 2, null), groups.map { it.first })
        assertEquals(listOf(listOf(4, 3), listOf(2), listOf(1, 0)), groups.map { g -> g.second.map { it.index } })
    }

    @Test
    fun `the next episode crosses seasons and ends with the pack`() {
        val m = metadata(video(0, "x", 2, 1), video(1, "y", 1, 2), video(2, "z", 1, 1), video(3, "extra"))
        assertEquals(1, m.nextEpisode(m.files[2])?.index)
        assertEquals(0, m.nextEpisode(m.files[1])?.index)
        assertNull(m.nextEpisode(m.files[0]))
        assertNull(m.nextEpisode(m.files[3]))
    }

    @Test
    fun `magnet links are found in pasted text`() {
        val hash = "0123456789abcdef0123456789abcdef01234567"
        assertEquals("magnet:?xt=urn:btih:$hash&dn=a", magnetFrom("Look: magnet:?xt=urn:btih:$hash&dn=a now"))
        assertEquals("magnet:?dn=b&xt=urn:btmh:1220$hash", magnetFrom("magnet:?dn=b&xt=urn:btmh:1220$hash\n"))
        assertEquals("magnet:?xt=urn:btih:$hash", magnetFrom(" $hash "))
        for (bad in listOf("", "https://example.org", "magnet:?dn=x", hash + "0")) assertNull(bad, magnetFrom(bad))
    }

    @Test
    fun `tracker lists are checked line by line`() {
        val (good, bad) = parseTrackers(" udp://a.example:1/announce \n\nhttps://b.example/x\nwss://c.example\nnot a url\nudp://a.example:1/announce")
        assertEquals(listOf("udp://a.example:1/announce", "https://b.example/x"), good)
        assertEquals(listOf("wss://c.example", "not a url"), bad)
        assertEquals(DEFAULT_TRACKERS, parseTrackers(DEFAULT_TRACKERS.joinToString("\n")).first)
        val many = (1..25).joinToString("\n") { "udp://t$it.example:1" }
        assertEquals(MAX_TRACKERS, parseTrackers(many).first.size)
        assertEquals(5, parseTrackers(many).second.size)
    }

    @Test
    fun `small helpers`() {
        assertEquals("0:05", formatTime(5_999))
        assertEquals("1:02:03", formatTime(3_723_000))
        assertEquals(MimeTypes.TEXT_SSA, subtitleMimeType("a.b.ASS"))
        assertEquals(MimeTypes.TEXT_VTT, subtitleMimeType("x.vtt"))
        assertEquals(MimeTypes.APPLICATION_SUBRIP, subtitleMimeType("x.srt"))
    }
}
