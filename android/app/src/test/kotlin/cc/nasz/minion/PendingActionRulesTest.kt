package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

// AND-05 ordinary path, AND-21: launch once when resumed and unlocked, one notification per action, exact taps.
class PendingActionRulesTest {
    private val a = PendingActionInfo("app:j1:7", "Confirm A", "a".repeat(32), since = 10)
    private val b = PendingActionInfo("update:r1:9", "Confirm B", "b".repeat(32), since = 20)

    @Test fun resumedLaunchesTheOldestOnceWhenUnlocked() {
        assertEquals(a, PendingActionRules.onResume(listOf(b, a), unlocked = true))
        assertNull(PendingActionRules.onResume(listOf(b, a), unlocked = false))
        // A launched (consumed) action is never launched again; the next one follows.
        assertEquals(b, PendingActionRules.onResume(listOf(b, a.copy(launched = true)), unlocked = true))
        assertNull(PendingActionRules.onResume(listOf(a.copy(launched = true), b.copy(launched = true)), unlocked = true))
    }

    // The exported launcher accepts only the exact token of a live, unconsumed action; nothing else from its intent.
    @Test fun notificationTapsNameOneExactAction() {
        assertEquals(b, PendingActionRules.byToken(listOf(a, b), "b".repeat(32)))
        assertNull(PendingActionRules.byToken(listOf(a, b), "c".repeat(32)))
        assertNull(PendingActionRules.byToken(listOf(a, b), ""))
        assertNull(PendingActionRules.byToken(listOf(a, b), null))
        // A stale tap after the action was consumed or cleared does nothing.
        assertNull(PendingActionRules.byToken(listOf(a, b.copy(launched = true)), "b".repeat(32)))
        assertNull(PendingActionRules.byToken(listOf(a), "b".repeat(32)))
    }

    // Notifications denied or muted: nothing is marked delivered, the action stays pending (app and Hub) and is
    // posted after a regrant; a delivered one is not posted twice.
    @Test fun notifyOnlyWhenDeliverableAndNotYetDelivered() {
        assertTrue(PendingActionRules.shouldNotify(a, deliverable = true))
        assertFalse(PendingActionRules.shouldNotify(a, deliverable = false))
        assertFalse(PendingActionRules.shouldNotify(a.copy(notified = true), deliverable = true))
        assertFalse(PendingActionRules.shouldNotify(a.copy(launched = true), deliverable = true))
    }

    // D11: a notification tap launches only its own action; a stale or consumed token launches nothing (never
    // another job's confirmation); an ordinary resume launches the oldest.
    @Test fun resumeWithAndWithoutAToken() {
        assertEquals(b, PendingActionRules.toLaunch(listOf(a, b), "b".repeat(32), unlocked = true))
        assertNull(PendingActionRules.toLaunch(listOf(a, b), "c".repeat(32), unlocked = true))
        assertNull(PendingActionRules.toLaunch(listOf(a, b.copy(launched = true)), "b".repeat(32), unlocked = true))
        assertEquals(a, PendingActionRules.toLaunch(listOf(b, a), null, unlocked = true))
        assertEquals(a, PendingActionRules.toLaunch(listOf(b, a), "", unlocked = true))
        assertNull(PendingActionRules.toLaunch(listOf(a, b), "b".repeat(32), unlocked = false))
    }

    // One notification per job: distinct ids, never the Worker's own.
    @Test fun notificationIdsPerAction() {
        assertNotEquals(PendingActionRules.notificationId(a.key), PendingActionRules.notificationId(b.key))
        assertTrue(PendingActionRules.notificationId(a.key) >= 1000)
        assertEquals(PendingActionRules.notificationId(a.key), PendingActionRules.notificationId("app:j1:7"))
    }
}
