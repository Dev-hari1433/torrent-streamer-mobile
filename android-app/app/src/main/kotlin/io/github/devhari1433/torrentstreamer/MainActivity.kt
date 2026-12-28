package io.github.devhari1433.torrentstreamer

import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import io.github.devhari1433.torrentstreamer.ui.AppScreen
import io.github.devhari1433.torrentstreamer.ui.AppTheme

class MainActivity : ComponentActivity() {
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

    private fun handle(intent: Intent) {
        // Starting from the recents list repeats an old link.
        if (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return
        val uri = intent.data?.takeIf { intent.action == Intent.ACTION_VIEW } ?: return
        if (uri.scheme == "magnet") model.openText(uri.toString()) else model.openFile(uri)
    }
}
