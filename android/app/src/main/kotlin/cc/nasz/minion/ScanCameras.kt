package cc.nasz.minion

import android.hardware.camera2.CameraCharacteristics
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import java.nio.ByteBuffer

// The parts of the scan screen (ScanActivity) that need no device: which cameras it offers, the sizes it asks for,
// the copy of a frame's luminance and the QR decoder (ZXing core, no Google Play services).
internal object ScanCameras {
    // A camera of the device: its camera2 id and its CameraCharacteristics.LENS_FACING.
    data class Camera(val id: String, val facing: Int)

    data class Size(val width: Int, val height: Int) {
        val area: Long get() = width.toLong() * height
    }

    // The most the scan screen asks of a camera: 1920×1080 and the display, which bound the PREVIEW size that every
    // camera2 device supports with a preview and a YUV stream together; and the analysis size it prefers.
    private val MAX = Size(1920, 1080)
    private val WANTED = Size(1280, 720)
    // The pair a camera gets after it refused the first one: both streams at most 640×480.
    private val SMALL = Size(640, 480)

    // The cameras the scan screen offers, in the order Switch camera goes through them: the first back camera, the
    // first front camera and the first external camera. It starts with the first of these.
    fun order(cameras: List<Camera>): List<Camera> = listOf(
        CameraCharacteristics.LENS_FACING_BACK, CameraCharacteristics.LENS_FACING_FRONT, CameraCharacteristics.LENS_FACING_EXTERNAL,
    ).mapNotNull { facing -> cameras.firstOrNull { it.facing == facing } }

    // Switch camera is shown only when there is another camera to switch to.
    fun canSwitch(cameras: List<Camera>): Boolean = cameras.size >= 2

    // What the switch button says for the camera it switches to.
    fun label(camera: Camera): String = when (camera.facing) {
        CameraCharacteristics.LENS_FACING_FRONT -> "Use the front camera"
        CameraCharacteristics.LENS_FACING_BACK -> "Use the back camera"
        else -> "Use the external camera"
    }

    private fun fits(s: Size, max: Size) =
        s.width > 0 && s.height > 0 && maxOf(s.width, s.height) <= max.width && minOf(s.width, s.height) <= max.height

    // The bound of both streams: 1920×1080 and the display (its long and short side).
    fun bound(display: Size): Size = Size(
        minOf(MAX.width, maxOf(display.width, display.height)).coerceAtLeast(SMALL.width),
        minOf(MAX.height, minOf(display.width, display.height)).coerceAtLeast(SMALL.height),
    )

    // The size of the frames the decoder reads: of the supported YUV sizes within max, the one closest to 1280×720;
    // when none is that small, the smallest. null when the camera offers none.
    fun analysisSize(supported: List<Size>, max: Size = MAX): Size? {
        val small = supported.filter { fits(it, max) }
        if (small.isEmpty()) return supported.filter { it.width > 0 && it.height > 0 }.minByOrNull { it.area }
        return small.minWithOrNull(compareBy<Size> { kotlin.math.abs(it.area - WANTED.area) }.thenByDescending { it.area })
    }

    // The size of the preview: the largest supported one within max with the aspect ratio of the analysis size;
    // without one, the largest within max; null when the camera offers none.
    fun previewSize(supported: List<Size>, analysis: Size, max: Size = MAX): Size? {
        val small = supported.filter { fits(it, max) }
        val ratio = analysis.width.toDouble() / analysis.height
        return small.filter { kotlin.math.abs(it.width.toDouble() / it.height - ratio) < 0.01 }.maxByOrNull { it.area }
            ?: small.maxByOrNull { it.area }
    }

    // The analysis and preview sizes of a camera, both within 1920×1080 and the display; null when it offers none.
    fun pair(yuv: List<Size>, preview: List<Size>, display: Size): Pair<Size, Size>? {
        val max = bound(display)
        val analysis = analysisSize(yuv, max) ?: return null
        return analysis to (previewSize(preview, analysis, max) ?: analysis)
    }

    // The pair after a camera refused the first one: the largest size up to 640×480 that both streams offer, else
    // the smallest of each; null when the camera offers none.
    fun smallPair(yuv: List<Size>, preview: List<Size>): Pair<Size, Size>? {
        val common = yuv.filter { fits(it, SMALL) && it in preview }.maxByOrNull { it.area }
        if (common != null) return common to common
        val a = yuv.filter { it.width > 0 && it.height > 0 }.minByOrNull { it.area } ?: return null
        val p = preview.filter { it.width > 0 && it.height > 0 }.minByOrNull { it.area } ?: a
        return a to p
    }

    // The luminance (Y plane) of a frame as width × height bytes, one row after the other: the plane's rows are
    // rowStride bytes apart and its pixels pixelStride bytes apart (padding is left out). The buffer is read from
    // its start; its position is not changed.
    fun luminance(plane: ByteBuffer, width: Int, height: Int, rowStride: Int, pixelStride: Int): ByteArray {
        require(width > 0 && height > 0 && rowStride >= width * pixelStride && pixelStride >= 1)
        val buffer = plane.duplicate()
        val out = ByteArray(width * height)
        if (pixelStride == 1) {
            for (y in 0 until height) {
                buffer.position(y * rowStride)
                buffer.get(out, y * width, width)
            }
        } else {
            for (y in 0 until height) {
                val row = y * rowStride
                for (x in 0 until width) out[y * width + x] = buffer.get(row + x * pixelStride)
            }
        }
        return out
    }

    private val hints = mapOf(DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE))

    // The text of the QR code in a frame's luminance (width × height bytes), or null when the frame shows none.
    fun decode(luminance: ByteArray, width: Int, height: Int): String? = try {
        val source = PlanarYUVLuminanceSource(luminance, width, height, 0, 0, width, height, false)
        QRCodeReader().decode(BinaryBitmap(HybridBinarizer(source)), hints).text
    } catch (_: ReaderException) {
        null
    }
}

// One join per scan screen. Every camera start gets a new generation; a frame is acted on only while its generation
// is the current one (not after a pause, a switch or a close), and only the first valid scan takes the join.
internal class ScanGate {
    private var generation = 0
    private var taken = false

    // A new camera start: frames of earlier ones no longer count.
    @Synchronized fun next(): Int = ++generation

    // Whether a frame of generation gen still counts.
    @Synchronized fun current(gen: Int): Boolean = gen == generation && !taken

    // Takes the join for a frame of generation gen: true once, for the first frame that asks while it counts.
    @Synchronized fun take(gen: Int): Boolean {
        if (gen != generation || taken) return false
        taken = true
        return true
    }

    // The screen closes: no frame counts any more.
    @Synchronized fun close() {
        generation++
        taken = true
    }
}
