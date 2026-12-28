package io.github.devhari1433.torrentstreamer

import android.app.Application
import io.github.devhari1433.torrentstreamer.data.SettingsStore
import io.github.devhari1433.torrentstreamer.engine.EngineConfig
import io.github.devhari1433.torrentstreamer.engine.EngineController
import io.github.devhari1433.torrentstreamer.engine.GoBinding
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import torrentengine.Torrentengine

/** Holds what must exist once per process. Nothing in it runs without a stream. */
class App : Application() {
    /** For work that must finish after a screen or the service has gone. */
    private val processScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    // One task at a time, so the wipe below always comes before the first engine.
    private val engineDispatcher = Dispatchers.IO.limitedParallelism(1)

    val settings by lazy { SettingsStore(this) }

    val engine by lazy {
        EngineController(GoBinding, engineDispatcher, processScope) {
            val settings = settings.settings.first()
            EngineConfig(
                cacheDir.path, settings.trackers, settings.uploadBytesPerSec,
                transport = settings.transport.name, fastSeek = settings.fastSeek,
            )
        }
    }

    override fun onCreate() {
        super.onCreate()
        processScope.launch(engineDispatcher) {
            try {
                Torrentengine.cleanStaleCache(cacheDir.path)
            } catch (_: Exception) {
                // The next start tries again.
            }
        }
    }
}
