// The controller's one-time setup on a fully managed device (plan item 2: "The controller installs the signed
// Worker and binds it to the same Hub and device during setup"): its key, the signed Minion app from the
// verified source of the QR code (digest and release signer checked), the join with the code's single-use
// invitation code, and its enrollment statement with the code's single-use binding, both handed to the app
// through its link service. Every step is idempotent and recorded, so an interrupted setup continues (boot,
// the app's next bind) and its state is reported. Never a reset, never a prompt.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import android.os.IBinder
import android.os.Parcel
import cc.nasz.minion.shared.ControllerContract
import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.bool
import cc.nasz.minion.shared.long
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

object Setup {
    private const val MAX_APK = 400L * 1024 * 1024
    private val running = java.util.concurrent.atomic.AtomicBoolean()
    @Volatile private var installLatch: CountDownLatch? = null
    private val installResult = AtomicReference<Pair<Int, String>>()

    private fun stateFile(context: Context) = File(context.noBackupFilesDir, "setup.json")

    data class State(
        val extras: Map<String, String> = emptyMap(),
        val workerInstalled: Boolean = false,
        val joinHanded: Boolean = false,
        val enrollHanded: Boolean = false,
        val error: String = "",
        /** The app reported pairing with the intended Hub (Codex verdict 5 finding 3). */
        val joinConfirmed: Boolean = false,
        /** Retries scheduled so far (the pause grows). */
        val retries: Int = 0,
        /**
         * Make this device hands-off (DESIGN-15): the Hub, Hub root (base64) and one-time code given by the Minion
         * app on an existing device. Pending until [adoptCommitted]: the Hub's signed confirmation of this
         * controller's key verified against that root. Only a committed root authorizes anything.
         */
        val adoptHub: String = "",
        val adoptRoot: String = "",
        val adoptBinding: String = "",
        val adoptCommitted: Boolean = false,
    ) {
        val handed: Boolean get() = workerInstalled && joinHanded && enrollHanded
        val done: Boolean get() = handed && joinConfirmed
    }

    @Synchronized fun state(context: Context): State {
        val f = stateFile(context)
        if (!f.isFile) return State()
        return runCatching {
            val o = MiniJson.obj(f.readText(Charsets.UTF_8))
            State(o.obj("extras")?.mapValues { it.value as? String ?: "" } ?: emptyMap(), o.bool("worker_installed"),
                o.bool("join_handed"), o.bool("enroll_handed"), o.str("error"), o.bool("join_confirmed"), o.long("retries").toInt(),
                o.str("adopt_hub"), o.str("adopt_root"), o.str("adopt_binding"), o.bool("adopt_committed"))
        }.getOrDefault(State())
    }

    @Synchronized private fun save(context: Context, s: State) {
        val f = stateFile(context)
        val tmp = File(f.parentFile, ".setup.json.tmp")
        tmp.writeText(MiniJson.write(linkedMapOf("schema" to 1, "extras" to LinkedHashMap<String, Any?>(s.extras),
            "worker_installed" to s.workerInstalled, "join_handed" to s.joinHanded, "enroll_handed" to s.enrollHanded,
            "error" to s.error, "join_confirmed" to s.joinConfirmed, "retries" to s.retries,
            "adopt_hub" to s.adoptHub, "adopt_root" to s.adoptRoot, "adopt_binding" to s.adoptBinding,
            "adopt_committed" to s.adoptCommitted)), Charsets.UTF_8)
        check(tmp.renameTo(f))
    }

    /** Keeps the QR code's admin extras (the first valid set wins; a later provisioning step repeats them). */
    @Synchronized fun remember(context: Context, extras: Map<String, String?>) {
        if (extras.isEmpty()) return
        val cur = state(context)
        if (cur.extras.isNotEmpty()) return
        val (parsed, why) = ProvisioningExtras.parse(extras, BuildConfig.SIGNING_CERT_SHA256)
        save(context, if (parsed != null) cur.copy(extras = parsed.toMap()) else cur.copy(error = why))
    }

    /** The Hub root of a committed adoption (Make this device hands-off), or null. */
    fun adoptedRoot(context: Context): ByteArray? = state(context).takeIf { it.adoptCommitted }?.let { decodeRoot(it.adoptRoot) }

    /** The Hub of a committed adoption, "" without one. */
    fun adoptedHub(context: Context): String = state(context).takeIf { it.adoptCommitted }?.adoptHub.orEmpty()

    private fun decodeRoot(b64: String): ByteArray? =
        runCatching { java.util.Base64.getDecoder().decode(b64) }.getOrNull()?.takeIf { it.size == 32 }

