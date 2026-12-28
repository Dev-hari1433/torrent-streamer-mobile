package io.github.devhari1433.torrentstreamer.playback

import io.github.devhari1433.torrentstreamer.data.Settings
import io.github.devhari1433.torrentstreamer.engine.CacheMode
import io.github.devhari1433.torrentstreamer.engine.EngineEvent
import io.github.devhari1433.torrentstreamer.engine.EngineException
import io.github.devhari1433.torrentstreamer.engine.EngineState
import io.github.devhari1433.torrentstreamer.engine.ErrorCode
import io.github.devhari1433.torrentstreamer.engine.NetworkState
import io.github.devhari1433.torrentstreamer.engine.StreamInfo
import io.github.devhari1433.torrentstreamer.engine.Telemetry
import io.github.devhari1433.torrentstreamer.engine.TorrentEngine
import io.github.devhari1433.torrentstreamer.engine.TorrentFile
import io.github.devhari1433.torrentstreamer.engine.TorrentSource
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/**
 * Runs one stream from a magnet link to the end of the film. It joins the engine, the
 * player, the network and the memory policy, and holds no Android classes.
 *
 * All functions must be called on the thread of [scope], which is the main thread.
 */
class StreamController(
    private val engine: TorrentEngine,
    private val player: StreamPlayer,
    private val connection: StateFlow<Connection>,
    settings: Flow<Settings>,
    private val memory: MemorySource,
    private val scope: CoroutineScope,
    private val nowMs: () -> Long,
) : StreamPlayer.Listener {
    private val _state = MutableStateFlow(StreamState())
    val state: StateFlow<StreamState> = _state.asStateFlow()

    /** Engine telemetry, completed with the bitrate, which needs the duration. */
    private val _telemetry = MutableStateFlow<Telemetry?>(null)
    val telemetry: StateFlow<Telemetry?> = _telemetry.asStateFlow()

    private val allowedOnce = MutableStateFlow(false)
    private val waitForWifi = MutableStateFlow(false)
    private val network: StateFlow<NetworkState?> =
        combine(connection, settings, allowedOnce) { c, s, once -> c.toEngine(s, once) }
            .stateIn(scope, SharingStarted.Eagerly, null)

    private val pressure = PressurePolicy()
    private var source: TorrentSource? = null
    private var stream: StreamInfo? = null

    /** File and position to continue with once the torrent is open. */
    private var startAt: Pair<Int, Long>? = null
    private var session: Job? = null
    private var starting: Job? = null
    private var pauseTimer: Job? = null
    private var noticeTimer: Job? = null
    private var slowSinceMs: Long? = null

    private val playing get() = _state.value.stage as? Stage.Playing

    init {
        player.listener = this
        scope.launch { network.filterNotNull().collect(engine::setNetwork) }
        scope.launch {
            combine(network, waitForWifi) { net, wifi ->
                when {
                    net == null -> Waiting.NONE
                    !net.connected -> Waiting.CONNECTION
                    net.downloadsAllowed -> Waiting.NONE
                    wifi -> Waiting.WIFI
                    else -> Waiting.PERMISSION
                }
            }.collect { waiting -> _state.update { it.copy(waiting = waiting) } }
        }
        scope.launch {
            settings.map { it.uploadBytesPerSec }.distinctUntilChanged().collect(engine::setUploadLimit)
        }
        scope.launch { settings.map { it.fastSeek }.distinctUntilChanged().collect(engine::setFastSeek) }
        scope.launch { engine.state.collect(::onEngineState) }
        scope.launch { engine.telemetry.collect(::onTelemetry) }
        scope.launch {
            state.map { it.stage is Stage.Playing }.distinctUntilChanged().collectLatest { active ->
                while (active) {
                    checkMemory()
                    delay(MEMORY_POLL)
                }
            }
        }
    }

    // Requests from the user

    fun open(source: TorrentSource) = open(source, null)

    fun resume() {
        val point = _state.value.resume ?: return
        open(point.source, point.fileIndex to point.positionMs)
    }

    /** Starts again after a failure, at the same place. */
    fun retry() {
        open(source ?: return, startAt)
    }

    fun select(file: TorrentFile) {
        if (playing?.file == file) return
        launchStart(file, 0)
    }

    /** Shows the file list while the current file keeps its place. */
    fun chooseAnother() {
        val current = playing ?: return
        player.playWhenReady = false
        _state.update { it.copy(stage = Stage.Choosing(current.file)) }
    }

    fun cancelChoosing() {
        val current = (_state.value.stage as? Stage.Choosing)?.current ?: return stop()
        _state.update { it.copy(stage = Stage.Playing(current)) }
        onEngineState(engine.state.value)
    }

    fun allowMobileData() {
        allowedOnce.value = true
    }

    fun waitForWifi() {
        waitForWifi.value = true
    }

    /** Ends the stream. The engine cleans up in the background. */
    fun stop() {
        reset(Stage.Idle)
        source = null
        startAt = null
        scope.launch { engine.stop() }
    }

    fun onTrimMemory(level: Int) {
        if (_state.value.stage is Stage.Playing) applyPressure { onTrim(level, nowMs()) }
    }

    // Opening and starting

    private fun open(source: TorrentSource, at: Pair<Int, Long>?) {
        reset(Stage.Opening)
        _state.update { it.copy(resume = null) }
        this.source = source
        startAt = at
        allowedOnce.value = false
        waitForWifi.value = false
        session = scope.launch {
            engine.stop()
            // The engine is not started before traffic is allowed, as even the lookup uses data.
            engine.setNetwork(network.filterNotNull().first { it.connected && it.downloadsAllowed })
            guard { engine.open(source).collect(::onEvent) }
        }
    }

    private fun launchStart(file: TorrentFile, positionMs: Long, mode: CacheMode = CacheMode.AUTO) {
        starting?.cancel()
        starting = scope.launch { start(file, positionMs, mode) }
    }

    private suspend fun start(file: TorrentFile, positionMs: Long, mode: CacheMode) {
        player.clear()
        stream = null
        slowSinceMs = null
        startAt = file.index to positionMs
        _state.update { it.copy(stage = Stage.Playing(file), notice = null, lastSeekMs = null) }
        updatePauseTimer()
        guard {
            val info = selectWithRetry(file.index, mode)
            stream = info
            player.load(info, file.name, positionMs)
            onEngineState(engine.state.value)
            when {
                info.mode != CacheMode.DISK -> Unit
                mode == CacheMode.DISK -> show(Notice.MODE_CHANGED)
                memory.freeDiskBytes() < LOW_STORAGE_BYTES -> show(Notice.LOW_STORAGE)
                info.lengthBytes > LARGE_FILE_BYTES -> show(Notice.LARGE_ON_DISK)
            }
        }
    }

    private suspend fun selectWithRetry(index: Int, mode: CacheMode): StreamInfo = try {
        engine.select(index, memory.policy(mode))
    } catch (e: EngineException) {
        when (e.code) {
            ErrorCode.E_NO_MEMORY -> engine.select(index, memory.policy(CacheMode.DISK))
            ErrorCode.E_BIND -> engine.select(index, memory.policy(mode))
            else -> throw e
        }
    }

    private suspend fun guard(block: suspend () -> Unit) = try {
        block()
    } catch (e: EngineException) {
        fail(FailureReason.of(e.code))
    }

    private fun fail(reason: FailureReason, codec: String? = null) {
        val files = if (reason == FailureReason.NO_VIDEO) _state.value.metadata?.files.orEmpty() else emptyList()
        playing?.let { if (it.started) startAt = it.file.index to player.positionMs }
        reset(Stage.Failed(reason, codec, files))
        scope.launch { engine.stop() }
    }

    private fun reset(stage: Stage) {
        session?.cancel()
        starting?.cancel()
        pauseTimer?.cancel()
        noticeTimer?.cancel()
        slowSinceMs = null
        stream = null
        player.clear()
        _telemetry.value = null
        _state.update { it.copy(stage = stage, metadata = null, notice = null, lastSeekMs = null) }
    }

    // Reports from the engine

    private fun onEvent(event: EngineEvent) {
        when (event) {
            is EngineEvent.Metadata -> onMetadata(event)
            is EngineEvent.Failure -> fail(FailureReason.of(event.code))
            // The player got data that turned out to be wrong. The engine fetches it from others.
            is EngineEvent.Notice if event.code == BAD_DATA -> if (playing?.started == true) player.reload()
            is EngineEvent.Notice -> Notice.entries.find { it.name == event.code }?.let(::show)
        }
    }

    private fun onMetadata(metadata: EngineEvent.Metadata) {
        _state.update { it.copy(metadata = metadata) }
        val at = startAt
        val wanted = at?.first ?: metadata.suggestedFileIndex
        val file = metadata.files.find { it.index == wanted }
        when {
            // E_NO_VIDEO follows.
            metadata.suggestedFileIndex < 0 -> Unit
            file == null || (at == null && metadata.needsPicker) ->
                _state.update { it.copy(stage = Stage.Choosing(null)) }
            else -> launchStart(file, at?.second ?: 0)
        }
    }

    /** Starts playback once the engine has the first pieces. */
    private fun onEngineState(state: EngineState) {
        val stage = playing ?: return
        if (stage.started || stream == null) return
        if (state != EngineState.STREAMING && state != EngineState.SEEKING) return
        _state.update { it.copy(stage = stage.copy(started = true)) }
        player.playWhenReady = true
    }

    private fun onTelemetry(raw: Telemetry?) {
        val durationMs = player.durationMs
        val required = if (durationMs > 0) (raw?.fileBytes ?: 0) / 1e3 / durationMs else null
        val t = raw?.copy(requiredMBps = required)
        _telemetry.value = t
        if (t == null) return
        val missingMB = (t.fileBytes - t.playheadByte) / 1e6 - t.bufferedAheadMB
        val loadedToEnd = t.fileBytes > 0 && missingMB < 0.1 // the buffer is given in steps of 0.1 MB
        if (t.peersConnected > 0 || loadedToEnd) hide(Notice.NO_PEERS)
        val slow = required != null && playing?.started == true &&
            t.downMBps < required * 0.9 && t.bufferedAheadMB < required * SLOW_BUFFER_SECONDS && missingMB > 1
        val since = if (slow) slowSinceMs ?: nowMs() else null
        slowSinceMs = since
        when {
            since == null -> hide(Notice.SLOWER_THAN_BITRATE)
            nowMs() - since >= SLOW_AFTER_MS -> show(Notice.SLOWER_THAN_BITRATE)
        }
    }

    private fun show(notice: Notice) {
        if (_state.value.notice == notice) return
        noticeTimer?.cancel()
        _state.update { it.copy(notice = notice) }
        // These two stay until they are no longer true.
        if (notice == Notice.NO_PEERS || notice == Notice.SLOWER_THAN_BITRATE) return
        noticeTimer = scope.launch {
            delay(NOTICE_TIME)
            hide(notice)
        }
    }

    private fun hide(notice: Notice) = _state.update { if (it.notice == notice) it.copy(notice = null) else it }

    // Reports from the player

    override fun onPlayWhenReadyChanged(playWhenReady: Boolean) {
        val stage = playing
        if (playWhenReady && (stage == null || !stage.started)) {
            // Someone pressed play on a headset or in the notification too early.
            player.playWhenReady = false
            return
        }
        updatePauseTimer()
    }

    override fun onEndedChanged(ended: Boolean) {
        val stage = playing ?: return
        _state.update { it.copy(stage = stage.copy(ended = ended)) }
        updatePauseTimer()
    }

    override fun onSeekFinished(ms: Long) {
        if (playing?.started == true) _state.update { it.copy(lastSeekMs = ms) }
    }

    override fun onUnsupportedAudio() = show(Notice.UNSUPPORTED_AUDIO)

    override fun onFailed(reason: FailureReason, codec: String?) = fail(reason, codec)

    private fun updatePauseTimer() {
        pauseTimer?.cancel()
        if (player.playWhenReady && playing?.ended != true) return
        // A stream that never gets going must not run all night either.
        val limit = if (playing?.started == false) START_LIMIT else PAUSE_LIMIT
        pauseTimer = scope.launch {
            delay(limit)
            val source = source ?: return@launch
            val file = playing?.file ?: (_state.value.stage as? Stage.Choosing)?.current ?: return@launch
            val point = ResumePoint(source, file.index, player.positionMs, file.name)
            // reset() cancels this job, so nothing may suspend after it.
            stop()
            _state.update { it.copy(resume = point) }
        }
    }

    // Memory

    private fun checkMemory() {
        applyPressure { onReading(memory.read(), nowMs()) }
        val stage = playing ?: return
        if (pressure.persistent && stream?.mode == CacheMode.RAM) {
            val position = if (stage.started) player.positionMs else startAt?.second ?: 0
            launchStart(stage.file, position, CacheMode.DISK)
        }
    }

    private fun applyPressure(change: PressurePolicy.() -> Int) {
        val before = pressure.level
        val level = pressure.change()
        if (level != before) scope.launch { engine.setMemoryPressure(level) }
    }

    private companion object {
        const val BAD_DATA = "BAD_DATA"
        val MEMORY_POLL = 5.seconds
        val PAUSE_LIMIT = 10.minutes
        val START_LIMIT = 30.minutes
        val NOTICE_TIME = 8.seconds
        const val SLOW_AFTER_MS = 10_000L
        const val SLOW_BUFFER_SECONDS = 15
        const val LOW_STORAGE_BYTES = 500_000_000L
        const val LARGE_FILE_BYTES = 20L shl 30
    }
}
