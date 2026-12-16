package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// AND-03: the outcomes stay apart; a bare abort is never a human refusal.
class InstallOutcomeTest {
    @Test fun outcomes() {
        assertEquals(InstallOutcome.INSTALLED, InstallOutcome.of(0, "", "", false).kind)
        assertEquals(InstallOutcome.ABORTED, InstallOutcome.of(3, "", "", false).kind)
        assertEquals(InstallOutcome.ABORTED, InstallOutcome.of(3, "Session was abandoned", "", false).kind)
        assertEquals(InstallOutcome.DECLINED, InstallOutcome.of(3, "User rejected permissions", "", false).kind)
        assertEquals(InstallOutcome.CANCELLED, InstallOutcome.of(3, "User rejected permissions", "", true).kind)
        val blocked = InstallOutcome.of(2, "verifier rejected", "com.android.vending", false)
        assertEquals(InstallOutcome.OS_BLOCKED, blocked.kind)
        assertTrue(blocked.reason.contains("com.android.vending") && blocked.reason.contains("verifier rejected"))
        assertEquals(InstallOutcome.INCOMPATIBLE, InstallOutcome.of(7, "", "", false).kind)
        assertEquals("android_storage", InstallOutcome.of(6, "", "", false).code)
        assertEquals("android_conflict", InstallOutcome.of(5, "", "org.example", false).code)
        assertEquals("android_status_99", InstallOutcome.of(99, "", "", false).code)
    }
}
