package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PowerPolicyTest {
    private class FakeLock : WakeLockHandle {
        var acquires = 0
        var releases = 0
        var held = false
        var lastTimeout = 0L
        override fun acquire(timeoutMs: Long) { acquires++; held = true; lastTimeout = timeoutMs }
        override fun release() { check(held) { "release of a lock that is not held" }; releases++; held = false }
        override val isHeld: Boolean get() = held
    }

    @Test
    fun wakeLockOnlyForTheEligibleService() {
        // Unattended: on battery and on charger.
        assertTrue(PowerPolicy.wakeLockWanted(true, true, unattended = true, charging = false, hardPaused = false, startupFailed = false))
        assertTrue(PowerPolicy.wakeLockWanted(true, true, unattended = true, charging = true, hardPaused = false, startupFailed = false))
        // Ordinary service: only while charging.
        assertTrue(PowerPolicy.wakeLockWanted(true, true, unattended = false, charging = true, hardPaused = false, startupFailed = false))
        assertFalse(PowerPolicy.wakeLockWanted(true, true, unattended = false, charging = false, hardPaused = false, startupFailed = false))
        // Released on Stop, setup, hard pause and failed startup.
        assertFalse(PowerPolicy.wakeLockWanted(false, true, unattended = true, charging = true, hardPaused = false, startupFailed = false))
        assertFalse(PowerPolicy.wakeLockWanted(true, false, unattended = true, charging = true, hardPaused = false, startupFailed = false))
        assertFalse(PowerPolicy.wakeLockWanted(true, true, unattended = true, charging = true, hardPaused = true, startupFailed = false))
        assertFalse(PowerPolicy.wakeLockWanted(true, true, unattended = true, charging = true, hardPaused = false, startupFailed = true))
    }

    // Balanced under repeated starts, renewals, charging changes and stop: one bounded lock, never a double release.
    @Test
    fun keeperAcquiresRenewsAndReleasesBalanced() {
        val lock = FakeLock()
        val keeper = WakeLockKeeper(lock)
        assertEquals(WakeLockKeeper.Change.ACQUIRED, keeper.apply(true, 0))
        assertEquals(PowerPolicy.WAKE_LOCK_TIMEOUT_MS, lock.lastTimeout)
        assertNull(keeper.apply(true, 1_000)) // repeated start: nothing new
        assertEquals(WakeLockKeeper.Change.RENEWED, keeper.apply(true, PowerPolicy.WAKE_LOCK_RENEW_MS))
        assertEquals(WakeLockKeeper.Change.RELEASED, keeper.apply(false, PowerPolicy.WAKE_LOCK_RENEW_MS + 1_000))
        assertNull(keeper.apply(false, PowerPolicy.WAKE_LOCK_RENEW_MS + 2_000)) // repeated stop
        assertEquals(1, lock.releases)
        assertFalse(lock.held)
        assertEquals(PowerPolicy.WAKE_LOCK_RENEW_MS + 1_000, keeper.heldMs(PowerPolicy.WAKE_LOCK_RENEW_MS + 5_000))
        // A charging change acquires again; the total keeps counting.
        assertEquals(WakeLockKeeper.Change.ACQUIRED, keeper.apply(true, 1_000_000))
        assertEquals(PowerPolicy.WAKE_LOCK_RENEW_MS + 1_000 + 500, keeper.heldMs(1_000_500))
        assertTrue(lock.held)
    }

    // A lock whose timeout ran out (the thread did not run) is acquired again, and released only when held.
    @Test
    fun keeperRecoversAnExpiredLock() {
        val lock = FakeLock()
        val keeper = WakeLockKeeper(lock)
        keeper.apply(true, 0)
        lock.held = false // the timeout ended it
        assertEquals(WakeLockKeeper.Change.RENEWED, keeper.apply(true, 10))
        lock.held = false
        assertEquals(WakeLockKeeper.Change.RELEASED, keeper.apply(false, 20))
        assertEquals(0, lock.releases)
    }

    @Test
    fun batteryActionOnlyWhileNotExemptAndDirectOnlyOutsideThePlayStore() {
        assertTrue(BatteryExemption.offer(false))
        assertFalse(BatteryExemption.offer(true))
        assertFalse(BatteryExemption.offer(null))
        assertTrue(BatteryExemption.directRequest(null))
        assertTrue(BatteryExemption.directRequest("com.google.android.packageinstaller"))
        assertFalse(BatteryExemption.directRequest(BatteryExemption.PLAY_STORE))
    }

    @Test
    fun staleLinkWatchdogNudgesOnlyAStaleLinkAndIsDebounced() {
        val w = StaleLinkWatchdog(minGapMillis = 60_000)
        assertFalse(w.shouldNudge(0, "connected", verified = true, heardAgeSeconds = 400))
        assertFalse(w.shouldNudge(0, "connected", verified = null, heardAgeSeconds = 10))
        assertFalse(w.shouldNudge(0, "backoff", verified = false, heardAgeSeconds = null))
        assertTrue(w.shouldNudge(0, "connected", verified = false, heardAgeSeconds = null))
        assertFalse(w.shouldNudge(30_000, "connected", verified = false, heardAgeSeconds = null))
        assertTrue(w.shouldNudge(61_000, "connected", verified = null, heardAgeSeconds = 120))
    }

    @Test
    fun startupRetryIsBounded() {
        assertEquals(5, StartupRetry.reportDelaySeconds(0))
        assertEquals(10, StartupRetry.reportDelaySeconds(1))
        assertEquals(60, StartupRetry.reportDelaySeconds(10))
        assertEquals(60_000L, StartupRetry.rejectedDelayMs(0))
        assertEquals(120_000L, StartupRetry.rejectedDelayMs(1))
        assertEquals(30 * 60_000L, StartupRetry.rejectedDelayMs(StartupRetry.MAX_ATTEMPTS - 1))
        assertNull(StartupRetry.rejectedDelayMs(StartupRetry.MAX_ATTEMPTS))
    }
}
