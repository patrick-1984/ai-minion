package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.assertFalse
import org.junit.Test

class JoinDefaultsTest {
    @Test
    fun joiningUsesBaselineReportingAndSharesAllSessions() {
        assertFalse(JoinDefaults.EXPLICIT_USAGE_ACCEPTANCE)
        assertTrue(JoinDefaults.NOTICE.contains("reports usage"))
        assertEquals("all", JoinDefaults.SHARE)
    }

    @Test
    fun noticeExplainsUsageSharingAndWhereToChangeSharing() {
        assertEquals(
            "This device reports usage and shares its sessions with your Hub; change sharing later on the main screen.",
            JoinDefaults.NOTICE,
        )
    }

    @Test
    fun detailsExplainSessionSharingAndWhereToTurnItOff() {
        assertTrue(JoinDefaults.SHARING.contains("terminal sessions"))
        assertTrue(JoinDefaults.SHARING.contains("Change sharing"))
        assertTrue(JoinDefaults.SHARING.contains("main screen"))
    }
}
