package io.github.devhari1433.torrentstreamer

import androidx.annotation.OptIn
import androidx.media3.common.util.UnstableApi
import androidx.media3.decoder.ffmpeg.FfmpegLibrary
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import torrentengine.EventListener
import torrentengine.Torrentengine

/**
 * Loads both native libraries and runs a session from opening to cleanup without using
 * the network. The result starts with "PASS" or "FAIL"; CI looks for it in the log.
 */
@OptIn(UnstableApi::class)
fun checkEngine(cacheDir: File): String = try {
    Torrentengine.cleanStaleCache(cacheDir.path)
    val types = CopyOnWriteArrayList<String>()
    val config = """{"contractVersion":1,"cacheDir":"${cacheDir.path}","logLevel":"off"}"""
    val engine = Torrentengine.newEngine(config, object : EventListener {
        override fun onEvent(json: String) {
            val event = Json.parseToJsonElement(json).jsonObject
            types += event.getValue("type").jsonPrimitive.content
        }
    })
    try {
        val session = engine.openMagnet("magnet:?xt=urn:btih:" + "0".repeat(39) + "1")
        engine.stop(session, STOP_TIMEOUT_MS)
    } finally {
        engine.close(STOP_TIMEOUT_MS)
    }
    check(types.count { it == "STATE" } == EXPECTED_STATES) { "events: $types" }
    check(FfmpegLibrary.isAvailable()) { "FFmpeg did not load" }
    "PASS ${Torrentengine.buildInfo()} FFmpeg ${FfmpegLibrary.getVersion()}"
} catch (e: Exception) {
    "FAIL $e"
} catch (e: LinkageError) {
    "FAIL $e"
}

private const val STOP_TIMEOUT_MS = 3000

/** To RESOLVING_META, STOPPING and CLEANED_UP. */
private const val EXPECTED_STATES = 3
