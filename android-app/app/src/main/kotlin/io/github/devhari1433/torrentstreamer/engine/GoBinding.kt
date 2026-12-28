package io.github.devhari1433.torrentstreamer.engine

import torrentengine.Engine
import torrentengine.EventListener
import torrentengine.Torrentengine

/** Connects [EngineController] to the generated classes. */
object GoBinding : GoEngine.Factory {
    override fun create(config: String, onEvent: (String) -> Unit): GoEngine =
        Binding(Torrentengine.newEngine(config, Listener(onEvent)))

    private class Listener(private val onEvent: (String) -> Unit) : EventListener {
        override fun onEvent(event: String) = onEvent.invoke(event)
    }

    private class Binding(private val go: Engine) : GoEngine {
        override fun openMagnet(uri: String): String = go.openMagnet(uri)
        override fun openTorrentFile(bytes: ByteArray): String = go.openTorrentFile(bytes)
        override fun selectFile(session: String, index: Int, policy: String): String =
            go.selectFile(session, index, policy)
        override fun setNetwork(network: String) = go.setNetwork(network)
        override fun setUploadLimit(bytesPerSec: Long) = go.setUploadLimit(bytesPerSec)
        override fun setFastSeek(on: Boolean) = go.setFastSeek(on)
        override fun setMemoryPressure(level: Int) = go.setMemoryPressure(level)
        override fun close(timeoutMs: Int) = go.close(timeoutMs)
    }
}
