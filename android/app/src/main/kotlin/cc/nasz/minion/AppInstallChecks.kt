package cc.nasz.minion

import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.nio.file.Files
import java.nio.file.LinkOption
import java.security.MessageDigest

// Pure checks of installing another app from the Minion files folder
// (app_install, app.install.v1), free of Android types so the JVM unit tests
// cover them. AppInstaller feeds them what Package Manager reports.

/**
 * One job of app-install-jobs.json: the Worker's staged copy of an APK from
 * the Minion files folder, which the Go Worker checked (confinement, size,
 * SHA-256) and asks the app to install.
 * [expiresAt] (epoch ms, 0 none) bounds when the app may take it.
 */
internal data class PendingAppInstall(
    val id: String,
    val path: String,
    val relPath: String,
    val sha256: String,
    val size: Long,
    val allowNew: Boolean,
    val expiresAt: Long = 0,
    /** The install intent (AND-15): install, update_only or reinstall; see [AppInstallChecks.intentOf]. */
    val intent: String = AppInstallChecks.intentOf("", allowNew),
)

/** What getPackageArchiveInfo says about the APK to install. */
internal data class AppArchiveFacts(
    val packageName: String?,
    val versionCode: Long,
    val versionName: String,
    val label: String,
    /** SHA-256 (hex) of the DER encoding of each current signer. */
    val signers: List<String>,
    /**
     * SHA-256 of each certificate of the APK's signing lineage (APK
     * signature scheme v3 key rotation, oldest first, the current one
     * included); empty without rotation or with several signers.
     */
    val lineage: List<String> = emptyList(),
    val targetSdk: Int? = null,
)

/** The installed package of the same name, or null when it is not installed. */
internal data class InstalledApp(
    val versionCode: Long,
    val signers: List<String>,
    /** SHA-256 of the installed APK (a single base.apk); null when unknown (split APKs, unreadable). */
    val apkSha256: String? = null,
)

/**
 * What Package Manager said about the installed package (AND-16): a lookup
 * that finds nothing is confirmed absence only where Android shows Minion
 * every package (before API 30) or where Minion installed the package itself
 * (its installs stay visible to it); on API 30 and newer package visibility
 * can hide an installed app, which is unknown, not absent.
 */
internal sealed class InstalledLookup {
    object Absent : InstalledLookup()
    data class Visible(val app: InstalledApp) : InstalledLookup()
    /** Not found, and Android may hide it from Minion (package visibility). */
    object Unknown : InstalledLookup()
    /** The lookup itself failed. */
    data class Failed(val reason: String) : InstalledLookup()

    companion object {
        /**
         * The lookup of a package Package Manager did not find: absent before
         * API 30 or for a package Minion installed, else unknown.
         */
        fun notFound(sdkInt: Int, installedByMinion: Boolean): InstalledLookup =
            if (sdkInt < 30 || installedByMinion) Absent else Unknown
    }
}

internal object AppInstallChecks {
    /** Upper bound of an APK the app streams into an install session. */
    const val MAX_APK_BYTES = 512L shl 20

    /**
     * Why the request cannot be used at all, or null. [filesDir] is the
     * folder the path must be in: the Worker's staging folder of the jobs.
     */
    fun requestProblem(request: PendingAppInstall, filesDir: File): String? {
        if (request.id.isBlank()) return "the install request has no id"
        if (!UpdateChecks.validDigest(request.sha256)) return "the install request has no valid SHA-256"
        if (request.size <= 0 || request.size > MAX_APK_BYTES) return "the APK has an invalid size (${request.size} bytes)"
        return pathProblem(request.path, request.size, filesDir)
    }

    /**
     * The APK must be a plain, regular .apk file inside the Minion files
     * folder: absolute, no "." or "..", no link (neither the file nor a
     * folder on the way), and of the size the Worker measured.
     */
    fun pathProblem(path: String, size: Long, filesDir: File): String? {
        if (path.isBlank() || !path.startsWith("/")) return "the APK path is not absolute"
        if (path.split('/').drop(1).any { it.isEmpty() || it == "." || it == ".." }) return "the APK path is not plain"
        val file = File(path)
        // A dot-named APK is an APK like any other (AND-36): the Worker lists
        // and accepts it.
        if (!file.name.lowercase().endsWith(".apk") || file.name == ".apk") return "the file is not an .apk file"
        // The folder itself must be the directory, never a link put in its
        // place (the Go Worker refuses a linked root leaf the same way); a
        // link in a system ancestor such as /data/user/0 is resolved.
        if (Files.isSymbolicLink(filesDir.toPath())) return "the staging folder of the jobs is a link"
        val dir = runCatching { filesDir.canonicalFile }.getOrNull() ?: return "the staging folder of the jobs cannot be resolved"
        // The path as written must already be inside the folder (the folder's
        // own path may contain a system link such as /data/user/0).
        val base = filesDir.absolutePath.trimEnd('/')
        val canonicalBase = dir.path.trimEnd('/')
        val relative = when {
            path.startsWith("$base/") -> path.removePrefix("$base/")
            path.startsWith("$canonicalBase/") -> path.removePrefix("$canonicalBase/")
            else -> return "the APK is outside the staging folder of the jobs"
        }
        // No link anywhere below the folder.
        var current = dir
        for (part in relative.split('/')) {
            current = File(current, part)
            if (Files.isSymbolicLink(current.toPath())) return "the APK path contains a link"
        }
        val canonical = runCatching { file.canonicalFile }.getOrNull() ?: return "the APK path cannot be resolved"
        if (!canonical.path.startsWith("$canonicalBase/")) return "the APK is outside the staging folder of the jobs"
        if (!Files.isRegularFile(current.toPath(), LinkOption.NOFOLLOW_LINKS)) return "the APK is not a regular file"
        if (current.length() != size) return CHANGED
        return null
    }

