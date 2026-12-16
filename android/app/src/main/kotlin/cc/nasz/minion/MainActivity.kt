package cc.nasz.minion

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.app.UiModeManager
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.IBinder
import android.provider.Settings
import android.text.InputFilter
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.WindowInsets
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import java.net.URI
import java.time.ZoneId

class MainActivity : Activity() {
    private var worker: WorkerService.LocalBinder? = null
    private var bound = false
    private var model = WorkerView()
    private var drawing = false
    private var television = false
    // The token of the install-confirmation notification that opened this screen (AND-05); never an intent.
    private var pendingToken: String? = null
    // The QR code on the screen, and the sign-in address the browser opens (phone or tablet); epic E2.
    private var qrShown: List<List<Boolean>>? = null
    private var signInPage = ""

    private lateinit var status: TextView
    private lateinit var autostart: TextView
    private lateinit var notice: TextView
    private lateinit var hub: TextView
    private lateinit var dialOverride: TextView
    private lateinit var workerWords: TextView
    private lateinit var hubWords: TextView
    private lateinit var registrationText: TextView
    private lateinit var registrationCode: TextView
    private lateinit var registrationAfter: TextView
    private lateinit var qr: ImageView
    private lateinit var sessions: TextView
    private lateinit var usageStatus: TextView
    private lateinit var updateStatus: TextView
    private lateinit var installUpdate: Button
    private lateinit var appInstallStatus: TextView
    private lateinit var minionFiles: Button
    private lateinit var allowInstalls: Button
    private lateinit var allowNotifications: Button
    private lateinit var updatePolicy: Button
    private lateinit var share: Button
    private lateinit var shareStatus: TextView
    private lateinit var fileTransfer: Button
    private lateinit var filesFolder: TextView
    private lateinit var done: Button
    private lateinit var scan: Button
    private lateinit var token: Button
    private lateinit var signIn: Button
    private lateinit var chooseProvider: Button
    private lateinit var openSignIn: Button
    private lateinit var start: Button
    // The connection controls (AND-09, AND-27): a stable section of their own at the end of the screen, away from
    // Install and Update and from the first D-pad focus. Each runs one separate idempotent command.
    private lateinit var connectionTitle: TextView
    private lateinit var pauseNote: TextView
    private lateinit var pauseWork: Button
    private lateinit var resumeWork: Button
    private lateinit var disconnect: Button
    private lateinit var resumeConnection: Button
    private lateinit var stop: Button
    // Power (AND-07): the facts, the one battery settings action while not exempt, and the HyperOS guide.
    private lateinit var power: TextView
    // AND-11: the optional Minion controller's effective state (empty without a controller).
    private lateinit var controllerLine: TextView
    private lateinit var battery: Button
    private lateinit var hyperOs: Button
    private lateinit var enable: Button
    private lateinit var disable: Button
    private lateinit var forget: Button
    private lateinit var clearOverride: Button
    private lateinit var reviewUsage: Button
    private lateinit var setupLine: TextView
    private lateinit var setupButton: Button
    private var setupRows: List<SetupChecklist.Row> = emptyList()
    // The controller's device control screen (D18); shown only when the controller's build has it.
    private var deviceControl: Button? = null