    /**
     * Make this device hands-off, step e (DESIGN-15): the controller, device owner now, takes the Hub root and the
     * one-time code the Minion app got from its Hub, makes its key and answers its signed enrollment statement
     * (the app hands it to the Worker, which sends it to the Hub). The root stays pending until [confirm]; a new
     * adoption replaces a pending one; after a confirmed one only the same root is taken again. Returns the
     * statement JSON or null with the reason.
     */
    @Synchronized fun adopt(context: Context, hub: String, rootB64: String, binding: String): Pair<String?, String> {
        if (!Owner.isDeviceOwner(context)) return null to "the controller is not the device owner yet"
        val root = decodeRoot(rootB64) ?: return null to "the Hub key is missing or malformed"
        if (binding.isEmpty() || binding.length > 128) return null to "the one-time code is missing"
        val s = state(context)
        extras(context)?.let { e ->
            if (!e.hubRoot.contentEquals(root)) return null to "this controller was enrolled with another Hub's QR code"
        }
        if (s.adoptCommitted && decodeRoot(s.adoptRoot)?.contentEquals(root) != true) {
            return null to "this controller is enrolled with another Hub"
        }
        if (!ControllerKey.ensure()) return null to "the controller key could not be made"
        val key = ControllerKey.publicKey() ?: return null to "the controller key is missing"
        save(context, s.copy(adoptHub = hub.take(300), adoptRoot = rootB64, adoptBinding = binding))
        val statement = ControllerKey.sign(Statements.PURPOSE_ENROLL,
            Statements.enroll(binding, key, root, BuildConfig.VERSION_CODE.toLong(), true))
        return statement.json() to ""
    }

    /**
     * Commits a pending adoption with the Hub's signed confirmation (op enrolled) of this controller's key, verified
     * against the pending root. "" when committed, else the reason.
     */
    @Synchronized fun confirm(context: Context, authorization: String): String {
        val s = state(context)
        val root = decodeRoot(s.adoptRoot) ?: return "no hands-off enrollment is pending"
        return when (val v = Authorization.verify(authorization, root, ControllerKey.keyId(), System.currentTimeMillis())) {
            is Verdict.Refused -> v.reason
            is Verdict.Ok -> if (v.payload.op != Authorization.OP_ENROLLED) "the Hub's answer is not an enrollment confirmation" else {
                save(context, s.copy(adoptCommitted = true, error = ""))
                ""
            }
        }
    }

    fun extras(context: Context): ProvisioningExtras? =
        ProvisioningExtras.parse(state(context).extras, BuildConfig.SIGNING_CERT_SHA256).first

    fun runAsync(context: Context) {
        if (state(context).done) return
        Thread({ run(context, launch = true) }, "controller-setup").start()
    }

    /**
     * Runs the remaining steps; "" when setup is complete, else the reason it is not (also recorded, and a retry is
     * scheduled: unfinished setup completes by itself after an interruption). [launch] opens the Minion app once the
     * signed app is installed and both handoffs are made (never inside the setup wizard), until the app confirms the
     * pairing with the intended Hub.
     */
    fun run(context: Context, launch: Boolean): String = SetupRules.attempt(
        // Gate B #10: the successor is armed before the attempt starts, so a process that dies during the download
        // or the install wait still has its next attempt; a complete setup disarms it.
        arm = { if (state(context).extras.isNotEmpty() && !state(context).done) scheduleRetry(context) },
        steps = { runSteps(context, launch) },
        disarm = { cancelRetry(context) },
    )

    private const val RUNNING = "setup is running"

    private fun runSteps(context: Context, launch: Boolean): String {
        if (!running.compareAndSet(false, true)) return RUNNING
        try {
            var s = state(context)
            val extras = ProvisioningExtras.parse(s.extras, BuildConfig.SIGNING_CERT_SHA256).first
                ?: return record(context, s, s.error.ifEmpty { "this device was not enrolled with a Minion provisioning code" })
            if (!Owner.isDeviceOwner(context)) return record(context, s, "the controller is not the device owner")
            if (!ControllerKey.ensure()) return record(context, s, "the controller key could not be made")
            if (!s.workerInstalled) {
                installWorker(context, extras)?.let { return record(context, s, it) }
                s = s.copy(workerInstalled = true); save(context, s)
            }
            if (!s.joinHanded || !s.enrollHanded) {
                val key = ControllerKey.publicKey() ?: return record(context, s, "the controller key is missing")
                val statement = ControllerKey.sign(Statements.PURPOSE_ENROLL,
                    Statements.enroll(extras.binding, key, extras.hubRoot, BuildConfig.VERSION_CODE.toLong(), true))
                link(context) { binder ->
                    if (!s.joinHanded && transact(binder, ControllerContract.TX_LINK_JOIN) { writeString(extras.hub); writeString(extras.code) }) {
                        s = s.copy(joinHanded = true)
                    }
                    if (!s.enrollHanded && transact(binder, ControllerContract.TX_LINK_ENROLL) { writeString(statement.json()) }) {
                        s = s.copy(enrollHanded = true)
                    }
                }?.let { return record(context, s, it) }
                save(context, s)
                if (!s.handed) return record(context, s, "the Minion app did not take the join")
            }
            if (!s.joinConfirmed) {
                var confirmed = false
                link(context) { binder -> confirmed = transactJson(binder, ControllerContract.TX_LINK_STATE) {}.let { it.bool("joined") } }
                if (confirmed) {
                    s = s.copy(joinConfirmed = true)
                } else {
                    // The app joins when it runs in the foreground: open it (a device owner may start it from the
                    // background), then check again later.
                    if (launch) openWorker(context)
                    save(context, s)
                    return record(context, s, "waiting for the Minion app to join the Hub")
                }
            }
            save(context, s.copy(error = "", retries = 0))
            return ""
        } catch (e: Exception) {
            return record(context, state(context), "setup failed: ${e.message ?: e.javaClass.simpleName}")
        } finally {
            running.set(false)
        }
    }