    const val INTENT_INSTALL = "install"
    const val INTENT_UPDATE_ONLY = "update_only"
    const val INTENT_REINSTALL = "reinstall"

    /**
     * The effective intent of a request: [intent] when it names one, else
     * the legacy meaning of allow_new (true: reinstall, which also installs a
     * new app; false: update only).
     */
    fun intentOf(intent: String, allowNew: Boolean): String = when (intent) {
        INTENT_INSTALL, INTENT_UPDATE_ONLY, INTENT_REINSTALL -> intent
        else -> if (allowNew) INTENT_REINSTALL else INTENT_UPDATE_ONLY
    }

    /** A personal device may update packages Minion installed or owns. A first install
     * needs Android's confirmation. Never infer ownership from a prior job alone. */
    fun canUpdateSilently(
        api: Int, ownPackage: String, installer: String?, updateOwner: String?,
        installedVersion: Long, candidateVersion: Long, targetSdk: Int?,
        sourceAllowed: Boolean, updateAllowed: Boolean,
    ): Boolean {
        if (api < 31 || !sourceAllowed || !updateAllowed || installedVersion <= 0 ||
            candidateVersion <= installedVersion || targetSdk == null) return false
        val minimum = UpdateChecks.silentTargetSdk(api) ?: return false
        if (targetSdk < minimum) return false
        return if (api >= 34 && !updateOwner.isNullOrEmpty()) updateOwner == ownPackage else installer == ownPackage
    }

    /** What to do with a checked APK. */
    sealed class Decision {
        /** Hand it to Android. */
        object Install : Decision()
        /** The same version from the same signer is installed: report it, install nothing. */
        object AlreadyInstalled : Decision()
        data class Refuse(val reason: String) : Decision()
        /** The checks could not run (a failed lookup): a failure, not a refusal of the APK. */
        data class Fail(val reason: String) : Decision()
        /** The same version is installed, but not provably these bytes (Gate A #10): nothing is installed or claimed. */
        data class Conflict(val reason: String, val code: String) : Decision()
    }

    /**
     * Whether the APK may be installed under [intent], or why not. [own] is
     * this app's package; [installed] the installed app of the same package,
     * or null when it is not installed.
     */
    fun decide(facts: AppArchiveFacts?, own: String, installed: InstalledApp?, intent: String): Decision =
        decide(facts, own, installed?.let { InstalledLookup.Visible(it) } ?: InstalledLookup.Absent, intent)

