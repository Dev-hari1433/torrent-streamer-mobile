package io.github.devhari1433.torrentstreamer.e2e

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.PointF
import android.graphics.Rect
import android.media.AudioManager
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Bundle
import android.os.SystemClock
import android.util.Log
import android.view.InputDevice
import android.view.MotionEvent
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.By
import androidx.test.uiautomator.BySelector
import androidx.test.uiautomator.Configurator
import androidx.test.uiautomator.StaleObjectException
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.UiObject2
import androidx.test.uiautomator.Until
import java.io.File
import kotlin.math.abs
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.FixMethodOrder
import org.junit.Test
import org.junit.runner.RunWith
import org.junit.runners.MethodSorters

private const val APP = "io.github.devhari1433.torrentstreamer"

/**
 * Streams generated videos from a sharer on the host through the installed app. The
 * magnet links come as arguments from scripts/smoke-emulator.sh.
 */
@RunWith(AndroidJUnit4::class)
@FixMethodOrder(MethodSorters.NAME_ASCENDING)
class StreamingTest {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val device = UiDevice.getInstance(instrumentation)
    private val arguments: Bundle = InstrumentationRegistry.getArguments()
    private val shots = File(instrumentation.targetContext.getExternalFilesDir(null), "shots").apply { mkdirs() }

    @Before
    fun start() {
        // The position on the screen changes all the time, so it is never idle.
        Configurator.getInstance().waitForIdleTimeout = 300
        device.wakeUp()
        shell("am force-stop $APP")
    }

    @After
    fun finish() {
        // After a failure a finger may still be down, and no touch would work in the next test.
        held?.up()
        shot("end-${SystemClock.uptimeMillis()}")
        device.setOrientationNatural()
        device.unfreezeRotation()
        shell("svc wifi enable")
        shell("am force-stop $APP")
    }

    @Test
    fun a_firstRunAndSettings() {
        launch()
        shot("notice")
        tap(By.res("accept"))
        find(By.res("paste"))
        shot("home")
        tap(By.res("settings"))
        find(By.text("Upload limit"))
        shot("settings")
        scrollTo(By.res("open-licences"))
        shot("settings-end")
        tap(By.res("open-licences"))
        find(By.textContains("GNU General Public License"))
        shot("licences")
        tap(By.textStartsWith("Jellyfin FFmpeg"))
        find(By.textContains("GNU GENERAL PUBLIC LICENSE"))
        shot("licence-text")
        repeat(2) { tap(By.res("back")) }
        find(By.text("Upload limit"))
        tap(By.res("back"))
        // Not a magnet link.
        view("magnet:?dn=nothing")
        find(By.textContains("That is not a magnet link"))
    }

