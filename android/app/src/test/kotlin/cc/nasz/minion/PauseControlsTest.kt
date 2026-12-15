package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PauseControlsTest {
    @Test
    fun separateCommandsFollowTheReportedMode() {
        val none = PauseControls.buttons(PauseControls.NONE, wanted = true, busy = false, transition = false, unattended = false)
        assertTrue(none.pauseWork && none.disconnect && none.stop)
        assertFalse(none.resumeWork || none.resumeConnection)
        val work = PauseControls.buttons(PauseControls.WORK, wanted = true, busy = false, transition = false, unattended = false)
        assertTrue(work.resumeWork)
        assertFalse(work.pauseWork || work.disconnect || work.resumeConnection)
        val hard = PauseControls.buttons(PauseControls.HARD, wanted = true, busy = false, transition = false, unattended = false)
        assertTrue(hard.resumeConnection)
        assertFalse(hard.pauseWork || hard.resumeWork || hard.disconnect)
    }

    // Unattended removes Pause from the primary screen; Resume stays so that a paused Worker can be resumed.
    @Test
    fun unattendedHasNoPauseButKeepsResume() {
        val none = PauseControls.buttons(PauseControls.NONE, wanted = true, busy = false, transition = false, unattended = true)
        assertFalse(none.pauseWork || none.disconnect)
        assertTrue(PauseControls.buttons(PauseControls.WORK, true, false, false, unattended = true).resumeWork)
        assertTrue(PauseControls.buttons(PauseControls.HARD, true, false, false, unattended = true).resumeConnection)
    }

    @Test
    fun everyControlWaitsDuringATransitionAndNothingShowsWhenStopped() {
        assertFalse(PauseControls.buttons(PauseControls.NONE, true, false, transition = true, unattended = false).enabled)
        val stopped = PauseControls.buttons(PauseControls.HARD, wanted = false, busy = false, transition = false, unattended = false)
        assertFalse(stopped.pauseWork || stopped.resumeWork || stopped.disconnect || stopped.resumeConnection || stopped.stop)
    }

    @Test
    fun modeFromTheReportWithLegacyFallback() {
        assertEquals(PauseControls.WORK, PauseControls.mode("work", legacyPaused = false))
        assertEquals(PauseControls.HARD, PauseControls.mode(null, legacyPaused = true))
        assertEquals(PauseControls.NONE, PauseControls.mode(null, legacyPaused = false))
        assertEquals(PauseControls.HARD, PauseControls.mode("bogus", legacyPaused = true))
    }

    // The legacy hard pause: the app waits longer than the Worker's settle period and its own CLI wait.
    @Test
    fun hardPauseDeadlineIsLongerThanTheSettlePeriod() {
        assertTrue(PauseControls.HARD_PAUSE_TIMEOUT_SECONDS > PauseControls.WORKER_CLI_WAIT_SECONDS)
        assertTrue(PauseControls.HARD_PAUSE_TIMEOUT_SECONDS > PauseControls.WORKER_SETTLE_SECONDS)
    }

    @Test
    fun corruptMarkerIsExplainedWithItsRecovery() {
        val text = PauseControls.explanation(PauseControls.HARD, "corrupt", unattended = false)
        assertTrue(text, text.contains("corrupt") && text.contains("Resume"))
        assertEquals("", PauseControls.explanation(PauseControls.NONE, "", unattended = false))
        assertTrue(PauseControls.explanation(PauseControls.HARD, "", false).contains("Resume connection"))
    }
}
