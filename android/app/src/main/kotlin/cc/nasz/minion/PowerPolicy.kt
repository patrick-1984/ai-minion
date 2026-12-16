package cc.nasz.minion

/**
 * Screen-off reachability (AND-07): when the service holds its one partial
 * wake lock, how it renews it, and the battery exemption request. Pure Kotlin,
 * so the rules are unit tested without Android.
 */
internal object PowerPolicy {
    /** Each acquire holds the lock at most this long; a renewal restarts it. */
    const val WAKE_LOCK_TIMEOUT_MS = 10 * 60_000L
    /** A held lock is renewed this often while the service stays eligible. */
    const val WAKE_LOCK_RENEW_MS = 5 * 60_000L

    /**
     * Whether the service holds its partial wake lock: a wanted, running
     * service that is not hard-paused and did not fail to start, on battery or
     * charger when the Hub assigned Unattended, otherwise only while charging.
     */
    fun wakeLockWanted(
        wanted: Boolean, running: Boolean, unattended: Boolean, charging: Boolean,
        hardPaused: Boolean, startupFailed: Boolean,
    ): Boolean = wanted && running && !hardPaused && !startupFailed && (unattended || charging)
}

/** The partial wake lock as the keeper uses it (PowerManager.WakeLock in the app, a fake in tests). */
internal interface WakeLockHandle {
    fun acquire(timeoutMs: Long)
    fun release()
    val isHeld: Boolean
}

/**
 * One non-reference-counted partial wake lock: acquired with a bounded
 * timeout, renewed while eligible, released as soon as it is not, and the
 * holding time counted. All calls come from the service's single queue thread.
 */
internal class WakeLockKeeper(private val lock: WakeLockHandle) {
    enum class Change { ACQUIRED, RENEWED, RELEASED }

    private var heldSince = -1L
    private var lastRenew = -1L
    private var totalMs = 0L

    val held: Boolean get() = heldSince >= 0

    /** Applies the decision at [nowMs] (elapsed realtime); returns what changed, or null. */
    fun apply(want: Boolean, nowMs: Long): Change? {
        if (!want) {
            if (heldSince < 0) return null
            totalMs += (nowMs - heldSince).coerceAtLeast(0)
            heldSince = -1
            lastRenew = -1
            if (lock.isHeld) runCatching { lock.release() }
            return Change.RELEASED
        }
        if (heldSince < 0) {
            lock.acquire(PowerPolicy.WAKE_LOCK_TIMEOUT_MS)
            heldSince = nowMs
            lastRenew = nowMs
            return Change.ACQUIRED
        }
        // The timeout ran out (a long gap of this thread) or renewal is due.
        if (!lock.isHeld || nowMs - lastRenew >= PowerPolicy.WAKE_LOCK_RENEW_MS) {
            lock.acquire(PowerPolicy.WAKE_LOCK_TIMEOUT_MS)
            lastRenew = nowMs
            return Change.RENEWED
        }
        return null
    }

    /** The total holding time since the service started, the current hold included. */
    fun heldMs(nowMs: Long): Long = totalMs + if (heldSince >= 0) (nowMs - heldSince).coerceAtLeast(0) else 0
}

internal object BatteryExemption {
    const val PLAY_STORE = "com.android.vending"

    /**
     * Whether the battery settings action sends the direct exemption request
     * (ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS). The documented
     * core-function exception covers Minion's own signed distribution (a
     * remote-management agent that must keep its Hub connection); a copy
     * installed from Google Play is held to that store's policy and opens the
     * standard battery optimization settings instead.
     */
    fun directRequest(installer: String?): Boolean = installer != PLAY_STORE

    /** Whether the action is offered at all: only while not exempt. Never a prerequisite, never a reminder. */
    fun offer(exempt: Boolean?): Boolean = exempt == false
}

/**
 * The stale-link watchdog (AND-07): a running Worker whose report says
 * connected but has not heard the Hub for too long gets the same debounced
 * reconnect/probe as a network change. A fresh link is never touched.
 */
internal class StaleLinkWatchdog(private val minGapMillis: Long = 60_000) {
    private var last = Long.MIN_VALUE

    fun shouldNudge(nowMillis: Long, state: String, verified: Boolean?, heardAgeSeconds: Long?): Boolean {
        val stale = state == "connected" && when {
            verified != null -> !verified
            heardAgeSeconds != null -> heardAgeSeconds > WorkerStatusLine.FRESH_SECONDS
            else -> false
        }
        if (!stale) return false
        if (last != Long.MIN_VALUE && nowMillis - last < minGapMillis) return false
        last = nowMillis
        return true
    }
}

/**
 * Bounded backoff of a startup Android refused or a status read that failed
 * right after a boot (AND-28): the next permitted opportunity is retried, never
 * forever and never with an exact alarm.
 */
internal object StartupRetry {
    /** Status reads of an automatic start: 5 s doubling to 60 s, this many tries. */
    const val REPORT_TRIES = 15
    const val MAX_ATTEMPTS = 8

    fun reportDelaySeconds(attempt: Int): Long = minOf(5L shl attempt.coerceIn(0, 4), 60L)

    /** A refused start: 1 min doubling to 30 min; null when the attempts are used up. */
    fun rejectedDelayMs(attempt: Int): Long? =
        if (attempt >= MAX_ATTEMPTS) null else minOf(60_000L shl attempt.coerceIn(0, 5), 30 * 60_000L)
}
