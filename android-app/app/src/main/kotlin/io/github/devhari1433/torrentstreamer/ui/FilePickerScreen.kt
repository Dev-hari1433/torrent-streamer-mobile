package io.github.devhari1433.torrentstreamer.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.engine.EngineEvent.Metadata
import io.github.devhari1433.torrentstreamer.engine.TorrentFile

@Composable
fun FilePickerScreen(
    metadata: Metadata?,
    current: TorrentFile?,
    onSelect: (TorrentFile) -> Unit,
    onBack: () -> Unit,
) {
    if (metadata == null) return
    val groups = remember(metadata) { groupVideos(metadata.videos) }
    Column(Modifier.fillMaxSize().safeDrawingPadding()) {
        ScreenBar(stringResource(R.string.choose_title), metadata.name, onBack)
        LazyColumn(Modifier.fillMaxSize().testTag("files")) {
            for ((season, files) in groups) {
                item(key = "season-$season") {
                    val title = when {
                        season == null && groups.size == 1 -> null
                        season == null -> stringResource(R.string.other_files)
                        season == 0 -> stringResource(R.string.episodes)
                        else -> stringResource(R.string.season, season)
                    }
                    if (title != null) SectionTitle(title)
                }
                items(files, key = { it.index }) { file -> FileRow(file, file.index == current?.index, onSelect) }
            }
            if (metadata.truncated) {
                item { Text(stringResource(R.string.files_truncated), Modifier.padding(24.dp)) }
            }
        }
    }
}

@Composable
private fun FileRow(file: TorrentFile, playing: Boolean, onSelect: (TorrentFile) -> Unit) = Row(
    Modifier.fillMaxWidth().clickable(role = Role.Button) { onSelect(file) }
        .heightIn(min = 64.dp).padding(horizontal = 24.dp, vertical = 10.dp),
    Arrangement.spacedBy(16.dp),
    Alignment.CenterVertically,
) {
    Column(Modifier.weight(1f)) {
        if (file.episode > 0) {
            Text(stringResource(R.string.episode, file.episode), style = MaterialTheme.typography.titleMedium)
        }
        Text(
            file.name,
            style = if (file.episode > 0) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodyLarge,
            color = if (file.episode > 0) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        if (playing) {
            Text(
                stringResource(R.string.now_playing),
                style = MaterialTheme.typography.labelLarge,
                color = MaterialTheme.colorScheme.primary,
            )
        }
    }
    Text(
        formatBytes(file.bytes),
        style = MaterialTheme.typography.bodyMedium.tabular(),
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

@Composable
fun SectionTitle(text: String) = Text(
    text,
    Modifier.padding(start = 24.dp, end = 24.dp, top = 20.dp, bottom = 4.dp).semantics { heading() },
    style = MaterialTheme.typography.titleMedium,
    color = MaterialTheme.colorScheme.secondary,
)

@Composable
fun ScreenBar(title: String, subtitle: String?, onBack: () -> Unit) = Row(
    Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 8.dp),
    Arrangement.spacedBy(8.dp),
    Alignment.CenterVertically,
) {
    IconButton(onBack, Modifier.testTag("back")) {
        Icon(painterResource(R.drawable.ic_back), stringResource(R.string.back))
    }
    Column(Modifier.weight(1f)) {
        Text(title, Modifier.semantics { heading() }, style = MaterialTheme.typography.titleLarge)
        if (subtitle != null) {
            Text(
                subtitle,
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
