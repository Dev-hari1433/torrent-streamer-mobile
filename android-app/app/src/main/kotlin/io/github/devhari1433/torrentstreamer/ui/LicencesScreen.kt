package io.github.devhari1433.torrentstreamer.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import io.github.devhari1433.torrentstreamer.R
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/** Written by scripts/licences.py. Components with the same text share it. */
@Serializable
class Licences(val components: List<Component>, val texts: List<String>) {
    @Serializable
    class Component(
        val name: String, val version: String, val licence: String, val source: String, val texts: List<Int>,
    )
}

/** What the GPL and the other licences ask for: who wrote what, on which terms, and the source. */
@Composable
fun LicencesScreen(onBack: () -> Unit) {
    val assets = LocalContext.current.assets
    val licences by produceState<Licences?>(null) {
        value = withContext(Dispatchers.IO) {
            Json.decodeFromString<Licences>(assets.open("licences.json").use { it.readBytes().decodeToString() })
        }
    }
    var shown by rememberSaveable { mutableStateOf<Int?>(null) }
    val list = licences
    val component = shown?.let { list?.components?.getOrNull(it) }
    BackHandler { if (shown != null) shown = null else onBack() }
    Column(Modifier.fillMaxSize().safeDrawingPadding()) {
        if (component == null) {
            ScreenBar(stringResource(R.string.licences_title), null, onBack)
            if (list != null) ComponentList(list) { shown = it }
        } else {
            ScreenBar(component.name, component.licence) { shown = null }
            // By paragraph, as one text of 35 KB takes a moment to lay out.
            val paragraphs = component.texts.flatMap { list!!.texts[it].split("\n\n") }
            SelectionContainer {
                LazyColumn(Modifier.fillMaxSize().padding(horizontal = 24.dp).testTag("licence")) {
                    item {
                        Text(component.source, Modifier.padding(bottom = 16.dp), style = MaterialTheme.typography.bodyMedium)
                    }
                    items(paragraphs) {
                        Text(it, Modifier.padding(bottom = 12.dp), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
    }
}

@Composable
private fun ComponentList(list: Licences, onShow: (Int) -> Unit) = LazyColumn(Modifier.fillMaxSize().testTag("licences")) {
    item {
        Column(Modifier.padding(horizontal = 24.dp, vertical = 8.dp)) {
            for (text in listOf(R.string.licences_app, R.string.licences_offer, R.string.licences_warranty)) {
                Text(
                    stringResource(text), Modifier.padding(bottom = 12.dp),
                    style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        HorizontalDivider()
    }
    items(list.components.size) { i ->
        val c = list.components[i]
        Column(
            Modifier.fillMaxWidth().clickable(role = Role.Button) { onShow(i) }.padding(horizontal = 24.dp, vertical = 12.dp),
        ) {
            Text(c.name, style = MaterialTheme.typography.titleMedium)
            Text(
                listOf(c.version, c.licence).filter(String::isNotEmpty).joinToString(" · "),
                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}
