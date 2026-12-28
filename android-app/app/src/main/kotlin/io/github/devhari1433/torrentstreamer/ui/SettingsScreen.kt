package io.github.devhari1433.torrentstreamer.ui

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Switch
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.devhari1433.torrentstreamer.AppViewModel
import io.github.devhari1433.torrentstreamer.BuildConfig
import io.github.devhari1433.torrentstreamer.R
import io.github.devhari1433.torrentstreamer.data.DEFAULT_TRACKERS
import io.github.devhari1433.torrentstreamer.data.MAX_TRACKERS
import io.github.devhari1433.torrentstreamer.data.Settings
import io.github.devhari1433.torrentstreamer.data.Transport
import io.github.devhari1433.torrentstreamer.data.UNLIMITED
import io.github.devhari1433.torrentstreamer.data.UPLOAD_PRESETS
import io.github.devhari1433.torrentstreamer.data.parseTrackers
import kotlinx.coroutines.launch

@Composable
fun SettingsScreen(model: AppViewModel, onBack: () -> Unit) {
    val settings = model.settings.collectAsStateWithLifecycle().value ?: return
    val scope = rememberCoroutineScope()
    var licences by rememberSaveable { mutableStateOf(false) }
    if (licences) return LicencesScreen { licences = false }
    Column(Modifier.fillMaxSize().safeDrawingPadding()) {
        ScreenBar(stringResource(R.string.settings), null, onBack)
        Column(Modifier.verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Toggle(settings.fastSeek, R.string.fast_seek_title, R.string.fast_seek_text, "fast-seek") {
                scope.launch { model.store.setFastSeek(it) }
            }
            Toggle(settings.mobileData, R.string.mobile_setting, R.string.mobile_setting_text, "mobile") {
                scope.launch { model.store.setMobileData(it) }
            }
            Upload(settings.uploadBytesPerSec) { scope.launch { model.store.setUpload(it) } }
            Toggle(settings.uploadOnMobileData, R.string.upload_mobile, R.string.upload_mobile_text, "upload-mobile") {
                scope.launch { model.store.setUploadOnMobileData(it) }
            }
            TransportChoice(settings.transport) { scope.launch { model.store.setTransport(it) } }
            Trackers(
                settings,
                onSave = { scope.launch { model.store.setTrackers(it) } },
                onReset = { scope.launch { model.store.resetTrackers() } },
            )
            SectionTitle(stringResource(R.string.about_title))
            Hint(stringResource(R.string.about_text, BuildConfig.VERSION_NAME))
            TextButton({ licences = true }, Modifier.padding(horizontal = 12.dp).testTag("open-licences")) {
                Text(stringResource(R.string.licences_title))
            }
        }
    }
}

@Composable
private fun Toggle(
    on: Boolean,
    @StringRes title: Int,
    @StringRes text: Int,
    tag: String,
    onChange: (Boolean) -> Unit,
) = Row(
    Modifier.fillMaxWidth().toggleable(on, role = Role.Switch, onValueChange = onChange)
        .padding(horizontal = 24.dp, vertical = 12.dp).testTag(tag),
    Arrangement.spacedBy(16.dp),
    Alignment.CenterVertically,
) {
    Column(Modifier.weight(1f)) {
        Text(stringResource(title), style = MaterialTheme.typography.titleMedium)
        Text(
            stringResource(text),
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
    Switch(on, onCheckedChange = null)
}

@Composable
private fun Upload(current: Long, onChange: (Long) -> Unit) {
    SectionTitle(stringResource(R.string.upload_title))
    Hint(stringResource(R.string.upload_text))
    FlowRow(Modifier.fillMaxWidth().selectableGroup().padding(horizontal = 12.dp), maxItemsInEachRow = 2) {
        for (limit in UPLOAD_PRESETS) {
            Row(
                Modifier.weight(1f).heightIn(min = 48.dp)
                    .selectable(limit == current, role = Role.RadioButton) { onChange(limit) }
                    .padding(horizontal = 12.dp),
                Arrangement.spacedBy(12.dp),
                Alignment.CenterVertically,
            ) {
                RadioButton(limit == current, onClick = null)
                val kb = (limit / 1024).toInt()
                Text(
                    when {
                        limit == UNLIMITED -> stringResource(R.string.upload_unlimited)
                        kb < 1024 -> stringResource(R.string.upload_kb, kb)
                        else -> stringResource(R.string.upload_mb, kb / 1024)
                    },
                )
            }
        }
    }
}

@Composable
private fun TransportChoice(current: Transport, onChange: (Transport) -> Unit) {
    SectionTitle(stringResource(R.string.transport_title))
    Hint(stringResource(R.string.transport_text))
    Column(Modifier.fillMaxWidth().selectableGroup().padding(horizontal = 12.dp)) {
        for (choice in Transport.entries) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 48.dp)
                    .selectable(choice == current, role = Role.RadioButton) { onChange(choice) }
                    .padding(horizontal = 12.dp),
                Arrangement.spacedBy(12.dp),
                Alignment.CenterVertically,
            ) {
                RadioButton(choice == current, onClick = null)
                Text(
                    stringResource(
                        when (choice) {
                            Transport.AUTO -> R.string.transport_auto
                            Transport.TCP -> R.string.transport_tcp
                            Transport.UTP -> R.string.transport_utp
                        },
                    ),
                )
            }
        }
    }
}

@Composable
private fun Trackers(settings: Settings, onSave: (List<String>) -> Unit, onReset: () -> Unit) {
    var text by rememberSaveable { mutableStateOf(settings.trackers.joinToString("\n")) }
    var saved by rememberSaveable { mutableStateOf(false) }
    val (good, bad) = parseTrackers(text)
    SectionTitle(stringResource(R.string.trackers_title))
    Hint(stringResource(R.string.trackers_text))
    val problem = when {
        bad.isEmpty() -> null
        good.size == MAX_TRACKERS -> stringResource(R.string.trackers_too_many)
        else -> stringResource(R.string.trackers_bad, bad.first())
    }
    OutlinedTextField(
        value = text,
        onValueChange = {
            text = it
            saved = false
        },
        modifier = Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 8.dp),
        label = { Text(stringResource(R.string.trackers_label)) },
        textStyle = MaterialTheme.typography.bodyMedium,
        isError = problem != null,
        supportingText = problem?.let { { Text(it) } },
        minLines = 4,
        maxLines = 12,
        keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Uri),
    )
    Row(Modifier.padding(horizontal = 24.dp), Arrangement.spacedBy(8.dp)) {
        Button(
            onClick = {
                onSave(good)
                saved = true
            },
            enabled = problem == null && good != settings.trackers,
        ) { Text(stringResource(if (saved) R.string.trackers_saved else R.string.trackers_save)) }
        TextButton(
            onClick = {
                onReset()
                text = DEFAULT_TRACKERS.joinToString("\n")
                saved = true
            },
        ) { Text(stringResource(R.string.trackers_reset)) }
    }
}

@Composable
private fun Hint(text: String) = Text(
    text,
    Modifier.padding(horizontal = 24.dp, vertical = 4.dp),
    style = MaterialTheme.typography.bodyMedium,
    color = MaterialTheme.colorScheme.onSurfaceVariant,
)
