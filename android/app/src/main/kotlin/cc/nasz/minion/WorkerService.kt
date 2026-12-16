package cc.nasz.minion

import android.app.ActivityManager
import android.app.AlarmManager
import android.app.ForegroundServiceStartNotAllowedException
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.SharedPreferences
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.BatteryManager
import android.os.Binder
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import org.json.JSONObject
import java.time.Instant
import java.util.concurrent.ScheduledThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

internal data class WorkerView(
    val wanted: Boolean = false,
    val busy: Boolean = false,
    val status: String = "Stopped",
    val message: String = "",
    val hub: String = "",
    val workerWords: String = "",
    val hubWords: String = "",
    val paired: Boolean = false,
    val sessions: String = "",
    val share: Boolean = true,
    val boot: Boolean = false,
    val usage: UsageRegistration? = null,
    val dialOverride: String = "",
    val update: UpdateView = UpdateView(),
    // "" unless device control is compiled in and enabled; else its status line (design 4.7).
    val deviceControl: String = "",
    // The local file transfer switch (on, send_only, receive_only or off; ""
    // before the first read), the Minion files folder, and why this device
    // cannot transfer files ("" when it can or when the Worker does not say).
    val fileTransfer: String = "",
    val filesFolder: String = "",
    val filesUnavailable: String = "",
    // An app install from Minion files (app_install) and whether it waits for a confirmation here.
    val appInstall: AppInstallView = AppInstallView(),
    // The registration the running Worker reports (epic E2); null when there is none.
    val registration: Registration? = null,
    // Whether the Worker status (paired among it) could be read.
    val reported: Boolean = false,
    // Whether the Worker state holds a registration that waits, running Worker or not.
    val registrationSaved: Boolean = false,
    // The authoritative pause (AND-09): none, work or hard, its revision, a marker that cannot be read, and
    // whether a pause command runs now (every connection control waits for its result).
    val pauseMode: String = PauseControls.NONE,
    val pauseRevision: Long = 0,
    val pauseError: String = "",
    val pauseBusy: Boolean = false,
    // The Hub's Unattended preset (contract C1).
    val unattended: Boolean = false,
    // Power and reachability facts (AND-07).
    val power: PowerView = PowerView(),
    // The last error of the Hub connection while a Hub address override is active (AND-31).
    val dialOverrideError: String = "",
    // When the Worker starts next (AND-27) and a start Android refused (AND-28).
    val nextStart: String = "",
    val startupRejected: String = "",
)

// What the screen shows about power (AND-07). null: not known.
internal data class PowerView(
    val exempt: Boolean? = null,
    val idle: Boolean? = null,
    val charging: Boolean? = null,
    val backgroundRestricted: Boolean? = null,
    val wakeLockHeld: Boolean = false,
    val lastNetworkTransition: String = "",
    val lastHeartbeat: String = "",
)

// How the screen offers joining a Hub (Scan QR code, Use an invitation code, Sign in to a Hub): JoinEligibility, the one
// predicate the main screen, the scanner and the service share.
internal fun WorkerView.joinMode(): JoinEligibility.Join =
    JoinEligibility.of(busy, hub.isBlank(), reported, wanted, paired, registration, registrationSaved)

// Whether the screen offers joining (the shared predicate of D7: an ended, unpaired registration is replaced).
internal fun WorkerView.canEnroll(): Boolean = joinMode() != JoinEligibility.Join.NONE

internal fun workerPreferences(context: Context): SharedPreferences =
    context.getSharedPreferences("supervisor", Context.MODE_PRIVATE)

/**
 * The Hub URL the app last saw in the Worker's report: the app's own record
 * that a Hub is set up, so that a status read that fails or comes too early
 * (right after a boot) is never shown as "No Hub configured". Removed by Forget.
 */
internal const val SAVED_HUB = "hub_url"

/** Enabled (start after restarts): true unless the person chose otherwise. */
internal fun autostartEnabled(preferences: SharedPreferences): Boolean =
    Autostart.enabled(if (preferences.contains(Autostart.ENABLED)) preferences.getBoolean(Autostart.ENABLED, true) else null)

/**
 * A device restart or an app install/update: an earlier Stop is over, and the
 * Worker starts when Autostart says so (it starts only with a Hub set up).
 */
internal fun autostartAfter(context: Context, trigger: Autostart.Trigger) {
    val preferences = workerPreferences(context)
    val running = preferences.getBoolean(Autostart.WANTED, false)
    if (trigger == Autostart.Trigger.PACKAGE_REPLACED) {
        AppEvents.record(context, AppEvents.PACKAGE, "package_replaced", "was_running=$running")
    }
    val stoppedByUser: Boolean
    if (trigger == Autostart.Trigger.RETRY) {
        // A retry of a refused start: a Stop pressed meanwhile wins.
        stoppedByUser = preferences.getBoolean(Autostart.STOPPED_BY_USER, false)
    } else {
        stoppedByUser = false
        val edit = preferences.edit().remove(Autostart.STOPPED_BY_USER)
        // Nothing runs after a boot; a stale intent must not start a Disabled Worker later.
        if (trigger == Autostart.Trigger.BOOT) edit.putBoolean(Autostart.WANTED, false)
        edit.commit()
    }
    if (!Autostart.shouldStart(trigger, autostartEnabled(preferences), running, stoppedByUser)) return
    try {
        context.startForegroundService(Intent(context, WorkerService::class.java).setAction(WorkerService.AUTOSTART))
    } catch (e: IllegalStateException) {
        startupRejected(context, e)
    }
}

/**
 * Android refused a start from the background (AND-28): saved with its reason, journaled, and retried at the
 * next permitted opportunity with a bounded backoff (an inexact alarm; opening the app or the next boot also
 * starts an Enabled Worker). Never an exact alarm.
 */
