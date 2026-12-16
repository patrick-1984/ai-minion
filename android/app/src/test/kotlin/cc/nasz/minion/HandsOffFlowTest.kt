package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// Make this device hands-off (DESIGN-15 item 1, Astra review): one step at a time from facts; an older Hub or
// controller is handled before anything changes on the device; users and owners are named before anybody signs out;
// a device owner already set goes straight to the enrollment; ready only when the Hub confirmed.
class HandsOffFlowTest {
    private val now = 1_000_000L
    private val code = HandsOffFlow.Code("ok", "", "code-1", "cm9vdA==", now + 60_000, "controller.apk", "")
    private val clean = HandsOffFlow.Check(true, "", false, "", false, 1, emptyList())
    private fun facts(
        code: HandsOffFlow.Code? = this.code, installed: Boolean = true, supports: Boolean = true, owner: Boolean = false,
        ready: Boolean = false, paired: Boolean = true, check: HandsOffFlow.Check? = clean, started: Boolean = true,
    ) = HandsOffFlow.Facts(code, installed, supports, owner, ready, paired, check, now, setupStarted = started)

    private fun step(f: HandsOffFlow.Facts) = HandsOffFlow.step(f).step

    @Test fun managedSetupRequiresAnExplicitStartOnEveryNewScreen() {
        assertEquals(HandsOffFlow.Step.INTRO, step(facts(code = null, installed = false, started = false)))
        // A pending Hub answer or a previous pairing still cannot restart setup after the person leaves it.
        assertEquals(HandsOffFlow.Step.INTRO, step(facts(paired = false, started = false)))
        assertEquals(HandsOffFlow.Step.INTRO, step(facts(owner = true, started = false)))
        assertEquals(HandsOffFlow.Step.READY, step(facts(ready = true, started = false)))
        assertEquals(HandsOffFlow.Step.DEVICE_CONTROL, step(facts(paired = false)))
    }

    @Test fun theStepsInOrder() {
        assertEquals(HandsOffFlow.Step.HUB_CODE, step(facts(code = null)))
        assertEquals(HandsOffFlow.Step.HUB_CODE, step(facts(code = code.copy(expiresAtMs = now - 1))))
        assertEquals(HandsOffFlow.Step.CONTROLLER, step(facts(installed = false)))
        // A v0.35.5 controller (no hands-off transactions) is updated first, not skipped.
        assertEquals(HandsOffFlow.Step.CONTROLLER, step(facts(supports = false)))
        assertEquals(HandsOffFlow.Step.DEVICE_CONTROL, step(facts(paired = false)))
        assertEquals(HandsOffFlow.Step.CHECK, step(facts(check = null)))
        assertEquals(HandsOffFlow.Step.ACCOUNTS, step(facts(check = clean.copy(accounts = listOf("com.xiaomi" to "1")))))
        assertEquals(HandsOffFlow.Step.OWNER, step(facts()))
        assertEquals(HandsOffFlow.Step.ENROLL, step(facts(owner = true, paired = false, check = null)))
        assertEquals(HandsOffFlow.Step.ENROLL, step(facts(check = clean.copy(alreadyOwner = true))))
        assertEquals(HandsOffFlow.Step.READY, step(facts(ready = true, code = null)))
    }

    @Test fun anOlderHubOrABlockerStopsBeforeAnythingChanges() {
        val older = HandsOffFlow.step(facts(code = code.copy(result = "unsupported", reason = "update the Hub")))
        assertEquals(HandsOffFlow.Step.BLOCKED, older.step)
        assertEquals("update the Hub", older.reason)
        val users = HandsOffFlow.step(facts(check = clean.copy(users = 2, accounts = listOf("com.google" to "x"))))
        assertEquals(HandsOffFlow.Step.BLOCKED, users.step)
        assertTrue(users.reason.contains("one user"))
        assertEquals(HandsOffFlow.Step.BLOCKED, step(facts(check = clean.copy(otherOwner = "org.example.mdm"))))
        assertEquals(HandsOffFlow.Step.BLOCKED, step(facts(check = clean.copy(profileOwner = true))))
    }

    @Test fun answersAreRead() {
        val c = HandsOffFlow.code("""{"schema":1,"request_id":"r1","result":"ok","binding":"b","hub_root":"cm9vdA==","expires_at_ms":5,"apk":"controller.apk"}""", "r1")
        assertEquals("b", c!!.binding)
        assertEquals(null, HandsOffFlow.code("""{"request_id":"r0","result":"ok"}""", "r1"))
        val k = HandsOffFlow.check("""{"ok":true,"users":1,"accounts":[{"type":"com.xiaomi","name":"123"}]}""")!!
        assertEquals(listOf("com.xiaomi" to "123"), k.accounts)
        assertTrue(HandsOffFlow.supportsHandsOff("""{"handsoff":1}"""))
        assertFalse(HandsOffFlow.supportsHandsOff("""{"device_owner":false}"""))
        assertTrue(HandsOffFlow.paired("""{"device_control":{"paired":true}}"""))
        assertTrue(HandsOffFlow.paired("""{"device_control":{"paired":false,"state":"READY"}}"""))
        assertFalse(HandsOffFlow.paired(null))
        assertEquals("Mi account: 123", HandsOffFlow.accountLabel("com.xiaomi", "123"))
    }
}
