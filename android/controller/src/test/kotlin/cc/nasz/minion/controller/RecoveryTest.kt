package cc.nasz.minion.controller

import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

// Codex verdict 5 finding 7: a vanished session proves an install only when the version was not there before; stored
// callbacks are read back in order for the cold start.
class RecoveryTest {
    @get:Rule val tmp = TemporaryFolder()

    @Test fun workerUpdateProofNeedsEarlierInstalledVersionAndAuthorizedBytes() {
        val digest = "a".repeat(64)
        fun outcome(before: Long, version: Long? = 3, installed: String? = digest) =
            Recovery.outcome(before, version, 3, "b".repeat(64), installed, digest, workerUpdate = true)

        assertEquals("installed", outcome(2))
        assertEquals("interrupted", outcome(0))
        assertEquals("interrupted", outcome(3))
        assertEquals("interrupted", outcome(2, version = 4))
        assertEquals("interrupted", outcome(2, installed = null))
        assertEquals("interrupted", outcome(2, installed = "b".repeat(64)))
    }

    @Test fun inference() {
        // Re-check B new 2: a changed version proves nothing without the authorized bytes.
        assertEquals("interrupted", Recovery.outcome(installedBefore = 1, installedNow = 2, wanted = 2))
        assertEquals("installed", Recovery.outcome(installedBefore = 0, installedNow = 2, wanted = 2, shaNow = "s", wantedSha = "s"))
        // A same-version reinstall: the version was there already.
        assertEquals("interrupted", Recovery.outcome(installedBefore = 2, installedNow = 2, wanted = 2))
        assertEquals("interrupted", Recovery.outcome(installedBefore = 1, installedNow = 1, wanted = 2))
        assertEquals("interrupted", Recovery.outcome(installedBefore = 0, installedNow = null, wanted = 2))
    }

    @Test fun inboxKeepsCallbacks() {
        val inbox = CallbackInbox(tmp.newFolder("callbacks"))
        val f = inbox.persist(CallbackInbox.Callback("job-1", 1, 7, -1, "failed"))
        inbox.persist(CallbackInbox.Callback("job-2", 1, 8, 0, ""))
        val got = inbox.pending()
        assertEquals(listOf("job-1", "job-2"), got.map { it.second.tag })
        assertEquals(-1, got[0].second.status)
        f.delete()
        assertEquals(1, inbox.pending().size)
    }

    @Test fun interruptedIsFinal() {
        assertEquals(true, ControllerJob("j", 1, "interrupted").final)
    }
}

// Codex verdict 5 finding 3: an unfinished setup is tried again by itself, with a growing pause.
class SetupRulesTest {
    @Test fun retryDelay() {
        assertEquals(60_000L, SetupRules.retryDelayMs(0))
        assertEquals(120_000L, SetupRules.retryDelayMs(1))
        assertEquals(30 * 60_000L, SetupRules.retryDelayMs(10))
    }
}
