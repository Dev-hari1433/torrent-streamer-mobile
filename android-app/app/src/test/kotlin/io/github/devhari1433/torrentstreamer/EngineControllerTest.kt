package io.github.devhari1433.torrentstreamer

import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.EngineConfig
import io.github.devhari1433.torrentstreamer.engine.EngineController
import io.github.devhari1433.torrentstreamer.engine.EngineEvent
import io.github.devhari1433.torrentstreamer.engine.EngineException
import io.github.devhari1433.torrentstreamer.engine.EngineState
import io.github.devhari1433.torrentstreamer.engine.ErrorCode
import io.github.devhari1433.torrentstreamer.engine.GoEngine
import io.github.devhari1433.torrentstreamer.engine.MemoryPolicy
import io.github.devhari1433.torrentstreamer.engine.NetworkState
import io.github.devhari1433.torrentstreamer.engine.TorrentSource
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class EngineControllerTest {
    private class FakeGo(val id: String, val emit: (String) -> Unit) : GoEngine {
        val calls = mutableListOf<String>()
        var selectError: Exception? = null
        var openError: Exception? = null
        var deviceError: Exception? = null
        var closeError: Exception? = null

        override fun openMagnet(uri: String): String {
            openError?.let { throw it }
            calls += "magnet $uri"
            // Go reports the first state before the id is known in Kotlin.
            state("IDLE", "RESOLVING_META")
            return id
        }

        override fun openTorrentFile(bytes: ByteArray) = id.also { calls += "file ${bytes.size}" }
        override fun selectFile(session: String, index: Int, policy: String): String {
            selectError?.let { throw it }
            calls += "select $session $index"
            return """{"sessionId":"$session","url":"u","authToken":"secret","contentType":"video/mp4",
                "lengthBytes":5,"mode":"DISK","ringBytes":1,"slotCount":5,"pieceLength":9,
                "subtitles":[{"fileIndex":1,"url":"v","contentType":"t","name":"a.srt","language":"en"}]}"""
        }

        override fun setNetwork(network: String) {
            deviceError?.let { throw it }
            calls += "network $network"
        }
        override fun setUploadLimit(bytesPerSec: Long) { calls += "upload $bytesPerSec" }
        override fun setFastSeek(on: Boolean) { calls += "fast $on" }
        override fun setMemoryPressure(level: Int) { calls += "pressure $level" }
        override fun close(timeoutMs: Int) {
            calls += "close"
            closeError?.let { throw it }
        }

        fun event(type: String, data: String, session: String = id) =
            emit("""{"v":1,"type":"$type","sessionId":"$session","seq":1,"tsMs":1,"data":$data}""")

        fun state(from: String, to: String) = event("STATE", """{"from":"$from","to":"$to","reason":"R"}""")
    }

    private val engines = mutableListOf<FakeGo>()
    private var prepare: (FakeGo) -> Unit = {}
    private val configs = mutableListOf<String>()
    private val magnet = TorrentSource.Magnet("magnet:?xt=urn:btih:aa")

    private fun TestScope.controller(
        config: suspend () -> EngineConfig = { EngineConfig("/cache", listOf("udp://t:1"), 262144) },
    ) = EngineController(
        factory = { json, emit ->
            configs += json
            FakeGo("s-${engines.size}", emit).also(prepare).also(engines::add)
        },
        dispatcher = StandardTestDispatcher(testScheduler),
        scope = this,
        config = config,
    )

    @Test
    fun `config follows the contract`() = runTest {
        controller().open(magnet)
        val config = Json.parseToJsonElement(configs.single()).jsonObject
        assertEquals("1", config.getValue("contractVersion").jsonPrimitive.content)
        assertEquals("/cache", config.getValue("cacheDir").jsonPrimitive.content)
        assertEquals("off", config.getValue("logLevel").jsonPrimitive.content)
        assertEquals("true", config.getValue("enableDht").jsonPrimitive.content)
        assertEquals("AUTO", config.getValue("transport").jsonPrimitive.content)
        assertEquals("true", config.getValue("fastSeek").jsonPrimitive.content)
        assertEquals("200", config.getValue("maxPeers").jsonPrimitive.content)
    }

    @Test
    fun `device state set earlier applies to the new engine before it opens`() = runTest {
        val c = controller()
        c.setNetwork(NetworkState(true, true, false, "wlan0", 3))
        c.setMemoryPressure(2)
        c.setUploadLimit(99_000)
        c.setFastSeek(false)
        c.open(magnet)
        val calls = engines.single().calls
        assertTrue(calls[0].startsWith("network") && """"interfaceName":"wlan0"""" in calls[0])
        assertEquals(listOf("upload 99000", "fast false", "pressure 2", "magnet ${magnet.uri}"), calls.drop(1))
    }

    @Test
    fun `events reach the state, telemetry and event flows in order`() = runTest {
        val c = controller()
        val events = c.open(magnet)
        val seen = mutableListOf<EngineEvent>()
        val job = launch { events.collect(seen::add) }
        advanceUntilIdle()
        assertEquals(EngineState.RESOLVING_META, c.state.value)

        val go = engines.single()
        go.event("METADATA_READY", """{"name":"N","totalBytes":7,"private":true,"needsPicker":true,"suggestedFileIndex":0,
            "future":1,"files":[{"index":0,"path":"a/b.mkv","bytes":7,"kind":"VIDEO","season":1,"episode":2}]}""")
        go.event("TELEMETRY", """{"mode":"RAM","downMBps":2.5,"requiredMBps":null,"pieceMap":{"first":4,"states":"VP."}}""")
        go.event("NOTICE", """{"code":"NO_PEERS"}""")
        go.event("ERROR", """{"code":"E_META_TIMEOUT","fatal":true}""")
        go.event("NEW_TYPE", "{}")
        go.event("STATE", """{"to":"NEW_STATE"}""")
        go.event("STATE", "[]")
        go.emit("not json")
        advanceUntilIdle()

        val metadata = seen[0] as EngineEvent.Metadata
        assertTrue(metadata.isPrivate && metadata.needsPicker)
        assertEquals("b.mkv", metadata.videos.single().name)
        assertEquals(listOf(EngineEvent.Notice("NO_PEERS"), EngineEvent.Failure(ErrorCode.E_META_TIMEOUT)), seen.drop(1))
        assertEquals("VP.", c.telemetry.value?.pieceMap?.states)
        assertEquals(EngineState.RESOLVING_META, c.state.value)
        job.cancel()
    }

    @Test
    fun `a new stream closes the old engine and ignores its late events`() = runTest {
        val c = controller()
        val first = mutableListOf<EngineEvent>()
        val job = launch { c.open(magnet).collect(first::add) }
        advanceUntilIdle()
        val second = mutableListOf<EngineEvent>()
        val job2 = launch { c.open(TorrentSource.File(ByteArray(3))).collect(second::add) }
        advanceUntilIdle()
        assertEquals("close", engines[0].calls.last())
        assertEquals("file 3", engines[1].calls.last())

        engines[0].event("NOTICE", """{"code":"NO_PEERS"}""")
        engines[0].state("STREAMING", "SEEKING")
        advanceUntilIdle()
        assertTrue(first.isEmpty() && second.isEmpty())
        assertEquals(EngineState.IDLE, c.state.value)
        job.cancel()
        job2.cancel()
    }

    @Test
    fun `select returns the stream without exposing its token in text`() = runTest {
        val c = controller()
        c.open(magnet)
        val info = c.select(4, MemoryPolicy(CacheMode.DISK))
        assertEquals(CacheMode.DISK, info.mode)
        assertEquals("a.srt", info.subtitles.single().name)
        assertFalse("secret" in info.toString())
        // A state from the previous file must not count for this one.
        assertEquals(EngineState.PREBUFFERING, c.state.value)
    }

    @Test
    fun `errors carry their code and nothing else`() = runTest {
        val c = controller()
        assertEquals(ErrorCode.E_NO_SESSION, codeOf { c.select(0, MemoryPolicy()) })
        c.open(magnet)
        engines.single().selectError = Exception("E_NO_SPACE: only 5 bytes")
        assertEquals(ErrorCode.E_NO_SPACE, codeOf { c.select(0, MemoryPolicy()) })
        engines.single().selectError = Exception("something else")
        assertEquals(ErrorCode.E_INTERNAL, codeOf { c.select(0, MemoryPolicy()) })
    }

    @Test
    fun `an engine that rejects news about the device does not stop the app`() = runTest {
        val c = controller()
        c.open(magnet)
        engines.single().deviceError = Exception("E_INTERNAL: panic")
        c.setNetwork(NetworkState(true, true, false, "wlan0", 4))
        assertEquals("magnet ${magnet.uri}", engines.single().calls.last())
    }

    @Test
    fun `an engine that cannot open is closed again`() = runTest {
        val c = controller()
        prepare = { it.openError = Exception("E_BAD_INPUT: magnet") }
        assertEquals(ErrorCode.E_BAD_INPUT, codeOf { c.open(magnet) })
        assertEquals("close", engines.single().calls.last())
        assertEquals(EngineState.IDLE, c.state.value)
    }

    @Test
    fun `stop survives a failing close, repeats safely and clears telemetry`() = runTest {
        val c = controller()
        c.open(magnet)
        engines.single().event("TELEMETRY", "{}")
        advanceUntilIdle()
        engines.single().closeError = Exception("E_STOP_TIMEOUT: slow")
        c.stop()
        c.stop()
        assertEquals(1, engines.single().calls.count { it == "close" })
        assertNull(c.telemetry.value)
        assertEquals(EngineState.IDLE, c.state.value)
        c.open(magnet)
        assertEquals(2, engines.size)
    }

    @Test
    fun `cancelling while settings load starts no engine`() = runTest {
        val gate = CompletableDeferred<EngineConfig>()
        val c = controller { gate.await() }
        val job = launch { c.open(magnet) }
        advanceUntilIdle()
        job.cancel()
        gate.complete(EngineConfig("/c", emptyList(), 1))
        advanceUntilIdle()
        assertTrue(engines.isEmpty())
    }

    private suspend fun codeOf(block: suspend () -> Unit): ErrorCode? = try {
        block()
        null
    } catch (e: EngineException) {
        e.code
    }
}
