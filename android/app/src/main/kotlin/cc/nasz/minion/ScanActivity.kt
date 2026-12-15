package cc.nasz.minion

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.ImageFormat
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.hardware.camera2.CameraAccessException
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CaptureRequest
import android.hardware.camera2.params.OutputConfiguration
import android.hardware.camera2.params.SessionConfiguration
import android.media.ImageReader
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.view.Gravity
import android.view.Surface
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.View
import android.view.WindowInsets
import android.view.WindowManager
import android.widget.Button
import android.widget.CheckBox
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

// The scan screen (v0.35.0): the camera reads the QR code of an invitation on the Hub's Add worker page and the app
// joins that Hub with its code at once, the same way as the typed "Use an invitation code" dialog. Usage monitoring
// is accepted first (frames are read only while its box is ticked); after a scan nothing is asked on the phone: the
// Hub's page shows the device and asks there to approve it.
//
// The code stays in memory: it goes to the Worker service on stdin like a typed code, the window is secure (no
// screenshot, no recents thumbnail), no frame is kept, and the screen is reached only from the app's own main screen
// (not exported, no link handler). Camera: the platform camera2 API (no AndroidX), a SurfaceView preview and an
// ImageReader whose luminance the ZXing decoder reads on a background thread.
class ScanActivity : Activity() {
    private var worker: WorkerService.LocalBinder? = null
    private var bound = false
    private var resumed = false
    private var permissionAsked = false
    private val gate = ScanGate()
    private val main = Handler(Looper.getMainLooper())

    // The camera, all on the main thread; frames are read on the scan thread.
    private var cameras: List<ScanCameras.Camera> = emptyList()
    private var cameraIndex = 0
    private var scanThread: HandlerThread? = null
    private var scanHandler: Handler? = null
    private var device: CameraDevice? = null
    private var session: CameraCaptureSession? = null
    private var reader: ImageReader? = null
    private var surfaceReady = false
    // active: the camera runs (or starts) for this resumed screen. cameraBusy: a camera is opening, open or closing,
    // until its onClosed. next: the camera to open once none is busy (index, tries left, small sizes).
    private var active = false
    private var cameraBusy = false
    // The open attempt that set cameraBusy: only its onClosed (or its failed open) releases it; a late callback of
    // an earlier attempt only closes its own camera.
    private var attempts = 0
    private var busyOwner = 0
    private var next: Triple<Int, Int, Boolean>? = null
    @Volatile private var reading = false
    @Volatile private var lastDecode = 0L
    private var lastBad = ""

    private lateinit var usage: CheckBox
    private lateinit var share: CheckBox
    private lateinit var status: TextView
    private lateinit var preview: AspectSurface
    private lateinit var switchCamera: Button
    private lateinit var allowCamera: Button

