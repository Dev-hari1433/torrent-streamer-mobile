package io.github.devhari1433.torrentstreamer.playback

import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.ComponentCallbacks2
import android.content.Context
import android.os.Build
import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.MemoryPolicy
import java.util.concurrent.TimeUnit

data class MemoryReading(
    val availBytes: Long,
    val totalBytes: Long,
    val thresholdBytes: Long,
    val lowMemory: Boolean,
)

/** What the device reports. Faked in tests. */
interface MemorySource {
    fun read(): MemoryReading
    val lowRamDevice: Boolean

    /** True if Android recently killed the app for its memory use. */
    val killedForMemory: Boolean
    fun freeDiskBytes(): Long
}

fun MemorySource.policy(mode: CacheMode) = read().let {
    MemoryPolicy(
        mode = mode,
        availMemBytes = it.availBytes,
        totalMemBytes = it.totalBytes,
        lowMemory = it.lowMemory,
        lowRamDevice = lowRamDevice,
        lastExitWasMemory = killedForMemory,
        freeDiskBytes = freeDiskBytes(),
    )
}

/**
 * Turns readings and trim signals into levels 0 to 3, following docs/ARCHITECTURE.md
 * section 8.3. A level is raised at once and falls one step after a quiet minute.
 */
class PressurePolicy {
    var level = 0
        private set

    /** True when readings have been critical for 15 seconds. */
    var persistent = false
        private set

    private var lastSignalMs = 0L
    private var criticalSinceMs: Long? = null

    fun onReading(reading: MemoryReading, nowMs: Long): Int {
        val now = levelOf(reading)
        val since = if (now == 3) criticalSinceMs ?: nowMs else null
        criticalSinceMs = since
        persistent = since != null && nowMs - since >= PERSISTENT_MS
        return raise(now, nowMs)
    }

    fun onTrim(trimLevel: Int, nowMs: Long): Int = raise(levelOfTrim(trimLevel), nowMs)

    private fun raise(signal: Int, nowMs: Long): Int {
        if (signal > 0 && signal >= level) {
            level = signal
            lastSignalMs = nowMs
        } else if (level > 0 && nowMs - lastSignalMs >= QUIET_MS) {
            level--
            lastSignalMs = nowMs
        }
        return level
    }

    companion object {
        private const val QUIET_MS = 60_000L
        private const val PERSISTENT_MS = 15_000L

        fun levelOf(r: MemoryReading) = when {
            r.lowMemory -> 3
            r.availBytes < r.thresholdBytes * 1.2 -> 2
            r.availBytes < r.thresholdBytes * 1.5 -> 1
            else -> 0
        }

        /** Android 14 to 17 do not send the RUNNING levels, so polling does most of the work. */
        @Suppress("DEPRECATION")
        fun levelOfTrim(level: Int) = when {
            level >= ComponentCallbacks2.TRIM_MEMORY_BACKGROUND -> 1
            level == ComponentCallbacks2.TRIM_MEMORY_RUNNING_CRITICAL -> 3
            level == ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW -> 2
            else -> 0
        }
    }
}

/** One earlier end of this process, from [ApplicationExitInfo]. */
data class ProcessExit(val reason: Int, val importance: Int, val description: String?, val timeMs: Long)

/**
 * True if one of these exits was a kill for memory while the app was in use. Cached
 * processes are killed for memory all the time, which says nothing about our streams.
 */
fun wasKilledForMemory(exits: List<ProcessExit>, nowMs: Long): Boolean = exits.any {
    val recent = nowMs - it.timeMs < TimeUnit.DAYS.toMillis(7)
    val inUse = it.importance <= ActivityManager.RunningAppProcessInfo.IMPORTANCE_PERCEPTIBLE
    val memory = it.reason == ApplicationExitInfo.REASON_LOW_MEMORY ||
        it.description.orEmpty().contains("MemoryLimiter", ignoreCase = true)
    recent && inUse && memory
}

class DeviceMemory(private val context: Context) : MemorySource {
    private val manager = context.getSystemService(ActivityManager::class.java)

    override fun read(): MemoryReading {
        val info = ActivityManager.MemoryInfo().also(manager::getMemoryInfo)
        return MemoryReading(info.availMem, info.totalMem, info.threshold, info.lowMemory)
    }

    override val lowRamDevice get() = manager.isLowRamDevice

    override val killedForMemory: Boolean by lazy {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return@lazy false
        val exits = manager.getHistoricalProcessExitReasons(null, 0, 5)
            .map { ProcessExit(it.reason, it.importance, it.description, it.timestamp) }
        wasKilledForMemory(exits, System.currentTimeMillis())
    }

    override fun freeDiskBytes() = context.cacheDir.usableSpace
}