internal fun startupRejected(context: Context, e: Exception) {
    val preferences = workerPreferences(context)
    val restricted = runCatching { context.getSystemService(ActivityManager::class.java).isBackgroundRestricted }.getOrDefault(false)
    val reason = when {
        restricted -> "background_restricted"
        Build.VERSION.SDK_INT >= 31 && e is ForegroundServiceStartNotAllowedException -> "restricted_startup"
        else -> "start_refused"
    }
    val attempt = preferences.getInt(Autostart.STARTUP_RETRY_ATTEMPT, 0)
    val delay = StartupRetry.rejectedDelayMs(attempt)
    preferences.edit().putString(Autostart.STARTUP_REJECTED_AT, Instant.now().toString())
        .putString(Autostart.STARTUP_REJECTED_REASON, reason)
        .putInt(Autostart.STARTUP_RETRY_ATTEMPT, attempt + 1).commit()
    AppEvents.record(context, AppEvents.LIFECYCLE, "startup_rejected",
        "reason=$reason attempt=${attempt + 1}" + if (delay == null) " retries=exhausted" else " retry_in_s=${delay / 1000}")
    if (delay == null) return
    runCatching {
        val retry = PendingIntent.getBroadcast(context, 0, Intent(context, StartRetryReceiver::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        context.getSystemService(AlarmManager::class.java)
            .set(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + delay, retry)
    }
}

/** A start reached the service: the refusal and its retries are over. */
internal fun startupAccepted(context: Context) {
    val preferences = workerPreferences(context)
    if (!preferences.contains(Autostart.STARTUP_REJECTED_AT) && !preferences.contains(Autostart.STARTUP_RETRY_ATTEMPT)) return
    preferences.edit().remove(Autostart.STARTUP_REJECTED_AT).remove(Autostart.STARTUP_REJECTED_REASON)
        .remove(Autostart.STARTUP_RETRY_ATTEMPT).commit()
    AppEvents.record(context, AppEvents.LIFECYCLE, "startup_recovered")
}

class WorkerService : Service() {
    private val queue = ScheduledThreadPoolExecutor(1)
    private val main = Handler(Looper.getMainLooper())
    private val stopping = AtomicBoolean()
    private lateinit var native: NativeWorker
    private lateinit var preferences: SharedPreferences
    private lateinit var updater: ApkUpdater
    private lateinit var appInstaller: AppInstaller
    private var worker: java.lang.Process? = null
    private var tmux: java.lang.Process? = null

    // The executor owns child handles, restart timing, and the persisted
    // intent to run. Only cancellation of a transient process crosses it.
    private var wanted = false
    private var busy = false
    private var notice = ""
    private var report: JSONObject? = null
    private var usage: UsageRegistration? = null
    private var fileTransfer = ""
    private var nextUsageReport = 0L
    // The registration of the last report, for Registration.follow.
    private var lastRegistration: Registration? = null
    private var restartAt = 0L
    private var nextReport = 0L
    private var backoff = 1L
    private var healthySince = 0L
    private var expectingTmux = false
    private var tmuxStartedAt = 0L

    // The network callback (binder threads) records whether the device has a
    // network; reconnect requests go through the queue.
    @Volatile private var networkUp: Boolean? = null
    private val nudge = ReconnectNudge()
    private val transitions = NetworkTransitions()
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    // The last network transition (event and wall-clock time), written by the binder threads.
    @Volatile private var lastNetworkEvent = ""
    @Volatile private var lastNetworkAt = 0L

    // Power (AND-07), owned by the queue thread: the one partial wake lock, the stale-link watchdog, screen,
    // unlock, power and idle transitions, and the Hub's Unattended preset.
    private lateinit var wakeLock: WakeLockKeeper
    private val watchdog = StaleLinkWatchdog()
    private var powerReceiver: BroadcastReceiver? = null
    private var unattended = false
    private var startupFailed = false
    private var batteryAtAcquire = -1
    // The power facts, read with every Worker report (every 4 s) and after a power transition, not every second.
    private var powerFacts = PowerView()
    // A pause command runs (AND-09).
    private var pauseTransition = false
    // The C2 device status last written (AND-07/08/09/27/31) and when the slowly changing facts were.
    private var statusWritten = ""
    private var statusWrittenAt = 0L
    // When the install facts may be read again (writeInstallFacts); 0: now.
    @Volatile private var nextInstallFacts = 0L

    // The Android main thread owns the private Binder observer.
    private val binder = LocalBinder()
    private var listener: ((WorkerView) -> Unit)? = null
    private var view = WorkerView()
    private var foreground = false
    private var requestId = 0L
    // Main thread: the sign-in addresses the screen opened in the browser.
    private val handOff = SignInHandOff()

    internal inner class LocalBinder : Binder() {
        fun observe(observer: ((WorkerView) -> Unit)?) {
            listener = observer
            observer?.invoke(view)
            if (observer != null) queue.execute {
                nextReport = 0
                nextUsageReport = 0
            }
        }

        // The state the screen shows now (main thread), for a screen that does not observe it (the scan screen).
        fun snapshot(): WorkerView = view

        fun start() = launch(null, "all")
        // The invitation code of epic E1, handed to the embedded Worker on stdin. dialOverride is
        // "hostname=address", or "" for none; it replaces the saved one.
        fun joinWithCode(server: String, code: String, share: String, acceptUsage: Boolean, dialOverride: String, hubKey: String = "") =
            launch(server, share, acceptUsage, dialOverride, code, hubKey = hubKey)
        // Self-registration (epic E2): worker up --register, which the Worker continues once it runs.
        fun register(server: String, share: String, acceptUsage: Boolean, dialOverride: String, hubKey: String = "") =
            launch(server, share, acceptUsage, dialOverride, register = true, hubKey = hubKey)
        // The identity provider the person chose for the registration that asks for one.
        fun chooseProvider(id: String) {
            queue.execute {
                if (busy) return@execute
                val chosen = runCatching { native.chooseProvider(id) }.getOrDefault(false)
                notice = if (chosen) "" else "The Worker could not take the choice of the identity provider. Try again."
                nextReport = 0
                tick()
            }
        }
        // Whether the screen opens this sign-in address in the browser now (once per address).
        fun takeHandOff(address: String): Boolean = handOff.take(address)
        fun stop() = stopWorker(Autostart.StopSource.APP)
        // AND-09: separate idempotent commands; the Worker's report afterwards is the result.
        fun pauseWork() = pauseCommand(PAUSE_WORK)
        fun resumeWork() = pauseCommand(RESUME_WORK)
        // The explicitly local hard disconnect (pause.json): no Hub link until Resume connection here.
        fun disconnect() = pauseCommand(HARD_PAUSE)
        fun resumeConnection() = pauseCommand(HARD_RESUME)
        // Back from the battery or app settings: read the power facts again.
        fun refreshPower() = queue.execute { nextReport = 0 }
        fun share(share: Boolean) {
            // Design 5: device control needs a dedicated Worker; sharing is refused while it is enabled.
            if (share && ControllerRelay.get(this@WorkerService).state.dcEnabled) {
                queue.execute {
                    notice = "Disable Device control before sharing this Worker's terminal sessions."
                    nextReport = 0
                    publish()
                }
                return
            }
            runCommand("config", "share", if (share) "all" else "none")
        }
        // Saved in the Worker config file, which the Worker reads again at every
        // file request and before every publish: it applies at once, also to a
        // transfer in progress that has not published yet.
        // [mode] is one of the four saved values (AND-22: a directional mode is
        // kept, never collapsed to on or off).
        fun fileTransfer(mode: String) = runCommand("config", "set", NativeWorker.FILE_TRANSFER_KEY, mode)
        // Enable / Disable: whether the Worker starts after restarts. Enable also
        // starts a stopped Worker now; Disable leaves a running one running.
        fun autostart(enabled: Boolean) {
            queue.execute {
                if (!preferences.edit().putBoolean(Autostart.ENABLED, enabled).commit()) {
                    notice = "Android could not save the change. Try again."
                }
                publish()
            }
            if (enabled && !view.wanted && !view.busy && view.hub.isNotBlank()) launch(null, "all")
        }

        // The screen opened: an Enabled, set-up Worker that is not running and
        // was not stopped with Stop since the last restart starts now (A124).
        fun opened() {
            val id = requestId
            queue.execute {
                if (wanted || busy) return@execute
                val start = Autostart.shouldStart(
                    Autostart.Trigger.APP_OPENED, autostartEnabled(preferences), running = false,
                    stoppedByUser = preferences.getBoolean(Autostart.STOPPED_BY_USER, false),
                )
                if (!start) return@execute
                val configured = configuredHub(runCatching { native.report() }.getOrNull()).isNotBlank()
                // A Stop or Start pressed meanwhile wins.
                if (configured) main.post { if (id == requestId) launch(null, "all") }
            }
        }

        fun acceptUsage(registration: UsageRegistration) {
            queue.execute {
                if (busy) return@execute
                val accepted = runCatching { native.acceptUsage(registration) }.getOrDefault(false)
                notice = if (accepted) "" else "Could not accept usage monitoring. Review this enrollment and try again."
                nextReport = 0
                nextUsageReport = 0
                tick()
            }
        }

        // Updates: Automatic / Ask / Off. Off is also the Worker's local veto
        // (remote_update=off, read at its next start); the app enforces it at once.
        fun updatePolicy(policy: UpdatePolicy) {
            updater.setPolicy(policy)
            queue.execute {
                if (busy) return@execute
                val value = if (policy == UpdatePolicy.OFF) "off" else "on"
                val saved = runCatching { native.workerCommand("config", "set", "remote_update", value) }.getOrDefault(false)
                if (!saved && !report?.optString("hub_url").isNullOrBlank()) {
                    notice = "The Worker could not save the update setting. The app still applies it."
                }
                publish()
            }
        }

        fun installUpdate() = updater.installNow(updater.view.requestKey.ifEmpty { null })

        // AND-18/AND-21: back from a settings page (install source, notifications): read the facts again at once.
        fun refreshInstallFacts() = queue.execute { nextInstallFacts = 0; publish() }

        // AND-31: clears the override and redials with the Hub's name at once. A running Worker restarts only
        // its connection process (the terminal sessions and the enrollment stay); a stopped one uses DNS from its
        // next start.
        fun clearDialOverride() {
            queue.execute {
                if (busy) return@execute
                if (!preferences.edit().remove(HubDialOverride.PREFERENCE).commit()) {
                    notice = "Android could not save the change. Try again."
                    publish()
                    return@execute
                }
                AppEvents.record(this@WorkerService, AppEvents.RECOVERY, "dial_override_cleared", if (wanted) "redial" else "stopped")
                if (wanted && !stopping.get() && worker != null) {
                    runCatching { NativeWorker.reap(worker) }
                    native.stderrSummary(worker)
                    worker = null
                    restartAt = 0
                    backoff = 1
                    notice = "The Hub address override is cleared. The Worker reconnects using the Hub's name."
                } else {
                    notice = ""
                }
                nextReport = 0
                tick()
            }
        }

        fun forget() {
            queue.execute {
                if (wanted || busy) return@execute
                val ok = runCatching { native.workerCommand("reset", "--yes") &&
                    native.workerCommand("config", "unset", "hub_fingerprint") &&
                    native.workerCommand("resume") }.getOrDefault(false)
                // The override belongs to the forgotten Hub's hostname.
                if (ok) preferences.edit().remove(HubDialOverride.PREFERENCE).remove(SAVED_HUB).commit()
                notice = if (ok) "" else "Could not forget the Hub. Try again."
                report = null
                usage = null
                nextReport = 0
                nextUsageReport = 0
                publish()
            }
        }
    }

    override fun onCreate() {
        super.onCreate()
        native = NativeWorker(this)
        preferences = workerPreferences(this)
        updater = ApkUpdater.get(this)
        updater.onChange = { queue.execute { publish() } }
        appInstaller = AppInstaller.get(this)
        appInstaller.onChange = { queue.execute { publish() } }
        // The shared pending-action handler (AND-05): both owners report where their confirmation is.
        PendingActions.onChange = {
            updater.refresh()
            appInstaller.poll()
        }
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, "Minion Worker", NotificationManager.IMPORTANCE_LOW)
        )
        val pm = getSystemService(PowerManager::class.java)
        val lock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "minion:worker").apply { setReferenceCounted(false) }
        wakeLock = WakeLockKeeper(object : WakeLockHandle {
            override fun acquire(timeoutMs: Long) = lock.acquire(timeoutMs)
            override fun release() = lock.release()
            override val isHeld: Boolean get() = lock.isHeld
        })
        unattended = HubPolicy.unattended(this)
        AppEvents.record(this, AppEvents.LIFECYCLE, "service_create")
        queue.execute { recordExitHistory() }
        queue.scheduleWithFixedDelay({ tick() }, 0, 1, TimeUnit.SECONDS)
        watchNetwork()
        watchPower()
    }

    // AND-08: the app's own earlier exits (API 30+), once each, on the next start: why Android ended the
    // process, including an explicit force-stop, which then counts as the last stop.
    private fun recordExitHistory() {
        if (Build.VERSION.SDK_INT < 30) return
        runCatching {
            val seen = preferences.getLong(EXIT_SEEN, 0)
            val list = getSystemService(ActivityManager::class.java).getHistoricalProcessExitReasons(packageName, 0, 16)
            var newest = seen
            for (info in list.filter { it.timestamp > seen }.sortedBy { it.timestamp }) {
                newest = maxOf(newest, info.timestamp)
                val main = info.processName == packageName
                AppEvents.record(this, AppEvents.EXIT, "app_exit",
                    "reason=${ExitEvidence.reasonName(info.reason)} status=${info.status} importance=${info.importance} " +
                        "process=${if (main) "main" else "other"} at=${Instant.ofEpochMilli(info.timestamp)}" +
                        info.description?.let { " description=" + ExitEvidence.redact(it).take(120) }.orEmpty())
                if (main && ExitEvidence.forceStop(info.reason)) {
                    preferences.edit().putString(Autostart.LAST_STOP_SOURCE, Autostart.StopSource.FORCE_STOP).apply()
                }
            }
            if (newest > seen) preferences.edit().putLong(EXIT_SEEN, newest).apply()
        }
    }

    // AND-07: screen on, unlock, charger and idle transitions get the same debounced reconnect/probe as a
    // network change (a healthy link is kept), and the wake lock decision is made again.
    private fun watchPower() {
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                val reason = when (intent.action) {
                    Intent.ACTION_SCREEN_ON -> "screen-on"
                    Intent.ACTION_USER_PRESENT -> "unlock"
                    Intent.ACTION_POWER_CONNECTED -> "power-connected"
                    Intent.ACTION_POWER_DISCONNECTED -> "power-disconnected"
                    PowerManager.ACTION_DEVICE_IDLE_MODE_CHANGED -> "idle-changed"
                    else -> return
                }
                // An update Android held back while the device was locked runs again once it is unlocked.
                if (reason == "screen-on" || reason == "unlock") updater.unlocked()
                if (reason.startsWith("power") || reason == "idle-changed") {
                    val idle = runCatching { getSystemService(PowerManager::class.java).isDeviceIdleMode }.getOrNull()
                    AppEvents.record(this@WorkerService, AppEvents.POWER, reason.replace('-', '_'),
                        if (reason == "idle-changed") "idle=$idle" else "battery=${batteryLevel()}")
                    queue.execute { nextReport = 0 }
                    // Leaving idle is a recovery opportunity; entering it is not.
                    if (reason == "idle-changed" && idle == true) return
                }
                requestReconnect(reason)
            }
        }
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_USER_PRESENT)
            addAction(Intent.ACTION_POWER_CONNECTED)
            addAction(Intent.ACTION_POWER_DISCONNECTED)
            addAction(PowerManager.ACTION_DEVICE_IDLE_MODE_CHANGED)
        }
        try {
            if (Build.VERSION.SDK_INT >= 33) registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED)
            else registerReceiver(receiver, filter)
            powerReceiver = receiver
        } catch (_: RuntimeException) {
            // Without it the network callbacks, the watchdog and the Worker's keepalive still recover the link.
        }
    }

    private fun batteryLevel(): Int =
        runCatching { getSystemService(BatteryManager::class.java).getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY) }
            .getOrDefault(-1)

    private fun charging(): Boolean? = runCatching { getSystemService(BatteryManager::class.java).isCharging }.getOrNull()

    // AND-07: one partial wake lock, decided from the current facts on the queue thread; acquire, renewal and
    // release are journaled with the battery level so that its cost can be read later.
    private fun evaluatePower() {
        if (!::wakeLock.isInitialized) return
        val now = SystemClock.elapsedRealtime()
        val want = PowerPolicy.wakeLockWanted(
            wanted = wanted, running = !busy && !stopping.get(), unattended = unattended, charging = powerFacts.charging == true,
            hardPaused = currentPauseMode() == PauseControls.HARD, startupFailed = startupFailed,
        )
        when (runCatching { wakeLock.apply(want, now) }.getOrNull()) {
            WakeLockKeeper.Change.ACQUIRED -> {
                batteryAtAcquire = batteryLevel()
                AppEvents.record(this, AppEvents.POWER, "wake_lock_acquired",
                    "unattended=$unattended charging=${charging()} battery=$batteryAtAcquire")
            }
            WakeLockKeeper.Change.RELEASED -> AppEvents.record(this, AppEvents.POWER, "wake_lock_released",
                "held_total_ms=${wakeLock.heldMs(now)} battery=${batteryLevel()} battery_at_acquire=$batteryAtAcquire")
            else -> {}
        }
    }

    private fun currentPauseMode(): String =
        PauseControls.mode(report?.optString("pause_mode")?.takeIf { report?.has("pause_mode") == true }, report?.optBoolean("paused") == true)

    // When a network becomes usable (available, or validated for the first
    // time) the Worker is told to reconnect at once: it may still hold a
    // half-open connection from before a standby, or wait out a long backoff,
    // while the Hub sees it offline.
    private fun watchNetwork() {
        val cm = getSystemService(ConnectivityManager::class.java) ?: return
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                networkUp = true
                noteNetwork("available")
                requestReconnect("network-available")
            }

            // Called on every capability change (signal strength, too): only
            // the first validation of a network asks for a reconnect.
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                val isValidated = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
                if (isValidated) networkUp = true
                if (transitions.capabilities(network.networkHandle, isValidated)) {
                    noteNetwork("validated")
                    requestReconnect("network-validated")
                }
            }

            override fun onLost(network: Network) {
                transitions.lost(network.networkHandle)
                networkUp = cm.activeNetwork != null
                noteNetwork("lost")
                queue.execute { publish() }
            }
        }
        try {
            cm.registerDefaultNetworkCallback(callback)
            networkCallback = callback
        } catch (_: RuntimeException) {
            // Without the callback the Worker still reconnects by its own keepalive and backoff.
        }
    }

    private fun noteNetwork(event: String) {
        lastNetworkEvent = event
        lastNetworkAt = System.currentTimeMillis()
        AppEvents.record(this, AppEvents.RECOVERY, "network_$event")
    }

    // The existing debounced reconnect/probe (the Worker probes a working link and keeps it).
    private fun requestReconnect(reason: String) {
        if (!nudge.take(SystemClock.elapsedRealtime())) return
        queue.execute {
            if (!wanted || busy || stopping.get() || worker?.isAlive != true) return@execute
            val ok = runCatching { native.workerCommand("reconnect", "--reason", reason) }.getOrDefault(false)
            AppEvents.record(this, AppEvents.RECOVERY, "reconnect_request", "reason=$reason ok=$ok")
            nextReport = 0
        }
    }

    override fun onBind(intent: Intent?): IBinder = binder

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            stopWorker(Autostart.StopSource.NOTIFICATION)
            return START_NOT_STICKY
        }
        showForeground(WorkerStatusLine.STARTING)
        startupAccepted(this)
        if (intent?.action == AUTOSTART) {
            val id = requestId
            AppEvents.record(this, AppEvents.LIFECYCLE, "service_start", "trigger=autostart")
            queue.execute { autostart(id, 0) }
        } else if (intent?.action != UI_START) {
            queue.execute {
                if (!stopping.get() && preferences.getBoolean(Autostart.WANTED, false)) {
                    // AND-28: Android reclaimed the process and restored the sticky service.
                    AppEvents.record(this, AppEvents.LIFECYCLE, "service_start",
                        if (intent == null) "trigger=restored_after_process_reclaim" else "trigger=restore")
                    safely { restore() }
                } else {
                    main.post { leaveForeground() }
                }
            }
        }
        return START_STICKY
    }

    // After a boot or an app update (autostartAfter decided), on the queue: start when a Hub is set up. A status
    // read that fails (a device still busy right after boot) is tried again a few times; a Worker without a Hub
    // stays stopped quietly.
    // AND-28: a status read that fails right after a boot is tried again with a bounded backoff; a Hub the app
    // saved earlier is enough to start (restore falls back to it), so a slow read never leaves a set-up Worker
    // stopped.
    private fun autostart(id: Long, attempt: Int) {
        if (wanted || busy) return
        if (stopping.get() || id != requestId) {
            main.post { if (id == requestId && foreground) leaveForeground() }
            return
        }
        val latest = runCatching { native.report() }.getOrNull()
        val saved = !preferences.getString(SAVED_HUB, null).isNullOrBlank()
        if (latest == null && !saved && attempt + 1 < StartupRetry.REPORT_TRIES) {
            queue.schedule({ autostart(id, attempt + 1) }, StartupRetry.reportDelaySeconds(attempt), TimeUnit.SECONDS)
            return
        }
        if (latest == null) {
            AppEvents.record(this, AppEvents.LIFECYCLE, "autostart_status_unavailable",
                "attempts=${attempt + 1} saved_hub=$saved")
        }
        rememberHub(latest)
        if (configuredHub(latest).isBlank()) {
            main.post { if (id == requestId && foreground) leaveForeground() }
        } else {
            report = latest
            safely { restore() }
        }
    }

    private fun launch(
        server: String?, share: String, acceptUsage: Boolean = false, dialOverride: String? = null,
        code: String? = null, register: Boolean = false, hubKey: String = "",
    ) {
        ++requestId
        stopping.set(false)
        try {
            startForegroundService(Intent(this, WorkerService::class.java).setAction(UI_START))
        } catch (_: IllegalStateException) {
            view = view.copy(message = "Android blocked background startup. Open Minion Worker and try again.")
            listener?.invoke(view)
            return
        }
        queue.execute {
            if (stopping.get() || busy) return@execute
            // D7: the same predicate as the screens, on the state of this queue: a running Worker is replaced only when
            // its unpaired registration ended; an active request or an enrollment is never touched.
            val r = report
            val mode = JoinEligibility.of(busy, configuredHub(r).isBlank(), r != null, wanted, r?.optBoolean("paired") == true,
                lastRegistration, r?.optBoolean("registration_saved") == true)
            if (wanted && (mode != JoinEligibility.Join.REPLACE || server == null)) return@execute
            if (server != null && mode == JoinEligibility.Join.NONE) return@execute
            safely {
                busy = true
                notice = ""
                publish()
                if (server != null && mode == JoinEligibility.Join.REPLACE && !replaceEndedRegistration()) {
                    decline("Could not clear the ended registration. Try again.")
                    return@safely
                }
                if (server != null) {
                    // Saved before provisioning: the enrollment and the registration dial already use it.
                    val edit = preferences.edit()
                    if (dialOverride.isNullOrBlank()) edit.remove(HubDialOverride.PREFERENCE)
                    else edit.putString(HubDialOverride.PREFERENCE, dialOverride)
                    check(edit.commit())
                    saveWanted(true)
                    val completed = runCatching { native.provision(server, code, share, acceptUsage, register, hubKey) }.getOrDefault(false)
                    if (stopping.get()) return@safely
                    report = native.report()
                    val configured = !report?.optString("hub_url").isNullOrBlank()
                    val paired = report?.optBoolean("paired") == true
                    if (!NativeWorker.provisioned(code, completed, configured, paired, registers = true)) {
                        decline(when {
                            code != null -> "Could not set up the Worker. Check the Hub address and the invitation code and try again."
                            register -> "Could not start the sign-in. Check the Hub address (and the Hub key, needed when this " +
                                "device cannot verify the Hub's certificate) and try again, or use an invitation code."
                            else -> "Could not set up the Worker. Check the Hub address and try again."
                        })
                        return@safely
                    }
                }
                restore()
            }
        }
    }

    private fun restore() {
        report = native.report()
        rememberHub(report)
        if (configuredHub(report).isBlank()) {
            decline("Set up a Hub connection before starting the Worker.")
            return
        }
        if (stopping.get()) return
        saveWanted(true)
        busy = false
        backoff = 1
        restartAt = 0
        nextReport = 0
        publish()
    }

    private fun saveWanted(value: Boolean) {
        val edit = preferences.edit().putBoolean(Autostart.WANTED, value)
        if (value) edit.remove(Autostart.STOPPED_BY_USER)
        check(edit.commit())
        wanted = value
    }

    private fun decline(message: String) {
        wanted = false
        busy = false
        notice = message
        preferences.edit().putBoolean(Autostart.WANTED, false)
            .putString(Autostart.LAST_STOP_SOURCE, Autostart.StopSource.STARTUP_FAILED).commit()
        AppEvents.record(this, AppEvents.LIFECYCLE, "startup_failed")
        evaluatePower()
        publish()
        main.post { if (foreground) leaveForeground() }
    }

    private fun stopWorker(source: String) {
        val id = ++requestId
        stopping.set(true)
        native.cancelCommand()
        queue.execute {
            // Stop holds until the next restart or update (or Start / Enable); Enabled stays.
            val saved = preferences.edit().putBoolean(Autostart.WANTED, false)
                .putBoolean(Autostart.STOPPED_BY_USER, true).putString(Autostart.LAST_STOP_SOURCE, source).commit()
            AppEvents.record(this, AppEvents.LIFECYCLE, "service_stop", "source=$source")
            wanted = false
            busy = false
            restartAt = 0
            notice = if (saved) "" else "The Worker stopped. Android could not save the Stop preference."
            try {
                stopChildren()
            } catch (_: Exception) {
                notice = "The Worker could not confirm that all terminal processes stopped."
            } finally {
                report?.remove("sessions")
                nextReport = 0
                evaluatePower()
                publish()
                main.post { if (id == requestId) leaveForeground() }
            }
        }
    }

    // D7: clears an ended, unpaired registration for a new join in the same submission: stops its Worker and resets the
    // pairing (its resume record goes with it). Nothing else is reset; the caller provisions the new join at once.
    private fun replaceEndedRegistration(): Boolean {
        AppEvents.record(this, AppEvents.LIFECYCLE, "registration_replaced", "state=${lastRegistration?.state.orEmpty()}")
        wanted = false
        try {
            stopChildren()
        } catch (_: Exception) {
            return false
        }
        lastRegistration = null
        return runCatching { native.workerCommand("reset", "--yes") }.getOrDefault(false)
    }

    private fun stopChildren() {
        try {
            NativeWorker.reap(worker)
        } finally {
            native.stderrSummary(worker)
            worker = null
            runCatching { native.stopBridge() }
            NativeWorker.reap(tmux)
            native.stderrSummary(tmux)
            tmux = null
            expectingTmux = false
        }
    }

    // AND-08: a native child that ended on its own: its exit value and a bounded, redacted stderr summary.
    private fun recordChildExit(child: String, process: java.lang.Process?) {
        if (process == null) return
        val code = runCatching { process.exitValue().toString() }.getOrDefault("running")
        val summary = native.stderrSummary(process)
        AppEvents.record(this, AppEvents.EXIT, "native_exit",
            "child=$child exit=$code" + if (summary.isEmpty()) "" else " stderr=$summary")
    }

    // AND-09: one command, then the Worker's report is read: it is the result. Every connection control waits
    // (pauseBusy) until then. The hard pause waits longer than the Worker's own settle period, and a command that
    // timed out is reconciled from the report, never assumed.
    private fun pauseCommand(kind: String) {
        queue.execute {
            if (busy || !wanted || stopping.get() || pauseTransition) return@execute
            pauseTransition = true
            publish()
            try {
                safely {
                    val confirmed = when (kind) {
                        PAUSE_WORK, RESUME_WORK -> native.workerJson(kind, "--json") != null
                        else -> native.workerCommandWithin(PauseControls.HARD_PAUSE_TIMEOUT_SECONDS, kind)
                    }
                    report = native.report()
                    nextReport = SystemClock.elapsedRealtime() + 4_000
                    val mode = currentPauseMode()
                    val expected = when (kind) {
                        PAUSE_WORK -> PauseControls.WORK
                        HARD_PAUSE -> PauseControls.HARD
                        else -> PauseControls.NONE
                    }
                    notice = when {
                        report == null -> "The Worker did not report its state. Try again."
                        mode == expected -> ""
                        // Resume work while hard-paused, or the reverse: the other pause is still in force.
                        else -> (if (confirmed) "" else "The Worker did not confirm. ") +
                            "It reports: " + (if (mode == PauseControls.NONE) "not paused" else if (mode == PauseControls.WORK) "work paused" else "disconnected") + "."
                    }
                    AppEvents.record(this, AppEvents.PAUSE, kind.replace('-', '_'),
                        "confirmed=$confirmed mode=$mode revision=${report?.optJSONObject("work_pause")?.optLong("revision") ?: 0}")
                }
            } finally {
                pauseTransition = false
                evaluatePower()
                publish()
            }
        }
    }

    private fun runCommand(vararg args: String) {
        queue.execute {
            if (busy || stopping.get() && wanted) return@execute
            safely {
                if (!native.workerCommand(*args)) notice = "The Worker could not apply the change. Try again."
                nextReport = 0
                tick()
            }
        }
    }

    private fun tick() {
        if (busy || stopping.get() && wanted) return
        safely {
            val now = SystemClock.elapsedRealtime()
            if (wanted && !stopping.get()) supervise(now)
            if (now >= nextReport) {
                report = native.report()
                rememberHub(report)
                fileTransfer = native.fileTransferMode()
                unattended = HubPolicy.unattended(this)
                powerFacts = readPowerFacts(report?.optJSONObject("connection"))
                nextReport = now + 4_000
                // AND-07: the stale-link watchdog while running.
                val connection = report?.optJSONObject("connection")
                if (wanted && !stopping.get() && worker?.isAlive == true && connection != null && watchdog.shouldNudge(
                        now, connection.optString("state"),
                        connection.takeIf { it.has("verified") }?.optBoolean("verified"),
                        connection.takeIf { it.has("last_heard_age_s") }?.optLong("last_heard_age_s"))) {
                    AppEvents.record(this, AppEvents.RECOVERY, "stale_link")
                    requestReconnect("stale-link")
                }
                updater.poll(report, wanted && !busy && !stopping.get() && worker?.isAlive == true)
                appInstaller.poll()
                // The Minion controller: package operations and its state (AND-11, AND-12); the join it handed over
                // during setup, once the Worker can enroll.
                ControllerRelay.get(this).poll()
                ControllerLink.join(this, binder)
                if (report?.optBoolean("paired") != true) {
                    usage = null
                    nextUsageReport = 0
                } else if (now >= nextUsageReport) {
                    usage = runCatching { native.usageRegistration() }.getOrNull()
                    nextUsageReport = now + 12_000
                }
            }
            evaluatePower()
            publish()
        }
    }

    private fun supervise(now: Long) {
        if (tmux?.isAlive != true) {
            if (expectingTmux) notice = "The terminal server stopped. Its sessions ended."
            if (tmux != null) recordChildExit("tmux", tmux)
            if (worker != null || tmux != null) {
                stopChildren()
                retry(now)
            }
            if (now < restartAt) return
            tmux = native.startTmux()
            expectingTmux = true
            tmuxStartedAt = now
            healthySince = 0
            return
        }
        if (worker?.isAlive == true) {
            if (now - healthySince > 30_000) backoff = 1
            startupFailed = false
            return
        }
        if (worker != null) {
            recordChildExit("worker", worker)
            NativeWorker.reap(worker)
            worker = null
            notice = "The Worker disconnected. Its terminal sessions are still running."
            retry(now)
        }
        if (now < restartAt || stopping.get()) return
        if (!native.tmuxReady()) {
            if (now - tmuxStartedAt > 15_000) {
                stopChildren()
                notice = "The terminal server did not become ready. Retrying."
                retry(now)
            }
            return
        }
        worker = native.startWorker()
        healthySince = now
        nextReport = 0
    }

    private fun retry(now: Long) {
        restartAt = now + backoff * 1_000
        backoff = minOf(backoff * 2, 30)
    }

    private fun safely(action: () -> Unit) {
        try {
            action()
        } catch (_: Exception) {
            if (busy) {
                decline("The Android Worker could not start. Try again.")
            } else if (wanted && !stopping.get()) {
                // AND-07: no wake lock while the native processes fail to start.
                startupFailed = true
                notice = "The Worker could not start its native processes. Retrying."
                retry(SystemClock.elapsedRealtime())
            } else if (!stopping.get()) {
                notice = "The Android Worker status is unavailable."
            }
            publish()
        }
    }

    private fun publish() {
        val r = report
        val connection = r?.optJSONObject("connection")
        val live = if (wanted && !busy && !stopping.get() && worker?.isAlive == true) native.liveStatus() else null
        val registration = NativeWorker.registration(live?.optJSONObject("registration"))?.follow(lastRegistration)
        lastRegistration = registration
        val paused = r?.optBoolean("paused") == true
        val pauseMode = currentPauseMode()
        val status = WorkerStatusLine.of(
            WorkerStatusLine.Input(
                busy = busy, wanted = wanted, paused = paused, workPaused = pauseMode == PauseControls.WORK,
                identityAlarm = r?.optString("alarm") == "hub_identity_changed",
                registration = registration?.status.orEmpty(),
                usageRequired = usage?.let { it.required && !it.accepted } == true,
                workerAlive = worker?.isAlive == true,
                reportAvailable = r != null && connection != null,
                state = connection?.optString("state").orEmpty(),
                approvalPending = r?.optString("approval") == "pending",
                verified = connection?.takeIf { it.has("verified") }?.optBoolean("verified"),
                heardAgeSeconds = connection?.takeIf { it.has("last_heard_age_s") }?.optLong("last_heard_age_s"),
                networkUp = networkUp,
            )
        )
        val workerWords = r?.optString("worker_fingerprint_words").orEmpty()
        val hubWords = r?.optString("hub_fingerprint_words").orEmpty()
        val share = r?.optJSONObject("share")
        // Fail closed: a share change while enabled disables device control (in the controller) and closes its streams.
        ControllerRelay.get(this).observeShare(if (worker?.isAlive == true) share?.optString("mode") else null)
        val v = WorkerView(
            wanted, busy, status, notice, configuredHub(r), workerWords, hubWords,
            r?.optBoolean("paired") == true, r?.optInt("sessions", -1)?.takeIf { it >= 0 }?.toString().orEmpty(),
            share?.optString("mode") != "none", autostartEnabled(preferences),
            usage, preferences.getString(HubDialOverride.PREFERENCE, null).orEmpty(), updater.view,
            ControllerRelay.get(this).state.let { if (it.dcEnabled) it.dcLine else "" },
            fileTransfer, native.minionFilesPath, filesUnavailable(r), appInstaller.view, registration, r != null,
            r?.optBoolean("registration_saved") == true,
            pauseMode = pauseMode,
            pauseRevision = r?.optJSONObject("work_pause")?.optLong("revision") ?: 0,
            pauseError = r?.optString("pause_error")?.takeIf { it.isNotBlank() }
                ?: r?.optJSONObject("work_pause")?.optString("error").orEmpty(),
            pauseBusy = pauseTransition,
            unattended = unattended,
            power = powerFacts.copy(wakeLockHeld = ::wakeLock.isInitialized && wakeLock.held),
            dialOverrideError = dialOverrideError(r),
            nextStart = Autostart.nextStart(wanted || busy, autostartEnabled(preferences),
                preferences.getBoolean(Autostart.STOPPED_BY_USER, false)),
            startupRejected = preferences.getString(Autostart.STARTUP_REJECTED_REASON, null).orEmpty(),
        )
        writeDeviceStatus(v)
        writeInstallFacts()
        main.post {
            if (v != view) {
                val changed = view.status != v.status || view.deviceControl != v.deviceControl || view.unattended != v.unattended
                view = v
                listener?.invoke(v)
                if (foreground && changed) {
                    getSystemService(NotificationManager::class.java).notify(NOTIFICATION, notification(v.status))
                }
            }
        }
    }

    private fun readPowerFacts(connection: JSONObject?): PowerView {
        val pm = getSystemService(PowerManager::class.java)
        val heardAt = connection?.optString("last_heard_at").orEmpty()
        return PowerView(
            exempt = runCatching { pm.isIgnoringBatteryOptimizations(packageName) }.getOrNull(),
            idle = runCatching { pm.isDeviceIdleMode }.getOrNull(),
            charging = charging(),
            backgroundRestricted = runCatching { getSystemService(ActivityManager::class.java).isBackgroundRestricted }.getOrNull(),
            lastNetworkTransition = if (lastNetworkAt == 0L) "" else
                "$lastNetworkEvent ${Instant.ofEpochMilli(lastNetworkAt)}",
            lastHeartbeat = heardAt,
        )
    }

    // AND-31: the last connection error while an override is active (the Worker's own override report when it
    // gives one).
    private fun dialOverrideError(r: JSONObject?): String {
        if (preferences.getString(HubDialOverride.PREFERENCE, null).isNullOrBlank()) return ""
        r?.optJSONObject("dial_override")?.optString("last_error")?.takeIf { it.isNotBlank() }?.let { return it }
        return r?.optJSONObject("connection")?.optString("last_error").orEmpty()
    }

    // Contract C2: this service's facts (power, service, pause, dial_override) in android-status.json, written
    // when one changes and on start; the slowly growing counters (holding time, heartbeat) at most once a minute.
    private fun writeDeviceStatus(v: WorkerView) {
        val p = v.power
        val power = JSONObject().put("wake_lock_held", p.wakeLockHeld)
        p.exempt?.let { power.put("exempt", it) }
        p.idle?.let { power.put("idle", it) }
        p.charging?.let { power.put("charging", it) }
        p.backgroundRestricted?.let { power.put("background_restricted", it) }
        if (lastNetworkAt != 0L) {
            power.put("last_network_transition", JSONObject().put("event", lastNetworkEvent).put("at", Instant.ofEpochMilli(lastNetworkAt).toString()))
        }
        val service = JSONObject().put("wanted", v.wanted).put("running", worker?.isAlive == true)
            .put("autostart", v.boot).put("next_start", v.nextStart)
        preferences.getString(Autostart.LAST_STOP_SOURCE, null)?.let { service.put("last_stop_source", it) }
        preferences.getString(Autostart.STARTUP_REJECTED_AT, null)?.let {
            service.put("startup_rejected", JSONObject().put("at", it).put("reason", v.startupRejected))
        }
        val pause = JSONObject().put("mode", v.pauseMode).put("revision", v.pauseRevision)
        if (v.pauseError.isNotEmpty()) pause.put("error", v.pauseError)
        val dial = JSONObject().put("active", v.dialOverride.isNotBlank())
        if (v.dialOverrideError.isNotEmpty()) dial.put("last_error", v.dialOverrideError)
        val key = power.toString() + service + pause + dial
        val now = SystemClock.elapsedRealtime()
        if (key == statusWritten && now - statusWrittenAt < 60_000) return
        if (::wakeLock.isInitialized) power.put("wake_lock_held_ms", wakeLock.heldMs(now))
        if (p.lastHeartbeat.isNotEmpty()) power.put("last_heartbeat", p.lastHeartbeat)
        if (DeviceStatus.update(this, mapOf("power" to power, "service" to service, "pause" to pause, "dial_override" to dial))) {
            statusWritten = key
            statusWrittenAt = now
        }
    }

    // AND-18, AND-20, AND-21: the effective install capabilities, Minion's package facts and the notification
    // state in the C2 device status, on service start and whenever they change (read at most every 4 s, and at once
    // after a settings page).
    private fun writeInstallFacts() {
        val now = SystemClock.elapsedRealtime()
        if (now < nextInstallFacts) return
        nextInstallFacts = now + 4_000
        runCatching {
            val u = updater.view
            reconcileRemoteUpdate(u.policy)
            val facts = InstallFactsReader.read(this, u.policy, u.selfSigned, packageManager.canRequestPackageInstalls(), updater.incomingTarget)
            val code = runCatching { packageManager.getPackageInfo(packageName, 0).longVersionCode }.getOrDefault(0L)
            InstallFactsReader.publish(this, facts, PendingActions.notificationFacts(this), code, PendingActions.snapshot(),
                updater.askMigrated())
        }
    }

    // AND-38: one effective policy: the Worker's remote_update follows the app's setting (Off is off, anything else
    // on); a mismatch (an older build, a hand edit, a failed save) is corrected, and the Worker applies it at once.
    private fun reconcileRemoteUpdate(policy: UpdatePolicy) {
        val want = if (policy == UpdatePolicy.OFF) "off" else "on"
        val saved = native.remoteUpdate() ?: return
        if ((saved == "off") == (want == "off")) return
        if (runCatching { native.workerCommand("config", "set", "remote_update", want) }.getOrDefault(false)) {
            AppEvents.record(this, AppEvents.RECOVERY, "remote_update_reconciled", want)
        }
    }

    // The Hub the Worker reports, else the one the app saved earlier (a report
    // that failed or came before the Worker was up says nothing about it).
    private fun configuredHub(r: JSONObject?): String =
        WorkerStatusLine.hub(r?.optString("hub_url"), preferences.getString(SAVED_HUB, null))

    private fun rememberHub(r: JSONObject?) {
        val hub = r?.optString("hub_url").orEmpty()
        if (hub.isNotBlank() && preferences.getString(SAVED_HUB, null) != hub) {
            preferences.edit().putString(SAVED_HUB, hub).apply()
        }
    }

    // A running Worker whose probe found no safe confinement on this device
    // does not announce files.v1 and says why in its status ("files" object:
    // available, reason). A Worker that does not report it shows nothing.
    private fun filesUnavailable(report: JSONObject?): String {
        val files = report?.optJSONObject("files") ?: return ""
        if (files.optBoolean("available", true)) return ""
        return files.optString("reason").ifBlank { "no reason given" }
    }

    private fun showForeground(status: String) {
        val note = notification(status)
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIFICATION, note, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIFICATION, note)
        }
        foreground = true
    }

    private fun notification(status: String): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        // AND-27: an Unattended device offers Open controls instead of the one-tap Stop.
        val action = if (unattended) {
            Notification.Action.Builder(null, "Open controls", open).build()
        } else {
            val stop = PendingIntent.getService(
                this, 1, Intent(this, WorkerService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE
            )
            Notification.Action.Builder(null, "Stop Worker", stop).build()
        }
        return Notification.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.notification_icon)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(
                view.deviceControl.ifEmpty { null }?.let { "$status · $it" } ?: status
            )
            .setContentIntent(open)
            .setOngoing(true)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .addAction(action)
            .build()
    }

    private fun leaveForeground() {
        foreground = false
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    // AND-27: dismissing the task leaves the service running.
    override fun onTaskRemoved(rootIntent: Intent?) {
        AppEvents.record(this, AppEvents.LIFECYCLE, "task_removed", "wanted=$wanted")
        super.onTaskRemoved(rootIntent)
    }

    override fun onDestroy() {
        // A destroy that no Stop asked for: the system stopped the service. It stays effective.
        if (wanted && !stopping.get()) {
            preferences.edit().putString(Autostart.LAST_STOP_SOURCE, Autostart.StopSource.SYSTEM).commit()
        }
        AppEvents.record(this, AppEvents.LIFECYCLE, "service_destroy", "wanted=$wanted")
        networkCallback?.let { cb ->
            runCatching { getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(cb) }
        }
        networkCallback = null
        powerReceiver?.let { runCatching { unregisterReceiver(it) } }
        powerReceiver = null
        listener = null
        updater.onChange = null
        appInstaller.onChange = null
        PendingActions.onChange = null
        stopping.set(true)
        native.cancelCommand()
        queue.execute {
            try {
                stopChildren()
            } finally {
                // AND-07: the lock never outlives the service.
                runCatching { wakeLock.apply(false, SystemClock.elapsedRealtime()) }
                queue.shutdown()
            }
        }
        super.onDestroy()
    }

    companion object {
        private const val CHANNEL = "worker"
        private const val NOTIFICATION = 1
        private const val STOP = "cc.nasz.minion.STOP"
        private const val UI_START = "cc.nasz.minion.UI_START"
        internal const val AUTOSTART = "cc.nasz.minion.AUTOSTART"
        private const val EXIT_SEEN = "exit_info_seen_ts"
        // The Worker commands of the connection controls (AND-09).
        private const val PAUSE_WORK = "pause-work"
        private const val RESUME_WORK = "resume-work"
        private const val HARD_PAUSE = "pause"
        private const val HARD_RESUME = "resume"
    }
}

