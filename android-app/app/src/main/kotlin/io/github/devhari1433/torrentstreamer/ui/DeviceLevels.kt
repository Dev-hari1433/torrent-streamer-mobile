package io.github.devhari1433.torrentstreamer.ui

import android.app.Activity
import android.content.Context
import android.media.AudioManager
import android.provider.Settings
import android.view.WindowManager.LayoutParams.BRIGHTNESS_OVERRIDE_NONE
import kotlin.math.pow
import kotlin.math.roundToInt

/** The brightness of this window only, from 0 to 1. Other apps and the phone keep theirs. */
class WindowBrightness(private val activity: Activity) {
    private var level: Float? = null

    /** Returns the new level. */
    fun change(by: Float): Float {
        val next = ((level ?: current()) + by).coerceIn(0f, 1f)
        level = next
        // The eye sees steps in the dark as larger. Zero would switch some screens off.
        set(next.pow(GAMMA).coerceAtLeast(0.01f))
        return next
    }

    fun restore() {
        level = null
        set(BRIGHTNESS_OVERRIDE_NONE)
    }

    private fun set(value: Float) {
        activity.window.attributes = activity.window.attributes.apply { screenBrightness = value }
    }

    private fun current(): Float {
        val own = activity.window.attributes.screenBrightness
        val linear = if (own >= 0) own else {
            Settings.System.getInt(activity.contentResolver, Settings.System.SCREEN_BRIGHTNESS, 128) / 255f
        }
        return linear.coerceIn(0f, 1f).pow(1 / GAMMA)
    }

    private companion object {
        const val GAMMA = 2.2f
    }
}

/** The media volume of the phone, from 0 to 1. */
class MediaVolume(context: Context) {
    private val audio = context.getSystemService(AudioManager::class.java)
    private val max = audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)

    // The phone knows about 15 steps, and a slow swipe moves less than one.
    private var level = 0f

    /** Returns the new level. */
    fun change(by: Float): Float {
        val step = audio.getStreamVolume(AudioManager.STREAM_MUSIC)
        if ((level * max).roundToInt() != step) level = step.toFloat() / max
        level = (level + by).coerceIn(0f, 1f)
        val next = (level * max).roundToInt()
        if (next != step) {
            try {
                audio.setStreamVolume(AudioManager.STREAM_MUSIC, next, 0)
            } catch (_: SecurityException) {
                // "Do not disturb" can forbid it.
            }
        }
        return level
    }
}