    /** Every sound format that needs FFmpeg, subtitles, seeking, rotation and background play. */
    @Test
    fun b_film() {
        view(argument("film"))
        awaitPlaying()
        shot("film")
        assertPictureMoves()

        for (track in listOf("Track-EAC3", "Track-DTS", "Track-TrueHD", "Track-AC3")) {
            track(By.textContains(track))
            assertAdvances("sound track $track")
        }
        // Choosing this one would hang the player.
        press("Audio and subtitles")
        val stereo = find(By.textStartsWith("Track-Stereo-TrueHD")).text
        assertTrue(stereo, stereo.endsWith("(not supported)"))
        device.pressBack()

        track(By.textContains("Film.en.srt"))
        assertAdvances("external subtitles")
        Thread.sleep(2_000)
        shot("subtitles")
        press("Audio and subtitles")
        tap(By.text("Large"))
        // On a phone on its side this is below the edge of the screen.
        val x = find(By.text("Large")).visibleCenter.x
        device.swipe(x, device.displayHeight * 4 / 5, x, device.displayHeight / 4, 20)
        repeat(2) { tap(By.desc("2 seconds later")) }
        find(By.text("4 s later"))
        shot("tracks")
        device.pressBack()
        assertAdvances("moved subtitles")
        Thread.sleep(2_000)
        shot("subtitles-moved")

        // Out of the buffer in both directions.
        seek(0.8)
        awaitPosition(185_000L..220_000L)
        shot("seek-end")
        seek(0.1)
        awaitPosition(18_000L..60_000L)

        menu("Speed", By.text("1.5×"))
        menu("Speed", By.text("1×"))
        menu("Picture size", By.text("Fill and crop"))

        freshControls()
        onControls { device.findObject(By.res("swarm"))?.click() }
        find(By.text("Video needs"))
        find(By.text("RAM"))
        find(By.text("Active fast peers"))
        assertTrue("the jumps were not timed", !device.hasObject(By.text("None yet")))
        shot("stats")
        // For the log, to judge the numbers over time.
        repeat(5) {
            Log.i("StreamingTest", device.findObjects(By.clazz("android.widget.TextView")).joinToString(transform = ::textOf))
            Thread.sleep(2_000)
        }
        scrollTo(By.text("Pieces"))
        repeat(2) { scrollDown() }
        shot("stats-map")
        device.pressBack()

        val before = position()
        device.setOrientationNatural()
        assertAdvances("rotation to portrait")
        shot("portrait")
        device.setOrientationLeft()
        assertAdvances("rotation to landscape")
        assertTrue("rotation restarted the film", position() >= before)

        device.pressHome()
        Thread.sleep(6_000)
        assertTrue("not playing in the small window", isPlaying())
        assertTrue("no small window", isSmall())
        shot("small-window")
        view(null)
        await("the small window did not grow", 10_000) { !isSmall() }
        assertTrue("background play restarted the film", position() >= before + 5_000)
        assertPictureMoves()

        press("Pause")
        device.wait(Until.hasObject(By.desc("Play")), 5_000)
        assertTrue("still playing after pause", !isPlaying())
        press("Stop")
        find(By.res("paste"))
    }

    /** HEVC with the index at the end of the file, and both kinds of Dolby Vision. */
    @Test
    fun c_season() {
        view(argument("show"))
        find(By.text("Season 1"))
        shot("picker")
        tap(By.text("Show.S01E01.mp4"))
        awaitPlaying()
        assertPictureMoves()

        // The end offers the next episode.
        seek(0.98)
        find(By.res("next"))
        shot("next-episode")
        tap(By.text("Play now"))
        awaitPlaying()
        onControls { device.findObject(By.text("Show.S01E02")) }

        chooseFile("Show.S02E01.Profile7.mp4")
        awaitPlaying()
        assertPictureMoves()
        shot("profile7")

        chooseFile("Show.S02E02.Profile5.mp4")
        find(By.textContains("Dolby Vision profile 5"))
        shot("profile5")
        tap(By.res("close"))
        find(By.res("paste"))
    }

    /** A change to mobile data asks first, then the same stream goes on. */
    @Test
    fun d_mobileData() {
        wifi(false)
        view(argument("film"))
        find(By.text("Allow mobile data for this stream?"))
        shot("mobile-data")
        tap(By.text("Wait for Wi-Fi"))
        find(By.text("Waiting for Wi-Fi."))
        wifi(true)
        awaitPlaying()

        // The answer was for that stream only.
        view(argument("film"))
        Thread.sleep(1_000)
        awaitPlaying()
        wifi(false)
        tap(By.text("Allow"), 30_000)
        // Behind the 64 MiB buffer, so this needs the mobile connection.
        seek(0.8)
        awaitPosition(185_000L..220_000L)

        // Once it is always allowed, the film goes on from one network to the other and back.
        view(argument("film"))
        tap(By.text("Always allow"), 30_000)
        awaitPlaying()
        for ((on, place, range) in listOf(Triple(true, 0.4, 85_000L..125_000L), Triple(false, 0.8, 185_000L..220_000L))) {
            wifi(on)
            Thread.sleep(3_000)
            assertAdvances("change of network")
            // Out of the buffer, so this comes over the new network.
            seek(place)
            awaitPosition(range)
        }
        shot("always-allowed")
    }

