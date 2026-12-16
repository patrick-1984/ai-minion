package cc.nasz.minion.controller

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

// Make this device hands-off (DESIGN-15 item 1): the controller reads Android's own answers before anybody signs
// out, recognizes dpm's success, gives one plain hint for its known refusals, and accepts the Hub's enrollment
// confirmation (op enrolled) only in its exact shape.
class HandsOffTest {
    private val accounts = """
        User UserInfo{0:Owner:c13}:
          Accounts: 3
            Account {name=someone@example.org, type=com.google}
            Account {name=12345678, type=com.xiaomi}
            Account {name=someone@example.org, type=com.google}
    """.trimIndent() + "\n"

    @Test fun accountsUsersAndOwnersAreRead() {
        val c = HandsOffRules.check(accounts, "Users:\n\tUserInfo{0:Owner:c13} running\n", "Device policy\n", "cc.nasz.minion.controller")
        assertEquals(listOf("com.google" to "someone@example.org", "com.xiaomi" to "12345678"), c.accounts)
        assertEquals(1, c.users)
        assertEquals("", c.otherOwner)
        assertFalse(c.profileOwner)
        assertFalse(c.alreadyOwner)

        val two = HandsOffRules.check("", "Users:\n\tUserInfo{0:Owner:c13} running\n\tUserInfo{10:Work profile:1030} running\n",
            "Device Owner: \n  admin=ComponentInfo{org.example.mdm/org.example.mdm.Admin}\n  name=\nProfile Owner (User 10): \n", "cc.nasz.minion.controller")
        assertEquals(0, two.accounts.size)
        assertEquals(2, two.users)
        assertEquals("org.example.mdm", two.otherOwner)
        assertTrue(two.profileOwner)

        val own = HandsOffRules.check("", "UserInfo{0:Owner:c13}", "Device Owner: \n  admin=ComponentInfo{cc.nasz.minion.controller/cc.nasz.minion.controller.AdminReceiver}\n",
            "cc.nasz.minion.controller")
        assertTrue(own.alreadyOwner)
        assertEquals("", own.otherOwner)
    }

    @Test fun dpmAnswersAreRecognized() {
        assertTrue(HandsOffRules.ownerSet("Success: Device owner set to package ComponentInfo{cc.nasz.minion.controller/cc.nasz.minion.controller.AdminReceiver}\nActive admin set to component"))
        assertFalse(HandsOffRules.ownerSet("java.lang.IllegalStateException: Not allowed to set the device owner because there are already some accounts on the device"))
        assertTrue(HandsOffRules.ownerHint("Not allowed to set the device owner because there are already some accounts on the device").contains("sign out"))
        assertTrue(HandsOffRules.ownerHint("Not allowed to set the device owner because there are already several users on the device").contains("one user"))
        assertTrue(HandsOffRules.ownerHint("java.lang.SecurityException: Neither user 2000 nor current process has android.permission.MANAGE_DEVICE_ADMINS").contains("USB debugging (Security settings)"))
        assertEquals("", HandsOffRules.ownerHint("something else"))
        assertEquals("dpm set-device-owner cc.nasz.minion.controller/.AdminReceiver", HandsOffRules.CMD_OWNER)
    }

    @Test fun theEnrollmentConfirmationHasItsExactShape() {
        val key = "9c3c94d82b1788690613da5448b6f82f8506f6b0230b3fa268c2d5758dadbbcf"
        val ok = """{"v":1,"op":"enrolled","worker_id":"0190d2a6-7b1e-7c3d-9a00-000000000001","binding":"0190d2a6-7b1e-7c3d-9a00-0000000000b1",""" +
            """"key_id":"$key","id":"0190d2a6-7b1e-7c3d-9a00-0000000000b1","package":"","issued_at_ms":1797000000000,"ttl_ms":300000}"""
        val p = Authorization.decode(ok)
        assertNotNull(p)
        assertEquals(Authorization.OP_ENROLLED, p!!.op)
        assertNull(Authorization.decode(ok.replace(""""package":""""", """"package":"org.example.x"""")))
        assertNull(Authorization.decode(ok.replace("\"enrolled\"", "\"enrolled_now\"")))
    }
}
