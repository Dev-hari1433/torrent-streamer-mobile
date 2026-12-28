package io.github.devhari1433.torrentstreamer.e2e

import android.content.Intent
import android.graphics.Bitmap
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Bundle
import android.os.SystemClock
import android.util.Log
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
            menu("Audio", By.textContains(track))
            assertAdvances("sound track $track")
        }
        // Choosing this one would hang the player.
        onControls { device.findObject(By.descStartsWith("Audio"))?.click() }
        val stereo = find(By.textStartsWith("Track-Stereo-TrueHD")).text
        assertTrue(stereo, stereo.endsWith("(not supported)"))
        device.pressBack()

        menu("Subtitles", By.textContains("Film.en.srt"))
        assertAdvances("external subtitles")
        Thread.sleep(2_000)
        shot("subtitles")

        // Out of the buffer in both directions.
        seek(0.8)
        awaitPosition(185_000L..220_000L)
        shot("seek-end")
        seek(0.1)
        awaitPosition(18_000L..60_000L)

        menu("Speed", By.text("1.5×"))
        menu("Speed", By.text("1×"))
        menu("Picture size", By.text("Fill and crop"))

        press("Live statistics")
        find(By.text("Video needs"))
        find(By.text("RAM"))
        shot("stats")
        // For the log, to judge the numbers over time.
        repeat(5) {
            Log.i("StreamingTest", device.findObjects(By.clazz("android.widget.TextView")).joinToString(transform = ::textOf))
            Thread.sleep(2_000)
        }
        val x = device.displayWidth / 2
        repeat(2) { device.swipe(x, device.displayHeight * 3 / 4, x, device.displayHeight / 4, 20) }
        find(By.text("Pieces"))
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
        assertTrue("not playing in the background", isPlaying())
        view(null)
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

    private fun chooseFile(name: String) {
        press("Other files")
        tap(By.text(name))
    }

    private fun press(button: String) {
        onControls { device.findObject(By.desc(button))?.click() }
    }

    private fun menu(name: String, choice: BySelector) {
        onControls { device.findObject(By.descStartsWith(name))?.click() }
        tap(choice)
    }

    /**
     * Shows the controls and uses them. They hide after four seconds, which can happen at any
     * point, so it tries again until [use] gives a result.
     */
    private fun <T : Any> onControls(use: () -> T?): T {
        repeat(10) {
            if (!device.hasObject(By.res("seek"))) {
                device.click(device.displayWidth / 5, device.displayHeight / 3)
                device.wait(Until.hasObject(By.res("seek")), 2_000)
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

    private fun isPlaying(): Boolean = shell("dumpsys media_session").substringAfter("package=$APP", "")
        .lineSequence().firstOrNull { "state=PlaybackState" in it }.orEmpty().contains(Regex("""state=(PLAYING\()?3"""))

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

    // Helpers

    private fun textOf(view: UiObject2): String = try {
        view.text.orEmpty()
    } catch (_: StaleObjectException) {
        "(changed)"
    }

    private fun find(selector: BySelector, timeoutMs: Long = 30_000): UiObject2 =
        device.wait(Until.findObject(selector), timeoutMs) ?: throw AssertionError("not on the screen: $selector")

    private fun tap(selector: BySelector, timeoutMs: Long = 30_000) = find(selector, timeoutMs).click()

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