    /** Everything that fingers do on the picture. */
    @Test
    fun e_gestures() {
        view(argument("film"))
        awaitPlaying()
        awaitHiddenControls()

        // Twice on the right goes on by ten seconds, and each further tap by ten more.
        var before = position()
        awaitHiddenControls()
        taps(0.85f, 4)
        find(By.res("seconds"), 2_000)
        shot("double-tap")
        awaitPosition(before + 28_000..before + 60_000)
        before = position()
        awaitHiddenControls()
        taps(0.15f, 2)
        awaitPosition(before - 12_000..before + 3_000)

        // Holding doubles the speed for as long as the finger is down.
        val finger = Finger()
        finger.down(0.5f, 0.4f)
        await("no double speed", 5_000) { speed() == 2f }
        shot("hold")
        finger.up()
        await("the speed did not go back", 5_000) { speed() == 1f }

        // The left side changes this window only, and the right side the phone.
        assertTrue("a brightness is set already", brightness() == null)
        finger.down(0.2f, 0.7f)
        finger.move(0.2f, 0.3f)
        shot("brightness")
        finger.up()
        await("the brightness did not change", 5_000) { (brightness() ?: 0f) > 0f }
        val audio = instrumentation.targetContext.getSystemService(AudioManager::class.java)
        finger.down(0.8f, 0.1f)
        finger.move(0.8f, 0.9f)
        shot("volume")
        finger.up()
        await("the volume did not fall", 5_000) { audio.getStreamVolume(AudioManager.STREAM_MUSIC) == 0 }
        finger.down(0.8f, 0.8f)
        finger.move(0.8f, 0.5f)
        finger.up()
        await("the volume did not rise", 5_000) { audio.getStreamVolume(AudioManager.STREAM_MUSIC) > 0 }

        // Nothing is loaded before the finger lifts.
        seek(0.1)
        awaitPosition(18_000L..70_000L)
        before = position()
        finger.down(0.2f, 0.5f)
        finger.move(0.8f, 0.5f)
        find(By.res("scrub"), 5_000)
        shot("scrub")
        finger.up()
        awaitPosition(before + 40_000..before + 75_000)

        pinch(open = true)
        shot("zoomed")
        assertPictureMoves()
        pinch(open = false)

        press("Lock")
        shot("locked")
        await("the lock did not hide the controls", 10_000) { !device.hasObject(By.res("unlock")) }
        taps(0.85f, 1)
        find(By.res("unlock"))
        assertTrue("the controls work although the screen is locked", !device.hasObject(By.res("seek")))
        device.pressBack()
        assertTrue("back stopped a locked film", isPlaying())
        tap(By.res("unlock"))
        assertAdvances("unlocking")

        press("Stop")
        find(By.res("paste"))
        await("the brightness stayed after the film", 5_000) { brightness() == null }
    }

    /** Closing the small window is a stop, with nothing left. */
    @Test
    fun f_closeSmallWindow() {
        view(argument("film"))
        awaitPlaying()
        press("Small window")
        await("no small window", 15_000) { isSmall() }
        // Android 8 shows the buttons for a while when the window opens.
        Thread.sleep(6_000)
        assertTrue("the small window does not play", isPlaying() && isForeground())
        repeat(5) {
            val window = smallWindow() ?: return@repeat
            // The first touch shows the buttons.
            device.click(window.centerX(), window.centerY())
            val close = device.wait(Until.findObject(By.res("com.android.systemui", "dismiss")), 1_000)
            if (close != null) {
                close.click()
            } else {
                // Android 8 shows the button to people but not to tests. It may have moved the window.
                val now = smallWindow() ?: return@repeat
                val corner = (24 * instrumentation.targetContext.resources.displayMetrics.density).toInt()
                device.click(now.right - corner, now.top + corner)
            }
            // The buttons go away, or a touch in the middle would open the whole screen.
            Thread.sleep(5_000)
        }
        shot("closed")
        // Android 16 keeps the screen in the list of recent apps, and with it an idle service.
        await("the film goes on after its window was closed", 15_000) { !isPlaying() && !isForeground() }
        view(null)
        find(By.res("paste"))
    }

