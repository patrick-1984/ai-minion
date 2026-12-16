// Device control screen (D-pad): enable with one action and the plain statement inline, the transport in use (legacy
// adb on 127.0.0.1:5555 or Wireless debugging TLS) and the first-connection hint for the TV dialog; Pair is the one
// local action of the optional paired path (AND-33): in-app code entry with Settings beside it on a tablet, the
// overlay keypad only as a TV convenience where Android allows it; manual connection port, status, disable, Forget
// guidance. Managed package operations need none of this (the Minion controller). Declared only in -PminionDeviceControl=true builds; exported
// only to holders of the signature permission cc.nasz.minion.permission.CONTROLLER (the Minion app opens it).
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.devicecontrol

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.text.InputFilter
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

class DeviceControlActivity : Activity() {
    private lateinit var control: DeviceControl
    private val main = Handler(Looper.getMainLooper())
    private lateinit var status: TextView
    private lateinit var detail: TextView
    private lateinit var notice: TextView
    private lateinit var enable: Button
    private lateinit var pair: Button
    private lateinit var port: Button
    private lateinit var disable: Button
    private lateinit var forget: Button
    private var overlay: PairingOverlay? = null
    private val listener: () -> Unit = { main.post { render() } }
    private val tick = object : Runnable { override fun run() { render(); main.postDelayed(this, 2_000) } }
    /** Opened by Make this device hands-off (DESIGN-15): the pairing opens at once and the screen closes when paired. */
    private var handsOff = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (!DeviceControl.available) { finish(); return }
        control = DeviceControl.get(this)
        setContentView(screen())
        handsOff = intent?.getBooleanExtra(cc.nasz.minion.shared.ControllerContract.EXTRA_HANDSOFF, false) == true
        if (handsOff && savedInstanceState == null) {
            if (!control.setup) control.setSetup(true)
            main.post { pairInApp() }
        }
    }

    override fun onStart() {
        super.onStart()
        if (!DeviceControl.available) return
        control.observe(listener)
        main.post(tick)
    }

    override fun onStop() {
        if (DeviceControl.available) control.unobserve(listener)
        main.removeCallbacks(tick)
        super.onStop()
    }

    private fun screen(): View {
        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(48), dp(28), dp(48), dp(28)) }
        page.addView(label("Device control", 32f, Color.WHITE, true))
        status = label("", 22f, mint, true); page.addView(status)
        detail = label("", 16f, ink); page.addView(detail)
        notice = label("", 16f, Color.parseColor("#F3C969")); page.addView(notice)
        enable = button("Enable device control") { notice.text = control.enable() ?: ""; render() }
        pair = button("Pair Wireless debugging") { startPairing() }
        port = button("Wireless debugging connection port") { askPort() }
        disable = button("Disable device control") { control.disable("app"); notice.text = control.forgetGuidance() }
        forget = button("How to remove the authorization from Android") {
            AlertDialog.Builder(this).setTitle("Forget in Android").setMessage(control.forgetGuidance())
                .setPositiveButton("OK", null).show()
        }
        for (b in listOf(enable, pair, port, disable, forget)) page.addView(b, row(10))
        page.addView(label(
            "Sessions of this Worker get shell-level control of this device (install apps, change settings, read the screen, " +
                "send key presses) while adb is on; disable it here or on the Hub at any time. " +
                "Uses adb on 127.0.0.1:5555 when this TV has it (no Wi-Fi needed; the first connection asks \"Allow debugging?\" " +
                "on the TV once, tick \"Always allow\"). Otherwise Wireless debugging, which needs Wi-Fi and a pairing. " +
                "Only for a dedicated Worker that is not shared.",
            15f, ink), row(16))
        return ScrollView(this).apply { addView(page) }
    }

    private fun render() {
        if (isFinishing) return
        status.text = control.statusLine()
        val s = control.status()
        detail.text = buildString {
            append("State ").append(s.optString("state"))
            when (s.optString("transport")) {
                DeviceControl.TRANSPORT_LEGACY -> append("\nTransport legacy adb (127.0.0.1:5555)")
                DeviceControl.TRANSPORT_TLS -> append("\nTransport Wireless debugging (TLS, 127.0.0.1:").append(s.optInt("port")).append(")")
            }
            control.manualPort?.let { append("\nConnection port (manual) ").append(it) }
            s.optString("key_storage").takeIf { it.isNotEmpty() }?.let { append("\nKey ").append(it) }
            s.optString("key_warning").takeIf { it.isNotEmpty() }?.let { append("\n").append(it) }
            s.optString("last_error_message").takeIf { it.isNotEmpty() }?.let { append("\nLast error: ").append(it) }
        }
        if (s.optString("state") == DcState.AWAITING_AUTHORIZATION.name) {
            notice.text = "First connection: look at the TV. ${LegacyConnector.CONFIRM}"
        }
        val on = control.enabled
        enable.visibility = if (on) View.GONE else View.VISIBLE
        // AND-33: Pair is offered whenever the paired path is not ready, also before Enable (it enables first).
        pair.visibility = if (PairingRoute.offerPair(control.paired, control.state == DcState.READY) || on || control.setup) View.VISIBLE else View.GONE
        port.visibility = if (on) View.VISIBLE else View.GONE
        disable.visibility = if (on) View.VISIBLE else View.GONE
        if (currentFocus == null) listOf(enable, pair).firstOrNull { it.visibility == View.VISIBLE }?.requestFocus()
    }

    private fun startPairing() {
        if (!control.enabled && !control.setup) control.enable()?.let { notice.text = it; render(); return }
        val television = getSystemService(android.app.UiModeManager::class.java)?.currentModeType ==
            android.content.res.Configuration.UI_MODE_TYPE_TELEVISION
        if (PairingRoute.choose(television, Settings.canDrawOverlays(this)) == PairingRoute.Way.IN_APP) {
            pairInApp()
            return
        }
        val o = PairingOverlay(this, control) { result ->
            overlay = null
            main.post {
                notice.text = result ?: ("Paired. You may revoke \"Display over other apps\" for the Minion controller again.")
                render()
            }
        }
        if (!o.show()) return
        overlay = o
        notice.text = "Now open Settings > Developer options > Wireless debugging > Pair device with pairing code."
        runCatching { startActivity(Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS)) }
    }

    /**
     * AND-33: normal in-app code entry. Settings opens beside Minion where the device supports split screen (a
     * tablet); the code and the pairing port are typed here. No overlay and no other permission.
     */
    private fun pairInApp() {
        control.startPairing()
        runCatching {
            startActivity(Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS)
                .addFlags(Intent.FLAG_ACTIVITY_LAUNCH_ADJACENT or Intent.FLAG_ACTIVITY_NEW_TASK))
        }
        val code = EditText(this).apply {
            hint = "Pairing code (6 digits)"
            inputType = InputType.TYPE_CLASS_NUMBER
            filters = arrayOf(InputFilter.LengthFilter(6))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
        }
        val portField = EditText(this).apply {
            hint = "Pairing port"
            inputType = InputType.TYPE_CLASS_NUMBER
            filters = arrayOf(InputFilter.LengthFilter(5))
            isSaveEnabled = false
            control.pairingPortHint()?.let { setText(it.toString()) }
        }
        val box = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(16), dp(8), dp(16), 0); addView(code); addView(portField) }
        notice.text = "In Settings: Developer options > Wireless debugging > Pair device with pairing code. Type the code and the port here."
        AlertDialog.Builder(this)
            .setTitle("Pair Wireless debugging")
            .setView(box)
            .setNegativeButton("Cancel") { _, _ -> control.stopPairing() }
            .setPositiveButton("Pair") { _, _ ->
                val p = portField.text.toString().trim().toIntOrNull()
                val digits = code.text.toString().trim().toCharArray()
                code.text.clear()
                if (p == null || !EndpointChooser.validPort(p) || digits.size != 6) {
                    digits.fill('\u0000')
                    control.stopPairing()
                    notice.text = "Type the 6-digit code and the pairing port shown in Settings."
                    return@setPositiveButton
                }
                control.pair(p, digits) { error ->
                    main.post {
                        control.stopPairing()
                        notice.text = error ?: "Paired as ${AdbKeys.NAME}."
                        render()
                        // Back to Make this device hands-off, which goes on by itself.
                        if (error == null && handsOff) finish()
                    }
                }
            }
            .show()
    }

    private fun askPort() {
        val input = EditText(this).apply {
            hint = "Port from Wireless debugging > IP address & Port (empty = automatic)"
            inputType = InputType.TYPE_CLASS_NUMBER
            filters = arrayOf(InputFilter.LengthFilter(5))
            isSaveEnabled = false
            importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            setText(control.manualPort?.toString().orEmpty())
        }
        AlertDialog.Builder(this)
            .setTitle("Connection port")
            .setView(input)
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Save") { _, _ ->
                val p = input.text.toString().trim().toIntOrNull()
                control.setManualPort(p?.takeIf { EndpointChooser.validPort(it) })
                render()
            }
            .show()
    }

    private fun label(text: String, size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        this.text = text; textSize = size; setTextColor(color)
        if (bold) setTypeface(typeface, Typeface.BOLD)
        setPadding(0, dp(4), 0, dp(4))
    }

    private fun button(text: String, action: () -> Unit) = Button(this).apply {
        this.text = text; isAllCaps = false; minHeight = dp(48); textSize = 18f
        gravity = Gravity.CENTER_VERTICAL or Gravity.START
        setTextColor(Color.WHITE)
        background = StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(), surface("#252F35", "#3B4B51", 1))
        }
        setOnClickListener { action() }
    }

    private fun surface(fill: String, stroke: String, line: Int) = GradientDrawable().apply {
        setColor(Color.parseColor(fill)); setStroke(dp(line), Color.parseColor(stroke)); cornerRadius = dp(9).toFloat()
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density + 0.5f).toInt()
    private fun row(top: Int) = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT)
        .apply { topMargin = dp(top) }

    private val mint = Color.parseColor("#83E2BA")
    private val ink = Color.parseColor("#CFD8DA")
}
