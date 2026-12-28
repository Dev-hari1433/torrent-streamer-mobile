package io.github.devhari1433.torrentstreamer.ui

import androidx.activity.compose.BackHandler
import androidx.annotation.StringRes
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.playback.FailureReason
import io.github.devhari1433.torrentstreamer.playback.Stage

@StringRes
fun messageOf(reason: FailureReason): Int = when (reason) {
    FailureReason.BAD_INPUT -> R.string.fail_bad_input
    FailureReason.NO_METADATA -> R.string.fail_no_metadata
    FailureReason.TORRENT_TOO_LARGE -> R.string.fail_torrent_too_large
    FailureReason.NO_VIDEO -> R.string.fail_no_video
    FailureReason.PIECES_TOO_LARGE -> R.string.fail_pieces_too_large
    FailureReason.NO_MEMORY -> R.string.fail_no_memory
    FailureReason.NO_SPACE -> R.string.fail_no_space
    FailureReason.ENGINE -> R.string.fail_engine
    FailureReason.UNSUPPORTED_VIDEO -> R.string.fail_unsupported_video
    FailureReason.DOLBY_VISION_5 -> R.string.fail_dolby_vision
    FailureReason.UNSUPPORTED_FILE -> R.string.fail_unsupported_file
    FailureReason.PLAYBACK -> R.string.fail_playback
}

@Composable
fun FailureScreen(failure: Stage.Failed, onRetry: () -> Unit, onClose: () -> Unit) {
    BackHandler(onBack = onClose)
    CenteredColumn {
        Text(
            stringResource(R.string.failed_title),
            Modifier.semantics { heading() },
            style = MaterialTheme.typography.headlineMedium,
        )
        Text(
            stringResource(messageOf(failure.reason), failure.codec.orEmpty()),
            Modifier.testTag("failure").semantics { liveRegion = LiveRegionMode.Polite },
            style = MaterialTheme.typography.bodyLarge,
        )
        if (failure.files.isNotEmpty()) {
            Text(stringResource(R.string.contents), style = MaterialTheme.typography.titleMedium)
            Text(
                failure.files.take(MAX_FILES).joinToString("\n") { it.name },
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (failure.reason.canRetry) {
            Button(onRetry, Modifier.fillMaxWidth()) { Text(stringResource(R.string.retry)) }
        }
        OutlinedButton(onClose, Modifier.fillMaxWidth().testTag("close")) { Text(stringResource(R.string.close)) }
    }
}

private const val MAX_FILES = 12
