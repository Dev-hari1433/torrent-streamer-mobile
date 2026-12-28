package io.github.devhari1433.torrentstreamer.data

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.emptyPreferences
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import java.io.IOException
import java.net.URI
import java.net.URISyntaxException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.catch
import kotlinx.coroutines.flow.map

data class Settings(
    val noticeAccepted: Boolean = false,
    val mobileData: Boolean = false,
    val uploadBytesPerSec: Long = DEFAULT_UPLOAD,
    val trackers: List<String> = DEFAULT_TRACKERS,
)

const val DEFAULT_UPLOAD = 256L * 1024

/** Limits above the default apply on Wi-Fi only. */
val UPLOAD_PRESETS = listOf(64L, 128L, 256L, 512L, 1024L, 2048L).map { it * 1024 }

const val MAX_TRACKERS = 20

/** From https://ngosang.github.io/trackerslist/trackers_best.txt on 27 December 2026. */
val DEFAULT_TRACKERS = listOf(
    "http://tracker.opentrackr.org:1337/announce",
    "udp://open.stealth.si:80/announce",
    "udp://tracker.torrent.eu.org:451/announce",
    "udp://open.demonii.com:1337/announce",
    "udp://open.tracker.cl:1337/announce",
    "udp://tracker.qu.ax:6969/announce",
    "udp://tracker.theoks.net:6969/announce",
    "udp://tracker.dler.org:6969/announce",
    "udp://explodie.org:6969/announce",
)

/** Splits an edited list into usable trackers and lines that are not. */
fun parseTrackers(text: String): Pair<List<String>, List<String>> {
    val lines = text.lines().map(String::trim).filter(String::isNotEmpty).distinct()
    val (good, bad) = lines.partition { line ->
        try {
            val uri = URI(line)
            uri.scheme in listOf("udp", "http", "https") && !uri.host.isNullOrEmpty()
        } catch (_: URISyntaxException) {
            false
        }
    }
    return good.take(MAX_TRACKERS) to bad + good.drop(MAX_TRACKERS)
}

private val Context.dataStore: DataStore<Preferences> by preferencesDataStore(
    "settings",
    // Defaults are better than an app that cannot start.
    corruptionHandler = ReplaceFileCorruptionHandler { emptyPreferences() },
)

/** The only data that the app keeps. */
class SettingsStore(context: Context) {
    private val store = context.applicationContext.dataStore

    val settings: Flow<Settings> = store.data.catch { if (it is IOException) emit(emptyPreferences()) else throw it }.map { p ->
        Settings(
            noticeAccepted = p[NOTICE] ?: false,
            mobileData = p[MOBILE] ?: false,
            uploadBytesPerSec = p[UPLOAD] ?: DEFAULT_UPLOAD,
            trackers = p[TRACKERS]?.lines()?.filter(String::isNotEmpty) ?: DEFAULT_TRACKERS,
        )
    }

    suspend fun acceptNotice() { store.edit { it[NOTICE] = true } }
    suspend fun setMobileData(on: Boolean) { store.edit { it[MOBILE] = on } }
    suspend fun setUpload(bytesPerSec: Long) { store.edit { it[UPLOAD] = bytesPerSec } }
    suspend fun setTrackers(list: List<String>) { store.edit { it[TRACKERS] = list.joinToString("\n") } }
    suspend fun resetTrackers() { store.edit { it -= TRACKERS } }

    private companion object {
        val NOTICE = booleanPreferencesKey("notice_accepted")
        val MOBILE = booleanPreferencesKey("mobile_data")
        val UPLOAD = longPreferencesKey("upload_bytes_per_sec")
        val TRACKERS = stringPreferencesKey("trackers")
    }
}
