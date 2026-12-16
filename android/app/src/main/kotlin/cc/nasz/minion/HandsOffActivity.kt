package cc.nasz.minion

import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.widget.Button
import android.widget.TextView
import cc.nasz.minion.shared.ControllerContract
import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str
import java.io.File
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import java.util.concurrent.Executors

/**
 * Optional managed installs (DESIGN-15 item 1). The overview can be opened from Device settings or a Hub
 * notification. The controller setup begins only when the person starts it here.
 */
class HandsOffActivity : SimpleScreen() {
    private val work = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private lateinit var current: TextView
    private lateinit var detail: TextView
    private lateinit var primary: Button
    private lateinit var secondary: Button
    private lateinit var signBackIn: Button
    @Volatile private var check: HandsOffFlow.Check? = null
    @Volatile private var busy = ""
    @Volatile private var note = ""
    @Volatile private var setupStarted = false
    @Volatile private var resumed = false
    private var requestId = "" // used on the work executor
    private var primaryAction: () -> Unit = {}
    private val tick = object : Runnable {
        override fun run() {
            refresh()
            if (resumed) main.postDelayed(this, 2_000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setupStarted = savedInstanceState?.getBoolean(SETUP_STARTED) == true
        setContentView(page { p ->
            p.addView(label("Managed installs", 28f, android.graphics.Color.WHITE, true))
            current = label("", 20f, mint, true)
            p.addView(current, row(16))
            detail = label("", 15f, ink)
            p.addView(detail, row(6))
            primary = button("") { primaryAction() }.also { it.visible(false) }
            p.addView(primary, row(12))
            secondary = button("Keep using Minion") { finish() }
            p.addView(secondary, row(8))
            signBackIn = button("Sign back in to your accounts") {
                openAccounts()
                prefs(this).edit().putBoolean(ACCOUNTS_LISTED, false).apply()
            }.also { it.visible(false) }
            p.addView(signBackIn, row(8))
        })
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        HandsOffRequests.opened(this)
        // Back from Settings (accounts, Wireless debugging) or Android's install confirmation: read everything again.
        check = null
        HandsOffEvents.listener = { main.post { refresh() } }
        main.post(tick)
    }

    override fun onPause() {
        resumed = false
        main.removeCallbacks(tick)
        HandsOffEvents.listener = null
        super.onPause()
    }

    override fun onDestroy() {
        if (isFinishing) {
            HandsOffRequests.dismissed(this)
            val app = applicationContext
            work.execute {
                discardRequest(app, requestId)
                if (setupStarted) ControllerClient.get(app).handsoffSetup(false)
            }
        }
        work.shutdown()
        super.onDestroy()
    }

    override fun onSaveInstanceState(outState: Bundle) {
        outState.putBoolean(SETUP_STARTED, setupStarted)
        super.onSaveInstanceState(outState)
    }

    private fun refresh() {
        if (!resumed || isFinishing) return
        work.execute {
            if (!resumed) return@execute
            var facts = runCatching { facts() }.getOrNull() ?: return@execute
            if (!resumed) return@execute
            var view = HandsOffFlow.step(facts)
            if (view.step == HandsOffFlow.Step.CHECK && facts.check == null && busy.isEmpty()) {
                check = readCheck()
                if (!resumed) return@execute
                facts = facts.copy(check = check)
                view = HandsOffFlow.step(facts)
            }
            if (view.step == HandsOffFlow.Step.ENROLL) enroll(facts.code!!)
            if (view.step == HandsOffFlow.Step.HUB_CODE && facts.code?.result == "failed") requestId = newRequest(this)
            main.post { render(facts, view) }
        }
    }

    private fun facts(): HandsOffFlow.Facts {
        val client = ControllerClient.get(this)
        val installed = client.installed() == true
        val status = if (installed) client.status() else null
        val ready = client.state().ready
        val code = if (setupStarted && resumed && !ready) {
            requestId = ensureRequest(this)
            HandsOffFlow.code(readCtl(this, CODE_FILE), requestId)
        } else null
        return HandsOffFlow.Facts(code, installed, HandsOffFlow.supportsHandsOff(status), HandsOffFlow.deviceOwner(status),
            ready, HandsOffFlow.paired(status), check, System.currentTimeMillis(), setupStarted)
    }

    private fun readCheck(): HandsOffFlow.Check {
        val result = HandsOffFlow.check(ControllerClient.get(this).handsoffShell("check"))
            ?: HandsOffFlow.Check(false, "the Minion controller did not answer", false, "", false, 1, emptyList())
        if (result.accounts.isNotEmpty()) prefs(this).edit().putBoolean(ACCOUNTS_LISTED, true).apply()
        return result
    }

    /** Step e: the controller's signed enrollment goes to the Hub; the Hub's signed confirmation commits it. */
    private fun enroll(code: HandsOffFlow.Code) {
        val p = prefs(this)
        val client = ControllerClient.get(this)
        if (p.getString(ENROLLED_BINDING, "") != code.binding) {
            val answer = client.handsoffEnroll("", code.hubRoot, code.binding)?.let { runCatching { MiniJson.obj(it) }.getOrNull() }
            val statement = answer?.str("statement").orEmpty()
            if (statement.isEmpty()) {
                note = answer?.str("reason").orEmpty().ifEmpty { "the Minion controller did not answer" }
                return
            }
            val payload = runCatching { Base64.getDecoder().decode(MiniJson.obj(statement).str("payload")) }.getOrNull() ?: return
            val digest = MessageDigest.getInstance("SHA-256").digest(payload).joinToString("") { "%02x".format(it) }
            File(ctlDir(this), ENROLLED_FILE).delete()
            writeCtl(this, ENROLL_FILE, "{\"schema\":1,\"statement\":$statement}")
            p.edit().putString(ENROLLED_BINDING, code.binding).putString(ENROLLED_STATEMENT, digest).putInt(CONFIRM_TRIES, 0).apply()
        }
        val e = readCtl(this, ENROLLED_FILE)?.let { runCatching { MiniJson.obj(it) }.getOrNull() } ?: run {
            note = "waiting for the Hub to confirm the controller"
            return
        }
        if (e.str("statement_sha256") != p.getString(ENROLLED_STATEMENT, "")) return
        when (e.str("result")) {
            "enrolled" -> {
                val confirmation = e.obj("confirmation") ?: run {
                    note = "the Hub did not send its confirmation; update the Hub"
                    return
                }
                val answer = client.handsoffConfirm(MiniJson.write(confirmation))?.let { runCatching { MiniJson.obj(it) }.getOrNull() }
                if (answer?.get("ok") != true) {
                    val tries = p.getInt(CONFIRM_TRIES, 0)
                    note = answer?.str("reason").orEmpty().ifEmpty { "the Minion controller did not answer" }
                    if (tries < 3) {
                        // An old confirmation (expired): the Worker asks the Hub again for a fresh one.
                        p.edit().putInt(CONFIRM_TRIES, tries + 1).apply()
                        File(ctlDir(this), ENROLLED_FILE).delete()
                    }
                } else {
                    note = ""
                    ControllerRelay.get(this).refresh()
                }
            }
            "refused" -> {
                if (e.str("code") == "controller_binding_invalid") {
                    // The one-time code expired or was used: a new one, then the same steps go on by themselves.
                    p.edit().remove(ENROLLED_BINDING).apply()
                    requestId = newRequest(this)
                } else {
                    note = e.str("reason").ifEmpty { "the Hub refused the controller" }
                }
            }
        }
    }

    private fun render(f: HandsOffFlow.Facts, v: HandsOffFlow.View) {
        if (!resumed || isFinishing) return
        var title = ""
        var text = v.reason
        var primaryText = ""
        primaryAction = {}
        when (v.step) {
            HandsOffFlow.Step.INTRO -> {
                title = "Optional for managed devices"
                text = "On a personal device, confirm new app installs in Android. Managed setup lets an enrolled controller " +
                    "install apps without a confirmation. On an existing device, setup can require Wireless debugging and temporarily " +
                    "signing out of accounts."
                primaryText = "Start managed setup"
                primaryAction = {
                    setupStarted = true
                    primary.isEnabled = false
                    refresh()
                }
            }
            HandsOffFlow.Step.HUB_CODE -> {
                title = "Connecting managed setup to your Hub"
                if (text.isEmpty()) text = "The Hub prepares the controller enrollment automatically."
            }
            HandsOffFlow.Step.BLOCKED -> {
                title = "Not possible yet"
                primaryText = "Try again"
                primaryAction = {
                    check = null
                    work.execute {
                        if (!resumed) return@execute
                        requestId = newRequest(this)
                        main.post { refresh() }
                    }
                }
            }
            HandsOffFlow.Step.CONTROLLER -> {
                title = if (f.controllerInstalled) "Update the Minion controller" else "Install the Minion controller"
                text = listOf(text, ControllerInstall.lastError(this)).filter { it.isNotEmpty() }.joinToString("\n")
                    .ifEmpty { "Android asks you once to confirm the install." }
                primaryText = title
                primaryAction = { installController(f.code) }
            }
            HandsOffFlow.Step.DEVICE_CONTROL -> {
                val developer = Settings.Global.getInt(contentResolver, Settings.Global.DEVELOPMENT_SETTINGS_ENABLED, 0) == 1
                if (!developer) {
                    title = "Turn on Developer options"
                    text = "In About (About phone or About device) tap the OS version or Build number 7 times, then come back."
                    primaryText = "Open About"
                    primaryAction = { openFirst(Intent(Settings.ACTION_DEVICE_INFO_SETTINGS), Intent(Settings.ACTION_SETTINGS)) }
                } else {
                    title = "Wireless debugging for managed setup"
                    text = "The controller uses Android's Wireless debugging to complete managed setup. Open pairing only if " +
                        "you want this device to become managed."
                    primaryText = "Open Wireless debugging pairing"
                    primaryAction = { pair() }
                }
            }
            HandsOffFlow.Step.CHECK -> {
                title = "Checking what Android needs..."
                if (text.isNotEmpty()) {
                    primaryText = "Try again"
                    primaryAction = { check = null; refresh() }
                }
            }
            HandsOffFlow.Step.ACCOUNTS -> {
                title = "Sign out of these accounts for now"
                val list = check?.accounts.orEmpty().joinToString("\n") { "- " + HandsOffFlow.accountLabel(it.first, it.second) }
                text = "Android allows this step only while no account is signed in (the Mi account too); you sign in again " +
                    "right after.\n$list"
                primaryText = "Open Accounts"
                primaryAction = { openAccounts() }
            }
            HandsOffFlow.Step.OWNER -> {
                title = "Set the controller as device owner"
                text = listOf(text, note).filter { it.isNotEmpty() }.joinToString("\n")
                primaryText = if (busy.isNotEmpty()) "Working..." else "Set device owner"
                primaryAction = { makeOwner() }
            }
            HandsOffFlow.Step.ENROLL -> {
                title = "Confirming with your Hub..."
                text = note
            }
            HandsOffFlow.Step.READY -> {
                title = "Managed installs are ready"
                text = "The enrolled controller can install and update apps from your Hub without a device confirmation." + pendingInstallsLine()
                primaryText = "Done"
                primaryAction = { finish() }
            }
        }
        current.show(title)
        detail.show(text)
        primary.text = primaryText
        primary.visible(primaryText.isNotEmpty())
        primary.isEnabled = busy.isEmpty()
        secondary.visible(v.step != HandsOffFlow.Step.READY)
        // Offered after the owner step and whenever the setup stops, never depending on the Hub (Astra review 5).
        val listed = prefs(this).getBoolean(ACCOUNTS_LISTED, false)
        signBackIn.visible(listed && v.step != HandsOffFlow.Step.ACCOUNTS && v.step != HandsOffFlow.Step.OWNER)
    }

    private fun pendingInstallsLine(): String {
        val v = AppInstaller.get(this).view
        if (!v.waiting) return ""
        return "\n\nStill waiting for a tap from before: ${v.label.ifEmpty { "an app" }}. Install it again from the Hub: it now " +
            "goes through the controller with nobody at the device."
    }

    private fun installController(code: HandsOffFlow.Code?) {
        if (busy.isNotEmpty()) return
        val apk = code?.apk?.takeIf { it.isNotEmpty() }?.let { File(ctlDir(this), it) }
        if (apk == null) {
            note = code?.apkError.orEmpty()
            refresh()
            return
        }
        busy = "install"
        work.execute {
            try {
                if (resumed) ControllerInstall.install(this, apk)
            } finally {
                busy = ""
                main.post { refresh() }
            }
        }
    }

    private fun pair() {
        if (busy.isNotEmpty()) return
        busy = "pair"
        primary.isEnabled = false
        work.execute {
            if (resumed) ControllerClient.get(this).handsoffSetup(true)
            main.post {
                busy = ""
                if (!resumed || isFinishing) return@post
                openFirst(Intent().setClassName(ControllerContract.CONTROLLER_PACKAGE, ControllerContract.DEVICE_CONTROL_ACTIVITY)
                    .putExtra(ControllerContract.EXTRA_HANDSOFF, true))
                refresh()
            }
        }
    }

    private fun makeOwner() {
        if (busy.isNotEmpty()) return
        busy = "owner"
        note = ""
        refresh()
        work.execute {
            try {
                if (!resumed) return@execute
                val answer = ControllerClient.get(this).handsoffShell("owner")?.let { runCatching { MiniJson.obj(it) }.getOrNull() }
                note = when {
                    answer == null -> "the Minion controller did not answer; try again"
                    answer["ok"] == true -> ""
                    else -> listOf(answer.str("hint"), answer.str("output").ifEmpty { answer.str("reason") })
                        .filter { it.isNotEmpty() }.joinToString("\n")
                }
            } finally {
                check = null
                busy = ""
                main.post { refresh() }
            }
        }
    }

    private fun openAccounts() {
        openFirst(Intent(Settings.ACTION_SYNC_SETTINGS), Intent(Settings.ACTION_SETTINGS))
    }

    companion object {
        private const val PREFS = "handsoff"
        private const val SETUP_STARTED = "setup_started"
        private const val REQUEST_ID = "request_id"
        private const val ACCOUNTS_LISTED = "accounts_listed"
        private const val ENROLLED_BINDING = "enrolled_binding"
        private const val ENROLLED_STATEMENT = "enrolled_statement"
        private const val CONFIRM_TRIES = "confirm_tries"
        const val REQUEST_FILE = "handsoff.json"
        const val CODE_FILE = "handsoff-code.json"
        const val ENROLL_FILE = "enroll.json"
        const val ENROLLED_FILE = "enrolled.json"

        private fun prefs(context: Context) = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

        fun ctlDir(context: Context) = File(stateDir(context), "controller")

        fun readCtl(context: Context, name: String): String? =
            runCatching { File(ctlDir(context), name).takeIf { it.isFile && it.length() <= 64 * 1024 }?.readText() }.getOrNull()

        fun writeCtl(context: Context, name: String, text: String) {
            val dir = ctlDir(context).apply { mkdirs() }
            val tmp = File(dir, ".$name.tmp")
            tmp.writeText(text)
            tmp.renameTo(File(dir, name))
        }

        /** The current request for a one-time code (handsoff.json), made once. */
        fun ensureRequest(context: Context): String {
            val p = prefs(context)
            p.getString(REQUEST_ID, "")?.takeIf { it.isNotEmpty() && File(ctlDir(context), REQUEST_FILE).isFile }?.let { return it }
            return newRequest(context)
        }

        /** A new request: the Worker asks the Hub for a fresh one-time code. */
        fun newRequest(context: Context): String {
            val id = ByteArray(12).also(SecureRandom()::nextBytes).joinToString("") { "%02x".format(it) }
            writeCtl(context, REQUEST_FILE, "{\"schema\":1,\"id\":\"$id\"}")
            prefs(context).edit().putString(REQUEST_ID, id).apply()
            return id
        }

        private fun discardRequest(context: Context, id: String) {
            val p = prefs(context)
            if (id.isEmpty() || p.getString(REQUEST_ID, "") != id) return
            File(ctlDir(context), REQUEST_FILE).delete()
            p.edit().remove(REQUEST_ID).apply()
        }

        fun open(context: Context) {
            context.startActivity(Intent(context, HandsOffActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP))
        }
    }
}