    /** The pictures of the player for the README, with a landscape in place of the test card. */
    @Test
    fun g_pictures() {
        view(argument("evening"))
        awaitPlaying()
        seek(0.3)
        awaitPosition(45_000L..75_000L)
        freshControls()
        onControls { device.findObject(By.res("seek")) }
        shot("readme-player")
        awaitHiddenControls()
        val finger = Finger()
        finger.down(0.3f, 0.5f)
        finger.move(0.6f, 0.5f)
        find(By.res("scrub"), 5_000)
        shot("readme-scrub")
        finger.up()
        awaitPlaying()
        freshControls()
        onControls { device.findObject(By.res("swarm"))?.click() }
        find(By.text("Video needs"))
        shot("readme-swarm")
        device.pressBack()
        press("Stop")
        find(By.res("paste"))
    }

    // The app

    private fun launch() = view(null)

    private fun view(link: String?) {
        val intent = if (link == null) {
            Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        } else {
            Intent(Intent.ACTION_VIEW, Uri.parse(link)).addCategory(Intent.CATEGORY_BROWSABLE)
        }
        intent.setClassName(APP, "$APP.MainActivity").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        instrumentation.targetContext.startActivity(intent)
        assertTrue("the app did not open", device.wait(Until.hasObject(By.pkg(APP)), 20_000))
    }

    private fun scrollDown() {
        val x = device.displayWidth / 2
        device.swipe(x, device.displayHeight * 3 / 4, x, device.displayHeight / 4, 20)
    }

    /** How far down it is depends on the screen, so this scrolls until it shows. */
    private fun scrollTo(selector: BySelector) {
        repeat(6) { if (!device.hasObject(selector)) scrollDown() }
        find(selector)
    }

    private fun chooseFile(name: String) {
        press("Episodes")
        tap(By.text(name))
    }

    private fun press(button: String) {
        freshControls()
        onControls { device.findObject(By.desc(button))?.click() }
    }

    /** Chooses a sound track or subtitles. */
    private fun track(choice: BySelector) {
        press("Audio and subtitles")
        tap(choice)
        device.pressBack()
        assertTrue("the list did not close", device.wait(Until.gone(choice), 10_000))
    }

    private fun menu(name: String, choice: BySelector) {
        freshControls()
        onControls { device.findObject(By.descStartsWith(name))?.click() }
        tap(choice)
    }

    /**
     * Before a touch on a button. Controls that have been there for a while could hide between
     * finding the button and touching it, so they have to come up again, for another three seconds.
     */
    private fun freshControls() {
        if (!device.hasObject(By.res("seek"))) return
        device.click(device.displayWidth / 2, device.displayHeight / 4)
        // They stay while the film is paused, which is just as good.
        device.wait(Until.gone(By.res("seek")), 4_000)
        // Two quick touches would be one gesture.
        Thread.sleep(500)
    }

    /**
     * Shows the controls and uses them. They hide after three seconds, which can happen at any
     * point, so it tries again until [use] gives a result.
     */
    private fun <T : Any> onControls(use: () -> T?): T {
        repeat(10) {
            if (!device.hasObject(By.res("seek"))) {
                device.click(device.displayWidth / 2, device.displayHeight / 4)
                // A slow emulator needs a while. Another touch too early would hide them again.
                device.wait(Until.hasObject(By.res("seek")), 5_000)
            }
            try {
                use()?.let { return it }
            } catch (_: StaleObjectException) {
                // They have just gone.
            }
        }
        shot("no-controls")
        throw AssertionError("the controls cannot be used")
    }

    private fun seek(fraction: Double) {
        freshControls()
        val bar = onControls { device.findObject(By.res("seek"))?.visibleBounds }
        val from = bar.left + bar.width() / 2
        val to = bar.left + (bar.width() * fraction).toInt()
        device.swipe(arrayOf(android.graphics.Point(from, bar.centerY()), android.graphics.Point(to, bar.centerY())), 20)
    }

    private fun position(): Long {
        val text = onControls { device.findObject(By.res("position"))?.text }
        val parts = text.split(':').map(String::toLong)
        return parts.fold(0L) { sum, n -> sum * 60 + n } * 1000
    }

    private fun playback(): String = shell("dumpsys media_session").substringAfter("package=$APP", "")
        .lineSequence().firstOrNull { "state=PlaybackState" in it }.orEmpty()

