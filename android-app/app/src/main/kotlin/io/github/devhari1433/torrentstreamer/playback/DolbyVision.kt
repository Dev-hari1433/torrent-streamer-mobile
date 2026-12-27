package io.github.devhari1433.torrentstreamer.playback

import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.ColorInfo
import androidx.media3.common.Format
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.extractor.Extractor
import androidx.media3.extractor.ExtractorOutput
import androidx.media3.extractor.ExtractorsFactory
import androidx.media3.extractor.ForwardingExtractor
import androidx.media3.extractor.ForwardingExtractorOutput
import androidx.media3.extractor.ForwardingExtractorsFactory
import androidx.media3.extractor.ForwardingTrackOutput
import androidx.media3.extractor.TrackOutput

/** The profile in codec strings such as "dvhe.07.06", or null for other formats. */
@OptIn(UnstableApi::class)
fun dolbyVisionProfile(format: Format): Int? {
    if (format.sampleMimeType != MimeTypes.VIDEO_DOLBY_VISION) return null
    return format.codecs?.split('.')?.getOrNull(1)?.toIntOrNull()
}

/**
 * The HDR10 base layer of a profile 7 track, as a normal HEVC track. The configuration in
 * the format already describes the base layer, and HEVC decoders skip the NAL unit types
 * of the enhancement layer. Remove this with Media3 1.12, which has its own fallback.
 */
@OptIn(UnstableApi::class)
fun baseLayerOf(format: Format): Format {
    val hdr10 = ColorInfo.Builder()
        .setColorSpace(C.COLOR_SPACE_BT2020)
        .setColorRange(C.COLOR_RANGE_LIMITED)
        .setColorTransfer(C.COLOR_TRANSFER_ST2084)
        .setHdrStaticInfo(format.colorInfo?.hdrStaticInfo)
        .setLumaBitdepth(10)
        .setChromaBitdepth(10)
        .build()
    return format.buildUpon()
        .setSampleMimeType(MimeTypes.VIDEO_H265)
        // Main 10. The level is a low one, as the real one is not known here.
        .setCodecs("hvc1.2.4.L120.B0")
        .setColorInfo(hdr10)
        .build()
}

/** Presents profile 7 tracks as HEVC if [canDecode] says that the phone cannot play them. */
@OptIn(UnstableApi::class)
class BaseLayerExtractorsFactory(
    delegate: ExtractorsFactory,
    private val canDecode: (Format) -> Boolean,
) : ForwardingExtractorsFactory(delegate) {

    override fun createExtractors(): Array<Extractor> = wrap(super.createExtractors())

    override fun createExtractors(
        uri: Uri,
        responseHeaders: Map<String, List<String>>,
    ): Array<Extractor> = wrap(super.createExtractors(uri, responseHeaders))

    private fun wrap(extractors: Array<Extractor>): Array<Extractor> =
        extractors.map { BaseLayerExtractor(it, canDecode) }.toTypedArray()
}

@OptIn(UnstableApi::class)
private class BaseLayerExtractor(
    delegate: Extractor,
    private val canDecode: (Format) -> Boolean,
) : ForwardingExtractor(delegate) {
    override fun init(output: ExtractorOutput) = super.init(object : ForwardingExtractorOutput(output) {
        private val tracks = HashMap<Int, TrackOutput>()

        // Extractors may ask for the same track twice and expect the same object.
        override fun track(id: Int, type: Int): TrackOutput = tracks.getOrPut(id) {
            val track = super.track(id, type)
            if (type == C.TRACK_TYPE_VIDEO) BaseLayerTrack(track, canDecode) else track
        }
    })
}

@OptIn(UnstableApi::class)
internal class BaseLayerTrack(
    output: TrackOutput,
    private val canDecode: (Format) -> Boolean,
) : ForwardingTrackOutput(output) {
    override fun format(format: Format) =
        super.format(if (dolbyVisionProfile(format) == 7 && !canDecode(format)) baseLayerOf(format) else format)
}
