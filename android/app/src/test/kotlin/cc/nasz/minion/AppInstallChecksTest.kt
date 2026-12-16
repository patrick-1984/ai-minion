package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.nio.file.Files

class AppInstallChecksTest {
    @get:Rule val temp = TemporaryFolder()

    private val key = "1".repeat(64)
    private val otherKey = "2".repeat(64)
    private val digest = "a".repeat(64)
    private val own = "cc.nasz.minion"
    private val INSTALL = AppInstallChecks.INTENT_INSTALL
    private val UPDATE_ONLY = AppInstallChecks.INTENT_UPDATE_ONLY
    private val REINSTALL = AppInstallChecks.INTENT_REINSTALL

    private fun folder(): File = temp.newFolder("Minion files")

    private fun apk(dir: File, name: String = "app.apk", bytes: Int = 10): File =
        File(dir, name).apply { parentFile!!.mkdirs(); writeBytes(ByteArray(bytes)) }

    private fun request(path: String, size: Long = 10, sha: String = digest, id: String = "r1", allowNew: Boolean = false) =
        PendingAppInstall(id, path, File(path).name, sha, size, allowNew)

    private fun facts(pkg: String? = "com.example.app", code: Long = 5, signers: List<String> = listOf(key)) =
        AppArchiveFacts(pkg, code, "1.0", "Example", signers)

    @Test fun personalDeviceOnlyRequestsSilentUpdatesForEligiblePackages() {
        fun silent(api: Int = 36, installer: String? = "minion", owner: String? = null,
                   installed: Long = 1, target: Int? = 34, source: Boolean = true, permission: Boolean = true) =
            AppInstallChecks.canUpdateSilently(api, "minion", installer, owner, installed, 2, target, source, permission)
        assertTrue(silent())
        assertTrue(silent(installer = "other", owner = "minion"))
        assertFalse(silent(installer = "other"))
        assertFalse(silent(owner = "other"))
        assertFalse(silent(installer = null))
        assertFalse(silent(installed = 0))
        assertFalse(silent(installed = 2))
        assertFalse(silent(target = null))
        assertFalse(silent(target = 33))
        assertFalse(silent(api = 30))
        assertFalse(silent(permission = false))
        assertFalse(silent(source = false))
    }

    @Test fun plainApkInsideTheFolderIsAccepted() {
        val dir = folder()
        val file = apk(File(dir, "sub"))
        assertNull(AppInstallChecks.requestProblem(request(file.path), dir))
    }

    @Test fun requestFieldsAreChecked() {
        val dir = folder()
        val file = apk(dir)
        assertTrue(AppInstallChecks.requestProblem(request(file.path, id = ""), dir)!!.contains("no id"))
        assertTrue(AppInstallChecks.requestProblem(request(file.path, sha = "xyz"), dir)!!.contains("SHA-256"))
        assertTrue(AppInstallChecks.requestProblem(request(file.path, size = 0), dir)!!.contains("invalid size"))
        assertTrue(AppInstallChecks.requestProblem(request(file.path, size = AppInstallChecks.MAX_APK_BYTES + 1), dir)!!
            .contains("invalid size"))
        assertTrue(AppInstallChecks.requestProblem(request(file.path, size = 11), dir)!!.contains("changed"))
    }

    @Test fun pathOutsideTheFolderIsRefused() {
        val dir = folder()
        val outside = apk(temp.newFolder("elsewhere"))
        assertEquals("the APK is outside the staging folder of the jobs", AppInstallChecks.requestProblem(request(outside.path), dir))
        assertEquals("the APK path is not plain", AppInstallChecks.requestProblem(request("${dir.path}/../elsewhere/app.apk"), dir))
        assertEquals("the APK path is not absolute", AppInstallChecks.requestProblem(request("app.apk"), dir))
    }

    @Test fun notAnApkIsRefused() {
        val dir = folder()
        val file = apk(dir, "notes.txt")
        assertEquals("the file is not an .apk file", AppInstallChecks.requestProblem(request(file.path), dir))
        val upper = apk(dir, "APP.APK")
        assertNull(AppInstallChecks.requestProblem(request(upper.path), dir))
    }