    private fun isPlaying(): Boolean = playback().contains(Regex("""state=(PLAYING\()?3"""))
    private fun isForeground(): Boolean = "isForeground=true" in shell("dumpsys activity services $APP")
    private fun speed(): Float? = Regex("""speed=([\d.]+)""").find(playback())?.groupValues?.get(1)?.toFloat()
    /** Before Android 9 the small window is known only by the number of its stack. */
    private fun smallWindow(): Rect? =
        shell("am stack list").split(Regex("(?=(Stack|RootTask) id=)"))
            .firstOrNull { APP in it && (it.startsWith("Stack id=4 ") || "pinned" in it) }
            ?.let { Regex("""bounds=\[(-?\d+),(-?\d+)]\[(-?\d+),(-?\d+)]""").find(it) }
            ?.groupValues?.drop(1)?.map(String::toInt)?.let { (left, top, right, bottom) -> Rect(left, top, right, bottom) }

    private fun isSmall(): Boolean = smallWindow() != null

    /** What the window asks for, or null if it leaves the brightness to the phone. */
    private fun brightness(): Float? = shell("dumpsys window windows")
        .split("Window #").firstOrNull { "$APP/" in it.lineSequence().first() }
        ?.let { Regex("""sbrt=([\d.]+)""").find(it) }?.groupValues?.get(1)?.toFloat()

    private fun awaitPlaying() = await("playback did not start", 60_000) { isPlaying() }

    private fun assertAdvances(what: String) {
        awaitPlaying()
        val first = position()
        await("no progress after $what", 20_000) { position() > first }
        assertTrue("failed after $what", !device.hasObject(By.res("failure")))
    }

    private fun awaitPosition(range: LongRange) {
        await("position ${position()} is not in $range", 40_000) { position() in range && isPlaying() }
        assertAdvances("seeking")
    }

    /** The test card has a moving part, so two pictures must differ and must not be black. */
    private fun assertPictureMoves() = await("the picture does not move", 20_000) {
        val a = pixels()
        Thread.sleep(700)
        val b = pixels()
        val colourful = a.count { (it and 0xFF) > 100 || (it shr 8 and 0xFF) > 100 || (it shr 16 and 0xFF) > 100 }
        colourful > a.size / 4 && a.indices.count { abs((a[it] and 0xFF) - (b[it] and 0xFF)) > 40 } > a.size / 200
    }

    private fun pixels(): IntArray {
        val screen = instrumentation.uiAutomation.takeScreenshot().copy(Bitmap.Config.ARGB_8888, false)
        val small = Bitmap.createScaledBitmap(screen, 160, 90, false)
        return IntArray(160 * 90).also { small.getPixels(it, 0, 160, 0, 0, 160, 90) }
    }

    // Fingers. The events carry their own time, so that a slow emulator makes no difference.

    private fun inject(action: Int, points: List<PointF>, downTime: Long, time: Long) {
        val ids = Array(points.size) { i -> MotionEvent.PointerProperties().apply { id = i; toolType = MotionEvent.TOOL_TYPE_FINGER } }
        val at = Array(points.size) { i ->
            MotionEvent.PointerCoords().apply { x = points[i].x; y = points[i].y; pressure = 1f; size = 1f }
        }
        val event = MotionEvent.obtain(downTime, time, action, points.size, ids, at, 0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0)
        assertTrue("touch was refused", instrumentation.uiAutomation.injectInputEvent(event, true))
        event.recycle()
    }

    private fun at(x: Float, y: Float) = PointF(x * device.displayWidth, y * device.displayHeight)

    private fun taps(x: Float, count: Int) {
        val point = listOf(at(x, 0.4f))
        val start = SystemClock.uptimeMillis() - 200L * count
        for (i in 0 until count) {
            inject(MotionEvent.ACTION_DOWN, point, start + 200 * i, start + 200 * i)
            inject(MotionEvent.ACTION_UP, point, start + 200 * i, start + 200 * i + 50)
        }
    }

    private var held: Finger? = null

