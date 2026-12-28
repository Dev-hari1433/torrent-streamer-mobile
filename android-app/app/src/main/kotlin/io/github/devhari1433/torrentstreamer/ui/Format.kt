package io.github.devhari1433.torrentstreamer.ui

import io.github.devhari1433.torrentstreamer.engine.TorrentFile
import java.util.Locale
import kotlin.math.abs

/** 1 MB is 1,000,000 bytes, as in the engine. */
fun formatBytes(bytes: Long): String = when {
    bytes >= 1_000_000_000 -> String.format(Locale.getDefault(), "%.1f GB", bytes / 1e9)
    bytes >= 1_000_000 -> String.format(Locale.getDefault(), "%.0f MB", bytes / 1e6)
    else -> String.format(Locale.getDefault(), "%.0f KB", bytes / 1e3)
}

fun formatRate(mbPerSec: Double): String = String.format(Locale.getDefault(), "%.1f MB/s", mbPerSec)

fun formatTime(ms: Long): String {
    val s = ms.coerceAtLeast(0) / 1000
    return if (s >= 3600) String.format(Locale.ROOT, "%d:%02d:%02d", s / 3600, s / 60 % 60, s % 60)
    else String.format(Locale.ROOT, "%d:%02d", s / 60, s % 60)
}

/** For example "+01:25" or "-00:10". */
fun formatDelta(ms: Long): String = (if (ms < 0) "-" else "+") + String.format(
    Locale.ROOT, "%02d:%02d", abs(ms) / 60_000, abs(ms) / 1000 % 60,
)

private val MAGNET = Regex("""magnet:\?\S*xt=urn:bt(ih|mh):[0-9A-Za-z]+\S*""", RegexOption.IGNORE_CASE)
private val INFOHASH = Regex("""[0-9a-fA-F]{40}|[A-Za-z2-7]{32}""")

/** Finds a magnet link in pasted text, or builds one from a bare infohash. */
fun magnetFrom(text: String): String? {
    MAGNET.find(text)?.let { return it.value }
    val hash = text.trim()
    return if (INFOHASH.matches(hash)) "magnet:?xt=urn:btih:$hash" else null
}

/** Compares names so that "Part 2" comes before "Part 10". */
val naturalOrder: Comparator<String> = Comparator { a, b ->
    val x = CHUNKS.findAll(a.lowercase()).map { it.value }.iterator()
    val y = CHUNKS.findAll(b.lowercase()).map { it.value }.iterator()
    while (x.hasNext() && y.hasNext()) {
        val p = x.next()
        val q = y.next()
        val order = if (p[0].isDigit() && q[0].isDigit()) {
            compareValuesBy(p, q, { it.trimStart('0').length }, { it.trimStart('0') })
        } else {
            p.compareTo(q)
        }
        if (order != 0) return@Comparator order
    }
    x.hasNext().compareTo(y.hasNext())
}
private val CHUNKS = Regex("""\d+|\D+""")

/** Episodes by season first, then everything without an episode number as season null. */
fun groupVideos(videos: List<TorrentFile>): List<Pair<Int?, List<TorrentFile>>> {
    val (episodes, others) = videos.partition { it.episode > 0 }
    val seasons = episodes.groupBy { it.season }.toSortedMap()
        .map { (season, files) -> season to files.sortedBy { it.episode } }
    val rest = others.sortedWith(compareBy(naturalOrder) { it.path })
    return if (rest.isEmpty()) seasons else seasons + (null to rest)
}
