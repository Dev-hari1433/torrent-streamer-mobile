package io.github.devhari1433.torrentstreamer.playback

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import io.github.devhari1433.torrentstreamer.data.DEFAULT_UPLOAD
import io.github.devhari1433.torrentstreamer.data.Settings
import io.github.devhari1433.torrentstreamer.engine.NetworkState
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

/** The default network. [generation] changes whenever another network takes its place. */
data class Connection(
    val connected: Boolean = false,
    val cellular: Boolean = false,
    val metered: Boolean = false,
    val interfaceName: String = "",
    val generation: Long = 0,
) {
    /** True if traffic may cost money, so the user has to agree first. */
    val costly get() = cellular || metered
}

fun Connection.toEngine(settings: Settings, allowedOnce: Boolean) = NetworkState(
    connected = connected,
    metered = costly,
    downloadsAllowed = !costly || settings.mobileData || allowedOnce,
    interfaceName = interfaceName,
    generation = generation,
)

/** The presets above the default are for networks without a data limit. */
fun uploadLimit(settings: Settings, connection: Connection): Long =
    if (connection.costly) minOf(settings.uploadBytesPerSec, DEFAULT_UPLOAD)
    else settings.uploadBytesPerSec

/** Combines the callbacks of the platform into one [Connection]. */
class ConnectionTracker {
    private var network: Any? = null
    private var isNew = false
    private val _connection = MutableStateFlow(Connection())
    val connection: StateFlow<Connection> = _connection.asStateFlow()

    fun available(id: Any) {
        if (id == network) return
        network = id
        isNew = true
        // The capabilities follow at once. Until then nothing may be downloaded.
        _connection.update { Connection(generation = it.generation) }
    }

    fun capabilities(cellular: Boolean, metered: Boolean) = _connection.update {
        // The engine drops its sockets when it sees a new generation of a working network.
        val generation = if (isNew) it.generation + 1 else it.generation
        isNew = false
        it.copy(connected = true, cellular = cellular, metered = metered, generation = generation)
    }

    fun link(interfaceName: String) = _connection.update { it.copy(interfaceName = interfaceName) }

    fun lost() {
        network = null
        _connection.update { Connection(generation = it.generation) }
    }
}

class NetworkMonitor(context: Context) : AutoCloseable {
    private val manager = context.getSystemService(ConnectivityManager::class.java)
    private val tracker = ConnectionTracker()
    val connection get() = tracker.connection

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = tracker.available(network)

        override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) = tracker.capabilities(
            cellular = caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR),
            metered = !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED),
        )

        override fun onLinkPropertiesChanged(network: Network, link: LinkProperties) =
            tracker.link(link.interfaceName.orEmpty())

        override fun onLost(network: Network) = tracker.lost()
    }

    init {
        manager.registerDefaultNetworkCallback(callback)
    }

    override fun close() = manager.unregisterNetworkCallback(callback)
}