// BOOT_COMPLETED only: the app's settings live in credential-encrypted
// storage, which LOCKED_BOOT_COMPLETED (before the first unlock) cannot read.
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED) return
        // AND-28: a boot that waited for the first unlock says so (the locked-boot time is in device storage).
        val locked = context.createDeviceProtectedStorageContext().getSharedPreferences(LockedBootReceiver.PREFS, Context.MODE_PRIVATE)
        val at = locked.getLong(LockedBootReceiver.AT, 0L)
        locked.edit().remove(LockedBootReceiver.AT).apply()
        AppEvents.record(context, AppEvents.LIFECYCLE, "boot",
            if (at > 0) "waited_for_first_unlock_s=${(SystemClock.elapsedRealtime() - at).coerceAtLeast(0) / 1000}" else "")
        autostartAfter(context, Autostart.Trigger.BOOT)
    }
}

// LOCKED_BOOT_COMPLETED: the device booted and waits for its first unlock. Only the time goes to device-protected
// storage; the settings and credentials stay in credential storage, which opens at the unlock (BOOT_COMPLETED).
class LockedBootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_LOCKED_BOOT_COMPLETED) return
        context.createDeviceProtectedStorageContext().getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            .edit().putLong(AT, SystemClock.elapsedRealtime()).apply()
    }

    companion object {
        const val PREFS = "boot"
        const val AT = "locked_boot_at"
    }
}

// The bounded retry of a start Android refused (AND-28), from an inexact alarm.
class StartRetryReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        AppEvents.record(context, AppEvents.LIFECYCLE, "startup_retry")
        autostartAfter(context, Autostart.Trigger.RETRY)
    }
}
