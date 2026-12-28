package io.github.devhari1433.torrentstreamer.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import kotlin.math.ceil

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun StatsSheet(telemetry: Telemetry?, lastSeekMs: Long?, onDismiss: () -> Unit) = ModalBottomSheet(
    onDismissRequest = onDismiss,
    sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
) {
    val t = telemetry ?: Telemetry()
    Column(
        Modifier.verticalScroll(rememberScrollState()).padding(start = 24.dp, end = 24.dp, bottom = 24.dp).testTag("stats"),
        Arrangement.spacedBy(12.dp),
    ) {
        Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween, Alignment.CenterVertically) {
            Text(
                stringResource(R.string.stats),
                Modifier.semantics { heading() },
                style = MaterialTheme.typography.titleLarge,
            )
            ModeBadge(t.mode)
        }
        StatsBody(t, lastSeekMs)
    }
}

@Composable
private fun StatsBody(t: Telemetry, lastSeekMs: Long?) {
    val unknown = stringResource(R.string.stats_unknown)
    Stat(R.string.stats_download, formatRate(t.downMBps))
    Stat(R.string.stats_needed, t.requiredMBps?.let(::formatRate) ?: unknown)
    Stat(R.string.stats_upload, formatRate(t.upMBps))
    Stat(
        R.string.stats_seek,
        if (lastSeekMs == null) stringResource(R.string.stats_no_seek)
        else stringResource(R.string.stats_seconds, lastSeekMs / 1000f),
    )
    Stat(R.string.stats_fast, t.peersFast.toString())
    Stat(R.string.stats_peers, t.peersConnected.toString())
    Stat(R.string.stats_seeders, t.seedersConnected.toString())
    Stat(R.string.stats_known, t.peersKnown.toString())
    Stat(R.string.stats_transport, stringResource(R.string.stats_pair, t.peersTcp, t.peersUtp))
    Stat(R.string.stats_active, t.peersActive.toString())
    Stat(R.string.stats_choked, t.peersChoked.toString())
    Stat(R.string.stats_wait, stringResource(R.string.stats_wait_value, t.blockingWaitMs.toInt()))
    Stat(R.string.stats_prebuffer, "${t.prebufferPct}%")
    val ahead = t.bufferedAheadMB.toInt()
    val seconds = t.requiredMBps?.takeIf { it > 0 }?.let { (t.bufferedAheadMB / it).toInt() }
    Stat(
        R.string.stats_ahead,
        if (seconds == null) stringResource(R.string.stats_mb, ahead)
        else stringResource(R.string.stats_ahead_time, ahead, seconds),
    )
    Stat(R.string.stats_cache, stringResource(R.string.stats_cache_value, t.cacheUsedMB.toInt(), t.cacheCapMB.toInt()))
    ProgressLine(if (t.cacheCapMB > 0) (t.cacheUsedMB / t.cacheCapMB).toFloat() else 0f)
    Stat(R.string.stats_fill, formatRate(t.ringFillMBps))
    Stat(R.string.stats_downloaded, stringResource(R.string.stats_mb, t.downloadedMB.toInt()))
    Stat(R.string.stats_wasted, stringResource(R.string.stats_mb, t.wastedMB.toInt()))
    Stat(R.string.stats_failures, t.hashFailures.toString())
    Text(stringResource(R.string.stats_map), style = MaterialTheme.typography.titleMedium)
    PieceMap(t.pieceMap)
    PieceLegend()
}

@Composable
private fun Stat(label: Int, value: String) = Row(
    Modifier.fillMaxWidth().semantics(mergeDescendants = true) {},
    Arrangement.SpaceBetween,
) {
    Text(
        stringResource(label),
        style = MaterialTheme.typography.bodyLarge,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
    Text(value, style = MaterialTheme.typography.bodyLarge.tabular())
}

@Composable
fun ModeBadge(mode: CacheMode) {
    val text = when (mode) {
        CacheMode.RAM -> R.string.mode_ram
        CacheMode.DISK -> R.string.mode_disk
        CacheMode.AUTO -> return
    }
    Text(
        stringResource(text),
        Modifier.background(MaterialTheme.colorScheme.secondaryContainer, RoundedCornerShape(6.dp))
            .padding(horizontal = 8.dp, vertical = 2.dp),
        style = MaterialTheme.typography.labelLarge,
        color = MaterialTheme.colorScheme.onSecondaryContainer,
    )
}

/** A bar for [progress] from 0 to 1, or a moving one if it is null. */
@Composable
fun ProgressLine(progress: Float?) {
    val modifier = Modifier.fillMaxWidth()
    if (progress == null) LinearProgressIndicator(modifier) else LinearProgressIndicator({ progress }, modifier)
}

@Composable
private fun colorOf(state: Char): Color = when (state) {
    'V' -> MaterialTheme.colorScheme.secondary
    'P' -> MaterialTheme.colorScheme.primary
    'F' -> MaterialTheme.colorScheme.secondary.copy(alpha = 0.45f)
    'W' -> MaterialTheme.colorScheme.outlineVariant
    else -> MaterialTheme.colorScheme.surfaceContainerHighest
}

/** One cell for each piece in the buffer window, in the order of the film. */
@Composable
fun PieceMap(map: Telemetry.PieceMap) {
    val states = map.states
    if (states.isEmpty()) return
    val colors = "VPFW.".associateWith { colorOf(it) }
    val ready = states.count { it == 'V' }
    val description = stringResource(R.string.stats_map_description, ready, states.length)
    val rows = ceil(states.length / COLUMNS.toFloat()).toInt()
    Canvas(Modifier.fillMaxWidth().height((rows * 14).dp).semantics { contentDescription = description }) {
        val step = Size(size.width / minOf(COLUMNS, maxOf(states.length, 8)), size.height / rows)
        val gap = 2.dp.toPx()
        states.forEachIndexed { i, state ->
            drawRoundRect(
                color = colors[state] ?: colors.getValue('.'),
                topLeft = Offset(i % COLUMNS * step.width, i / COLUMNS * step.height),
                size = Size(step.width - gap, step.height - gap),
                cornerRadius = CornerRadius(gap),
            )
        }
    }
}

private const val COLUMNS = 32

@Composable
private fun PieceLegend() = FlowRow(
    horizontalArrangement = Arrangement.spacedBy(16.dp),
    verticalArrangement = Arrangement.spacedBy(4.dp),
) {
    val entries = listOf(
        'V' to R.string.legend_ready, 'F' to R.string.legend_loading,
        'P' to R.string.legend_playhead, 'W' to R.string.legend_wanted,
    )
    for ((state, label) in entries) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(12.dp).background(colorOf(state), RoundedCornerShape(3.dp)))
            Text(stringResource(label), style = MaterialTheme.typography.bodySmall)
        }
    }
}