    private val service = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, binder: IBinder) {
            worker = binder as WorkerService.LocalBinder
        }

        override fun onServiceDisconnected(name: ComponentName) {
            worker = null
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        cameras = listCameras()
        setContentView(screen())
        showSwitch()
        showStatus()
    }

    override fun onStart() {
        super.onStart()
        bound = bindService(Intent(this, WorkerService::class.java), service, Context.BIND_AUTO_CREATE)
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
            allowCamera.visibility = View.GONE
            startCamera()
        } else if (!permissionAsked) {
            askPermissions()
        } else {
            showDenied()
        }
    }

    override fun onPause() {
        resumed = false
        stopCamera()
        super.onPause()
    }

    override fun onStop() {
        if (bound) unbindService(service)
        bound = false
        worker = null
        super.onStop()
    }

    override fun onDestroy() {
        gate.close()
        super.onDestroy()
    }

    // The camera, and once per install the notifications (asked after a typed join; here before the scan, so that
    // nothing is asked on the phone after it).
    private fun askPermissions() {
        permissionAsked = true
        val wanted = mutableListOf(Manifest.permission.CAMERA)
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            !workerPreferences(this).getBoolean(NOTIFICATION_ASKED, false)) {
            workerPreferences(this).edit().putBoolean(NOTIFICATION_ASKED, true).apply()
            wanted.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        requestPermissions(wanted.toTypedArray(), PERMISSIONS)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        if (requestCode != PERMISSIONS) return
        if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
            allowCamera.visibility = View.GONE
            if (resumed) startCamera()
            showStatus()
        } else {
            showDenied()
        }
    }

    private fun showDenied() {
        status.text = "Minion needs the camera to scan the QR code. Allow the camera, or type the code instead."
        allowCamera.visibility = View.VISIBLE
    }

    // Asks again while Android still asks; then opens the app's settings page.
    private fun allowAgain() {
        if (shouldShowRequestPermissionRationale(Manifest.permission.CAMERA)) {
            requestPermissions(arrayOf(Manifest.permission.CAMERA), PERMISSIONS)
            return
        }
        try {
            startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName")))
        } catch (_: ActivityNotFoundException) {
            status.text = "Allow the camera for Minion in Android's settings, or type the code instead."
        } catch (_: SecurityException) {
            status.text = "Allow the camera for Minion in Android's settings, or type the code instead."
        }
    }

    private fun listCameras(): List<ScanCameras.Camera> = runCatching {
        val manager = getSystemService(CameraManager::class.java)
        ScanCameras.order(manager.cameraIdList.map { id ->
            ScanCameras.Camera(id, manager.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING) ?: -1)
        })
    }.getOrDefault(emptyList())

    private fun showSwitch() {
        val show = ScanCameras.canSwitch(cameras)
        switchCamera.visibility = if (show) View.VISIBLE else View.GONE
        if (show) switchCamera.text = ScanCameras.label(cameras[(cameraIndex + 1) % cameras.size])
    }

    private fun showStatus() {
        status.text = when {
            cameras.isEmpty() -> "This device has no camera that Minion can use. Type the code instead."
            !usage.isChecked -> "Tick \"${getString(R.string.accept_usage_enrollment)}\" to start scanning."
            else -> "Point the camera at the QR code."
        }
    }

    // -- the camera -------------------------------------------------------------------------------------------------
    //
    // One camera at a time, on the main thread. A camera is busy from its open until its onClosed: a switch, a
    // failover or a new start waits for that (some devices open only one camera at a time), then opens the camera
    // asked for last. A start that finds the camera already active does nothing.

    private fun startCamera() {
        if (!resumed || active || cameras.isEmpty() || !surfaceReady) return
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) return
        active = true
        val thread = HandlerThread("minion-scan").also { it.start() }
        scanThread = thread
        scanHandler = Handler(thread.looper)
        request(cameraIndex, cameras.size, false)
    }

    // Opens camera index once no camera is busy; on a failure the next one, tries cameras in all. small: the sizes
    // that every camera supports together (after the camera refused the first pair).
    private fun request(index: Int, tries: Int, small: Boolean) {
        next = Triple(index, tries, small)
        if (!cameraBusy) openNext()
    }

    private fun openNext() {
        val (index, tries, small) = next ?: return
        next = null
        if (active && resumed && surfaceReady && scanHandler != null) open(index, tries, small)
    }

    private fun open(index: Int, tries: Int, small: Boolean) {
        val gen = gate.next()
        val manager = getSystemService(CameraManager::class.java)
        val camera = cameras[index]
        val metrics = resources.displayMetrics
        val bound = ScanCameras.Size(maxOf(metrics.widthPixels, metrics.heightPixels), minOf(metrics.widthPixels, metrics.heightPixels))
        val chosen = runCatching {
            val chars = manager.getCameraCharacteristics(camera.id)
            val map = chars.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP) ?: return@runCatching null
            val yuv = map.getOutputSizes(ImageFormat.YUV_420_888).orEmpty().map { ScanCameras.Size(it.width, it.height) }
            val shown = map.getOutputSizes(SurfaceHolder::class.java).orEmpty().map { ScanCameras.Size(it.width, it.height) }
            val pair = (if (small) ScanCameras.smallPair(yuv, shown) else ScanCameras.pair(yuv, shown, bound)) ?: return@runCatching null
            val autofocus = chars.get(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES)
                ?.contains(CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE) == true
            Triple(pair, chars.get(CameraCharacteristics.SENSOR_ORIENTATION) ?: 90, autofocus)
        }.getOrNull()
        if (chosen == null) {
            failed(index, tries)
            return
        }
        val (pair, sensor, autofocus) = chosen
        val (analysis, shown) = pair
        cameraIndex = index
        showSwitch()
        preview.aspect = displayedAspect(shown, sensor, camera.facing)
        preview.requestLayout()
        preview.holder.setFixedSize(shown.width, shown.height)
        val frames = ImageReader.newInstance(analysis.width, analysis.height, ImageFormat.YUV_420_888, 2)
        frames.setOnImageAvailableListener({ onFrame(it, gen) }, scanHandler)
        reader = frames
        val attempt = ++attempts
        busyOwner = attempt
        cameraBusy = true
        val release = {
            if (busyOwner == attempt) {
                cameraBusy = false
                openNext()
            }
        }
        try {
            manager.openCamera(camera.id, object : CameraDevice.StateCallback() {
                override fun onOpened(opened: CameraDevice) {
                    if (!gate.current(gen) || !active) {
                        opened.close()
                        return
                    }
                    device = opened
                    configure(opened, frames, autofocus, gen, index, tries, small)
                }

                override fun onClosed(closed: CameraDevice) {
                    if (device === closed) device = null
                    release()
                }

                // The camera is closed in any case (its onClosed releases it), and while it is the current one
                // the next camera is asked for.
                override fun onDisconnected(closed: CameraDevice) {
                    val current = gate.current(gen)
                    closed.close()
                    if (current) failed(index, tries)
                }

                override fun onError(closed: CameraDevice, error: Int) {
                    val current = gate.current(gen)
                    closed.close()
                    if (current) failed(index, tries)
                }
            }, main)
        } catch (_: CameraAccessException) {
            if (busyOwner == attempt) cameraBusy = false
            failed(index, tries)
        } catch (_: SecurityException) {
            if (busyOwner == attempt) cameraBusy = false
            failed(index, tries)
        } catch (_: IllegalArgumentException) {
            if (busyOwner == attempt) cameraBusy = false
            failed(index, tries)
        }
    }

    private fun configure(opened: CameraDevice, frames: ImageReader, autofocus: Boolean, gen: Int, index: Int, tries: Int, small: Boolean) {
        val surface = preview.holder.surface
        if (surface == null || !surface.isValid) {
            failed(index, tries)
            return
        }
        try {
            val request = opened.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
                addTarget(surface)
                addTarget(frames.surface)
                if (autofocus) set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
            }.build()
            val outputs = listOf(OutputConfiguration(surface), OutputConfiguration(frames.surface))
            opened.createCaptureSession(SessionConfiguration(SessionConfiguration.SESSION_REGULAR, outputs, mainExecutor,
                object : CameraCaptureSession.StateCallback() {
                    override fun onConfigured(configured: CameraCaptureSession) {
                        if (!gate.current(gen) || device !== opened) {
                            configured.close()
                            return
                        }
                        session = configured
                        try {
                            configured.setRepeatingRequest(request, null, null)
                            showStatus()
                        } catch (_: CameraAccessException) {
                            failed(index, tries)
                        } catch (_: IllegalStateException) {
                            failed(index, tries)
                        }
                    }

                    override fun onConfigureFailed(failedSession: CameraCaptureSession) {
                        failedSession.close()
                        if (!gate.current(gen)) return
                        // The camera refused this pair of sizes together: once more with the small pair, then the
                        // next camera.
                        if (small) {
                            failed(index, tries)
                        } else {
                            closeCamera()
                            if (active) request(index, tries, true)
                        }
                    }
                }))
        } catch (_: CameraAccessException) {
            failed(index, tries)
        } catch (_: IllegalArgumentException) {
            failed(index, tries)
        } catch (_: IllegalStateException) {
            failed(index, tries)
        }
    }

    // A camera that cannot be used: the next one, while there is one left to try.
    private fun failed(index: Int, tries: Int) {
        closeCamera()
        if (!active) return
        if (tries > 1 && cameras.size > 1) {
            request((index + 1) % cameras.size, tries - 1, false)
            return
        }
        status.text = "The camera could not be opened. Type the code instead."
    }

    // Closes the camera (its onClosed opens the camera asked for next) and the reader.
    private fun closeCamera() {
        gate.next()
        session?.close()
        session = null
        device?.close()
        val frames = reader
        reader = null
        // The reader closes on the thread that reads its frames, after the frame being read.
        if (frames != null && scanHandler?.post { frames.close() } != true) frames.close()
    }

    private fun stopCamera() {
        active = false
        next = null
        closeCamera()
        scanThread?.quitSafely()
        scanThread = null
        scanHandler = null
    }

    // The aspect ratio (width / height) at which the preview appears on the screen: the camera's sensor is turned
    // against the display, so a quarter turn swaps width and height.
    private fun displayedAspect(size: ScanCameras.Size, sensor: Int, facing: Int): Float {
        val rotation = if (Build.VERSION.SDK_INT >= 30) display?.rotation else @Suppress("DEPRECATION") windowManager.defaultDisplay.rotation
        val display = when (rotation ?: Surface.ROTATION_0) {
            Surface.ROTATION_90 -> 90
            Surface.ROTATION_180 -> 180
            Surface.ROTATION_270 -> 270
            else -> 0
        }
        val turn = if (facing == CameraCharacteristics.LENS_FACING_FRONT) (sensor + display) % 360 else (sensor - display + 360) % 360
        return if (turn % 180 == 0) size.width.toFloat() / size.height else size.height.toFloat() / size.width
    }

    // -- frames (scan thread) ---------------------------------------------------------------------------------------

    private fun onFrame(frames: ImageReader, gen: Int) {
        val image = try {
            frames.acquireLatestImage()
        } catch (_: IllegalStateException) {
            null
        } ?: return
        try {
            val now = SystemClock.elapsedRealtime()
            if (!reading || !gate.current(gen) || now - lastDecode < DECODE_INTERVAL_MS) return
            lastDecode = now
            val plane = image.planes[0]
            val luminance = ScanCameras.luminance(plane.buffer, image.width, image.height, plane.rowStride, plane.pixelStride)
            val text = ScanCameras.decode(luminance, image.width, image.height) ?: return
            main.post { onScanned(text, gen) }
        } catch (_: IllegalStateException) {
            // The reader was closed while this frame was read.
        } finally {
            image.close()
        }
    }

    // -- a scan (main thread) ---------------------------------------------------------------------------------------

    private fun onScanned(text: String, gen: Int) {
        if (isFinishing || !resumed || !gate.current(gen) || !usage.isChecked) return
        val invitation = JoinQr.parse(text)
        if (invitation == null) {
            if (text != lastBad) {
                lastBad = text
                status.text = "This QR code is not a Minion invitation. Scan the QR code on the Hub's Add worker page."
            }
            return
        }
        val target = worker
        if (target == null) {
            status.text = "Connecting to the Minion service. Keep the camera on the QR code."
            return
        }
        val state = target.snapshot()
        if (!state.canEnroll(state.registration != null)) {
            status.text = "This device is already joined to a Hub, or the Worker is busy. Go back to the main screen."
            return
        }
        if (!gate.take(gen)) return
        target.joinWithCode(invitation.server, invitation.code, if (share.isChecked) "all" else "none", true, "")
        setResult(RESULT_OK)
        finish()
    }

    // -- the screen -------------------------------------------------------------------------------------------------

    // The page scrolls, so that a short window (landscape, split screen, large text) keeps every control reachable;
    // the preview keeps a usable height of its own.
    private fun screen(): View {
        val scroll = ScrollView(this).apply {
            isFillViewport = true
            setBackgroundColor(Color.parseColor("#13171B"))
        }
        val page = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(18), dp(18), dp(18))
        }
        scroll.addView(page, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT))
        if (Build.VERSION.SDK_INT >= 30) {
            scroll.setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
                insets
            }
        } else {
            scroll.fitsSystemWindows = true
        }
        page.addView(label("Scan the QR code", 24f, Color.WHITE, true))
        page.addView(label("On the Hub: Add worker, Create the code. Scan only an invitation of your own Hub: it can approve " +
            "this device at once.", 15f, ink), row(6))
        usage = CheckBox(this).apply {
            setText(R.string.accept_usage_enrollment)
            textSize = 16f
            setTextColor(Color.WHITE)
            minHeight = dp(48)
            isSaveEnabled = false
            setOnCheckedChangeListener { _, checked ->
                reading = checked
                if (checked) lastDecode = 0L
                showStatus()
            }
        }
        page.addView(usage, row(8))
        val details = button("What is shared?") {
            AlertDialog.Builder(this)
                .setTitle("Usage monitoring")
                .setMessage(R.string.usage_enrollment_disclosure)
                .setPositiveButton("OK", null)
                .show()
        }
        page.addView(details, LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT))
        share = CheckBox(this).apply {
            text = "Share this device's terminal sessions with the Hub"
            textSize = 16f
            setTextColor(Color.WHITE)
            minHeight = dp(48)
            isChecked = true
            isSaveEnabled = false
        }
        page.addView(share, row(4))

        val frame = FrameLayout(this).apply { setBackgroundColor(Color.BLACK) }
        preview = AspectSurface(this)
        preview.holder.addCallback(object : SurfaceHolder.Callback {
            override fun surfaceCreated(holder: SurfaceHolder) {
                surfaceReady = true
                startCamera()
            }

            override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {}

            override fun surfaceDestroyed(holder: SurfaceHolder) {
                surfaceReady = false
                stopCamera()
            }
        })
        frame.addView(preview, FrameLayout.LayoutParams(FrameLayout.LayoutParams.WRAP_CONTENT, FrameLayout.LayoutParams.WRAP_CONTENT,
            Gravity.CENTER))
        val previewHeight = (resources.displayMetrics.heightPixels * 0.45f).toInt().coerceIn(dp(220), dp(560))
        page.addView(frame, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, previewHeight).apply { topMargin = dp(10) })

        status = label("", 16f, mint).apply { accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE }
        page.addView(status, row(10))
        allowCamera = button("Allow the camera") { allowAgain() }.apply { visibility = View.GONE }
        page.addView(allowCamera, row(8))
        val actions = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        switchCamera = button("") {
            if (cameras.size < 2) return@button
            // The next camera opens once the current one is released.
            stopCamera()
            cameraIndex = (cameraIndex + 1) % cameras.size
            showSwitch()
            startCamera()
        }
        val typeCode = button("Type the code") {
            gate.close()
            setResult(RESULT_TYPE_CODE)
            finish()
        }
        val cancel = button("Cancel") {
            gate.close()
            finish()
        }
        for (b in listOf(switchCamera, typeCode, cancel)) {
            actions.addView(b, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply { marginEnd = dp(6) })
        }
        page.addView(actions, row(8))
        return scroll
    }

    private fun label(text: String, size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        this.text = text
        textSize = size
        setTextColor(color)
        setLineSpacing(dp(2).toFloat(), 1f)
        if (bold) setTypeface(typeface, Typeface.BOLD)
    }

    private fun button(text: String, action: () -> Unit) = Button(this).apply {
        this.text = text
        isAllCaps = false
        minHeight = dp(48)
        textSize = 15f
        setPadding(dp(10), dp(6), dp(10), dp(6))
        setTextColor(Color.WHITE)
        background = StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(android.R.attr.state_pressed), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(), surface("#252F35", "#3B4B51"))
        }
        setOnClickListener { action() }
    }

    private fun surface(fill: String, stroke: String, line: Int = 1) = GradientDrawable().apply {
        setColor(Color.parseColor(fill))
        setStroke(dp(line), Color.parseColor(stroke))
        cornerRadius = dp(9).toFloat()
    }

    private fun dp(value: Int) = (value * resources.displayMetrics.density + 0.5f).toInt()
    private fun row(top: Int) = LinearLayout.LayoutParams(
        LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT
    ).apply { topMargin = dp(top) }

    private val mint = Color.parseColor("#83E2BA")
    private val ink = Color.parseColor("#CFD8DA")

    // The preview at the camera's aspect ratio, as large as its frame allows.
    private class AspectSurface(context: Context) : SurfaceView(context) {
        var aspect = 0f

        override fun onMeasure(widthSpec: Int, heightSpec: Int) {
            val width = MeasureSpec.getSize(widthSpec)
            val height = MeasureSpec.getSize(heightSpec)
            if (aspect <= 0f || width == 0 || height == 0) {
                setMeasuredDimension(width, height)
            } else if (width / aspect <= height) {
                setMeasuredDimension(width, (width / aspect).toInt())
            } else {
                setMeasuredDimension((height * aspect).toInt(), height)
            }
        }
    }

    companion object {
        // The result that asks the main screen for the typed dialog.
        const val RESULT_TYPE_CODE = RESULT_FIRST_USER + 1
        // Set once the notification permission was asked (the typed dialog asks it after a join).
        internal const val NOTIFICATION_ASKED = "notification_asked"
        private const val PERMISSIONS = 7
        // At most about eight decodes a second.
        private const val DECODE_INTERVAL_MS = 120L
    }
}
