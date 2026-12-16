package cc.nasz.minion

import cc.nasz.minion.JoinEligibility.Join
import org.junit.Assert.assertEquals
import org.junit.Test

class JoinEligibilityTest {
    private fun of(
        busy: Boolean = false, hubBlank: Boolean = false, reported: Boolean = true, wanted: Boolean = true,
        paired: Boolean = false, registration: Registration? = null, saved: Boolean = false,
    ) = JoinEligibility.of(busy, hubBlank, reported, wanted, paired, registration, saved)

    @Test
    fun endedUnpairedRegistrationsAreReplacedWhileTheWorkerRuns() {
        for (state in listOf(Registration.REJECTED, Registration.EXPIRED, Registration.STOPPED)) {
            assertEquals(state, Join.REPLACE, of(registration = Registration(state = state)))
            // Also with a saved resume record (a stopped request) and the Worker wanted.
            assertEquals(state, Join.REPLACE, of(registration = Registration(state = state), saved = true))
        }
    }

    @Test
    fun activeRequestsAndEnrollmentsArePreserved() {
        assertEquals(Join.NONE, of(registration = Registration(state = Registration.AWAITING_LOGIN)))
        assertEquals(Join.NONE, of(registration = Registration(state = Registration.AWAITING_APPROVAL), saved = true))
        assertEquals(Join.NONE, of(paired = true, registration = Registration(state = Registration.REJECTED)))
        assertEquals(Join.NONE, of(wanted = false, saved = true))
        assertEquals(Join.NONE, of(busy = true, hubBlank = true))
    }

    @Test
    fun firstJoins() {
        assertEquals(Join.NEW, of(hubBlank = true, reported = false))
        assertEquals(Join.NEW, of(wanted = false))
        assertEquals(Join.NONE, of(wanted = true))
        assertEquals(Join.NONE, of(wanted = false, reported = false))
    }
}
