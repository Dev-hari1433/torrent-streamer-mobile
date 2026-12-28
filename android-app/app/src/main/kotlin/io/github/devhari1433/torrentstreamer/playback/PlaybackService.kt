package io.github.devhari1433.torrentstreamer.playback

import android.app.PendingIntent
import android.content.Intent
import android.net.wifi.WifiManager
import android.os.Binder
import android.os.IBinder
import android.os.SystemClock
import androidx.annotation.OptIn
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSessionService
import io.github.devhari1433.torrentstreamer.App
import io.github.devhari1433.torrentstreamer.MainActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking

/**
 * Owns the player, the media session and the current stream, so that nothing depends on
 * an activity. Screens bind to it with [ACTION_BIND]. It is started while a stream is
 * open, and Media3 moves it to the foreground during playback.
 */
@OptIn(UnstableApi::class)
class PlaybackService : MediaSessionService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private lateinit var network: NetworkMonitor
    private lateinit var streamPlayer: ExoStreamPlayer
    private lateinit var session: MediaSession
    private lateinit var multicast: WifiManager.MulticastLock
    private lateinit var wifi: WifiManager.WifiLock
    private lateinit var controller: StreamController

    inner class LocalBinder : Binder() {
        val controller get() = this@PlaybackService.controller
        val player: Player get() = streamPlayer.exo
        val subtitleDelayMs get() = streamPlayer.subtitleDelayMs
        val setScrubbing: (Boolean) -> Unit = { streamPlayer.exo.isScrubbingModeEnabled = it }
    }

    override fun onCreate() {
        super.onCreate()
        val app = application as App
        network = NetworkMonitor(this)
        streamPlayer = ExoStreamPlayer(this) { app.engine.state.value.isStreaming }
        val openApp = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE,
        )
        session = MediaSession.Builder(this, streamPlayer.exo)
            .setSessionActivity(openApp)
            .setCallback(OnlySystemControllers)
            .build()
        // Without this Media3 waits for a MediaController before it shows a notification.
        addSession(session)
        setListener(object : Listener {
            // The stream became ready after the user had left the app. Android would soon
            // cut the sound off, so it waits for them.
            override fun onForegroundServiceStartNotAllowedException() = streamPlayer.exo.pause()
        })
        // Finding peers on the same Wi-Fi uses multicast, which Android filters out by default.
        val wifiManager = getSystemService(WifiManager::class.java)
        multicast = wifiManager.createMulticastLock("peers").apply { setReferenceCounted(false) }
        // Wi-Fi saves power by sleeping between packets, which costs speed. Media3 prevents that
        // only during playback, but the start buffer and a refill need it as well.
        @Suppress("DEPRECATION") // The new mode works only while the screen is on.
        wifi = wifiManager.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "stream")
            .apply { setReferenceCounted(false) }
        controller = StreamController(
            app.engine, streamPlayer, network.connection, app.settings.settings, DeviceMemory(this), scope,
            SystemClock::elapsedRealtime,
        )
        scope.launch {
            controller.state.map { it.stage !is Stage.Idle && it.stage !is Stage.Failed }
                .distinctUntilChanged().drop(1).collect(::onActiveChanged)
        }
    }

    private fun onActiveChanged(active: Boolean) {
        if (active) {
            // Only started services are told when the user swipes the app away.
            startService(Intent(this, PlaybackService::class.java))
            multicast.acquire()
            wifi.acquire()
        } else {
            multicast.release()
            wifi.release()
            stopSelf()
        }
    }

    override fun onBind(intent: Intent?): IBinder? =
        if (intent?.action == ACTION_BIND) LocalBinder() else super.onBind(intent)

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo) = session

    /** Media3 enters the foreground at playback. The start buffer needs it too, or Android freezes the app. */
    override fun onUpdateNotification(session: MediaSession, startInForegroundRequired: Boolean) {
        val stage = controller.state.value.stage
        val starting = stage is Stage.Playing && !stage.started
        super.onUpdateNotification(session, startInForegroundRequired || starting)
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        controller.onTrimMemory(level)
    }

    /** Media3 would keep playing. For this app, swiping it away ends everything. */
    override fun onTaskRemoved(rootIntent: Intent?) {
        pauseAllPlayersAndStopSelf()
        controller.stop()
        // Android may kill the process as soon as this returns.
        finishTeardown()
    }

    override fun onDestroy() {
        controller.stop()
        finishTeardown()
        scope.cancel()
        network.close()
        session.release()
        streamPlayer.release()
        super.onDestroy()
    }

    /** Waits for the engine, which needs a few milliseconds and never more than 3 seconds. */
    private fun finishTeardown() {
        runBlocking { (application as App).engine.stop() }
        if (multicast.isHeld) multicast.release()
        if (wifi.isHeld) wifi.release()
    }

    /**
     * Other apps could otherwise read the title. The system, headsets and watches may, but
     * not stop the player. Android 16 does that a moment after a notification goes away,
     * and would hit the next stream if the user has already opened one.
     */
    private object OnlySystemControllers : MediaSession.Callback {
        private val commands = MediaSession.ConnectionResult.DEFAULT_PLAYER_COMMANDS.buildUpon()
            .remove(Player.COMMAND_STOP).build()

        override fun onConnect(session: MediaSession, controller: MediaSession.ControllerInfo) =
            if (controller.isTrusted || session.isMediaNotificationController(controller)) {
                MediaSession.ConnectionResult.AcceptedResultBuilder(session)
                    .setAvailablePlayerCommands(commands).build()
            } else {
                MediaSession.ConnectionResult.reject()
            }
    }

    companion object {
        const val ACTION_BIND = "io.github.devhari1433.torrentstreamer.BIND"
    }
}
