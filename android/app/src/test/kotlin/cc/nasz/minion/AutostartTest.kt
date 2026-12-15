package cc.nasz.minion

import cc.nasz.minion.Autostart.Trigger.APP_OPENED
import cc.nasz.minion.Autostart.Trigger.BOOT
import cc.nasz.minion.Autostart.Trigger.PACKAGE_REPLACED
import cc.nasz.minion.Autostart.Trigger.RETRY
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AutostartTest {
    @Test
    fun enabledByDefaultAndExplicitChoiceKept() {
        assertTrue(Autostart.enabled(null)) // fresh install, or never answered
        assertTrue(Autostart.enabled(true))
        assertFalse(Autostart.enabled(false)) // an earlier "No" stays
    }

    @Test
    fun bootStartsWheneverEnabled() {
        for (running in listOf(false, true)) for (stopped in listOf(false, true)) {
            assertTrue(Autostart.shouldStart(BOOT, enabled = true, running = running, stoppedByUser = stopped))
            assertFalse(Autostart.shouldStart(BOOT, enabled = false, running = running, stoppedByUser = stopped))
        }
    }

    @Test
    fun updateStartsWhenEnabledOrInterrupted() {
        // Enabled: also after Stop and when it was not running (A124).
        assertTrue(Autostart.shouldStart(PACKAGE_REPLACED, enabled = true, running = false, stoppedByUser = true))
        assertTrue(Autostart.shouldStart(PACKAGE_REPLACED, enabled = true, running = false, stoppedByUser = false))
        // Disabled but running: the update only interrupted it.
        assertTrue(Autostart.shouldStart(PACKAGE_REPLACED, enabled = false, running = true, stoppedByUser = false))
        // Disabled and stopped stays stopped.
        assertFalse(Autostart.shouldStart(PACKAGE_REPLACED, enabled = false, running = false, stoppedByUser = false))
        assertFalse(Autostart.shouldStart(PACKAGE_REPLACED, enabled = false, running = false, stoppedByUser = true))
    }

    @Test
    fun appOpenStartsOnlyEnabledStoppedWorkerNotStoppedByUser() {
        assertTrue(Autostart.shouldStart(APP_OPENED, enabled = true, running = false, stoppedByUser = false))
        assertFalse(Autostart.shouldStart(APP_OPENED, enabled = true, running = false, stoppedByUser = true))
        assertFalse(Autostart.shouldStart(APP_OPENED, enabled = true, running = true, stoppedByUser = false))
        assertFalse(Autostart.shouldStart(APP_OPENED, enabled = false, running = false, stoppedByUser = false))
    }

    @Test
    fun stateLines() {
        assertEquals("Running · starts automatically", Autostart.stateLine(running = true, enabled = true))
        assertEquals("Stopped · starts automatically after restart", Autostart.stateLine(running = false, enabled = true))
        assertEquals("Running · automatic start is off: it will not start after a restart (Enable turns it on)", Autostart.stateLine(running = true, enabled = false))
        assertEquals("Stopped · automatic start is off (Enable turns it on)", Autostart.stateLine(running = false, enabled = false))
    }

    @Test
    fun buttonLabelsSayWhatHappens() {
        assertTrue(Autostart.stopLabel(enabled = true).contains("starts again"))
        assertEquals("Stop Worker now", Autostart.stopLabel(enabled = false))
        assertTrue(Autostart.enableLabel(running = false).contains("start now"))
        assertFalse(Autostart.enableLabel(running = true).contains("now"))
    }

    // AND-28: a refused start comes back at the next permitted moment unless Stop was pressed since.
    @Test
    fun retryStartsUnlessStoppedByUser() {
        assertTrue(Autostart.shouldStart(RETRY, enabled = true, running = false, stoppedByUser = false))
        assertTrue(Autostart.shouldStart(RETRY, enabled = false, running = true, stoppedByUser = false))
        assertFalse(Autostart.shouldStart(RETRY, enabled = true, running = false, stoppedByUser = true))
        assertFalse(Autostart.shouldStart(RETRY, enabled = false, running = false, stoppedByUser = false))
    }

    // AND-27: the next start condition is published on its own; a saved Disable is a visible exception.
    @Test
    fun nextStartConditions() {
        assertEquals("running", Autostart.nextStart(running = true, enabled = false, stoppedByUser = false))
        assertEquals("manual_start", Autostart.nextStart(running = false, enabled = false, stoppedByUser = false))
        assertEquals("after_restart_or_update", Autostart.nextStart(running = false, enabled = true, stoppedByUser = true))
        assertEquals("app_open_or_restart", Autostart.nextStart(running = false, enabled = true, stoppedByUser = false))
    }
}
