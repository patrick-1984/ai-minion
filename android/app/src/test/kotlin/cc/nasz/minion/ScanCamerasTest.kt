package cc.nasz.minion

import android.hardware.camera2.CameraCharacteristics
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import java.nio.ByteBuffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ScanCamerasTest {
    private val back = CameraCharacteristics.LENS_FACING_BACK
    private val front = CameraCharacteristics.LENS_FACING_FRONT
    private val external = CameraCharacteristics.LENS_FACING_EXTERNAL

    @Test
    fun theCamerasAreTheFirstBackFrontAndExternalOne() {
        val all = listOf(
            ScanCameras.Camera("2", front), ScanCameras.Camera("0", back), ScanCameras.Camera("1", back),
            ScanCameras.Camera("9", external), ScanCameras.Camera("3", front),
        )
        assertEquals(listOf("0", "2", "9"), ScanCameras.order(all).map { it.id })
        assertTrue(ScanCameras.canSwitch(ScanCameras.order(all)))
        // A front camera only (some tablets): no switch.
        val frontOnly = ScanCameras.order(listOf(ScanCameras.Camera("1", front)))
        assertEquals(listOf("1"), frontOnly.map { it.id })
        assertFalse(ScanCameras.canSwitch(frontOnly))
        assertFalse(ScanCameras.canSwitch(ScanCameras.order(emptyList())))
        assertEquals("Use the front camera", ScanCameras.label(ScanCameras.Camera("2", front)))
        assertEquals("Use the back camera", ScanCameras.label(ScanCameras.Camera("0", back)))
    }

    @Test
    fun theSizesAreSupportedOnesUpTo1080p() {
        fun sizes(vararg s: Pair<Int, Int>) = s.map { ScanCameras.Size(it.first, it.second) }
        val yuv = sizes(4032 to 3024, 1920 to 1080, 1280 to 960, 1280 to 720, 640 to 480, 320 to 240)
        val analysis = ScanCameras.analysisSize(yuv)
        assertEquals(ScanCameras.Size(1280, 720), analysis)
        assertEquals(ScanCameras.Size(1920, 1080), ScanCameras.previewSize(sizes(4032 to 3024, 1920 to 1080, 1280 to 720, 1440 to 1080), analysis!!))
        // Without the same aspect ratio: the largest up to 1080p.
        assertEquals(ScanCameras.Size(1440, 1080), ScanCameras.previewSize(sizes(4032 to 3024, 1440 to 1080, 640 to 480), analysis))
        // A camera with 4:3 sizes only (an older front camera).
        assertEquals(ScanCameras.Size(1280, 960), ScanCameras.analysisSize(sizes(1280 to 960, 640 to 480)))
        // Only large sizes: the smallest; none: null.
        assertEquals(ScanCameras.Size(2592, 1944), ScanCameras.analysisSize(sizes(4032 to 3024, 2592 to 1944)))
        assertNull(ScanCameras.analysisSize(emptyList()))
        assertNull(ScanCameras.previewSize(emptyList(), ScanCameras.Size(1280, 720)))
    }

    @Test
    fun theDisplayBoundsBothSizesAndASmallPairIsTheFallback() {
        fun sizes(vararg s: Pair<Int, Int>) = s.map { ScanCameras.Size(it.first, it.second) }
        val yuv = sizes(1920 to 1080, 1280 to 720, 640 to 480, 320 to 240)
        val preview = sizes(1920 to 1080, 1280 to 720, 960 to 540, 640 to 480)
        // A 720p display: no stream above 1280×720 (the guaranteed PREVIEW size), whichever way the display is held.
        assertEquals(ScanCameras.Size(1280, 720) to ScanCameras.Size(1280, 720),
            ScanCameras.pair(yuv, preview, ScanCameras.Size(720, 1280)))
        // A 1440p display: up to 1080p.
        assertEquals(ScanCameras.Size(1280, 720) to ScanCameras.Size(1920, 1080),
            ScanCameras.pair(yuv, preview, ScanCameras.Size(1440, 3120)))
        // A small display still gets the 640×480 floor.
        assertEquals(ScanCameras.Size(640, 480), ScanCameras.bound(ScanCameras.Size(320, 480)))
        // After a refusal: the largest size up to 640×480 that both streams offer, else the smallest of each.
        assertEquals(ScanCameras.Size(640, 480) to ScanCameras.Size(640, 480), ScanCameras.smallPair(yuv, preview))
        assertEquals(ScanCameras.Size(320, 240) to ScanCameras.Size(960, 540),
            ScanCameras.smallPair(sizes(1280 to 720, 320 to 240), sizes(1920 to 1080, 960 to 540)))
        assertNull(ScanCameras.smallPair(emptyList(), preview))
    }

    @Test
    fun theLuminanceLeavesTheRowPaddingOut() {
        val width = 3
        val height = 2
        val stride = 8
        val plane = ByteBuffer.wrap(byteArrayOf(1, 2, 3, 0, 0, 0, 0, 0, 4, 5, 6))
        assertArrayEquals(byteArrayOf(1, 2, 3, 4, 5, 6), ScanCameras.luminance(plane, width, height, stride, 1))
        assertEquals(0, plane.position())
        // A pixel stride of two.
        val wide = ByteBuffer.wrap(byteArrayOf(1, 9, 2, 9, 3, 9, 0, 0, 4, 9, 5, 9, 6))
        assertArrayEquals(byteArrayOf(1, 2, 3, 4, 5, 6), ScanCameras.luminance(wide, width, height, stride, 2))
    }

    // The QR code of the Hub's page, in a camera frame whose rows are padded, reads back as the invitation.
    @Test
    fun aFrameWithTheHubsQrCodeDecodesToTheInvitation() {
        val text = "https://hub.example.com:8443/join#code=MN-7K3Q-9FXT-AB12"
        val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 400, 400,
            mapOf(EncodeHintType.ERROR_CORRECTION to ErrorCorrectionLevel.M, EncodeHintType.MARGIN to 4))
        val width = 640
        val height = 480
        val stride = 704
        val frame = ByteArray(stride * (height - 1) + width) { 0x30 }
        for (y in 0 until height) for (x in 0 until width) {
            val mx = x - 120
            val my = y - 40
            val dark = mx in 0 until matrix.width && my in 0 until matrix.height && matrix.get(mx, my)
            frame[y * stride + x] = if (dark) 0x10 else if (mx in 0 until matrix.width && my in 0 until matrix.height) 0xE0.toByte() else 0x80.toByte()
        }
        val luminance = ScanCameras.luminance(ByteBuffer.wrap(frame), width, height, stride, 1)
        val decoded = ScanCameras.decode(luminance, width, height)
        assertEquals(text, decoded)
        assertEquals(JoinQr.Invitation("https://hub.example.com:8443", "MN-7K3Q-9FXT-AB12"), JoinQr.parse(decoded!!))
        // A frame without a QR code reads as nothing.
        assertNull(ScanCameras.decode(ByteArray(width * height) { 0x80.toByte() }, width, height))
    }

    @Test
    fun oneJoinPerScanScreen() {
        val gate = ScanGate()
        val first = gate.next()
        assertTrue(gate.current(first))
        // A camera switch: frames of the first camera no longer count.
        val second = gate.next()
        assertFalse(gate.current(first))
        assertFalse(gate.take(first))
        // Many frames, one join.
        assertTrue(gate.take(second))
        assertFalse(gate.take(second))
        assertFalse(gate.current(second))
        // After the screen closed, nothing counts.
        val closed = ScanGate()
        val gen = closed.next()
        closed.close()
        assertFalse(closed.current(gen))
        assertFalse(closed.take(gen))
        assertFalse(closed.take(closed.next()))
    }
}