    private inner class Finger {
        private var downTime = 0L
        private var where = PointF()

        fun down(x: Float, y: Float) {
            awaitHiddenControls()
            downTime = SystemClock.uptimeMillis()
            where = at(x, y)
            held = this
            inject(MotionEvent.ACTION_DOWN, listOf(where), downTime, downTime)
        }

        fun move(x: Float, y: Float) {
            val from = where
            where = at(x, y)
            for (i in 1..20) {
                val point = PointF(from.x + (where.x - from.x) * i / 20, from.y + (where.y - from.y) * i / 20)
                inject(MotionEvent.ACTION_MOVE, listOf(point), downTime, SystemClock.uptimeMillis())
            }
        }

        fun up() {
            held = null
            inject(MotionEvent.ACTION_UP, listOf(where), downTime, SystemClock.uptimeMillis())
        }
    }

    private fun pinch(open: Boolean) {
        awaitHiddenControls()
        val second = MotionEvent.ACTION_POINTER_DOWN or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT)
        fun fingers(i: Int): List<PointF> {
            val apart = (if (open) i else 20 - i) * 0.01f + 0.08f
            return listOf(at(0.5f - apart, 0.5f), at(0.5f + apart, 0.5f))
        }
        val downTime = SystemClock.uptimeMillis()
        inject(MotionEvent.ACTION_DOWN, fingers(0).take(1), downTime, downTime)
        inject(second, fingers(0), downTime, SystemClock.uptimeMillis())
        for (i in 1..20) inject(MotionEvent.ACTION_MOVE, fingers(i), downTime, SystemClock.uptimeMillis())
        shot(if (open) "pinch-open" else "pinch-close")
        inject(second - MotionEvent.ACTION_POINTER_DOWN + MotionEvent.ACTION_POINTER_UP, fingers(20), downTime, SystemClock.uptimeMillis())
        inject(MotionEvent.ACTION_UP, fingers(20).take(1), downTime, SystemClock.uptimeMillis())
    }

    // Helpers

    /** Otherwise a gesture could begin on a button. */
    private fun awaitHiddenControls() = await("the controls did not hide", 10_000) { !device.hasObject(By.res("seek")) }

    private fun textOf(view: UiObject2): String = try {
        view.text.orEmpty()
    } catch (_: StaleObjectException) {
        "(changed)"
    }

    private fun find(selector: BySelector, timeoutMs: Long = 30_000): UiObject2 =
        device.wait(Until.findObject(selector), timeoutMs) ?: throw AssertionError("not on the screen: $selector")

    private fun tap(selector: BySelector, timeoutMs: Long = 30_000) {
        repeat(5) {
            try {
                return find(selector, timeoutMs).click()
            } catch (_: StaleObjectException) {
                // The screen was drawn anew between finding and touching, so nothing was touched.
            }
        }
        throw AssertionError("changes all the time: $selector")
    }

    private fun await(message: String, timeoutMs: Long, condition: () -> Boolean) {
        val end = SystemClock.uptimeMillis() + timeoutMs
        while (!condition()) {
            if (SystemClock.uptimeMillis() > end) {
                shot("failed")
                throw AssertionError(message)
            }
            Thread.sleep(300)
        }
    }

    private fun argument(name: String): String =
        requireNotNull(arguments.getString(name)) { "missing argument $name" }

    /** Switches Wi-Fi and waits for the change, so that a phone that refuses is not taken for a fault of the app. */
    private fun wifi(on: Boolean) {
        shell("svc wifi ${if (on) "enable" else "disable"}")
        val manager = instrumentation.targetContext.getSystemService(ConnectivityManager::class.java)
        val transport = if (on) NetworkCapabilities.TRANSPORT_WIFI else NetworkCapabilities.TRANSPORT_CELLULAR
        val end = SystemClock.uptimeMillis() + 60_000
        while (manager.getNetworkCapabilities(manager.activeNetwork)?.hasTransport(transport) != true) {
            assertTrue("Wi-Fi did not turn ${if (on) "on" else "off"}", SystemClock.uptimeMillis() < end)
            Thread.sleep(200)
        }
    }

    private fun shell(command: String): String = device.executeShellCommand(command)

    private fun shot(name: String) {
        device.takeScreenshot(File(shots, "$name.png"))
    }
}