    /** [decide] on what the lookup of the installed package found (AND-16). */
    fun decide(facts: AppArchiveFacts?, own: String, lookup: InstalledLookup, intent: String, apkSha256: String? = null): Decision {
        if (facts == null || facts.packageName.isNullOrBlank()) return Decision.Refuse("Android cannot read the APK")
        if (facts.packageName == own) return Decision.Refuse("Minion updates itself with its own update path")
        if (facts.signers.isEmpty()) return Decision.Refuse("the APK has no signer")
        val installed = when (lookup) {
            is InstalledLookup.Failed -> return Decision.Fail("could not look up the installed ${facts.packageName}: ${lookup.reason}")
            InstalledLookup.Absent -> return if (intent != INTENT_UPDATE_ONLY) Decision.Install
                else Decision.Refuse("${facts.packageName} is not installed on this device; this request accepts only an update")
            // Android checks the signer and the version of a hidden
            // installed app itself; an update-only request cannot be
            // confirmed as an update and is not turned into a new install.
            InstalledLookup.Unknown -> return if (intent != INTENT_UPDATE_ONLY) Decision.Install
                else Decision.Refuse("Android does not show Minion whether ${facts.packageName} is installed; " +
                    "this request accepts only an update, so nothing was installed")
            is InstalledLookup.Visible -> lookup.app
        }
        if (!sameSigner(facts, installed)) {
            return Decision.Refuse("the APK is signed with another key than the installed app")
        }
        if (facts.versionCode < installed.versionCode) {
            return Decision.Refuse("refusing a downgrade from version code ${installed.versionCode} to ${facts.versionCode}")
        }
        if (facts.versionCode == installed.versionCode) {
            return when (intent) {
                INTENT_REINSTALL -> Decision.Install
                // Gate A #10: "already installed" only for the very bytes installed; same version and signer alone
                // do not prove it.
                INTENT_INSTALL -> when {
                    apkSha256 != null && installed.apkSha256 != null && UpdateChecks.normalizeDigest(installed.apkSha256) ==
                        UpdateChecks.normalizeDigest(apkSha256) -> Decision.AlreadyInstalled
                    installed.apkSha256 != null && apkSha256 != null -> Decision.Conflict(
                        "version code ${installed.versionCode} of ${facts.packageName} is installed with other bytes from the same " +
                            "signer; install it again with reinstall to replace it", "same_version_conflict")
                    else -> Decision.Conflict(
                        "version code ${installed.versionCode} of ${facts.packageName} is installed; whether it is this APK is " +
                            "unknown; install it again with reinstall to replace it", "same_version_unknown")
                }
                else -> Decision.Refuse("already installed at this version; this request accepts only an update")
            }
        }
        return Decision.Install
    }

    /** [decide] as the reason of a refusal, null otherwise (an already installed version included). */
    fun problem(facts: AppArchiveFacts?, own: String, installed: InstalledApp?, intent: String): String? =
        (decide(facts, own, installed, intent) as? Decision.Refuse)?.reason

    /**
     * Copies the APK [source] into [staged], the app's private copy, from one
     * open of the file and hashing exactly the bytes it copies. Package
     * Manager then reads and the install session then gets that copy only,
     * so the checks, the audited facts and the install describe the same
     * bytes, which are the bytes the Worker hashed: a file swapped in the
     * Minion files folder meanwhile cannot be checked as one APK and installed
     * as another. Returns why the copy cannot be used (and removes it), or
     * null when [staged] holds exactly [size] bytes with SHA-256 [sha256].
     * I/O errors are thrown (and the copy removed).
     */
    fun stage(source: File, size: Long, sha256: String, staged: File): String? {
        val problem = try {
            copyHashed(source, size, UpdateChecks.normalizeDigest(sha256), staged)
        } catch (e: Exception) {
            staged.delete()
            throw e
        }
        if (problem != null) staged.delete()
        return problem
    }

    private fun copyHashed(source: File, size: Long, sha256: String, staged: File): String? {
        staged.delete()
        FileInputStream(source).use { input ->
            // The size and every byte come from this one open file.
            val length = input.channel.size()
            if (length != size || length <= 0 || length > MAX_APK_BYTES) return CHANGED
            val digest = MessageDigest.getInstance("SHA-256")
            FileOutputStream(staged).use { out ->
                val buffer = ByteArray(64 * 1024)
                var total = 0L
                while (true) {
                    val n = input.read(buffer)
                    if (n < 0) break
                    total += n
                    if (total > length) return CHANGED_WHILE_READ
                    digest.update(buffer, 0, n)
                    out.write(buffer, 0, n)
                }
                if (total != length) return CHANGED_WHILE_READ
                out.fd.sync()
            }
            if (UpdateChecks.hex(digest.digest()) != sha256) return DIGEST_MISMATCH
        }
        return null
    }

    const val CHANGED = "the APK changed after the Worker checked it"
    const val CHANGED_WHILE_READ = "the APK changed while it was read"
    const val DIGEST_MISMATCH = "the APK does not match the SHA-256 the Worker computed"

    /**
     * Whether the APK's signer may update [installed]: the same signer set,
     * or one signer whose platform-verified lineage (key rotation) contains
     * the installed app's single signer. Android verifies the rotation again
     * at install. Minion's own release pin is separate (UpdateChecks).
     */
    fun sameSigner(facts: AppArchiveFacts, installed: InstalledApp): Boolean {
        if (normalized(facts.signers) == normalized(installed.signers)) return true
        if (facts.signers.size != 1 || installed.signers.size != 1 || facts.lineage.isEmpty()) return false
        val old = UpdateChecks.normalizeDigest(installed.signers[0])
        val lineage = normalized(facts.lineage)
        return old in lineage && UpdateChecks.normalizeDigest(facts.signers[0]) in lineage
    }

    /** The signer digests joined, as the status file reports them. */
    fun signerText(signers: List<String>): String = normalized(signers).joinToString(",")

    private fun normalized(signers: List<String>) = signers.map(UpdateChecks::normalizeDigest).sorted()
}