    private fun record(context: Context, s: State, why: String): String {
        runCatching { save(context, s.copy(error = why.take(300))) }
        return why
    }

    /** Downloads, verifies and installs the signed Minion app; null on success, else why not. */
    private fun installWorker(context: Context, extras: ProvisioningExtras): String? {
        if (workerSignedLikeUs(context)) return null
        val dir = File(context.noBackupFilesDir, "setup").apply { mkdirs() }
        val apk = File(dir, "worker.apk")
        val sha = download(extras.workerUrl, apk) ?: return "the Minion app could not be downloaded"
        if (sha != extras.workerSha256) {
            apk.delete()
            return "the downloaded Minion app does not have the digest of the signed release"
        }
        @Suppress("DEPRECATION")
        val info = if (Build.VERSION.SDK_INT >= 33) {
            context.packageManager.getPackageArchiveInfo(apk.path, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else context.packageManager.getPackageArchiveInfo(apk.path, PackageManager.GET_SIGNING_CERTIFICATES)
        val signers = info?.signingInfo?.apkContentsSigners.orEmpty().map { hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) }
        if (info?.packageName != ControllerContract.WORKER_PACKAGE || signers != listOf(BuildConfig.SIGNING_CERT_SHA256)) {
            apk.delete()
            return "the downloaded APK is not the Minion app signed with the release key"
        }
        val latch = CountDownLatch(1)
        installLatch = latch
        installResult.set(null)
        Installer.commit(context, apk, ControllerContract.WORKER_PACKAGE, sha, Installer.TAG_SETUP, 0) {}
        val done = latch.await(5, TimeUnit.MINUTES)
        apk.delete()
        val (status, message) = installResult.get() ?: (PackageInstaller.STATUS_FAILURE to "no result")
        return when {
            !done -> "Android did not finish installing the Minion app in time"
            status == PackageInstaller.STATUS_SUCCESS || workerSignedLikeUs(context) -> null
            else -> "Android refused to install the Minion app: ${message.take(200)}"
        }
    }

    fun onInstallResult(status: Int, message: String) {
        installResult.set(status to message)
        installLatch?.countDown()
    }

    private fun workerSignedLikeUs(context: Context): Boolean = runCatching {
        @Suppress("DEPRECATION")
        val info = if (Build.VERSION.SDK_INT >= 33) {
            context.packageManager.getPackageInfo(ControllerContract.WORKER_PACKAGE, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else context.packageManager.getPackageInfo(ControllerContract.WORKER_PACKAGE, PackageManager.GET_SIGNING_CERTIFICATES)
        info.signingInfo?.apkContentsSigners.orEmpty().map { hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) } ==
            listOf(BuildConfig.SIGNING_CERT_SHA256)
    }.getOrDefault(false)

    /** Downloads [url] (https only, redirects within https) into [dst]; its SHA-256, or null. */
    private fun download(url: String, dst: File): String? {
        var target = URL(url)
        repeat(5) {
            if (target.protocol != "https") return null
            val c = target.openConnection() as HttpURLConnection
            c.instanceFollowRedirects = false
            c.connectTimeout = 30_000
            c.readTimeout = 60_000
            try {
                when (c.responseCode) {
                    in 300..399 -> {
                        target = URL(target, c.getHeaderField("Location") ?: return null)
                        return@repeat
                    }
                    200 -> {
                        val digest = MessageDigest.getInstance("SHA-256")
                        var total = 0L
                        c.inputStream.use { input ->
                            FileOutputStream(dst).use { out ->
                                val buf = ByteArray(64 * 1024)
                                while (true) {
                                    val n = input.read(buf)
                                    if (n < 0) break
                                    total += n
                                    if (total > MAX_APK) return null
                                    digest.update(buf, 0, n)
                                    out.write(buf, 0, n)
                                }
                            }
                        }
                        return hex(digest.digest())
                    }
                    else -> return null
                }
            } finally {
                c.disconnect()
            }
        }
        return null
    }

    /** Binds the app's link service and runs [use] with it; null on success, else why not. */
    private fun link(context: Context, use: (IBinder) -> Unit): String? {
        val got = AtomicReference<IBinder?>()
        val latch = CountDownLatch(1)
        val conn = object : ServiceConnection {
            override fun onServiceConnected(name: ComponentName, service: IBinder) { got.set(service); latch.countDown() }
            override fun onServiceDisconnected(name: ComponentName) {}
        }
        val intent = Intent().setComponent(ComponentName(ControllerContract.WORKER_PACKAGE, ControllerContract.LINK_SERVICE))
        if (!context.bindService(intent, conn, Context.BIND_AUTO_CREATE)) return "the Minion app's link cannot be reached"
        try {
            if (!latch.await(30, TimeUnit.SECONDS)) return "the Minion app's link did not answer"
            use(got.get() ?: return "the Minion app's link did not answer")
            return null
        } finally {
            runCatching { context.unbindService(conn) }
        }
    }

    private fun transact(binder: IBinder, code: Int, write: Parcel.() -> Unit): Boolean = transactJson(binder, code, write).bool("ok")

    private fun transactJson(binder: IBinder, code: Int, write: Parcel.() -> Unit): Map<String, Any?> {
        val data = Parcel.obtain()
        val reply = Parcel.obtain()
        return try {
            data.writeInterfaceToken(ControllerContract.DESCRIPTOR)
            data.write()
            if (!binder.transact(code, data, reply, 0)) emptyMap() else runCatching { MiniJson.obj(reply.readString().orEmpty()) }.getOrDefault(emptyMap())
        } catch (_: Exception) {
            emptyMap()
        } finally {
            data.recycle(); reply.recycle()
        }
    }

    @Volatile private var lastOpen = 0L

    /** Opens the Minion app once in a while so that it starts and joins (no tap). */
    private fun openWorker(context: Context) {
        val now = android.os.SystemClock.elapsedRealtime()
        if (lastOpen != 0L && now - lastOpen < 120_000L) return
        lastOpen = now
        runCatching {
            context.startActivity(Intent(Intent.ACTION_MAIN)
                .setComponent(ComponentName(ControllerContract.WORKER_PACKAGE, "${ControllerContract.WORKER_PACKAGE}.MainActivity"))
                .putExtra(ControllerContract.EXTRA_FROM_CONTROLLER, true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }
    }

    /** The next automatic attempt of an unfinished setup: 1, 2, 4 ... up to 30 minutes later. */
    private fun retryIntent(context: Context) = PendingIntent.getBroadcast(context, 0,
        Intent(context, SetupRetryReceiver::class.java).setPackage(context.packageName),
        PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)

    /** Arms the next attempt now when setup is unfinished (receivers call it before they return). */
    fun armSuccessor(context: Context) {
        val s = state(context)
        if (s.extras.isNotEmpty() && !s.done) scheduleRetry(context)
    }

    private fun scheduleRetry(context: Context) {
        val s = state(context)
        val delay = SetupRules.retryDelayMs(s.retries)
        runCatching { save(context, s.copy(retries = s.retries + 1)) }
        val am = context.getSystemService(android.app.AlarmManager::class.java) ?: return
        runCatching { am.set(android.app.AlarmManager.ELAPSED_REALTIME_WAKEUP, android.os.SystemClock.elapsedRealtime() + delay, retryIntent(context)) }
    }

    private fun cancelRetry(context: Context) {
        runCatching { context.getSystemService(android.app.AlarmManager::class.java)?.cancel(retryIntent(context)) }
    }
}

/** The pause before the next setup attempt. Pure Kotlin. */
object SetupRules {
    /**
     * One attempt (Gate B #10): [arm] the successor first, run [steps] ("" complete, else why not), [disarm] only on a
     * complete setup. An attempt that dies inside [steps] leaves the successor armed.
     */
    fun attempt(arm: () -> Unit, steps: () -> String, disarm: () -> Unit): String {
        arm()
        val why = steps()
        if (why.isEmpty()) disarm()
        return why
    }

    fun retryDelayMs(retries: Int): Long = (60_000L shl retries.coerceIn(0, 5)).coerceAtMost(30 * 60_000L)
}

/** Runs an unfinished setup again (only the controller's own alarm reaches it). */
class SetupRetryReceiver : android.content.BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        // Re-check B residual 10: the successor is armed here, synchronously, before onReceive returns; a process
        // reclaimed while the attempt's thread runs keeps its next alarm.
        Setup.armSuccessor(context.applicationContext)
        Setup.runAsync(context.applicationContext)
    }
}
