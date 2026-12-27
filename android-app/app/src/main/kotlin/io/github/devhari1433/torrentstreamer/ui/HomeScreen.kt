package io.github.devhari1433.torrentstreamer.ui

import android.content.ClipboardManager
import android.content.Context
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.devhari1433.torrentstreamer.AppViewModel
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.playback.ResumePoint

@Composable
fun HomeScreen(model: AppViewModel, resume: ResumePoint?, onResume: () -> Unit, onSettings: () -> Unit) {
    val context = LocalContext.current
    val badInput by model.badInput.collectAsStateWithLifecycle()
    var link by rememberSaveable { mutableStateOf("") }
    var emptyClipboard by rememberSaveable { mutableStateOf(false) }
    // Providers give .torrent files many different types, so all files are offered.
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) model.openFile(uri)
    }

    Box(Modifier.fillMaxSize().safeDrawingPadding(), Alignment.TopCenter) {
        Column(
            Modifier.widthIn(max = 560.dp).verticalScroll(rememberScrollState())
                .padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
            Arrangement.spacedBy(16.dp),
        ) {
            Row(Modifier.fillMaxWidth(), Arrangement.End) {
                IconButton(onSettings, Modifier.testTag("settings")) {
                    Icon(painterResource(R.drawable.ic_settings), stringResource(R.string.settings))
                }
            }
            Text(
                stringResource(R.string.home_title),
                Modifier.semantics { heading() },
                style = MaterialTheme.typography.headlineMedium,
            )
            Text(
                stringResource(R.string.home_subtitle),
                style = MaterialTheme.typography.bodyLarge,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (resume != null) ResumeCard(resume, onResume)

            val error = when {
                emptyClipboard -> R.string.clipboard_empty
                badInput -> R.string.bad_input
                else -> null
            }
            OutlinedTextField(
                value = link,
                onValueChange = {
                    link = it
                    emptyClipboard = false
                    model.clearBadInput()
                },
                modifier = Modifier.fillMaxWidth().testTag("magnet"),
                label = { Text(stringResource(R.string.magnet_label)) },
                placeholder = { Text("magnet:?xt=urn:btih:") },
                isError = error != null,
                supportingText = error?.let { { Text(stringResource(it)) } },
                maxLines = 3,
                keyboardOptions = KeyboardOptions(
                    autoCorrectEnabled = false,
                    keyboardType = KeyboardType.Uri,
                    imeAction = ImeAction.Go,
                ),
                keyboardActions = KeyboardActions(onGo = { model.openText(link) }),
            )
            if (link.isBlank()) {
                Button(
                    onClick = {
                        val text = clipboardText(context)
                        val magnet = text?.let(::magnetFrom)
                        emptyClipboard = magnet == null
                        if (magnet != null) {
                            link = magnet
                            model.openText(magnet)
                        }
                    },
                    modifier = Modifier.fillMaxWidth().testTag("paste"),
                ) { Text(stringResource(R.string.paste)) }
            } else {
                Button({ model.openText(link) }, Modifier.fillMaxWidth().testTag("play")) {
                    Text(stringResource(R.string.magnet_play))
                }
            }
            OutlinedButton({ picker.launch(arrayOf("*/*")) }, Modifier.fillMaxWidth().testTag("file")) {
                Text(stringResource(R.string.open_file))
            }
        }
    }
}

@Composable
private fun ResumeCard(point: ResumePoint, onResume: () -> Unit) = Card(
    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
) {
    Row(Modifier.fillMaxWidth().padding(16.dp), Arrangement.spacedBy(16.dp), Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(stringResource(R.string.resume_title), style = MaterialTheme.typography.titleMedium)
            Text(
                stringResource(R.string.resume_text, point.title, formatTime(point.positionMs)),
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Button(onResume) { Text(stringResource(R.string.resume_button)) }
    }
}

private fun clipboardText(context: Context): String? {
    val clip = context.getSystemService(ClipboardManager::class.java).primaryClip ?: return null
    return if (clip.itemCount > 0) clip.getItemAt(0).coerceToText(context)?.toString() else null
}