    private val service = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, binder: IBinder) {
            worker = binder as WorkerService.LocalBinder
            worker?.observe(::render)
            worker?.opened()
            ControllerRelay.get(this@MainActivity).onChange = { runOnUiThread { render(model) } }
        }

        override fun onServiceDisconnected(name: ComponentName) {
            worker = null
            render(WorkerView(status = "Service unavailable"))
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // The launcher is exported for TV and phone launchers. Its intent is
        // never a source of Worker settings, commands, or credentials.
        television = getSystemService(UiModeManager::class.java).currentModeType == Configuration.UI_MODE_TYPE_TELEVISION
        // The one-time start-on-boot question (A112) is gone: Enabled is the
        // default and the Enable / Disable buttons replace it.
        // The remembered "Allow Minion to install updates" question is gone with the question (AND-18).
        workerPreferences(this).edit().remove(OLD_BOOT_QUESTION).remove(OLD_INSTALL_SETUP_ASKED).apply()
        // Only the token of this app's own notification is read, never a confirmation or another intent (AND-05).
        pendingToken = PendingActions.tokenOf(intent)
        setContentView(screen())
        render(model)
    }

    // Allow notifications: when Android shows no question any more (denied for good), its settings page opens.
    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != NOTIFICATION_REQUEST || Build.VERSION.SDK_INT < 33) return
        if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)) {
            openNotificationSettings()
        }
        worker?.refreshInstallFacts()
        PendingActions.postNotifications()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        PendingActions.tokenOf(intent)?.let { pendingToken = it }
    }

    override fun onStart() {
        super.onStart()
        bound = bindService(Intent(this, WorkerService::class.java), service, Context.BIND_AUTO_CREATE)
    }

    // The scan screen's "Type the code" result: the typed dialog opens once this screen is resumed.
    private var typeCodeNext = false

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == SCAN_REQUEST && resultCode == ScanActivity.RESULT_TYPE_CODE) typeCodeNext = true
    }

    override fun onResume() {
        super.onResume()
        if (typeCodeNext) {
            typeCodeNext = false
            showJoin(Join.CODE)
        }
        // Back from the Install unknown apps page: read the switch again; an update Android held back in the
        // background runs again now that Minion is in front.
        ApkUpdater.get(this).opened()
        AppInstaller.get(this)
        // AND-05: only the resumed screen starts Android's confirmation, once per action (a notification's own
        // action first); the others stay notified. Re-posts what notifications could not deliver before (AND-21).
        PendingActions.resumed(this, ::launchSystem, pendingToken)
        pendingToken = null
        // Back from the battery or app settings: read the power facts again.
        worker?.refreshPower()
        worker?.refreshInstallFacts()
        AppForeground.resumed = this
        // DESIGN-15: a Make hands-off request of the Hub that nobody saw opens its screen now.
        if (HandsOffRequests.takePending(this)) startActivity(Intent(this, HandsOffActivity::class.java))
        else refreshSetup(openIfDue = true)
    }

    /** The Set up this device line; the list opens once after the first join and after a regression (never a gate). */
    private fun refreshSetup(openIfDue: Boolean) {
        Thread {
            val rows = runCatching { SetupChecklist.rows(this) }.getOrNull() ?: return@Thread
            val open = openIfDue && SetupChecklist.shouldOpen(this, model.paired, PendingActions.snapshot().any { !it.launched }, rows)
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                setupRows = rows
                setupLine.show(SetupChecklist.summary(rows))
                if (open && AppForeground.resumed === this) startActivity(Intent(this, SetupActivity::class.java))
            }
        }.start()
    }

    override fun onPause() {
        if (AppForeground.resumed === this) AppForeground.resumed = null
        PendingActions.paused()
        super.onPause()
    }

    override fun onStop() {
        ControllerRelay.get(this).onChange = null
        worker?.observe(null)
        if (bound) unbindService(service)
        bound = false
        worker = null
        super.onStop()
    }

    // Back (and Escape, which Android maps to Back) never stops a running
    // Worker: the screen goes to the background and the service keeps
    // running. Stopping stays the explicit Stop Worker button.
    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (model.wanted || model.busy) {
            keepRunningInBackground()
        } else {
            super.onBackPressed()
        }
    }

    private fun keepRunningInBackground() {
        Toast.makeText(this, "Minion keeps running in the background. Open Minion again to stop it.", Toast.LENGTH_LONG).show()
        if (!moveTaskToBack(true)) finish()
    }

    private fun screen(): View {
        val scroll = ScrollView(this).apply { isFillViewport = true }
        val inset = if (television) 48 else 22
        scroll.setPadding(dp(inset), dp(28), dp(inset), dp(28))
        scroll.clipToPadding = false
        if (Build.VERSION.SDK_INT >= 30) {
            scroll.setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
                view.setPadding(dp(inset) + bars.left, dp(28) + bars.top, dp(inset) + bars.right, dp(28) + bars.bottom)
                insets
            }
        } else {
            scroll.fitsSystemWindows = true
        }
        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        val available = resources.configuration.screenWidthDp - inset * 2
        val width = if (available > 760) dp(760) else FrameLayout.LayoutParams.MATCH_PARENT
        scroll.addView(page, FrameLayout.LayoutParams(width, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        page.addView(label(getString(R.string.app_name), if (television) 36f else 30f, Color.WHITE, true))
        status = label("", if (television) 25f else 21f, mint, true)
        page.addView(status, row(8))
        autostart = label("", 17f, ink)
        page.addView(autostart, row(4))
        notice = label("", 16f, ink)
        notice.accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        page.addView(notice, row(5))

        val details = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = surface("#20272D", "#3A484D")
            setPadding(dp(16), dp(12), dp(16), dp(14))
        }
        page.addView(details, row(20))
        hub = label("", 16f, ink)
        details.addView(hub)
        dialOverride = label("", 16f, ink)
        details.addView(dialOverride, row(8))
        // A registration (epic E2): what to do with the address, the sign-in or confirmation code, the state, and on a
        // television the QR code of the address beside them, all in large type.
        registrationText = label("", if (television) 22f else 16f, Color.WHITE)
        registrationCode = label("", if (television) 40f else 26f, mint, true).apply { typeface = Typeface.MONOSPACE }
        registrationAfter = label("", if (television) 20f else 15f, ink)
        qr = ImageView(this).apply {
            contentDescription = "QR code of the sign-in address"
            visibility = View.GONE
        }
        val registrationWords = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        registrationWords.addView(registrationText)
        registrationWords.addView(registrationCode, row(8))
        registrationWords.addView(registrationAfter, row(8))
        val registration = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        registration.addView(registrationWords, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f))
        registration.addView(qr, LinearLayout.LayoutParams(dp(240), dp(240)).apply { marginStart = dp(16) })
        details.addView(registration, row(8))
        hubWords = label("", 18f, Color.WHITE)
        details.addView(hubWords, row(10))
        workerWords = label("", 18f, Color.WHITE)
        details.addView(workerWords, row(10))
        sessions = label("", 16f, ink)
        details.addView(sessions, row(8))
        usageStatus = label("", 16f, ink)
        details.addView(usageStatus, row(8))
        updateStatus = label("", 16f, ink)
        details.addView(updateStatus, row(8))
        power = label("", 15f, ink)
        details.addView(power, row(8))
        controllerLine = label("", 15f, ink)
        details.addView(controllerLine, row(8))

        done = button("OK, keep running in the background") { keepRunningInBackground() }
        // v0.35.0: the camera reads the QR code of an invitation on the Hub's Add worker page and joins at once.
        scan = button("Scan QR code") { startActivityForResult(Intent(this, ScanActivity::class.java), SCAN_REQUEST) }
        // Epic E1: the invitation code replaced the join token.
        token = button("Use an invitation code") { showJoin(Join.CODE) }
        // Epic E2: register this device by signing in, once the embedded Worker registers.
        signIn = button("Sign in to a Hub") { showJoin(Join.SIGN_IN) }
        chooseProvider = button("Choose an identity provider") { chooseProvider() }
        openSignIn = button("Open the sign-in page") { if (signInPage.isNotEmpty()) openSignIn(signInPage) }
        start = button("Start Worker") { worker?.start() }
        pauseWork = button("Pause work (stay connected)") { worker?.pauseWork() }
        resumeWork = button("Resume work") { worker?.resumeWork() }
        disconnect = button("Disconnect from the Hub (privacy)") { worker?.disconnect() }
        resumeConnection = button("Resume connection") { worker?.resumeConnection() }
        stop = button("Stop Worker") {
            if (model.sessions.toIntOrNull()?.let { it > 0 } == true) {
                AlertDialog.Builder(this)
                    .setTitle("Stop Worker?")
                    .setMessage("The Worker disconnects and closes its terminal sessions." +
                        if (model.boot) " It starts again after the next restart or app update (Enabled)." else "")
                    .setNegativeButton("Cancel", null)
                    .setPositiveButton("Stop") { _, _ -> worker?.stop() }.show()
            } else {
                worker?.stop()
            }
        }
        enable = button(Autostart.enableLabel(running = false)) { worker?.autostart(true) }
        disable = button(Autostart.DISABLE_LABEL) { worker?.autostart(false) }
        installUpdate = button("Install update") { worker?.installUpdate() }
        for (action in listOf(chooseProvider, openSignIn, installUpdate, done, scan, token, signIn, start, enable)) {
            page.addView(action, row(10))
        }

        // AND-25: the local override is a secondary control; the main screen says what is shared. The Hub's Sharing
        // panel changes the same rule from the Worker page.
        shareStatus = label("", 15f, ink)
        share = button("Change sharing") { chooseSharing() }
        // AND-22: the actual Send and Receive state and the layer that restricts it, not a tick; the setting
        // itself is a secondary control that keeps a directional choice.
        filesFolder = label("", 15f, ink)
        fileTransfer = button("Change file transfer") { chooseFileTransfer() }
        appInstallStatus = label("", 15f, ink)
        // AND-02: the private Minion files folder, browsed in the app (Install, Export to Downloads).
        minionFiles = button("Minion files") { startActivity(Intent(this, MinionFilesActivity::class.java)) }
        // DESIGN-15 item 6: the whole device setup in one list; one passive line here, never a gate.
        setupLine = label("", 15f, ink)
        setupButton = button("Set up this device") { startActivity(Intent(this, SetupActivity::class.java)) }
        page.addView(setupLine, row(12))
        page.addView(setupButton, row(2))
        page.addView(shareStatus, row(12))
        page.addView(share, row(2))
        page.addView(filesFolder, row(2))
        page.addView(fileTransfer, row(2))
        page.addView(minionFiles, row(6))
        page.addView(appInstallStatus, row(6))
        reviewUsage = button("Review usage monitoring") { model.usage?.let(::showUsage) }
        page.addView(reviewUsage, row(6))
        forget = button("Forget this Hub") {
            AlertDialog.Builder(this)
                .setTitle("Forget this Hub?")
                .setMessage("This deletes the Worker identity and the saved Hub connection. Remove the old Worker in the Hub as well.")
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Forget") { _, _ -> worker?.forget() }.show()
        }
        page.addView(forget, row(6))
        clearOverride = button("Clear Hub address override and reconnect") {
            AlertDialog.Builder(this)
                .setTitle("Clear the Hub address override?")
                .setMessage("The Worker reconnects at once and looks up the Hub's name with this network's DNS. " +
                    "Terminal sessions and the enrollment stay.")
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Clear") { _, _ -> worker?.clearDialOverride() }.show()
        }
        page.addView(clearOverride, row(6))
        // AND-18: the direct system settings action while the install-source permission is missing, whatever the
        // update policy and the signing.
        allowInstalls = button("Allow Minion to install apps") { openInstallSettings() }
        page.addView(allowInstalls, row(6))
        // Optional notification setup lives here, in the recovery settings, never in a join (Interaction acceptance,
        // AND-21): Android's permission question once on API 33+, else the notification settings (denied before, or
        // the install confirmation channel muted).
        allowNotifications = button("Allow notifications") {
            if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), NOTIFICATION_REQUEST)
            } else {
                openNotificationSettings()
            }
        }
        page.addView(allowNotifications, row(6))
        updatePolicy = button("Updates: Automatic") { choosePolicy() }
        page.addView(updatePolicy, row(6))
        battery = button("Battery: allow Minion to run unrestricted") { openBatterySettings() }
        page.addView(battery, row(6))
        hyperOs = button("HyperOS: keep Minion running") { showHyperOsGuide() }
        page.addView(hyperOs, row(6))
        // The optional paired adb path is the controller's (D18): its screen opens when its build has it.
        deviceControl = button("Device control") {
            runCatching {
                startActivity(Intent().setClassName(cc.nasz.minion.shared.ControllerContract.CONTROLLER_PACKAGE,
                    cc.nasz.minion.shared.ControllerContract.DEVICE_CONTROL_ACTIVITY))
            }
        }.also { page.addView(it, row(6)); it.visibility = View.GONE }
        connectionTitle = label("Connection", 17f, Color.WHITE, true)
        page.addView(connectionTitle, row(22))
        pauseNote = label("", 15f, ink)
        page.addView(pauseNote, row(6))
        // Fixed order; each pair shares one slot (only one of the two shows), so nothing moves when a row appears.
        for (action in listOf(resumeWork, pauseWork, resumeConnection, disconnect, stop, disable)) page.addView(action, row(10))
        return scroll
    }

    private fun render(value: WorkerView) {
        // DESIGN-15 item 6: right after the first join the setup list opens once (never a gate).
        val joinedNow = value.paired && !model.paired && value.reported
        model = value
        if (joinedNow) refreshSetup(openIfDue = AppForeground.resumed === this)
        drawing = true
        status.text = value.status
        val configured = value.hub.isNotBlank()
        val running = value.wanted || value.busy
        autostart.show(if (configured) Autostart.stateLine(running, value.boot) else "")
        notice.show(value.message)
        hub.show(if (value.hub.isBlank()) "No Hub configured" else "Hub\n${value.hub}")
        dialOverride.show(if (value.dialOverride.isBlank()) "" else
            "Hub address override\n${HubDialOverride.describe(value.dialOverride)} (TLS still checks the name)" +
                if (value.dialOverrideError.isBlank()) "" else "\nLast connection error: ${value.dialOverrideError}")
        val registration = value.registration?.screen(television, ZoneId.systemDefault())
        registrationText.show(registration?.text.orEmpty())
        registrationCode.show(registration?.code.orEmpty())
        registrationAfter.show(registration?.after.orEmpty())
        showQr(if (registration?.qr == true) value.registration?.qr.orEmpty() else emptyList())
        signInPage = registration?.open.orEmpty()
        hubWords.show(if (value.hubWords.isBlank()) "" else
            "${if (value.paired) "Hub key words" else "Presented Hub key words"}\n${value.hubWords}")
        workerWords.show(if (value.workerWords.isBlank()) "" else "Worker key words\n${value.workerWords}")
        sessions.show(if (value.sessions.isBlank()) "" else "Terminal sessions  ${value.sessions}")

        usageStatus.show(when (value.usage?.accepted) {
            true -> "Usage monitoring accepted"
            false -> if (value.usage.required) "Usage monitoring pending local acceptance" else "Usage monitoring acceptance is available"
            null -> ""
        })
        done.visible(value.wanted && !value.busy)
        // A saved Hub without an enrollment or a registration, saved or running (a pairing that never finished
        // before the pairing code was retired, epic E6): the stopped Worker enrolls again.
        // A saved registration that waits is never replaced by a new enrollment.
        // AND-30: only a request that still waits hides joining; a rejected, expired or stopped one offers it again.
        val enroll = value.canEnroll()
        // Only with a camera: an Android TV without one does not offer it.
        scan.visible(enroll && hasCamera)
        token.visible(enroll)
        signIn.visible(enroll)
        chooseProvider.visible(registration?.choose == true && !value.busy)
        openSignIn.visible(signInPage.isNotEmpty() && !value.busy)
        start.visible(configured && !value.wanted && !value.busy)
        val connection = PauseControls.buttons(value.pauseMode, value.wanted, value.busy, value.pauseBusy, value.unattended)
        pauseWork.visible(connection.pauseWork)
        resumeWork.visible(connection.resumeWork || (value.pauseError.isNotEmpty() && value.pauseMode == PauseControls.WORK))
        disconnect.visible(connection.disconnect)
        resumeConnection.visible(connection.resumeConnection)
        pauseNote.show(PauseControls.explanation(value.pauseMode, value.pauseError, value.unattended))
        stop.visible(connection.stop)
        stop.text = Autostart.stopLabel(value.boot)
        enable.visible(configured && !value.boot && !value.busy)
        enable.text = Autostart.enableLabel(running)
        disable.visible(configured && value.boot && !value.busy)
        connectionTitle.visible(connection.stop || disable.visibility == View.VISIBLE)
        power.show(if (configured) powerText(value) else "")
        controllerLine.show(ControllerRelay.get(this).state.line())
        deviceControl?.visible(ControllerRelay.get(this).state.dcAvailable)
        // The join the Minion controller handed over during setup (a fully managed device): once, with the usual
        // defaults, the same path as Scan QR code; nothing to tap.
        worker?.let { ControllerLink.join(this, it) }
        battery.visible(configured && !value.busy && BatteryExemption.offer(value.power.exempt))
        hyperOs.visible(configured && !value.busy && xiaomi)
        share.visible(configured && !value.busy)
        shareStatus.show(if (configured && !value.busy) {
            if (value.share) "Sharing: terminal sessions are shared with your Hub (also changeable on the Worker page in the Hub)."
            else "Sharing: no terminal session is shared with your Hub."
        } else "")
        // A local setting: it can be switched off before the first pairing.
        fileTransfer.visible(!value.busy)
        filesFolder.show(if (value.busy) "" else filesLine(value))
        reviewUsage.visible(value.usage?.accepted == false && !value.busy)
        // A saved registration without a saved Hub (a first setup that stopped in between) can be dropped here.
        forget.visible((configured || value.registrationSaved) && !value.wanted && !value.busy)
        clearOverride.visible(value.dialOverride.isNotBlank() && !value.busy)
        val update = value.update
        updateStatus.show(if (configured) updateText(update) else "")
        installUpdate.visible(update.offer && !value.busy)
        installUpdate.text = "Install update ${update.version}".trim()
        appInstallStatus.show(appInstallText(value.appInstall))
        minionFiles.visible(!value.busy && value.filesFolder.isNotBlank())
        allowInstalls.visible(!value.busy && !update.canInstall)
        allowNotifications.visible(!value.busy && !television && !PendingActions.notificationFacts(this).deliverable)
        updatePolicy.visible(configured && !value.busy)
        updatePolicy.text = "Updates: ${update.policy.label}"
        deviceControl?.let {
            it.visible(configured && !value.busy)
            it.text = value.deviceControl.ifEmpty { "Device control: off" }
        }
        val controls = listOfNotNull(
            chooseProvider, openSignIn, installUpdate, done, scan, token, signIn, start, enable, share, fileTransfer, minionFiles,
            reviewUsage, forget, clearOverride, allowInstalls, allowNotifications, updatePolicy, battery, hyperOs, deviceControl,
        )
        for (control in controls) control.isEnabled = worker != null
        val connectionControls = listOf(pauseWork, resumeWork, disconnect, resumeConnection, stop, disable)
        for (control in connectionControls) control.isEnabled = worker != null && connection.enabled
        // The first D-pad focus never lands on a connection control.
        if (television && currentFocus == null) {
            controls.firstOrNull { it.isEnabled && it.visibility == View.VISIBLE }?.requestFocus()
        }
        drawing = false
        // A phone or tablet opens the sign-in in the browser once; back from it, this screen shows the waiting state.
        if (signInPage.isNotEmpty() && !isFinishing && !isDestroyed && worker?.takeHandOff(signInPage) == true) {
            openSignIn(signInPage)
        }
    }

    // The QR code of the sign-in address on a television: the modules with the quiet zone of four, one pixel each,
    // scaled up without smoothing.
    private fun showQr(modules: List<List<Boolean>>) {
        if (modules == qrShown) return
        qrShown = modules
        if (modules.isEmpty()) {
            qr.setImageDrawable(null)
            qr.visibility = View.GONE
            return
        }
        val zone = 4
        val size = modules.size + 2 * zone
        val pixels = IntArray(size * size) { Color.WHITE }
        for ((y, row) in modules.withIndex()) {
            for ((x, dark) in row.withIndex()) if (dark) pixels[(y + zone) * size + x + zone] = Color.BLACK
        }
        val bitmap = Bitmap.createBitmap(pixels, size, size, Bitmap.Config.ARGB_8888)
        qr.setImageDrawable(BitmapDrawable(resources, bitmap).apply { isFilterBitmap = false })
        qr.visibility = View.VISIBLE
    }

    private fun openSignIn(address: String) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(address)).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, "No browser opens the sign-in here. Open the address on another device.", Toast.LENGTH_LONG).show()
        } catch (_: SecurityException) {
            Toast.makeText(this, "No browser opens the sign-in here. Open the address on another device.", Toast.LENGTH_LONG).show()
        }
    }

    // The registration asks which identity provider to sign in with (D-pad: the list of the dialog).
    private fun chooseProvider() {
        val providers = model.registration?.providers.orEmpty()
        if (providers.isEmpty()) return
        AlertDialog.Builder(this)
            .setTitle("Sign in with")
            .setItems(providers.map { it.name.ifBlank { it.id } }.toTypedArray()) { _, which -> worker?.chooseProvider(providers[which].id) }
            .setNegativeButton("Cancel", null)
            .show()
    }

    private fun openInstallSettings() {
        val page = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName"))
        for (intent in listOf(page, Intent(Settings.ACTION_SECURITY_SETTINGS), Intent(Settings.ACTION_SETTINGS))) {
            try {
                startActivity(intent)
                if (intent !== page) {
                    Toast.makeText(this, "Find Install unknown apps (or Unknown sources) and allow ${getString(R.string.app_name)}.",
                        Toast.LENGTH_LONG).show()
                }
                return
            } catch (_: ActivityNotFoundException) {
                // Some TV builds lack the per-app page: try the next one.
            } catch (_: SecurityException) {
            }
        }
        Toast.makeText(this, "Android has no settings page for this. Use adb: appops set $packageName REQUEST_INSTALL_PACKAGES allow",
            Toast.LENGTH_LONG).show()
    }

    // AND-05: Android's own confirmation (D-pad: Update / Install), started only by the resumed screen.
    private fun launchSystem(confirm: Intent): Boolean {
        if (isFinishing || isDestroyed) return false
        return try {
            startActivity(confirm)
            true
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, "Android could not show the install confirmation.", Toast.LENGTH_LONG).show()
            false
        } catch (_: SecurityException) {
            Toast.makeText(this, "Android could not show the install confirmation.", Toast.LENGTH_LONG).show()
            false
        }
    }

    // AND-21: the app's notification settings (the install confirmation channel when only it is muted).
    private fun openNotificationSettings() {
        val facts = PendingActions.notificationFacts(this)
        val channel = Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, packageName).putExtra(Settings.EXTRA_CHANNEL_ID, PendingActions.CHANNEL)
        val app = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
        val details = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName"))
        val list = if (facts.permission == true && facts.channelEnabled == false) listOf(channel, app, details) else listOf(app, details)
        for (intent in list) {
            try {
                startActivity(intent)
                return
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        Toast.makeText(this, "Android has no notification settings page for this.", Toast.LENGTH_LONG).show()
    }

    // AND-07: one settings action, never a prerequisite or a reminder. The direct exemption request only for
    // Minion's own distribution; a Google Play copy opens the standard battery optimization settings.
    @Suppress("DEPRECATION", "BatteryLife")
    private fun openBatterySettings() {
        val installer = runCatching {
            if (Build.VERSION.SDK_INT >= 30) packageManager.getInstallSourceInfo(packageName).installingPackageName
            else packageManager.getInstallerPackageName(packageName)
        }.getOrNull()
        val details = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName"))
        val list = buildList {
            if (BatteryExemption.directRequest(installer)) {
                add(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:$packageName")))
            }
            add(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            add(details)
        }
        for (intent in list) {
            try {
                startActivity(intent)
                return
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        Toast.makeText(this, "Android has no battery settings page for this.", Toast.LENGTH_LONG).show()
    }

    // AND-07: the short HyperOS guide; Android does not report these vendor settings, so the screen shows them unknown.
    private fun showHyperOsGuide() {
        AlertDialog.Builder(this)
            .setTitle("Keep Minion running on HyperOS")
            .setMessage(
                "1. Autostart: in Minion's app settings turn on Autostart.\n" +
                    "2. Battery saver: choose No restrictions for Minion.\n" +
                    "3. Recents: open Recents, long-press Minion and lock it, so that clearing Recents does not close it.\n\n" +
                    "Android does not tell apps these settings, so Minion shows them as unknown."
            )
            .setNegativeButton("Close", null)
            .setPositiveButton("Open app settings") { _, _ ->
                try {
                    startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:$packageName")))
                } catch (_: ActivityNotFoundException) {
                } catch (_: SecurityException) {
                }
            }
            .show()
    }

    // AND-07: the real power facts; vendor settings are unknown.
    private fun powerText(value: WorkerView): String {
        val p = value.power
        fun yesNo(v: Boolean?) = when (v) { true -> "yes"; false -> "no"; null -> "unknown" }
        val battery = when (p.exempt) { true -> "unrestricted"; false -> "optimized"; null -> "unknown" }
        val lines = mutableListOf(
            "Power  battery use: $battery · charging: ${yesNo(p.charging)} · device idle: ${yesNo(p.idle)} · " +
                "background restricted: ${yesNo(p.backgroundRestricted)} · keep-awake: ${if (p.wakeLockHeld) "held" else "not held"}",
        )
        val times = mutableListOf<String>()
        if (p.lastNetworkTransition.isNotBlank()) times.add("last network change: ${p.lastNetworkTransition}")
        if (p.lastHeartbeat.isNotBlank()) times.add("last Hub heartbeat: ${p.lastHeartbeat}")
        if (times.isNotEmpty()) lines.add(times.joinToString(" · "))
        if (xiaomi) lines.add("HyperOS autostart and Recents lock: unknown (Android does not report them)")
        if (value.startupRejected.isNotBlank()) {
            lines.add("Android refused a start in the background (${value.startupRejected}); Minion retries and starts when opened.")
        }
        return lines.joinToString("\n")
    }

    private fun choosePolicy() {
        // AND-38: Ask is the legacy choice the Hub migrates to Hub Manual; offered only while it is still the setting.
        val choices = UpdatePolicy.entries.filter { it != UpdatePolicy.ASK || model.update.policy == UpdatePolicy.ASK }
        AlertDialog.Builder(this)
            .setTitle("Updates on this device")
            .setSingleChoiceItems(choices.map { it.label }.toTypedArray(), choices.indexOf(model.update.policy)) { dialog, which ->
                worker?.updatePolicy(choices[which])
                dialog.dismiss()
            }
            .setNegativeButton("Cancel", null)
            .show()
    }

    // The latest app install from Minion files, and where Android's confirmation is when it asks (AND-05, AND-21).
    private fun appInstallText(v: AppInstallView): String {
        if (v.state.isEmpty()) return ""
        val state = when (v.state) {
            AppJobState.WAITING -> "waits for Android's confirmation"
            AppJobState.QUEUED -> "queued"
            AppJobState.CHECKING -> "checking"
            AppJobState.INSTALLING -> "installing"
            AppJobState.INSTALLED -> "installed"
            AppJobState.ALREADY_INSTALLED -> "already installed"
            else -> v.state.replace('_', ' ')
        }
        // DESIGN-15: where Android asks for a tap, Minion offers the way to installs nobody confirms.
        val offer = if (v.state == AppJobState.WAITING && !ControllerRelay.get(this).state.ready)
            "\nMake this device hands-off (Set up this device) and installs need nobody at the device." else ""
        return "App install ${v.label}: $state" + (if (v.reason.isBlank() || v.state == AppJobState.INSTALLING) "" else "\n${v.reason}") + offer
    }

    private fun updateText(update: UpdateView): String {
        val lines = mutableListOf("Updates  ${update.policy.label}")
        if (!update.selfSigned) lines.add("Self-update needs the release-signed app")
        else lines.add("Install unknown apps  ${if (update.canInstall) "allowed" else "not allowed"}")
        val version = update.version
        val state = when (update.state) {
            "" -> ""
            ApkUpdater.WAITING_APPROVAL -> "ready; waits for Install update (legacy Ask setting)"
            ApkUpdater.WAITING_IDLE -> "waits until the terminal sessions are idle"
            ApkUpdater.WAITING_THROTTLE -> "waits for Android's 60 s gap between silent updates"
            ApkUpdater.READY -> "waits until no session is busy"
            ApkUpdater.INSTALLING -> "installing"
            ApkUpdater.NEEDS_CONFIRMATION -> "waits for Android's confirmation"
            ApkUpdater.WAITING_UNLOCK -> "held back by Android in the background; runs again when you unlock or open Minion"
            ApkUpdater.INSTALLED -> "installed"
            ApkUpdater.DECLINED -> "declined in Android's confirmation"
            ApkUpdater.CANCELLED -> "cancelled"
            ApkUpdater.ABORTED -> "aborted by Android (cause unknown)"
            ApkUpdater.OS_BLOCKED -> "blocked by Android"
            ApkUpdater.INCOMPATIBLE -> "incompatible with this device"
            ApkUpdater.REFUSED -> "refused"
            ApkUpdater.FAILED -> "failed"
            ApkUpdater.BLOCKED -> "blocked"
            ApkUpdater.OFF -> "not installed (updates are off)"
            ApkUpdater.INTERRUPTED -> "interrupted"
            else -> update.state
        }
        if (state.isNotEmpty()) {
            lines.add("Update $version: $state" + if (update.reason.isBlank() || update.state == ApkUpdater.INSTALLING) "" else
                "\n${update.reason}")
            // AND-38: the restart impact inline, instead of a confirmation dialog.
            if (update.requestPresent && update.state !in setOf(ApkUpdater.INSTALLED, ApkUpdater.INSTALLING)) {
                lines.add(UpdateChecks.restartImpact(update.sessions))
            }
        } else if (update.lastResult.isNotBlank()) {
            lines.add(update.lastResult)
        }
        return lines.joinToString("\n")
    }

    // Change sharing: all sessions or none, the current one selected.
    private fun chooseSharing() {
        AlertDialog.Builder(this)
            .setTitle("Share terminal sessions with the Hub")
            .setSingleChoiceItems(arrayOf("Share all sessions", "Share no session"), if (model.share) 0 else 1) { dialog, which ->
                worker?.share(which == 0)
                dialog.dismiss()
            }
            .setNegativeButton("Cancel", null)
            .show()
    }

    // Change file transfer: the four saved values of this device's setting, the current one selected.
    private fun chooseFileTransfer() {
        val choices = FileTransferStatus.CHOICES
        AlertDialog.Builder(this)
            .setTitle("File transfer on this device")
            .setSingleChoiceItems(choices.map { it.label }.toTypedArray(), FileTransferStatus.choiceIndex(model.fileTransfer)) { dialog, which ->
                worker?.fileTransfer(choices[which].mode)
                dialog.dismiss()
            }
            .setNegativeButton("Cancel", null)
            .show()
    }

    // The file transfer lines: Send and Receive, the layer that restricts a
    // direction (AND-22), and the folder files move in and out of.
    private fun filesLine(value: WorkerView): String {
        val lines = mutableListOf("File transfer")
        val hub = HubPolicy.files(this)
        lines.addAll(FileTransferStatus.lines(value.fileTransfer, value.filesUnavailable, hub.send, hub.receive))
        if (value.filesFolder.isNotBlank()) {
            lines.add("Files move only in and out of this folder (~/Minion files in a terminal session):\n${value.filesFolder}")
        }
        return lines.joinToString("\n")
    }

    // CODE: the Hub address and an invitation code (epic E1). The code is a secret: hidden input, a secure window,
    // no autofill, no saved state. SIGN_IN: the Hub address, then the sign-in that registers this device (epic E2).
    // The pairing code and the join token were retired (epic E6).
    private enum class Join { CODE, SIGN_IN }

    private fun showJoin(kind: Join) {
        val byCode = kind == Join.CODE
        val input = EditText(this).apply {
            hint = "https://hub.example"
            setSingleLine()
            filters = arrayOf(InputFilter.LengthFilter(1024))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            imeOptions = EditorInfo.IME_ACTION_DONE or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        }
        val codeInput = EditText(this).apply {
            id = View.generateViewId()
            hint = "Invitation code, such as MN-XXXX-XXXX"
            setSingleLine()
            filters = arrayOf(InputFilter.LengthFilter(64))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            imeOptions = EditorInfo.IME_ACTION_DONE or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        }
        // The Hub's key (its six words or 52 characters), optional: needed to sign in at a Hub whose certificate
        // this device cannot verify. Not a secret; passed as --hub-fingerprint.
        val keyInput = EditText(this).apply {
            id = View.generateViewId()
            hint = "Hub key (optional): its six words or 52 characters"
            setSingleLine()
            filters = arrayOf(InputFilter.LengthFilter(256))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
            imeOptions = EditorInfo.IME_ACTION_DONE or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        }
        val notice = label(JoinDefaults.NOTICE, 16f, ink)
        val details = button("What is shared?") { showUsageDisclosure() }
        val overrideHelp = TextView(this).apply {
            text = "Advanced: Hub address override (optional)\n" +
                "Use only when this network's DNS cannot find the Hub. Enter the Hub's IP address, such as 192.0.2.10; " +
                "the name comes from the Hub URL. " +
                "TLS still checks the Hub's certificate name."
            textSize = 16f
        }
        // A plain text field: the D-pad reaches it in form order and the
        // on-screen keyboard of a TV remote can type it.
        val overrideInput = EditText(this).apply {
            id = View.generateViewId()
            hint = "IP address (leave empty for none)"
            setSingleLine()
            filters = arrayOf(InputFilter.LengthFilter(64))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            imeOptions = EditorInfo.IME_ACTION_DONE or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
        }
        val form = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(22), dp(12), dp(22), 0)
            addView(input)
            if (byCode) addView(codeInput, row(8))
            addView(keyInput, row(8))
            addView(notice, row(12))
            addView(details, row(8))
            addView(overrideHelp, row(16))
            addView(overrideInput, row(4))
        }
        val dialog = AlertDialog.Builder(this)
            .setTitle(when (kind) {
                Join.SIGN_IN -> "Sign in to a Hub"
                Join.CODE -> "Join a Hub"
            })
            .setView(ScrollView(this).apply { addView(form) })
            .setNegativeButton("Cancel", null)
            .setPositiveButton(when (kind) {
                Join.SIGN_IN -> "Sign in"
                Join.CODE -> "Join"
            }, null)
            .create()
        if (byCode) dialog.window?.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        dialog.setOnShowListener {
            val submit = dialog.getButton(AlertDialog.BUTTON_POSITIVE)
            submit.setOnClickListener {
                val value = input.text.toString().trim()
                if (!validServer(value)) {
                    input.error = "Enter a full Hub URL, such as https://hub.example"
                    return@setOnClickListener
                }
                val code = if (byCode) InvitationCode.parse(codeInput.text.toString().trim()) else null
                if (byCode && code == null) {
                    codeInput.error = "Enter the invitation code from the Hub's Add worker page, such as MN-XXXX-XXXX."
                    codeInput.requestFocus()
                    return@setOnClickListener
                }
                val overrideText = overrideInput.text.toString().trim()
                var dialValue = ""
                if (overrideText.isNotEmpty()) {
                    val host = HubDialOverride.hostOfServer(value)
                    val address = HubDialOverride.address(overrideText)
                    if (host == null) {
                        overrideInput.error = "The Hub address has no hostname to override. Leave this field empty."
                        overrideInput.requestFocus()
                        return@setOnClickListener
                    }
                    if (address == null) {
                        overrideInput.error = "Enter an IPv4 or IPv6 address, such as 192.0.2.10, without a port."
                        overrideInput.requestFocus()
                        return@setOnClickListener
                    }
                    dialValue = "$host=$address"
                }
                val target = worker ?: return@setOnClickListener
                val hubKey = keyInput.text.toString().trim()
                when (kind) {
                    Join.CODE -> target.joinWithCode(value, code ?: return@setOnClickListener, JoinDefaults.SHARE,
                        JoinDefaults.ACCEPT_USAGE, dialValue, hubKey)
                    Join.SIGN_IN -> target.register(value, JoinDefaults.SHARE, JoinDefaults.ACCEPT_USAGE, dialValue, hubKey)
                }
                input.text.clear()
                codeInput.text.clear()
                // No permission question on submission (Interaction acceptance): notifications are optional and
                // set up from "Allow notifications" on the main screen.
                dialog.dismiss()
            }
            val done = TextView.OnEditorActionListener { _, action, _ ->
                if (action != EditorInfo.IME_ACTION_DONE) false else {
                    submit.performClick()
                    true
                }
            }
            input.setOnEditorActionListener(done)
            codeInput.setOnEditorActionListener(done)
            keyInput.setOnEditorActionListener(done)
            overrideInput.setOnEditorActionListener(done)
        }
        dialog.setOnDismissListener {
            input.text.clear()
            codeInput.text.clear()
        }
        dialog.show()
    }

    private fun showUsage(registration: UsageRegistration) {
        val message = getString(R.string.usage_enrollment_disclosure) +
            "\n\nHub fingerprint\n${registration.hubFingerprint}" +
            "\n\nWorker registration\n${registration.workerId}" +
            "\n\nOwner\n${registration.owner}"
        AlertDialog.Builder(this)
            .setTitle("Usage monitoring")
            .setMessage(message)
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Accept") { _, _ -> worker?.acceptUsage(registration) }
            .show()
    }

    private fun validServer(value: String): Boolean = runCatching {
        val uri = URI(value)
        uri.scheme in setOf("https", "http", "wss", "ws") && uri.host != null &&
            uri.userInfo == null && uri.rawQuery == null && uri.rawFragment == null
    }.getOrDefault(false)

    private fun TextView.show(value: String) {
        text = value
        visible(value.isNotEmpty())
    }

    private fun View.visible(show: Boolean) {
        visibility = if (show) View.VISIBLE else View.GONE
    }

    private fun label(text: String, size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        this.text = text
        textSize = size
        setTextColor(color)
        setLineSpacing(dp(2).toFloat(), 1f)
        if (bold) setTypeface(typeface, Typeface.BOLD)
    }

    private fun button(text: String, action: () -> Unit) = Button(this).apply {
        id = View.generateViewId()
        this.text = text
        isAllCaps = false
        minHeight = dp(48)
        textSize = if (television) 18f else 16f
        gravity = Gravity.CENTER_VERTICAL or Gravity.START
        setPadding(dp(16), dp(8), dp(16), dp(8))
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

    private val hasCamera by lazy { packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) }

    private val xiaomi by lazy { Build.MANUFACTURER.lowercase() in setOf("xiaomi", "redmi", "poco") }

    private companion object {
        // The request code of the scan screen.
        const val SCAN_REQUEST = 21
        // The removed start-on-boot question's pending flag (A112), dropped on start.
        const val OLD_BOOT_QUESTION = "boot_question_pending"
        // The removed "Allow Minion to install updates" question's answered flag (AND-18), dropped on start.
        const val OLD_INSTALL_SETUP_ASKED = "install_setup_asked"
        // The request code of Allow notifications.
        const val NOTIFICATION_REQUEST = 22
    }
}

// "What is shared?" of the join screens: usage monitoring and session sharing, the two defaults of a join. onDismiss
// runs when the dialog closes (the scan screen holds scanning while it is open).
internal fun Activity.showUsageDisclosure(onDismiss: (() -> Unit)? = null) {
    AlertDialog.Builder(this)
        .setTitle("What is shared")
        .setMessage(getString(R.string.usage_enrollment_disclosure) + "\n\n" + JoinDefaults.SHARING)
        .setPositiveButton("OK", null)
        .setOnDismissListener { onDismiss?.invoke() }
        .show()
}
