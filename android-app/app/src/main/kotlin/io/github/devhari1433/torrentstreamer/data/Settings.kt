package io.github.devhari1433.torrentstreamer.data

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.emptyPreferences
import androidx.datastore.preferences.core.floatPreferencesKey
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
    /** Zero means no limit. */
    val uploadBytesPerSec: Long = DEFAULT_UPLOAD,
    val uploadOnMobileData: Boolean = true,
    /** Plays data after a jump before all of its piece has been checked. */
    val fastSeek: Boolean = true,
    val transport: Transport = Transport.AUTO,
    /** The size of subtitles, where 1 is the size that Android suggests. */
    val subtitleScale: Float = 1f,
    val trackers: List<String> = DEFAULT_TRACKERS,
)

/** How to connect to sharers. Some routers and providers slow down uTP. The names go to the engine. */
enum class Transport { AUTO, TCP, UTP }

const val DEFAULT_UPLOAD = 4096L * 1024
const val UNLIMITED = 0L

/**
 * Sharers send more to those who give something back, so a small limit makes films start
 * later. The last entry is no limit.
 */
val UPLOAD_PRESETS = listOf(256L, 512L, 1024L, 2048L, 4096L, 8192L).map { it * 1024 } + UNLIMITED

const val MAX_TRACKERS = 20

/**
 * From https://ngosang.github.io/trackerslist/trackers_best.txt on 28 December 2026. Some
 * networks block UDP and some block plain HTTP, so there are trackers of each kind.
 */
val DEFAULT_TRACKERS = listOf(
    "udp://tracker.opentrackr.org:1337/announce",
    "http://tracker.opentrackr.org:1337/announce",
    "udp://open.stealth.si:80/announce",
    "udp://tracker.torrent.eu.org:451/announce",
    "udp://open.demonii.com:1337/announce",
    "udp://open.tracker.cl:1337/announce",
    "udp://tracker.qu.ax:6969/announce",
    "udp://tracker.theoks.net:6969/announce",
    "udp://tracker.dler.org:6969/announce",
    "udp://explodie.org:6969/announce",
    "udp://tracker-udp.gbitt.info:80/announce",
    "udp://tracker.bittor.pw:1337/announce",
    "http://tracker2.dler.org:80/announce",
    "http://open.tracker.cl:1337/announce",
    "https://tracker.aburaya.live:443/announce",
    "https://track3r.site:443/announce",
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

/** Reads the stored choice. Those who switched uTP off in version 1.0 keep TCP. */
internal fun transportOf(stored: String?, utp: Boolean?): Transport =
    Transport.entries.find { it.name == stored } ?: if (utp == false) Transport.TCP else Transport.AUTO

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
            uploadOnMobileData = p[UPLOAD_MOBILE] ?: true,
            fastSeek = p[FAST_SEEK] ?: true,
            transport = transportOf(p[TRANSPORT], p[UTP]),
            subtitleScale = p[SUBTITLE_SCALE] ?: 1f,
            trackers = p[TRACKERS]?.lines()?.filter(String::isNotEmpty) ?: DEFAULT_TRACKERS,
        )
    }

    suspend fun acceptNotice() { store.edit { it[NOTICE] = true } }
    suspend fun setMobileData(on: Boolean) { store.edit { it[MOBILE] = on } }
    suspend fun setUpload(bytesPerSec: Long) { store.edit { it[UPLOAD] = bytesPerSec } }
    suspend fun setUploadOnMobileData(on: Boolean) { store.edit { it[UPLOAD_MOBILE] = on } }
    suspend fun setFastSeek(on: Boolean) { store.edit { it[FAST_SEEK] = on } }
    suspend fun setTransport(choice: Transport) { store.edit { it[TRANSPORT] = choice.name } }
    suspend fun setSubtitleScale(scale: Float) { store.edit { it[SUBTITLE_SCALE] = scale } }
    suspend fun setTrackers(list: List<String>) { store.edit { it[TRACKERS] = list.joinToString("\n") } }
    suspend fun resetTrackers() { store.edit { it -= TRACKERS } }

    private companion object {
        val NOTICE = booleanPreferencesKey("notice_accepted")
        val MOBILE = booleanPreferencesKey("mobile_data")
        val UPLOAD = longPreferencesKey("upload_bytes_per_sec")
        val UPLOAD_MOBILE = booleanPreferencesKey("upload_on_mobile_data")
        /** Version 1.0 had only this. */
        val UTP = booleanPreferencesKey("utp")
        val TRANSPORT = stringPreferencesKey("transport")
        val FAST_SEEK = booleanPreferencesKey("fast_seek")
        val SUBTITLE_SCALE = floatPreferencesKey("subtitle_scale")
        val TRACKERS = stringPreferencesKey("trackers")
    }
}
