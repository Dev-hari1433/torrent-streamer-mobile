package io.github.devhari1433.torrentstreamer.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.devhari1433.torrentstreamer.AppViewModel
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.playback.PlaybackService
import io.github.devhari1433.torrentstreamer.playback.Stage
import io.github.devhari1433.torrentstreamer.playback.StreamState
import io.github.devhari1433.torrentstreamer.playback.Waiting
import kotlinx.coroutines.launch

/** Shows the screen that fits the stage of the stream. */
@Composable
fun AppScreen(model: AppViewModel) {
    val settings by model.settings.collectAsStateWithLifecycle()
    val service by model.service.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    // The tags are visible to the emulator test.
    Surface(Modifier.fillMaxSize().semantics { testTagsAsResourceId = true }) {
        val current = settings ?: return@Surface
        val bound = service
        when {
            !current.noticeAccepted -> FirstRunScreen { scope.launch { model.store.acceptNotice() } }
            bound == null -> Unit
            else -> StreamScreens(model, bound, current.subtitleScale)
        }
    }
}

@Composable
private fun StreamScreens(model: AppViewModel, service: PlaybackService.LocalBinder, subtitleScale: Float) {
    val scope = rememberCoroutineScope()
    val controller = service.controller
    val state by controller.state.collectAsStateWithLifecycle()
    var inSettings by rememberSaveable { mutableStateOf(false) }
    when (val stage = state.stage) {
        Stage.Idle -> if (inSettings) {
            BackHandler { inSettings = false }
            SettingsScreen(model) { inSettings = false }
        } else {
            HomeScreen(model, state.resume, controller::resume) { inSettings = true }
        }
        Stage.Opening -> OpeningScreen(state, controller::stop, controller::allowMobileData)
        is Stage.Choosing -> {
            BackHandler(onBack = controller::cancelChoosing)
            FilePickerScreen(state.metadata, stage.current, controller::select, controller::cancelChoosing)
        }
        is Stage.Playing -> PlayerScreen(service, state, stage, subtitleScale) {
            scope.launch { model.store.setSubtitleScale(it) }
        }
        is Stage.Failed -> FailureScreen(stage, controller::retry, controller::stop)
    }
    val active = state.stage !is Stage.Idle && state.stage !is Stage.Failed
    if (active && state.waiting == Waiting.PERMISSION) {
        MobileDataDialog(
            state,
            onAllow = controller::allowMobileData,
            onAlways = { scope.launch { model.store.setMobileData(true) } },
            onWait = controller::waitForWifi,
        )
    }
}

@Composable
private fun FirstRunScreen(onAccept: () -> Unit) = CenteredColumn {
    Text(
        stringResource(R.string.notice_title),
        Modifier.semantics { heading() },
        style = MaterialTheme.typography.headlineMedium,
    )
    for (text in listOf(R.string.notice_ip, R.string.notice_rights, R.string.notice_storage)) {
        Text(stringResource(text), style = MaterialTheme.typography.bodyLarge)
    }
    Button(onAccept, Modifier.fillMaxWidth().testTag("accept")) { Text(stringResource(R.string.notice_accept)) }
}

@Composable
private fun OpeningScreen(state: StreamState, onStop: () -> Unit, onAllow: () -> Unit) {
    BackHandler(onBack = onStop)
    CenteredColumn {
        Text(
            stringResource(R.string.opening_title),
            Modifier.semantics { heading() },
            style = MaterialTheme.typography.headlineMedium,
        )
        if (state.waiting == Waiting.NONE) {
            ProgressLine(null)
            Text(stringResource(R.string.opening_text), style = MaterialTheme.typography.bodyLarge)
        } else {
            WaitingText(state.waiting, onAllow)
        }
        OutlinedButton(onStop, Modifier.fillMaxWidth().testTag("stop")) { Text(stringResource(R.string.stop)) }
    }
}

/** Says what the stream waits for, and offers mobile data again after a "no". */
@Composable
fun WaitingText(waiting: Waiting, onAllow: () -> Unit) {
    val text = when (waiting) {
        Waiting.NONE -> return
        Waiting.CONNECTION -> R.string.waiting_connection
        Waiting.PERMISSION -> R.string.waiting_permission
        Waiting.WIFI -> R.string.waiting_wifi
    }
    Text(stringResource(text), style = MaterialTheme.typography.bodyLarge)
    if (waiting == Waiting.WIFI) {
        TextButton(onAllow) { Text(stringResource(R.string.use_mobile_data)) }
    }
}

@Composable
private fun MobileDataDialog(state: StreamState, onAllow: () -> Unit, onAlways: () -> Unit, onWait: () -> Unit) {
    val size = (state.stage as? Stage.Playing)?.file?.bytes
    AlertDialog(
        onDismissRequest = onWait,
        title = { Text(stringResource(R.string.mobile_title)) },
        text = {
            Text(
                if (size == null) stringResource(R.string.mobile_text)
                else stringResource(R.string.mobile_text_size, formatBytes(size)),
            )
        },
        confirmButton = { Button(onAllow) { Text(stringResource(R.string.mobile_allow)) } },
        dismissButton = {
            TextButton(onWait) { Text(stringResource(R.string.mobile_wait)) }
            TextButton(onAlways) { Text(stringResource(R.string.mobile_always)) }
        },
    )
}

/** One readable column in the middle, which scrolls if the text is large. */
@Composable
fun CenteredColumn(content: @Composable () -> Unit) {
    Box(Modifier.fillMaxSize().safeDrawingPadding(), Alignment.Center) {
        Column(
            Modifier.widthIn(max = 560.dp).verticalScroll(rememberScrollState()).padding(24.dp),
            Arrangement.spacedBy(20.dp),
        ) { content() }
    }
}
