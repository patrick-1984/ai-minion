package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

// AND-18, AND-20, AND-21: effective capabilities from real facts, eligibility apart from outcomes, notification facts.
class InstallCapabilitiesTest {
    private fun facts(
        api: Int = 34, source: Boolean? = true, update: Boolean? = true, signed: Boolean = true,
        policy: UpdatePolicy = UpdatePolicy.AUTOMATIC, installer: String? = null, owner: String? = null,
        target: Int? = 35, incoming: Int? = null,
    ) = InstallFacts(api, source, update, signed, policy, installer, owner, "cc.nasz.minion", target, incoming)

    @Test fun grantedSourceOnAModernDevice() {
        val caps = InstallCapabilities.all(facts())
        assertEquals(InstallCapabilities.USER_ACTION, caps["new_app"]!!.state)
        assertEquals(InstallCapabilities.CONDITIONAL, caps["existing_app"]!!.state)
        // D15: unknown until the verified candidate supplies its own target.
        assertEquals(InstallCapabilities.UNKNOWN, caps["self_update"]!!.state)
        assertEquals(InstallCapabilities.SILENT, InstallCapabilities.all(facts(incoming = 35))["self_update"]!!.state)
        assertFalse(InstallCapabilities.offerSourceAction(facts()))
    }

    // Denied or revoked: never a veto; Android shows its own source setting, and the screen offers the settings action.
    @Test fun deniedOrRevokedSourcePermission() {
        val f = facts(source = false)
        for ((name, c) in InstallCapabilities.all(f)) {
            assertEquals(name, InstallCapabilities.USER_ACTION, c.state)
            assertEquals(name, "source_permission_missing", c.reason)
            assertEquals(name, InstallCapabilities.LAYER_SETTINGS, c.layer)
            assertTrue(name, c.nextAction.contains("Install unknown apps"))
        }
        assertTrue(InstallCapabilities.offerSourceAction(f))
    }

    // The settings action does not depend on the update policy or the signing.
    @Test fun sourceActionIndependentOfPolicyAndSigning() {
        assertTrue(InstallCapabilities.offerSourceAction(facts(source = false, policy = UpdatePolicy.OFF)))
        assertTrue(InstallCapabilities.offerSourceAction(facts(source = false, signed = false)))
        // Updates Off blocks only the self-update; installs of other apps stay what Android allows.
        val off = InstallCapabilities.all(facts(policy = UpdatePolicy.OFF))
        assertEquals(InstallCapabilities.BLOCKED, off["self_update"]!!.state)
        assertEquals("updates_off", off["self_update"]!!.reason)
        assertEquals(InstallCapabilities.LAYER_DEVICE, off["self_update"]!!.layer)
        assertEquals(InstallCapabilities.USER_ACTION, off["new_app"]!!.state)
        assertEquals(InstallCapabilities.CONDITIONAL, off["existing_app"]!!.state)
    }

    // A debug APK cannot self-update (signing), and still installs other apps.
    @Test fun debugBuild() {
        val caps = InstallCapabilities.all(facts(signed = false))
        assertEquals(InstallCapabilities.BLOCKED, caps["self_update"]!!.state)
        assertEquals(InstallCapabilities.LAYER_SIGNING, caps["self_update"]!!.layer)
        assertEquals(InstallCapabilities.USER_ACTION, caps["new_app"]!!.state)
    }

    // Cold boot: facts not read yet are unknown, never guessed silent.
    @Test fun coldBootUnknownFacts() {
        // Nothing read yet is unknown, never guessed silent.
        val caps = InstallCapabilities.all(facts(source = null, update = null, target = null))
        assertEquals(InstallCapabilities.UNKNOWN, caps["self_update"]!!.state)
        assertNull(InstallCapabilities.eligibility(facts(source = null, update = null, target = null)).silent)
    }

    // API 29-30: every install needs Android's confirmation; no Minion step.
    @Test fun android10And11() {
        for (api in listOf(29, 30)) {
            val caps = InstallCapabilities.all(facts(api = api, update = false))
            assertEquals(InstallCapabilities.USER_ACTION, caps["existing_app"]!!.state)
            assertEquals(InstallCapabilities.USER_ACTION, caps["self_update"]!!.state)
            assertEquals("android_version", caps["self_update"]!!.reason)
            assertEquals(false, InstallCapabilities.eligibility(facts(api = api)).silent)
        }
    }

    // AND-20: both sides of each floor, eligibility reported with self, owner, installer, permission and target.
    @Test fun eligibilityFloors() {
        for ((api, floor) in listOf(31 to 29, 32 to 29, 33 to 30, 34 to 31, 35 to 33, 36 to 34, 37 to 35)) {
            val at = InstallCapabilities.eligibility(facts(api = api, incoming = floor))
            assertEquals("api $api at floor", true, at.silent)
            assertEquals(floor, at.targetFloor)
            val below = InstallCapabilities.eligibility(facts(api = api, incoming = floor - 1))
            assertEquals("api $api below floor", false, below.silent)
            assertEquals("incoming_target_below_floor", below.reason)
        }
        val later = InstallCapabilities.eligibility(facts(api = 38, incoming = 40))
        assertNull(later.silent)
        assertEquals("android_release_unverified", later.reason)
        val e = InstallCapabilities.eligibility(facts(installer = "com.android.packageinstaller", owner = "cc.nasz.minion", incoming = 35))
        assertTrue(e.self)
        assertEquals("com.android.packageinstaller", e.installer)
        assertEquals("cc.nasz.minion", e.updateOwner)
        assertEquals(true, e.permission)
        assertEquals(35, e.incomingTarget)
        // A manually installed build (another installer of record) still qualifies: an app updating itself.
        assertEquals(true, InstallCapabilities.eligibility(facts(installer = "com.google.android.packageinstaller", incoming = 35)).silent)
        // D15: the installed target never stands in for the incoming one; both are reported apart.
        val unknown = InstallCapabilities.eligibility(facts(api = 36, target = 35, incoming = null))
        assertNull(unknown.silent)
        assertNull(unknown.incomingTarget)
        assertEquals(35, unknown.installedTarget)
        assertEquals("incoming_target_unknown", unknown.reason)
        assertEquals(false, InstallCapabilities.eligibility(facts(update = false)).silent)
        // The source-permission restriction stays on silent eligibility.
        assertEquals(false, InstallCapabilities.eligibility(facts(source = false, incoming = 35)).silent)
    }

    // AND-21: denial, a muted channel, a regrant and a TV.
    @Test fun notificationDelivery() {
        assertTrue(NotificationFacts(permission = true, channelEnabled = true).deliverable)
        assertTrue(NotificationFacts(permission = true, channelEnabled = null).deliverable)
        assertFalse(NotificationFacts(permission = false, channelEnabled = true).deliverable)
        assertFalse(NotificationFacts(permission = true, channelEnabled = false).deliverable)
        assertFalse(NotificationFacts(permission = null, channelEnabled = true).deliverable)
        assertFalse(NotificationFacts(permission = true, channelEnabled = true, television = true).deliverable)
    }
}
