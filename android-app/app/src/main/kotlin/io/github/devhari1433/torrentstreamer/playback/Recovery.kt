package io.github.devhari1433.torrentstreamer.playback

enum class Recovery { TRY_AGAIN, WITHOUT_SOUND, GIVE_UP }

/**
 * Decides what to do when the player reports an error. Many are over at once: Android takes
 * the decoder for another app, or the headphones change. A film without sound, where the
 * user can still pick another track, is better than no film.
 */
class RecoveryPolicy {
    private var lastTryMs: Long? = null

    /**
     * @param sound true if the sound caused the error and is not off already.
     * @param lasting true if the same error is certain to come again.
     */
    fun next(sound: Boolean, lasting: Boolean, nowMs: Long): Recovery {
        val last = lastTryMs
        return when {
            !lasting && (last == null || nowMs - last > CALM_MS) -> {
                lastTryMs = nowMs
                Recovery.TRY_AGAIN
            }
            sound -> Recovery.WITHOUT_SOUND
            else -> Recovery.GIVE_UP
        }
    }

    fun reset() {
        lastTryMs = null
    }

    private companion object {
        const val CALM_MS = 60_000L
    }
}

/**
 * Notices a decoder that hangs: the player waits although plenty is buffered. Nothing
 * reports this as an error. Call [check] regularly.
 */
class HangDetector {
    private var sinceMs: Long? = null
    private var positionMs = -1L

    fun check(waiting: Boolean, bufferedMs: Long, positionMs: Long, nowMs: Long): Boolean {
        if (!waiting || bufferedMs < ENOUGH_MS || positionMs != this.positionMs) {
            this.positionMs = positionMs
            sinceMs = if (waiting && bufferedMs >= ENOUGH_MS) nowMs else null
            return false
        }
        val since = sinceMs ?: nowMs.also { sinceMs = it }
        if (nowMs - since < HANG_MS) return false
        sinceMs = null
        return true
    }

    private companion object {
        /** Media3 starts to play with 2 seconds. */
        const val ENOUGH_MS = 5_000L
        const val HANG_MS = 8_000L
    }
}
