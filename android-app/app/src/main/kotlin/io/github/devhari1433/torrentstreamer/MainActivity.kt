package io.github.devhari1433.torrentstreamer

import android.content.Intent
import android.content.res.Configuration
import android.graphics.Color
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.lifecycle.Lifecycle
import io.github.devhari1433.torrentstreamer.ui.AppScreen
import io.github.devhari1433.torrentstreamer.ui.AppTheme

class MainActivity : ComponentActivity() {
    private var leftSmallWindow = false
    private val model: AppViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val dark = SystemBarStyle.dark(Color.TRANSPARENT)
        enableEdgeToEdge(dark, dark)
        // After rotation the same intent comes again.
        if (savedInstanceState == null) handle(intent)
        setContent { AppTheme { AppScreen(model) } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    /** Closing the small window ends the film. Going back to the full screen does not. */
    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        leftSmallWindow = !isInPictureInPictureMode
        // Android stops the activity before this call or after it.
        if (leftSmallWindow && !lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) model.stop()
    }

    override fun onResume() {
        super.onResume()
        leftSmallWindow = false
    }

    override fun onStop() {
        super.onStop()
        if (leftSmallWindow) model.stop()
    }

    private fun handle(intent: Intent) {
        // Starting from the recents list repeats an old link.
        if (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return
        val uri = intent.data?.takeIf { intent.action == Intent.ACTION_VIEW } ?: return
        if (uri.scheme == "magnet") model.openText(uri.toString()) else model.openFile(uri)
    }
}
