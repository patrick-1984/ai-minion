package cc.nasz.minion

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files

class HubPolicyTest {
    @Test
    fun readsTheWorkersFile() {
        assertTrue(HubPolicy.parseUnattended("""{"schema":1,"unattended":true,"updated_at":"2026-12-15T10:00:00.000Z"}"""))
        assertFalse(HubPolicy.parseUnattended("""{"schema":1,"unattended":false,"updated_at":"2026-12-15T10:00:00.000Z"}"""))
    }

    @Test
    fun unknownOrBrokenMeansNotUnattended() {
        assertFalse(HubPolicy.parseUnattended(""))
        assertFalse(HubPolicy.parseUnattended("""{"schema":2,"unattended":true}"""))
        assertFalse(HubPolicy.parseUnattended("""{"schema":12,"unattended":true}"""))
        assertFalse(HubPolicy.parseUnattended("""{"unattended":true}"""))
    }

    @Test
    fun missingFileMeansNotUnattended() {
        val dir = Files.createTempDirectory("hubpolicy").toFile()
        assertFalse(HubPolicy.isUnattended(dir))
        File(dir, "device").mkdirs()
        File(dir, HubPolicy.RELATIVE_PATH).writeText("""{"schema":1,"unattended":true,"updated_at":"x"}""")
        assertTrue(HubPolicy.isUnattended(dir))
        dir.deleteRecursively()
    }
}
