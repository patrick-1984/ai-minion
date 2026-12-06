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
import android.widget.CheckBox
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import cc.nasz.minion.devicecontrol.DeviceControl
import java.net.URI
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

class MainActivity : Activity() {
    private var worker: WorkerService.LocalBinder? = null
    private var bound = false
    private var model = WorkerView()
    private var drawing = false
    private var television = false
    private var installQuestion: AlertDialog? = null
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
    private lateinit var pairing: TextView
    private lateinit var expires: TextView
    private lateinit var registrationText: TextView
    private lateinit var registrationCode: TextView
    private lateinit var registrationAfter: TextView
    private lateinit var qr: ImageView
    private lateinit var sessions: TextView
    private lateinit var usageStatus: TextView
    private lateinit var updateStatus: TextView
    private lateinit var installUpdate: Button
    private lateinit var installApp: Button
    private lateinit var allowInstalls: Button
    private lateinit var updatePolicy: Button
    private lateinit var share: CheckBox
    private lateinit var fileTransfer: CheckBox
    private lateinit var filesFolder: TextView
    private lateinit var done: Button
    private lateinit var pair: Button
    private lateinit var token: Button
    private lateinit var signIn: Button
    private lateinit var chooseProvider: Button
    private lateinit var openSignIn: Button
    private lateinit var start: Button
    private lateinit var pause: Button
    private lateinit var stop: Button
    private lateinit var enable: Button
    private lateinit var disable: Button
    private lateinit var forget: Button
    private lateinit var clearOverride: Button
    private lateinit var reviewUsage: Button
    // Only in -PminionDeviceControl=true builds (BuildConfig.DEVICE_CONTROL); never created otherwise.
    private var deviceControl: Button? = null

