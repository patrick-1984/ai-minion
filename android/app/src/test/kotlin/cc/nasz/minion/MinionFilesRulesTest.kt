package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.nio.file.Files

// AND-02: the in-app files browser's confinement, routing and export naming.
class MinionFilesRulesTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun relativePaths() {
        assertTrue(MinionFilesRules.validRel("a.apk"))
        assertTrue(MinionFilesRules.validRel("nested/dir/a.apk"))
        assertTrue(MinionFilesRules.validRel("", folder = true))
        assertFalse(MinionFilesRules.validRel(""))
        for (bad in listOf("/abs.apk", "../up.apk", "a/../b.apk", "a//b.apk", "./a.apk", "a\\b.apk", "a/", "x".repeat(1025))) {
            assertFalse(bad, MinionFilesRules.validRel(bad))
        }
        assertEquals("nested", MinionFilesRules.parent("nested/dir"))
        assertEquals("", MinionFilesRules.parent("nested"))
    }

    // Nested files stay inside; a link out of the folder is refused.
    @Test fun confinement() {
        val root = temp.newFolder("Minion files")
        File(root, "nested/dir").mkdirs()
        File(root, "nested/dir/a.apk").writeText("x")
        assertNotNull(MinionFilesRules.confined(root, "nested/dir/a.apk"))
        val outside = temp.newFile("secret.apk")
        Files.createSymbolicLink(File(root, "link.apk").toPath(), outside.toPath())
        assertNull(MinionFilesRules.confined(root, "link.apk"))
        Files.createSymbolicLink(File(root, "out").toPath(), temp.root.toPath())
        assertNull(MinionFilesRules.confined(root, "out/secret.apk"))
        assertNull(MinionFilesRules.confined(root, "../secret.apk"))
        // The folder itself may be reached through a link (AND-01).
        val linked = File(temp.root, "linked")
        Files.createSymbolicLink(linked.toPath(), root.toPath())
        assertNotNull(MinionFilesRules.confined(linked, "nested/dir/a.apk"))
    }

    // Minion itself goes to the signed Update, never the ordinary installer.
    @Test fun routing() {
        assertEquals(RowAction.SIGNED_UPDATE, MinionFilesRules.action("cc.nasz.minion", "cc.nasz.minion"))
        assertEquals(RowAction.INSTALL, MinionFilesRules.action("org.example.notepad", "cc.nasz.minion"))
        assertEquals(RowAction.INSTALL, MinionFilesRules.action(null, "cc.nasz.minion"))
    }

    // Duplicate names are left to MediaStore (it numbers them); the shown location is what it stored.
    @Test fun exportNames() {
        assertEquals("notepad.apk", MinionFilesRules.exportName("nested/dir/notepad.apk"))
        assertEquals("a b.apk", MinionFilesRules.exportName("a b.apk"))
        assertEquals("minion-file.apk", MinionFilesRules.exportName("dir/"))
        assertEquals("Download/Minion/notepad (1).apk", MinionFilesRules.exportLocation("notepad (1).apk", "Download/Minion/"))
        assertEquals("Download/Minion/notepad.apk", MinionFilesRules.exportLocation("notepad.apk", null))
    }

    // D14: the signed candidate and its state, or truthful passive guidance; never the copied file.
    @Test fun signedCandidate() {
        assertTrue(MinionFilesRules.signedCandidateLine(false, "", "", "", false).startsWith("No signed Minion update is staged"))
        assertEquals("Signed Minion v0.36.0: staged, waits until no session is busy.",
            MinionFilesRules.signedCandidateLine(true, "v0.36.0", ApkUpdater.READY, "", false))
        assertTrue(MinionFilesRules.signedCandidateLine(true, "v0.36.0", ApkUpdater.WAITING_APPROVAL, "", true).contains("Install update"))
        assertTrue(MinionFilesRules.signedCandidateLine(true, "v0.36.0", ApkUpdater.WAITING_THROTTLE, "", false).contains("60 s"))
    }

    // Gate A #19: a button bound to candidate A never starts candidate B.
    @Test fun boundCandidate() {
        assertTrue(MinionFilesRules.boundCandidate("a|1|x", "a|1|x", true))
        assertFalse(MinionFilesRules.boundCandidate("a|1|x", "b|2|y", true))
        assertFalse(MinionFilesRules.boundCandidate("a|1|x", "a|1|x", false))
        assertFalse(MinionFilesRules.boundCandidate("", "", true))
    }

    @Test fun lines() {
        assertEquals("n.apk: Android asks to confirm it on this device (job j1)",
            MinionFilesRules.installLine("n.apk", "waiting_for_android", "Android asks", "j1"))
        assertEquals("n.apk: blocked: not enough space (job j2)", MinionFilesRules.installLine("n.apk", "blocked", "not enough space", "j2"))
        assertEquals("1.5 MB", MinionFilesRules.size(1_572_864))
        assertEquals("12 bytes", MinionFilesRules.size(12))
    }
}