    @Test fun linksAreRefused() {
        val dir = folder()
        val target = apk(temp.newFolder("real"))
        val link = File(dir, "link.apk")
        Files.createSymbolicLink(link.toPath(), target.toPath())
        assertEquals("the APK path contains a link", AppInstallChecks.requestProblem(request(link.path), dir))
        val linkedDir = File(dir, "d")
        Files.createSymbolicLink(linkedDir.toPath(), target.parentFile!!.toPath())
        assertEquals("the APK path contains a link", AppInstallChecks.requestProblem(request("${linkedDir.path}/app.apk"), dir))
    }

    // AND-01: the same fixture as the Go test: the app's data path goes
    // through a link in a system ancestor (/data/user/0 -> /data/data). The
    // APK is accepted by either spelling of the folder; a linked root leaf,
    // an inner link, traversal and a replaced file are refused.
    @Test fun symlinkedParentIsResolvedAndTheLeafIsNot() {
        val data = temp.newFolder("data")
        val real = File(data, "app/home/Minion files").apply { mkdirs() }
        val user0 = File(temp.root, "user0")
        Files.createSymbolicLink(user0.toPath(), data.toPath())
        val configured = File(user0, "app/home/Minion files")
        val file = apk(real, "notepad.apk")
        assertNull(AppInstallChecks.requestProblem(request("${configured.path}/notepad.apk"), configured))
        assertNull(AppInstallChecks.requestProblem(request(file.path), configured))
        // Linked root leaf.
        val leaf = File(data, "app/home/leaf")
        Files.createSymbolicLink(leaf.toPath(), real.toPath())
        assertEquals("the staging folder of the jobs is a link",
            AppInstallChecks.requestProblem(request("${File(user0, "app/home/leaf").path}/notepad.apk"), File(user0, "app/home/leaf")))
        // Inner link and traversal.
        val outside = apk(temp.newFolder("outside"), "evil.apk")
        Files.createSymbolicLink(File(real, "inner.apk").toPath(), outside.toPath())
        assertEquals("the APK path contains a link", AppInstallChecks.requestProblem(request("${configured.path}/inner.apk"), configured))
        assertEquals("the APK path is not plain",
            AppInstallChecks.requestProblem(request("${configured.path}/../../outside/evil.apk"), configured))
        // Replaced: other bytes (size) and then a link in its place.
        file.writeBytes(ByteArray(12))
        assertEquals(AppInstallChecks.CHANGED, AppInstallChecks.requestProblem(request("${configured.path}/notepad.apk"), configured))
        file.delete()
        Files.createSymbolicLink(file.toPath(), outside.toPath())
        assertEquals("the APK path contains a link", AppInstallChecks.requestProblem(request("${configured.path}/notepad.apk"), configured))
    }

    @Test fun folderIsNotARegularFile() {
        val dir = folder()
        val sub = File(dir, "x.apk").apply { mkdirs() }
        assertEquals("the APK is not a regular file", AppInstallChecks.requestProblem(request(sub.path), dir))
    }

    @Test fun minionItselfIsRefused() {
        assertEquals("Minion updates itself with its own update path",
            AppInstallChecks.problem(facts(pkg = own), own, null, INSTALL))
    }

    @Test fun unreadableArchiveIsRefused() {
        assertEquals("Android cannot read the APK", AppInstallChecks.problem(null, own, null, INSTALL))
        assertEquals("the APK has no signer", AppInstallChecks.problem(facts(signers = emptyList()), own, null, INSTALL))
    }