    private val service = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, binder: IBinder) {
            worker = binder as WorkerService.LocalBinder
            worker?.observe(::render)
            worker?.opened()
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
        workerPreferences(this).edit().remove(OLD_BOOT_QUESTION).apply()
        setContentView(screen())
        render(model)
    }

    override fun onStart() {
        super.onStart()
        bound = bindService(Intent(this, WorkerService::class.java), service, Context.BIND_AUTO_CREATE)
    }

    override fun onResume() {
        super.onResume()
        // Only the visible screen may start the system confirmation.
        val updater = ApkUpdater.get(this)
        updater.launcher = ::confirmUpdate
        // Back from the Install unknown apps page: read the switch again.
        updater.refresh()
        AppInstaller.get(this).launcher = ::confirmUpdate
    }

    override fun onPause() {
        ApkUpdater.get(this).launcher = null
        AppInstaller.get(this).launcher = null
        super.onPause()
    }

    override fun onStop() {
        worker?.observe(null)
        if (bound) unbindService(service)
        bound = false
        worker = null
        super.onStop()
    }

    override fun onDestroy() {
        // A question still open is asked again by the next screen.
        installQuestion?.dismiss()
        installQuestion = null
        super.onDestroy()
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
        pairing = label("", if (television) 32f else 26f, mint, true).apply { typeface = Typeface.MONOSPACE }
        details.addView(pairing, row(8))
        expires = label("", 15f, ink)
        details.addView(expires, row(4))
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

        done = button("OK, keep running in the background") { keepRunningInBackground() }
        pair = button("Pair with a Hub") { showJoin(Join.PAIR) }
        // Epic E1: the invitation code replaced the join token.
        token = button("Use an invitation code") { showJoin(Join.CODE) }
        // Epic E2: register this device by signing in, once the embedded Worker registers.
        signIn = button("Sign in to a Hub") { showJoin(Join.SIGN_IN) }
        chooseProvider = button("Choose an identity provider") { chooseProvider() }
        openSignIn = button("Open the sign-in page") { if (signInPage.isNotEmpty()) openSignIn(signInPage) }
        start = button("Start Worker") { worker?.start() }
        pause = button("Pause") { worker?.pause(model.status == "Paused") }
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
        installUpdate = button("Install update") { installUpdateNow() }
        // An app install from Minion files waits for the system confirmation (D-pad: no touch on TV).
        installApp = button("Install app") { worker?.confirmAppInstall() }
        for (action in listOf(chooseProvider, openSignIn, installApp, installUpdate, done, pair, token, signIn, start, pause, stop, enable,
            disable)) page.addView(action, row(10))

        share = CheckBox(this).apply {
            text = "Share terminal sessions with the Hub"
            textSize = if (television) 18f else 16f
            minHeight = dp(48)
            setOnCheckedChangeListener { _, value -> if (!drawing) worker?.share(value) }
        }
        fileTransfer = CheckBox(this).apply {
            text = "Allow file transfer (Minion files folder)"
            textSize = if (television) 18f else 16f
            minHeight = dp(48)
            setOnCheckedChangeListener { _, value -> if (!drawing) worker?.fileTransfer(value) }
        }
        filesFolder = label("", 15f, ink)
        page.addView(share, row(12))
        page.addView(fileTransfer, row(2))
        page.addView(filesFolder, row(2))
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
        clearOverride = button("Clear Hub address override") {
            AlertDialog.Builder(this)
                .setTitle("Clear the Hub address override?")
                .setMessage("The Worker looks up the Hub's name with this network's DNS again from its next start.")
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Clear") { _, _ -> worker?.clearDialOverride() }.show()
        }
        page.addView(clearOverride, row(6))
        allowInstalls = button("Allow Minion to install updates") { openInstallSettings() }
        page.addView(allowInstalls, row(6))
        updatePolicy = button("Updates: Automatic") { choosePolicy() }
        page.addView(updatePolicy, row(6))
        if (DeviceControl.available) {
            deviceControl = button("Device control") {
                startActivity(Intent().setClassName(this, "cc.nasz.minion.devicecontrol.DeviceControlActivity"))
            }.also { page.addView(it, row(6)) }
        }
        return scroll
    }

    private fun render(value: WorkerView) {
        model = value
        drawing = true
        status.text = value.status
        val configured = value.hub.isNotBlank()
        val running = value.wanted || value.busy
        autostart.show(if (configured) Autostart.stateLine(running, value.boot) else "")
        notice.show(value.message)
        hub.show(if (value.hub.isBlank()) "No Hub configured" else "Hub\n${value.hub}")
        dialOverride.show(if (value.dialOverride.isBlank()) "" else
            "Hub address override\n${HubDialOverride.describe(value.dialOverride)} (TLS still checks the name)")
        if (value.code.isBlank()) {
            pairing.show("")
            expires.show("")
            window.clearFlags(WindowManager.LayoutParams.FLAG_SECURE)
        } else {
            window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
            pairing.show(value.code)
            val deadline = runCatching {
                DateTimeFormatter.ofPattern("h:mm a").withZone(ZoneId.systemDefault()).format(Instant.parse(value.expires))
            }.getOrNull()
            expires.show("Compare the Hub words, then enter this code in Workers > Add worker." +
                if (deadline == null) "" else " Expires at $deadline.")
        }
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
        done.visible(value.wanted && !value.busy && value.code.isBlank())
        // The embedded Worker takes invitation codes, so it pairs with a pairing code only on a terminal.
        pair.visible(false)
        token.visible(!configured && !value.busy)
        signIn.visible(!configured && !value.busy)
        chooseProvider.visible(registration?.choose == true && !value.busy)
        openSignIn.visible(signInPage.isNotEmpty() && !value.busy)
        start.visible(configured && !value.wanted && !value.busy)
        pause.visible(value.wanted && !value.busy)
        pause.text = if (value.status == "Paused") "Resume" else "Pause"
        stop.visible(running)
        stop.text = Autostart.stopLabel(value.boot)
        enable.visible(configured && !value.boot && !value.busy)
        enable.text = Autostart.enableLabel(running)
        disable.visible(configured && value.boot && !value.busy)
        share.visible(configured && !value.busy)
        // A local setting: it can be switched off before the first pairing.
        fileTransfer.visible(!value.busy)
        filesFolder.show(if (value.busy) "" else filesLine(value))
        reviewUsage.visible(value.usage?.accepted == false && !value.busy)
        forget.visible(configured && !value.wanted && !value.busy)
        clearOverride.visible(value.dialOverride.isNotBlank() && !value.wanted && !value.busy)
        val update = value.update
        updateStatus.show(if (configured) updateText(update) else "")
        installUpdate.visible(update.offer && !value.busy)
        installUpdate.text = if (update.state == ApkUpdater.NEEDS_CONFIRMATION) "Install update ${update.version} (confirm)"
            else "Install update ${update.version}".trim()
        installApp.visible(value.appInstall.offer)
        installApp.text = "Install ${value.appInstall.label}".trim()
        allowInstalls.visible(configured && !update.canInstall && update.selfSigned && update.policy != UpdatePolicy.OFF)
        updatePolicy.visible(configured && !value.busy)
        updatePolicy.text = "Updates: ${update.policy.label}"
        deviceControl?.let {
            it.visible(configured && !value.busy)
            it.text = value.deviceControl.ifEmpty { "Device control: off" }
        }
        val controls = listOfNotNull(
            chooseProvider, openSignIn, installApp, installUpdate, done, pair, token, signIn, start, pause, stop, enable, disable, share, fileTransfer,
            reviewUsage, forget, clearOverride, allowInstalls, updatePolicy, deviceControl,
        )
        for (control in controls) control.isEnabled = worker != null
        if (television && currentFocus == null) {
            controls.firstOrNull { it.isEnabled && it.visibility == View.VISIBLE }?.requestFocus()
        }
        share.isChecked = value.share
        // Default on: unknown ("") shows the Worker's default.
        fileTransfer.isChecked = value.fileTransfer != NativeWorker.FILE_TRANSFER_OFF
        drawing = false
        // A phone or tablet opens the sign-in in the browser once; back from it, this screen shows the waiting state.
        if (signInPage.isNotEmpty() && !isFinishing && !isDestroyed && worker?.takeHandOff(signInPage) == true) {
            openSignIn(signInPage)
        }
        // Not over a pairing in progress: only once the Hub knows this Worker.
        if (configured && value.paired && value.code.isBlank() && !value.busy && worker != null && installQuestion == null &&
            !update.canInstall && update.selfSigned && update.policy != UpdatePolicy.OFF && !isFinishing && !isDestroyed &&
            !workerPreferences(this).getBoolean(INSTALL_SETUP_ASKED, false)) {
            askInstallSetup()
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

    // The one-time setup step of self-updates: Android asks the user once to
    // allow Install unknown apps for Minion. Asked once; the button below
    // the status stays while the switch is off.
    private fun askInstallSetup() {
        val answered = {
            installQuestion = null
            workerPreferences(this).edit().putBoolean(INSTALL_SETUP_ASKED, true).apply()
        }
        val dialog = AlertDialog.Builder(this)
            .setTitle("Allow Minion to install updates")
            .setMessage(
                "Minion can update itself when the Hub offers a new version, so you never install an APK by hand again.\n\n" +
                    "Android asks once: on the next page turn on \"Allow from this source\" for ${getString(R.string.app_name)}, " +
                    "then press Back to return here.\n\n" +
                    "You can change this later: Updates on the Minion screen, or the same Android setting."
            )
            .setNegativeButton("Not now") { _, _ -> answered() }
            .setPositiveButton("Open settings") { _, _ ->
                answered()
                openInstallSettings()
            }
            .setOnCancelListener { answered() }
            .create()
        dialog.setCanceledOnTouchOutside(false)
        dialog.setOnShowListener { dialog.getButton(AlertDialog.BUTTON_POSITIVE).requestFocus() }
        installQuestion = dialog
        dialog.show()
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

    private fun installUpdateNow() {
        val update = model.update
        val sessions = model.sessions.toIntOrNull() ?: 0
        if (update.state == ApkUpdater.NEEDS_CONFIRMATION || sessions <= 0) {
            worker?.installUpdate()
            return
        }
        AlertDialog.Builder(this)
            .setTitle("Install update ${update.version}?")
            .setMessage(
                "The update restarts Minion. $sessions terminal ${if (sessions == 1) "session ends" else "sessions end"}, " +
                    "with the programs running in them. Kept sessions come back with their windows and folders."
            )
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Install") { _, _ -> worker?.installUpdate() }
            .show()
    }

    // Launches the system's "Do you want to update this app?" (D-pad: Update).
    private fun confirmUpdate(confirm: Intent) {
        if (isFinishing || isDestroyed) return
        try {
            startActivity(confirm)
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, "Android could not show the install confirmation.", Toast.LENGTH_LONG).show()
        } catch (_: SecurityException) {
            Toast.makeText(this, "Android could not show the install confirmation.", Toast.LENGTH_LONG).show()
        }
    }

    private fun choosePolicy() {
        val choices = UpdatePolicy.entries
        AlertDialog.Builder(this)
            .setTitle("Updates on this device")
            .setSingleChoiceItems(choices.map { it.label }.toTypedArray(), choices.indexOf(model.update.policy)) { dialog, which ->
                worker?.updatePolicy(choices[which])
                dialog.dismiss()
            }
            .setNegativeButton("Cancel", null)
            .show()
    }

    private fun updateText(update: UpdateView): String {
        val lines = mutableListOf("Updates  ${update.policy.label}")
        if (!update.selfSigned) lines.add("Self-update needs the release-signed app")
        else lines.add("Install unknown apps  ${if (update.canInstall) "allowed" else "not allowed"}")
        val version = update.version
        val state = when (update.state) {
            "" -> ""
            ApkUpdater.WAITING_APPROVAL -> "ready to install"
            ApkUpdater.WAITING_IDLE -> "waits until the terminal sessions are idle"
            ApkUpdater.WAITING_THROTTLE -> "waits a moment"
            ApkUpdater.INSTALLING -> "installing"
            ApkUpdater.NEEDS_CONFIRMATION -> "confirm it with Install update"
            ApkUpdater.INSTALLED -> "installed"
            ApkUpdater.DECLINED -> "cancelled"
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
        } else if (update.lastResult.isNotBlank()) {
            lines.add(update.lastResult)
        }
        return lines.joinToString("\n")
    }

    // The folder line under the file transfer setting: the folder, a one-way
    // value saved with the CLI, and why this device cannot transfer files.
    private fun filesLine(value: WorkerView): String {
        val lines = mutableListOf<String>()
        if (value.filesUnavailable.isNotBlank()) {
            lines.add("Not supported on this device (${value.filesUnavailable})")
        }
        when (value.fileTransfer) {
            NativeWorker.FILE_TRANSFER_SEND_ONLY -> lines.add("Send only: files may leave this device, none arrive.")
            NativeWorker.FILE_TRANSFER_RECEIVE_ONLY -> lines.add("Receive only: files may arrive on this device, none leave.")
        }
        if (value.filesFolder.isNotBlank()) {
            lines.add("Files move only in and out of this folder (~/Minion files in a terminal session):\n${value.filesFolder}")
        }
        return lines.joinToString("\n")
    }

    // PAIR: the Hub address, then a pairing code on the screen. TOKEN: a join token. CODE: the Hub address and an
    // invitation code (epic E1). The token and the code are secrets: hidden input, a secure window, no autofill,
    // no saved state. SIGN_IN: the Hub address, then the sign-in that registers this device (epic E2).
    private enum class Join { PAIR, TOKEN, CODE, SIGN_IN }

    private fun showJoin(kind: Join) {
        val byToken = kind == Join.TOKEN
        val byCode = kind == Join.CODE
        val bySignIn = kind == Join.SIGN_IN
        val input = EditText(this).apply {
            hint = if (byToken) "Paste the join token" else "https://hub.example"
            setSingleLine()
            filters = arrayOf(InputFilter.LengthFilter(if (byToken) 4096 else 1024))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            inputType = InputType.TYPE_CLASS_TEXT or if (byToken) {
                InputType.TYPE_TEXT_VARIATION_PASSWORD
            } else InputType.TYPE_TEXT_VARIATION_URI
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
        val selection = CheckBox(this).apply {
            text = "Share this device's terminal sessions with the Hub"
            isChecked = true
        }
        val disclosure = TextView(this).apply {
            setText(R.string.usage_enrollment_disclosure)
            textSize = 16f
        }
        val usage = CheckBox(this).apply {
            setText(R.string.accept_usage_enrollment)
            isSaveEnabled = false
            setOnCheckedChangeListener { _, checked -> if (checked) error = null }
        }
        val overrideHelp = TextView(this).apply {
            text = "Advanced: Hub address override (optional)\n" +
                "Use only when this network's DNS cannot find the Hub. Enter the Hub's IP address, such as 192.0.2.10; " +
                (if (byCode || bySignIn) "the name comes from the Hub URL. " else "the name comes from the Hub URL or the join token. ") +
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
            if (byCode || bySignIn) addView(keyInput, row(8))
            addView(disclosure, row(12))
            addView(usage, row(8))
            addView(selection, row(12))
            addView(overrideHelp, row(16))
            addView(overrideInput, row(4))
        }
        val dialog = AlertDialog.Builder(this)
            .setTitle(when (kind) {
                Join.PAIR -> "Pair with a Hub"
                Join.SIGN_IN -> "Sign in to a Hub"
                else -> "Join a Hub"
            })
            .setView(ScrollView(this).apply { addView(form) })
            .setNegativeButton("Cancel", null)
            .setPositiveButton(when (kind) {
                Join.PAIR -> "Show pairing code"
                Join.SIGN_IN -> "Sign in"
                else -> "Join"
            }, null)
            .create()
        if (byToken || byCode) dialog.window?.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        dialog.setOnShowListener {
            val submit = dialog.getButton(AlertDialog.BUTTON_POSITIVE)
            submit.setOnClickListener {
                val value = input.text.toString().trim()
                val valid = if (byToken) value.startsWith("mnj1-") && value.none(Char::isWhitespace)
                    else validServer(value)
                if (!valid) {
                    input.error = if (byToken) "Paste a Minion join token from the Hub." else "Enter a full Hub URL, such as https://hub.example"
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
                    val host = if (byToken) HubDialOverride.hostOfToken(value) else HubDialOverride.hostOfServer(value)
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
                if (!usage.isChecked) {
                    usage.error = getString(R.string.usage_enrollment_required)
                    usage.requestFocus()
                    return@setOnClickListener
                }
                val target = worker ?: return@setOnClickListener
                val selectionValue = if (selection.isChecked) "all" else "none"
                when (kind) {
                    Join.TOKEN -> target.join(value, selectionValue, usage.isChecked, dialValue)
                    Join.CODE -> target.joinWithCode(value, code ?: return@setOnClickListener, selectionValue, usage.isChecked, dialValue,
                        keyInput.text.toString().trim())
                    Join.PAIR -> target.pair(value, selectionValue, usage.isChecked, dialValue)
                    Join.SIGN_IN -> target.register(value, selectionValue, usage.isChecked, dialValue, keyInput.text.toString().trim())
                }
                input.text.clear()
                codeInput.text.clear()
                dialog.dismiss()
                if (!television && Build.VERSION.SDK_INT >= 33 &&
                    checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
                    !workerPreferences(this).getBoolean("notification_asked", false)) {
                    workerPreferences(this).edit().putBoolean("notification_asked", true).apply()
                    requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
                }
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

    private companion object {
        // The removed start-on-boot question's pending flag (A112), dropped on start.
        const val OLD_BOOT_QUESTION = "boot_question_pending"
        // Set when the one-time "Allow Minion to install updates" question was answered.
        const val INSTALL_SETUP_ASKED = "install_setup_asked"
    }
}
