package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class JoinDefaultsTest {
    @Test
    fun joiningReportsUsageAndSharesAllSessions() {
        assertTrue(JoinDefaults.ACCEPT_USAGE)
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
        assertTrue(JoinDefaults.SHARING.contains("Share terminal sessions with the Hub"))
        assertTrue(JoinDefaults.SHARING.contains("main screen"))
    }
}
