package io.github.devhari1433.torrentstreamer.ui

import android.app.PictureInPictureParams
import android.content.pm.PackageManager
import android.graphics.Rect
import android.os.Build
import android.util.Rational
import androidx.activity.ComponentActivity
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.core.app.PictureInPictureModeChangedInfo
import androidx.core.util.Consumer
import kotlin.math.roundToInt

class PictureInPicture(private val activity: ComponentActivity) {
    val supported = activity.packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
    var active by mutableStateOf(activity.isInPictureInPictureMode)
        internal set
    private var automatic = false

    /** Returns false if the user has switched it off for this app. */
    fun enter(aspect: Float): Boolean = supported && try {
        activity.enterPictureInPictureMode(params(aspect, null))
    } catch (_: IllegalStateException) {
        false
    }

    internal fun update(aspect: Float, bounds: Rect?, automatic: Boolean) {
        this.automatic = automatic
        if (supported) activity.setPictureInPictureParams(params(aspect, bounds))
    }

    // The buttons in the window come from the media session.
    private fun params(aspect: Float, bounds: Rect?) = PictureInPictureParams.Builder().run {
        // The range that Android accepts is 1:2.39 to 2.39:1.
        setAspectRatio(Rational((aspect.coerceIn(0.42f, 2.38f) * 1000).roundToInt(), 1000))
        if (bounds != null) setSourceRectHint(bounds)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) setAutoEnterEnabled(automatic)
        build()
    }
}

/** Goes into a small window when the user leaves the app while [playing]. */
@Composable
fun rememberPictureInPicture(activity: ComponentActivity, playing: Boolean, aspect: Float, bounds: Rect?): PictureInPicture {
    val pip = remember(activity) { PictureInPicture(activity) }
    DisposableEffect(activity) {
        val changed = Consumer<PictureInPictureModeChangedInfo> { pip.active = it.isInPictureInPictureMode }
        activity.addOnPictureInPictureModeChangedListener(changed)
        onDispose {
            activity.removeOnPictureInPictureModeChangedListener(changed)
            // The home screen must not turn into a small window.
            pip.update(16 / 9f, null, automatic = false)
        }
    }
    LaunchedEffect(pip, playing, aspect, bounds) { pip.update(aspect, bounds, playing) }
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
        val shape by rememberUpdatedState(if (playing) aspect else null)
        DisposableEffect(activity) {
            val leaving = Runnable { shape?.let(pip::enter) }
            activity.addOnUserLeaveHintListener(leaving)
            onDispose { activity.removeOnUserLeaveHintListener(leaving) }
        }
    }
    return pip
}
