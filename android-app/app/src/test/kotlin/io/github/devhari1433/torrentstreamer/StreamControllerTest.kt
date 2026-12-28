package io.github.devhari1433.torrentstreamer

import android.content.ComponentCallbacks2
import io.github.devhari1433.torrentstreamer.data.Settings
import io.github.devhari1433.torrentstreamer.data.Transport
import io.github.devhari1433.torrentstreamer.data.transportOf
import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.EngineEvent
import io.github.devhari1433.torrentstreamer.engine.EngineException
import io.github.devhari1433.torrentstreamer.engine.EngineState
import io.github.devhari1433.torrentstreamer.engine.ErrorCode
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.engine.TorrentSource
import io.github.devhari1433.torrentstreamer.playback.Connection
import io.github.devhari1433.torrentstreamer.playback.FailureReason
import io.github.devhari1433.torrentstreamer.playback.Notice
import io.github.devhari1433.torrentstreamer.playback.Stage
import io.github.devhari1433.torrentstreamer.playback.StreamController
import io.github.devhari1433.torrentstreamer.playback.Waiting
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class StreamControllerTest {
    private val engine = FakeEngine()
    private val player = FakePlayer()
    private val memory = FakeMemory()
    private val wifi = Connection(connected = true, interfaceName = "wlan0", generation = 1)
    private val cellular = Connection(connected = true, cellular = true, metered = true, generation = 2)
    private val connection = MutableStateFlow(wifi)
    private val settings = MutableStateFlow(Settings())
    private val magnet = TorrentSource.Magnet("magnet:?xt=urn:btih:aa")
    private val film = video(0, "Film.mkv")
    private lateinit var c: StreamController

    private val stage get() = c.state.value.stage

    private fun test(block: suspend TestScope.() -> Unit) = runTest {
        c = StreamController(engine, player, connection, settings, memory, backgroundScope) { currentTime }
        runCurrent()
        block()
    }

    private fun TestScope.openFilm() {
        c.open(magnet)
        runCurrent()
        engine.events.trySend(metadata(film))
        runCurrent()
    }

    private fun TestScope.playFilm() {
        openFilm()
        engine.state.value = EngineState.STREAMING
        runCurrent()
    }

    private fun TestScope.wait(duration: kotlin.time.Duration) {
        advanceTimeBy(duration)
        runCurrent()
    }

    // From link to picture

    @Test
    fun `a single film starts without questions, once the engine has the first pieces`() = test {
        c.open(magnet)
        assertEquals(Stage.Opening, stage)
        runCurrent()
        assertEquals(listOf("stop", "open"), engine.calls)
        engine.events.trySend(metadata(film))
        runCurrent()
        assertEquals("select 0 AUTO", engine.calls.last())
        assertEquals(Stage.Playing(film, started = false), stage)
        // The player may read the index of the file, but not play yet.
        assertEquals("Film.mkv", player.loaded)
        assertFalse(player.playWhenReady)

        engine.state.value = EngineState.STREAMING
        runCurrent()
        assertEquals(Stage.Playing(film, started = true), stage)
        assertTrue(player.playWhenReady)
    }

    @Test
    fun `pressing play on a headset does not skip the start buffer`() = test {
        openFilm()
        player.playWhenReady = true
        assertFalse(player.playWhenReady)
        assertEquals(Stage.Playing(film, started = false), stage)
    }

    @Test
    fun `an engine that is ready before the player starts too`() = test {
        engine.state.value = EngineState.IDLE
        openFilm()
        engine.state.value = EngineState.SEEKING
        runCurrent()
        assertTrue(player.playWhenReady)
    }

    @Test
    fun `a pause by the user lasts through engine state changes`() = test {
        playFilm()
        player.playWhenReady = false
        engine.state.value = EngineState.SEEKING
        runCurrent()
        engine.state.value = EngineState.STREAMING
        runCurrent()
        assertFalse(player.playWhenReady)
    }

    // Choosing files

    private val pack = metadata(
        video(0, "S01E01.mkv", 1, 1), video(1, "S01E02.mkv", 1, 2), video(2, "S02E01.mkv", 2, 1), picker = true,
    )

    @Test
    fun `a season pack shows the picker, and another episode replaces the stream`() = test {
        c.open(magnet)
        runCurrent()
        engine.events.trySend(pack)
        runCurrent()
        assertEquals(Stage.Choosing(null), stage)
        c.select(pack.files[1])
        runCurrent()
        assertEquals("select 1 AUTO", engine.calls.last())
        engine.state.value = EngineState.STREAMING
        runCurrent()

        c.chooseAnother()
        assertEquals(Stage.Choosing(pack.files[1]), stage)
        assertFalse(player.playWhenReady)
        c.cancelChoosing()
        assertEquals(Stage.Playing(pack.files[1], started = true), stage)
        assertTrue(player.playWhenReady)

        c.select(pack.files[2])
        runCurrent()
        assertEquals("select 2 AUTO", engine.calls.last())
        assertEquals(1, engine.calls.count { it == "open" })
        assertEquals(Stage.Playing(pack.files[2], started = false), stage)
        assertFalse(player.playWhenReady)
    }

    @Test
    fun `leaving the picker without a stream ends the session`() = test {
        c.open(magnet)
        runCurrent()
        engine.events.trySend(pack)
        runCurrent()
        c.cancelChoosing()
        runCurrent()
        assertEquals(Stage.Idle, stage)
        assertEquals("stop", engine.calls.last())
    }

    @Test
    fun `no video lists the contents`() = test {
        c.open(magnet)
        runCurrent()
        engine.events.trySend(metadata(film.copy(kind = io.github.devhari1433.torrentstreamer.engine.TorrentFile.Kind.OTHER), suggested = -1))
        engine.events.trySend(EngineEvent.Failure(ErrorCode.E_NO_VIDEO))
        runCurrent()
        val failed = stage as Stage.Failed
        assertEquals(FailureReason.NO_VIDEO, failed.reason)
        assertEquals(1, failed.files.size)
    }

    // Errors

    @Test
    fun `memory and port errors are tried once more`() = test {
        engine.selectErrors += EngineException(ErrorCode.E_NO_MEMORY)
        openFilm()
        assertEquals(listOf("select 0 AUTO", "select 0 DISK"), engine.calls.takeLast(2))
        engine.selectErrors += EngineException(ErrorCode.E_BIND)
        c.stop()
        openFilm()
        assertEquals(listOf("select 0 AUTO", "select 0 AUTO"), engine.calls.takeLast(2))
        engine.selectErrors += listOf(EngineException(ErrorCode.E_BIND), EngineException(ErrorCode.E_BIND))
        c.stop()
        openFilm()
        assertEquals(FailureReason.ENGINE, (stage as Stage.Failed).reason)
    }

    @Test
    fun `a failure stops the engine, and retry continues at the same position`() = test {
        playFilm()
        player.positionMs = 90_000
        c.onFailed(FailureReason.PLAYBACK, null)
        runCurrent()
        assertEquals(Stage.Failed(FailureReason.PLAYBACK), stage)
        assertEquals("stop", engine.calls.last())
        assertNull(player.loaded)

        c.retry()
        runCurrent()
        engine.events.trySend(metadata(film))
        runCurrent()
        assertEquals(90_000L, player.positionMs)
    }

    @Test
    fun `events of a stopped session change nothing`() = test {
        openFilm()
        val old = engine.events
        c.open(magnet)
        runCurrent()
        old.trySend(EngineEvent.Failure(ErrorCode.E_META_TIMEOUT))
        runCurrent()
        assertEquals(Stage.Opening, stage)
    }

    @Test
    fun `every engine error has a reason`() {
        assertEquals(FailureReason.NO_METADATA, FailureReason.of(ErrorCode.E_META_TIMEOUT))
        assertTrue(ErrorCode.entries.all { FailureReason.of(it) in FailureReason.entries })
    }

    // Network

    @Test
    fun `on mobile data nothing starts before the user agrees`() = test {
        connection.value = cellular
        runCurrent()
        c.open(magnet)
        runCurrent()
        assertEquals(Waiting.PERMISSION, c.state.value.waiting)
        assertFalse("open" in engine.calls)

        c.allowMobileData()
        runCurrent()
        assertTrue("open" in engine.calls)
        assertEquals(Waiting.NONE, c.state.value.waiting)
        assertTrue(engine.networks.last().downloadsAllowed)

        // The permission is for one stream.
        c.open(magnet)
        runCurrent()
        assertEquals(Waiting.PERMISSION, c.state.value.waiting)
    }

    @Test
    fun `waiting for wifi starts by itself when wifi arrives`() = test {
        connection.value = cellular
        c.open(magnet)
        runCurrent()
        c.waitForWifi()
        runCurrent()
        assertEquals(Waiting.WIFI, c.state.value.waiting)
        connection.value = wifi.copy(generation = 3)
        runCurrent()
        assertTrue("open" in engine.calls)
        assertEquals(Waiting.NONE, c.state.value.waiting)
    }

    @Test
    fun `changing from wifi to mobile pauses downloads but not the stream`() = test {
        playFilm()
        connection.value = cellular
        runCurrent()
        assertEquals(false, engine.networks.last().downloadsAllowed)
        assertEquals(2L, engine.networks.last().generation)
        assertEquals(Waiting.PERMISSION, c.state.value.waiting)
        assertEquals(Stage.Playing(film, started = true), stage)
        assertTrue(player.playWhenReady)
        c.allowMobileData()
        runCurrent()
        assertEquals(true, engine.networks.last().downloadsAllowed)
    }

    @Test
    fun `the mobile data setting avoids the question`() = test {
        settings.value = Settings(mobileData = true)
        connection.value = cellular
        c.open(magnet)
        runCurrent()
        assertEquals(Waiting.NONE, c.state.value.waiting)
        assertTrue("open" in engine.calls)
    }

    @Test
    fun `offline waits for a connection`() = test {
        connection.value = Connection()
        c.open(magnet)
        runCurrent()
        assertEquals(Waiting.CONNECTION, c.state.value.waiting)
        connection.value = wifi
        runCurrent()
        assertTrue("open" in engine.calls)
    }

    @Test
    fun `always allowing mobile data answers the question for good`() = test {
        playFilm()
        connection.value = cellular
        runCurrent()
        assertEquals(Waiting.PERMISSION, c.state.value.waiting)
        settings.value = settings.value.copy(mobileData = true)
        runCurrent()
        assertEquals(Waiting.NONE, c.state.value.waiting)
        for (next in listOf(wifi.copy(generation = 3), cellular.copy(generation = 4))) {
            val before = engine.networks.size
            connection.value = next
            runCurrent()
            assertEquals(Waiting.NONE, c.state.value.waiting)
            assertTrue(engine.networks.drop(before).all { it.connected && it.downloadsAllowed && !it.uploadPaused })
            assertEquals(next.generation, engine.networks.last().generation)
        }
        assertEquals(Stage.Playing(film, started = true), stage)
    }

    @Test
    fun `uploads go on on mobile data unless the user turns them off`() = test {
        settings.value = Settings(uploadBytesPerSec = 2048 * 1024, mobileData = true)
        connection.value = cellular
        runCurrent()
        assertEquals(2048L * 1024, engine.uploadLimit)
        assertEquals(false, engine.networks.last().uploadPaused)
        settings.value = settings.value.copy(uploadOnMobileData = false)
        runCurrent()
        assertEquals(true, engine.networks.last().uploadPaused)
        connection.value = wifi.copy(generation = 3)
        runCurrent()
        assertEquals(false, engine.networks.last().uploadPaused)
        assertEquals(2048L * 1024, engine.uploadLimit)
    }

    // Memory

    @Test
    fun `the memory policy carries what the device reports`() = test {
        memory.killedForMemory = true
        memory.lowRamDevice = true
        openFilm()
        val policy = engine.policies.single()
        assertTrue(policy.lastExitWasMemory && policy.lowRamDevice && !policy.lowMemory)
        assertEquals(4 * GIB, policy.availMemBytes)
        assertEquals(100 * GIB, policy.freeDiskBytes)
    }

    @Test
    fun `lasting memory shortage moves the stream to disk at the same position`() = test {
        playFilm()
        player.positionMs = 60_000
        memory.reading = memory.reading.copy(lowMemory = true)
        wait(5.seconds)
        assertEquals(listOf(3), engine.pressures)
        assertEquals("select 0 AUTO", engine.calls.last())
        wait(15.seconds)
        assertEquals("select 0 DISK", engine.calls.last())
        assertEquals(60_000L, player.positionMs)
        assertEquals(Notice.MODE_CHANGED, c.state.value.notice)
        assertFalse(player.playWhenReady)
        engine.state.value = EngineState.STREAMING
        runCurrent()
        assertTrue(player.playWhenReady)
        // It happens once.
        wait(60.seconds)
        assertEquals(1, engine.calls.count { it == "select 0 DISK" })
    }

    @Test
    fun `memory is polled only during a stream`() = test {
        memory.reading = memory.reading.copy(lowMemory = true)
        wait(60.seconds)
        c.onTrimMemory(ComponentCallbacks2.TRIM_MEMORY_BACKGROUND)
        runCurrent()
        assertTrue(engine.pressures.isEmpty())
        playFilm()
        wait(1.seconds)
        assertEquals(listOf(3), engine.pressures)
    }

    @Test
    fun `disk mode warns about low storage and large files`() = test {
        engine.mode = CacheMode.DISK
        memory.freeDisk = 400_000_000
        openFilm()
        assertEquals(Notice.LOW_STORAGE, c.state.value.notice)
        wait(9.seconds)
        assertNull(c.state.value.notice)
    }

    // Pausing and stopping

    @Test
    fun `ten paused minutes stop the stream and offer to continue`() = test {
        playFilm()
        player.positionMs = 120_000
        player.playWhenReady = false
        wait(9.minutes)
        assertEquals(Stage.Playing(film, started = true), stage)
        player.playWhenReady = true
        player.playWhenReady = false
        wait(9.minutes)
        assertEquals(Stage.Playing(film, started = true), stage)
        wait(61.seconds)
        assertEquals(Stage.Idle, stage)
        assertEquals("stop", engine.calls.last())
        val resume = c.state.value.resume
        assertNotNull(resume)
        assertEquals(120_000L, resume!!.positionMs)

        c.resume()
        runCurrent()
        engine.events.trySend(metadata(film))
        runCurrent()
        assertEquals(120_000L, player.positionMs)
        assertNull(c.state.value.resume)
    }

    @Test
    fun `a stream that never starts ends after half an hour`() = test {
        openFilm()
        wait(29.minutes)
        assertEquals(Stage.Playing(film, started = false), stage)
        wait(2.minutes)
        assertEquals(Stage.Idle, stage)
        assertNotNull(c.state.value.resume)
        // One that starts late goes on.
        playFilm()
        wait(40.minutes)
        assertEquals(Stage.Playing(film, started = true), stage)
    }

    @Test
    fun `the end of the film counts as a pause, and playing again does not`() = test {
        playFilm()
        c.onEndedChanged(true)
        assertEquals(true, (stage as Stage.Playing).ended)
        wait(5.minutes)
        c.onEndedChanged(false)
        wait(20.minutes)
        assertEquals(Stage.Playing(film, started = true), stage)
        c.onEndedChanged(true)
        wait(11.minutes)
        assertEquals(Stage.Idle, stage)
    }

    @Test
    fun `stop clears everything and forgets the torrent`() = test {
        playFilm()
        c.stop()
        runCurrent()
        assertEquals(Stage.Idle, stage)
        assertNull(c.state.value.metadata)
        assertNull(c.state.value.resume)
        assertNull(player.loaded)
        val calls = engine.calls.size
        c.retry()
        runCurrent()
        assertEquals(calls, engine.calls.size)
    }

    // Statistics and notices

    @Test
    fun `the needed rate comes from size and duration, and slow connections are reported`() = test {
        playFilm()
        player.durationMs = 100_000
        fun report(down: Double, ahead: Double, peers: Int = 5) {
            engine.telemetry.value = Telemetry(downMBps = down, bufferedAheadMB = ahead, fileBytes = 1_000_000_000, peersConnected = peers)
        }
        report(3.0, 20.0)
        runCurrent()
        assertEquals(10.0, c.telemetry.value!!.requiredMBps!!, 0.001)
        assertNull(c.state.value.notice)
        wait(11.seconds)
        report(3.1, 20.0)
        runCurrent()
        assertEquals(Notice.SLOWER_THAN_BITRATE, c.state.value.notice)
        report(12.0, 20.0)
        runCurrent()
        assertNull(c.state.value.notice)
    }

    @Test
    fun `the no peers notice goes away when someone connects`() = test {
        openFilm()
        engine.events.trySend(EngineEvent.Notice("NO_PEERS"))
        engine.events.trySend(EngineEvent.Notice("SOMETHING_NEW"))
        wait(60.seconds)
        assertEquals(Notice.NO_PEERS, c.state.value.notice)
        engine.telemetry.value = Telemetry(peersConnected = 1)
        runCurrent()
        assertNull(c.state.value.notice)
    }

    @Test
    fun `the no peers notice goes away when the rest of the film is loaded`() = test {
        openFilm()
        engine.events.trySend(EngineEvent.Notice("NO_PEERS"))
        engine.telemetry.value = Telemetry(fileBytes = 100_000_000, playheadByte = 40_000_000, bufferedAheadMB = 59.0)
        runCurrent()
        assertEquals(Notice.NO_PEERS, c.state.value.notice)
        engine.telemetry.value = Telemetry(fileBytes = 100_000_000, playheadByte = 40_000_000, bufferedAheadMB = 60.0)
        runCurrent()
        assertNull(c.state.value.notice)
    }

    // Fast seek

    @Test
    fun `the fast seek setting reaches the engine at once`() = test {
        settings.value = Settings(fastSeek = false)
        runCurrent()
        assertEquals(listOf(true, false), engine.fastSeeks)
    }

    @Test
    fun `wrong data makes the player read again, but only once it plays`() = test {
        openFilm()
        engine.events.trySend(EngineEvent.Notice("BAD_DATA"))
        runCurrent()
        assertEquals(0, player.reloads)
        engine.state.value = EngineState.STREAMING
        engine.events.trySend(EngineEvent.Notice("BAD_DATA"))
        runCurrent()
        assertEquals(1, player.reloads)
        assertTrue(player.playWhenReady)
        assertNull(c.state.value.notice)
    }

    @Test
    fun `the time of the last jump belongs to the film`() = test {
        openFilm()
        c.onSeekFinished(300)
        assertNull(c.state.value.lastSeekMs)
        engine.state.value = EngineState.STREAMING
        runCurrent()
        c.onSeekFinished(1_800)
        assertEquals(1_800L, c.state.value.lastSeekMs)
        c.stop()
        assertNull(c.state.value.lastSeekMs)
    }

    @Test
    fun `uTP that was switched off in version 1_0 stays out of the way`() {
        assertEquals(Transport.TCP, transportOf(null, false))
        assertEquals(Transport.AUTO, transportOf(null, null))
        assertEquals(Transport.UTP, transportOf("UTP", false))
        assertEquals(Transport.AUTO, transportOf("?", true))
    }
}
