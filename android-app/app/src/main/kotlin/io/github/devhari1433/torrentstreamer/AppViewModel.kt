package io.github.devhari1433.torrentstreamer

import android.app.Application
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.net.Uri
import android.os.IBinder
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import io.github.devhari1433.torrentstreamer.data.Settings
import io.github.devhari1433.torrentstreamer.engine.TorrentSource
import io.github.devhari1433.torrentstreamer.playback.PlaybackService
import io.github.devhari1433.torrentstreamer.ui.magnetFrom
import java.io.ByteArrayOutputStream
import java.io.IOException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Keeps the service bound across rotation, and passes links and files to it. */
class AppViewModel(private val app: Application) : AndroidViewModel(app) {
    val store = (app as App).settings
    val settings: StateFlow<Settings?> = store.settings.stateIn(viewModelScope, SharingStarted.Eagerly, null)

    private val _service = MutableStateFlow<PlaybackService.LocalBinder?>(null)
    val service: StateFlow<PlaybackService.LocalBinder?> = _service.asStateFlow()

    /** True after input that is not a magnet link or a torrent file. */
    private val _badInput = MutableStateFlow(false)
    val badInput: StateFlow<Boolean> = _badInput.asStateFlow()

    private val connection = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, binder: IBinder) {
            _service.value = binder as PlaybackService.LocalBinder
        }

        override fun onServiceDisconnected(name: ComponentName) {
            _service.value = null
        }
    }

    init {
        val intent = Intent(app, PlaybackService::class.java).setAction(PlaybackService.ACTION_BIND)
        app.bindService(intent, connection, Context.BIND_AUTO_CREATE)
    }

    override fun onCleared() = app.unbindService(connection)

    /** Ends the stream and empties the cache. */
    fun stop() = service.value?.controller?.stop()

    fun openText(text: String) {
        val magnet = magnetFrom(text)
        _badInput.value = magnet == null
        if (magnet != null) viewModelScope.launch { open(TorrentSource.Magnet(magnet)) }
    }

    fun openFile(uri: Uri) = viewModelScope.launch {
        val bytes = withContext(Dispatchers.IO) { read(uri) }
        // Bencoded dictionaries start with a "d". The engine checks the rest.
        _badInput.value = bytes == null || bytes.firstOrNull() != 'd'.code.toByte()
        if (bytes != null && !_badInput.value) open(TorrentSource.File(bytes))
    }

    fun clearBadInput() {
        _badInput.value = false
    }

    /** Waits for the service, and for the user to accept the first-run notice. */
    private suspend fun open(source: TorrentSource) {
        settings.filterNotNull().first { it.noticeAccepted }
        service.filterNotNull().first().controller.open(source)
    }

    private fun read(uri: Uri): ByteArray? = try {
        app.contentResolver.openInputStream(uri)?.use { input ->
            val out = ByteArrayOutputStream()
            val buffer = ByteArray(64 * 1024)
            while (out.size() <= MAX_TORRENT_BYTES) {
                val n = input.read(buffer)
                if (n < 0) return out.toByteArray()
                out.write(buffer, 0, n)
            }
            null
        }
    } catch (_: IOException) {
        null
    } catch (_: SecurityException) {
        null
    }

    private companion object {
        /** The limit of the engine. */
        const val MAX_TORRENT_BYTES = 24 shl 20
    }
}
