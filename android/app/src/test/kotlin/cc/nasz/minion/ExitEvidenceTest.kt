package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ExitEvidenceTest {
    @Test
    fun summaryKeepsTheLastLinesRedactedAndBounded() {
        val tail = "starting\n\nlevel=INFO msg=dial url=https://hub.example/ws?token=abc\n" +
            "open /data/user/0/cc.nasz.minion/no_backup/state/worker.db: permission denied\n" +
            "dial tcp 192.0.2.10:443: connect refused password=hunter2 key ABCDEFGHIJKLMNOPQRSTUVWXYZ123456\n"
        val s = ExitEvidence.stderrSummary(tail)
        assertFalse(s, s.contains("starting"))
        for (secret in listOf("hub.example", "token=abc", "/data/user", "192.0.2.10", "hunter2", "ABCDEFGHIJKLMNOPQRSTUVWXYZ123456")) {
            assertFalse("$secret in $s", s.contains(secret))
        }
        assertTrue(s, s.contains("<url>") && s.contains("<path>") && s.contains("<address>") && s.contains("password=<redacted>"))
        assertTrue(ExitEvidence.stderrSummary("x".repeat(10) + "\n" + "word ".repeat(200)).length <= ExitEvidence.SUMMARY_CHARS)
        assertEquals("", ExitEvidence.stderrSummary("\n\n"))
    }

    @Test
    fun exitReasonsAndForceStop() {
        assertEquals("low_memory", ExitEvidence.reasonName(3))
        assertEquals("crash_native", ExitEvidence.reasonName(5))
        assertEquals("user_requested", ExitEvidence.reasonName(10))
        assertEquals("reason_99", ExitEvidence.reasonName(99))
        assertTrue(ExitEvidence.forceStop(10))
        assertTrue(ExitEvidence.forceStop(11))
        assertFalse(ExitEvidence.forceStop(3))
    }

    @Test
    fun stderrTailKeepsOnlyTheLastBytes() {
        val tail = StderrTail(capacity = 8)
        val bytes = "0123456789abc".toByteArray()
        tail.append(bytes, bytes.size)
        assertEquals("56789abc", tail.text())
    }

    @Test
    fun journalLineIsOneEscapedJsonObject() {
        val line = AppEvents.line("2026-12-15T10:00:00Z", "b1", 7, AppEvents.EXIT, "native_exit", "child=worker \"x\"\nnext\u0001")
        assertEquals("{\"ts\":\"2026-12-15T10:00:00Z\",\"boot_id\":\"b1\",\"seq\":7,\"kind\":\"exit\",\"reason\":\"native_exit\"," +
            "\"detail\":\"child=worker \\\"x\\\"\\nnext\\u0001\"}", line)
        assertFalse(line.contains("\n"))
    }
}
