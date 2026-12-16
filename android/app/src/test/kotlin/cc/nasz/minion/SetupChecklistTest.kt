package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// Set up this device (DESIGN-15 item 6): verified rows follow Android; rows Android cannot report stay unknown until
// marked done or not on this device; vendor rows only where their screen exists; a regression of a verified row is
// seen once.
class SetupChecklistTest {
    private fun facts(
        install: Boolean? = true, battery: Boolean? = false, notes: Boolean? = null, handsOff: Boolean = false,
        xiaomi: Boolean = true, autostart: Boolean = true, saver: Boolean = false, marks: Map<String, String> = emptyMap(),
    ) = SetupChecklist.Facts(install, battery, notes, handsOff, autostart, saver, xiaomi, marks)

    @Test fun rowsAndStates() {
        val rows = SetupChecklist.rows(facts(marks = mapOf(SetupChecklist.RECENTS to SetupChecklist.NOT_AVAILABLE)))
        val by = rows.associateBy { it.id }
        assertEquals(SetupChecklist.DONE, by.getValue(SetupChecklist.INSTALL).state)
        assertEquals(SetupChecklist.NEEDED, by.getValue(SetupChecklist.BATTERY).state)
        assertEquals(SetupChecklist.UNKNOWN, by.getValue(SetupChecklist.NOTIFICATIONS).state)
        assertEquals(SetupChecklist.UNKNOWN, by.getValue(SetupChecklist.AUTOSTART).state)
        assertFalse(SetupChecklist.NO_RESTRICTIONS in by)
        assertEquals(SetupChecklist.NOT_AVAILABLE, by.getValue(SetupChecklist.RECENTS).state)
        assertTrue(by.getValue(SetupChecklist.RECENTS).marked)
        assertEquals(SetupChecklist.NEEDED, by.getValue(SetupChecklist.HANDSOFF).state)
        assertEquals("Set up this device: 2 of 6 done", SetupChecklist.summary(rows))

        val other = SetupChecklist.rows(facts(xiaomi = false, autostart = false, handsOff = true)).map { it.id }
        assertEquals(listOf(SetupChecklist.INSTALL, SetupChecklist.BATTERY, SetupChecklist.NOTIFICATIONS, SetupChecklist.HANDSOFF), other)
    }

    @Test fun aRegressionOfAVerifiedRowIsSeen() {
        val rows = SetupChecklist.rows(facts(install = false))
        assertTrue(SetupChecklist.regressed(setOf(SetupChecklist.INSTALL), rows))
        assertFalse(SetupChecklist.regressed(emptySet(), rows))
        // A row Android cannot report never counts as a regression.
        assertFalse(SetupChecklist.regressed(setOf(SetupChecklist.AUTOSTART), SetupChecklist.rows(facts())))
    }
}