    // AND-15: the explicit install intent installs a new app; only update_only refuses it.
    @Test fun newInstallFollowsTheIntent() {
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(), own, null, INSTALL))
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(), own, null, REINSTALL))
        assertTrue(AppInstallChecks.problem(facts(), own, null, UPDATE_ONLY)!!.contains("accepts only an update"))
    }

    // The v1 wire meaning stays: no intent and allow_new false is update only, allow_new true also a new app.
    @Test fun legacyRequestKeepsItsMeaning() {
        assertEquals(UPDATE_ONLY, AppInstallChecks.intentOf("", false))
        assertEquals(REINSTALL, AppInstallChecks.intentOf("", true))
        assertEquals(UPDATE_ONLY, AppInstallChecks.intentOf("bogus", false))
        assertEquals(INSTALL, AppInstallChecks.intentOf(INSTALL, false))
        assertEquals(UPDATE_ONLY, PendingAppInstall("r", "/p", "p", digest, 1, allowNew = false).intent)
    }

    @Test fun signerMustMatchTheInstalledApp() {
        val installed = InstalledApp(4, listOf(otherKey))
        assertEquals("the APK is signed with another key than the installed app",
            AppInstallChecks.problem(facts(), own, installed, INSTALL))
        // Order and case do not matter.
        val two = InstalledApp(4, listOf(otherKey, key.uppercase()))
        assertNull(AppInstallChecks.problem(facts(signers = listOf(key, otherKey)), own, two, UPDATE_ONLY))
    }

    @Test fun downgradeIsRefused() {
        val installed = InstalledApp(6, listOf(key))
        assertTrue(AppInstallChecks.problem(facts(code = 5), own, installed, INSTALL)!!.contains("downgrade"))
    }

    // AND-15: a repeated Install of the installed version reports already installed; only a deliberate
    // reinstall installs it again; update_only refuses it.
    @Test fun sameVersionFollowsTheIntent() {
        val apk = "a".repeat(64)
        val installed = InstalledApp(5, listOf(key), apkSha256 = apk)
        assertEquals(AppInstallChecks.Decision.AlreadyInstalled,
            AppInstallChecks.decide(facts(code = 5), own, InstalledLookup.Visible(installed), INSTALL, apk.uppercase()))
        assertNull(AppInstallChecks.problem(facts(code = 5), own, installed, INSTALL))
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(code = 5), own, installed, REINSTALL))
        assertEquals("already installed at this version; this request accepts only an update",
            AppInstallChecks.problem(facts(code = 5), own, installed, UPDATE_ONLY))
    }

    // Gate A #10: same version and signer, other bytes (or bytes not known): a conflict, never "already installed".
    @Test fun sameVersionOtherBytesIsAConflict() {
        val other = AppInstallChecks.decide(facts(code = 5), own,
            InstalledLookup.Visible(InstalledApp(5, listOf(key), apkSha256 = "b".repeat(64))), INSTALL, "a".repeat(64))
        assertEquals("same_version_conflict", (other as AppInstallChecks.Decision.Conflict).code)
        val unknown = AppInstallChecks.decide(facts(code = 5), own, InstalledLookup.Visible(InstalledApp(5, listOf(key))), INSTALL, "a".repeat(64))
        assertEquals("same_version_unknown", (unknown as AppInstallChecks.Decision.Conflict).code)
        // A deliberate reinstall still installs.
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(code = 5), own,
            InstalledLookup.Visible(InstalledApp(5, listOf(key), apkSha256 = "b".repeat(64))), REINSTALL, "a".repeat(64)))
    }

    @Test fun updateWithTheSameSignerIsAccepted() {
        assertNull(AppInstallChecks.problem(facts(code = 7), own, InstalledApp(5, listOf(key)), UPDATE_ONLY))
    }

    @Test fun signerTextIsSortedAndLowercase() {
        assertEquals("$key,$otherKey", AppInstallChecks.signerText(listOf(otherKey.uppercase(), key)))
    }

    // Review finding (v0.25.0): the app read the APK by path for its checks
    // and opened the path again to install it, so a file swapped in between
    // was checked as one APK and installed as another. Now one open copies
    // the bytes the Worker hashed into a private file, and only that copy is
    // checked and installed.
    @Test fun stagedCopyIsTheHashedBytesAndOutlivesASwap() {
        val dir = folder()
        val good = File(dir, "app.apk").apply { writeBytes(ByteArray(3000) { (it % 251).toByte() }) }
        val sha = UpdateChecks.sha256(good.readBytes())
        val staged = File(temp.newFolder("stage"), "staged.apk")
        assertNull(AppInstallChecks.stage(good, good.length(), sha.uppercase(), staged))
        assertTrue(staged.readBytes().contentEquals(good.readBytes()))
        // Another APK renamed over the source afterwards leaves the copy that
        // is checked and installed as it was.
        val other = File(dir, "other.apk").apply { writeBytes(ByteArray(3000) { 7 }) }
        Files.move(other.toPath(), good.toPath(), java.nio.file.StandardCopyOption.REPLACE_EXISTING)
        assertEquals(sha, UpdateChecks.sha256(staged.readBytes()))
    }

    @Test fun stagingRefusesAnotherFileAndRemovesTheCopy() {
        val dir = folder()
        val swapped = File(dir, "app.apk").apply { writeBytes(ByteArray(3000) { 7 }) }
        val staged = File(temp.newFolder("stage"), "staged.apk")
        // The bytes are not the ones the Worker hashed.
        assertEquals(AppInstallChecks.DIGEST_MISMATCH, AppInstallChecks.stage(swapped, 3000, digest, staged))
        assertFalse(staged.exists())
        // Another size than the Worker measured.
        assertEquals(AppInstallChecks.CHANGED,
            AppInstallChecks.stage(swapped, 2999, UpdateChecks.sha256(swapped.readBytes()), staged))
        assertFalse(staged.exists())
        // A stale copy of an earlier attempt never stands in for a missing file.
        staged.writeBytes(swapped.readBytes())
        assertThrows(java.io.IOException::class.java) {
            AppInstallChecks.stage(File(dir, "gone.apk"), 3000, UpdateChecks.sha256(swapped.readBytes()), staged)
        }
        assertFalse(staged.exists())
    }

    // AND-16: a package Android may hide (API 30+) is unknown, not absent.
    @Test fun notFoundIsAbsentOnlyWhereItIsConfirmed() {
        assertEquals(InstalledLookup.Absent, InstalledLookup.notFound(29))
        assertEquals(InstalledLookup.Unknown, InstalledLookup.notFound(36))
        assertEquals(InstalledLookup.Unknown, InstalledLookup.notFound(30))
    }

    // AND-16: a hidden package keeps update-only semantics; the install intent lets Android decide.
    @Test fun launcherUpdateUsesTheCurrentVersionAndSigner() {
        val installed = InstalledLookup.Visible(InstalledApp(121, listOf(key)))
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(code = 122), own, installed, UPDATE_ONLY))
        assertTrue(AppInstallChecks.decide(facts(code = 122, signers = listOf("other")), own, installed, UPDATE_ONLY) is AppInstallChecks.Decision.Refuse)
        assertTrue(AppInstallChecks.decide(facts(code = 121), own, installed, UPDATE_ONLY) is AppInstallChecks.Decision.Refuse)
        val hidden = AppInstallChecks.decide(facts(code = 122), own, InstalledLookup.notFound(36), UPDATE_ONLY)
        assertTrue(hidden is AppInstallChecks.Decision.Refuse && hidden.reason.contains("does not show"))
    }

    @Test fun hiddenPackageKeepsUpdateOnly() {
        assertTrue(AppInstallChecks.decide(facts(), own, InstalledLookup.Unknown, UPDATE_ONLY) is AppInstallChecks.Decision.Refuse)
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(), own, InstalledLookup.Unknown, INSTALL))
    }

    // AND-16: a failed lookup is a failure with its reason, never "not installed".
    @Test fun failedLookupIsAFailure() {
        val d = AppInstallChecks.decide(facts(), own, InstalledLookup.Failed("binder died"), INSTALL)
        assertTrue(d is AppInstallChecks.Decision.Fail && d.reason.contains("binder died"))
    }

    // AND-16: an app installed by another installer is checked like any visible app.
    @Test fun anotherInstallersAppIsChecked() {
        val visible = InstalledLookup.Visible(InstalledApp(5, listOf(key)))
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(facts(code = 6), own, visible, UPDATE_ONLY))
        assertTrue(AppInstallChecks.decide(facts(code = 4), own, visible, INSTALL) is AppInstallChecks.Decision.Refuse)
    }

    // AND-16: platform-verified key rotation (lineage) is an update; a wrong signer is not.
    @Test fun signingLineageIsRecognized() {
        val installed = InstalledLookup.Visible(InstalledApp(5, listOf(otherKey)))
        val rotated = AppArchiveFacts("com.example.app", 6, "2", "Example", listOf(key), lineage = listOf(otherKey, key))
        assertEquals(AppInstallChecks.Decision.Install, AppInstallChecks.decide(rotated, own, installed, UPDATE_ONLY))
        val stranger = AppArchiveFacts("com.example.app", 6, "2", "Example", listOf(key), lineage = listOf("3".repeat(64), key))
        assertTrue(AppInstallChecks.decide(stranger, own, installed, UPDATE_ONLY) is AppInstallChecks.Decision.Refuse)
        val noLineage = AppArchiveFacts("com.example.app", 6, "2", "Example", listOf(key))
        assertTrue(AppInstallChecks.decide(noLineage, own, installed, INSTALL) is AppInstallChecks.Decision.Refuse)
        // A rotated downgrade is still a downgrade.
        val old = AppArchiveFacts("com.example.app", 4, "1", "Example", listOf(key), lineage = listOf(otherKey, key))
        assertTrue(AppInstallChecks.decide(old, own, installed, INSTALL) is AppInstallChecks.Decision.Refuse)
    }
}
