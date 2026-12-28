package io.github.devhari1433.torrentstreamer.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.media3.common.C
import androidx.media3.common.Player
import io.github.devhari1433.torrentstreamer.R
import kotlin.math.abs
import kotlinx.coroutines.flow.MutableStateFlow

private const val SYNC_STEP_MS = 2_000L
private const val MAX_SYNC_MS = 60_000L

private val SCALES = listOf(
    0.75f to R.string.subtitle_small, 1f to R.string.subtitle_normal,
    1.35f to R.string.subtitle_large, 1.75f to R.string.subtitle_huge,
)

/** Sound on one side and subtitles on the other, or below each other on a narrow screen. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TracksSheet(
    player: Player,
    ui: PlayerUi,
    delay: MutableStateFlow<Long>,
    scale: Float,
    onScale: (Float) -> Unit,
    onDismiss: () -> Unit,
) = ModalBottomSheet(
    onDismissRequest = onDismiss,
    sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    sheetMaxWidth = 800.dp,
) {
    BoxWithConstraints(
        Modifier.verticalScroll(rememberScrollState()).padding(bottom = 24.dp)
            // A sheet is a window of its own, which does not take this over from the screen.
            .semantics { testTagsAsResourceId = true }.testTag("tracks"),
    ) {
        if (maxWidth >= 560.dp) {
            Row {
                Audio(player, ui, Modifier.weight(1f))
                Subtitles(player, ui, delay, scale, onScale, Modifier.weight(1f))
            }
        } else {
            Column {
                Audio(player, ui, Modifier)
                Subtitles(player, ui, delay, scale, onScale, Modifier)
            }
        }
    }
}

@Composable
private fun Audio(player: Player, ui: PlayerUi, modifier: Modifier) = Column(modifier) {
    Heading(stringResource(R.string.audio))
    if (!ui.tracks.containsType(C.TRACK_TYPE_AUDIO)) Note(stringResource(R.string.audio_off))
    Column(Modifier.selectableGroup()) { Tracks(player, ui, C.TRACK_TYPE_AUDIO) }
}

@Composable
private fun Subtitles(
    player: Player,
    ui: PlayerUi,
    delay: MutableStateFlow<Long>,
    scale: Float,
    onScale: (Float) -> Unit,
    modifier: Modifier,
) = Column(modifier) {
    val delayMs by delay.collectAsStateWithLifecycle()
    val tracks = trackChoices(ui.tracks, C.TRACK_TYPE_TEXT)
    Heading(stringResource(R.string.subtitles))
    Column(Modifier.selectableGroup()) {
        Option(stringResource(R.string.subtitles_off), !ui.tracks.isTypeSelected(C.TRACK_TYPE_TEXT), true) {
            player.hideSubtitles()
        }
        Tracks(player, ui, C.TRACK_TYPE_TEXT)
    }
    if (tracks.isEmpty()) return@Column
    Heading(stringResource(R.string.subtitle_size))
    FlowRow(Modifier.selectableGroup().padding(horizontal = 24.dp), Arrangement.spacedBy(8.dp)) {
        for ((value, name) in SCALES) FilterChip(value == scale, { onScale(value) }, { Text(stringResource(name)) })
    }
    Heading(stringResource(R.string.subtitle_sync))
    val external = tracks.any { it.selected && it.external }
    if (!external) {
        Note(stringResource(R.string.subtitle_sync_hint))
        return@Column
    }
    fun shift(by: Long) {
        delay.value = (delayMs + by).coerceIn(-MAX_SYNC_MS, MAX_SYNC_MS)
    }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 24.dp),
        Arrangement.spacedBy(12.dp),
        Alignment.CenterVertically,
    ) {
        SyncButton("−2 s", stringResource(R.string.subtitle_earlier)) { shift(-SYNC_STEP_MS) }
        val seconds = (abs(delayMs) / 1000).toInt()
        Text(
            when {
                delayMs == 0L -> stringResource(R.string.subtitle_in_time)
                delayMs > 0 -> stringResource(R.string.subtitle_shifted_later, seconds)
                else -> stringResource(R.string.subtitle_shifted_earlier, seconds)
            },
            Modifier.testTag("sync"),
            style = MaterialTheme.typography.bodyLarge.tabular(),
        )
        SyncButton("+2 s", stringResource(R.string.subtitle_later)) { shift(SYNC_STEP_MS) }
    }
}

@Composable
private fun SyncButton(text: String, description: String, onClick: () -> Unit) =
    OutlinedButton(onClick, Modifier.semantics { contentDescription = description }) { Text(text) }

@Composable
private fun Tracks(player: Player, ui: PlayerUi, type: Int) {
    for (track in trackChoices(ui.tracks, type)) {
        val label = if (track.supported) track.label else stringResource(R.string.track_unsupported, track.label)
        Option(label, track.selected, track.supported) { track.apply(player) }
    }
}

@Composable
private fun Option(label: String, chosen: Boolean, enabled: Boolean, onClick: () -> Unit) = Row(
    Modifier.fillMaxWidth().heightIn(min = 48.dp)
        .selectable(chosen, enabled, onClick = onClick).padding(horizontal = 24.dp),
    Arrangement.spacedBy(12.dp),
    Alignment.CenterVertically,
) {
    RadioButton(chosen, onClick = null, enabled = enabled)
    Text(label, color = if (enabled) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
private fun Heading(text: String) = Text(
    text,
    Modifier.padding(start = 24.dp, end = 24.dp, top = 16.dp, bottom = 8.dp).semantics { heading() },
    style = MaterialTheme.typography.titleMedium,
)

@Composable
private fun Note(text: String) = Text(
    text,
    Modifier.padding(horizontal = 24.dp),
    style = MaterialTheme.typography.bodyMedium,
    color = MaterialTheme.colorScheme.onSurfaceVariant,
)
