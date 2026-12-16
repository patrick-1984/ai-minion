// What the controller decides about an APK before it commits it under its own authority (AND-05 managed path,
// AND-16 managed inventory): the same rules as the app's ordinary installer (AppInstallChecks.decide), on the
// controller's own view of installed packages. A managed Minion Worker update uses its own Hub authorization.
// Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

/** An installed package as the controller sees it. */
/** [apkSha256]: SHA-256 of the installed single-APK package's base.apk, null when unknown (split APKs, unreadable). */
data class Installed(val versionCode: Long, val signers: List<String>, val apkSha256: String? = null)

/** The controller's lookup of the installed package (AND-16): visible, absent or a failed lookup. */
sealed class Lookup {
    data class Visible(val app: Installed) : Lookup()
    object Absent : Lookup()
    data class Failed(val reason: String) : Lookup()
}

sealed class InstallDecision {
    object Install : InstallDecision()
    object AlreadyInstalled : InstallDecision()
    data class Refuse(val reason: String) : InstallDecision()
    data class Fail(val reason: String) : InstallDecision()
    /** The same version is installed with other bytes, or bytes that cannot be compared (Gate B #5). */
    data class Conflict(val reason: String, val code: String) : InstallDecision()
}

object InstallRules {
    const val INTENT_INSTALL = "install"
    const val INTENT_UPDATE_ONLY = "update_only"
    const val INTENT_REINSTALL = "reinstall"
    const val WORKER = "cc.nasz.minion"
    const val CONTROLLER = "cc.nasz.minion.controller"

    /**
     * [releaseSigner] is the release certificate (BuildConfig.SIGNING_CERT_SHA256). A managed Worker update needs
     * the dedicated operation and the release certificate on both the installed app and the candidate. A managed
     * controller upgrade keeps its own release signer and version check.
     */
    fun decide(packageName: String, versionCode: Long, signers: List<String>, lineage: List<String>, lookup: Lookup, intent: String,
               releaseSigner: String = "", apkSha256: String? = null, op: String = Authorization.OP_INSTALL): InstallDecision {
        if (packageName.isBlank()) return InstallDecision.Refuse("Android cannot read the APK")
        if (!Authorization.installOperationAllowed(op, packageName, intent)) {
            return InstallDecision.Refuse("a managed Minion Worker upgrade needs a dedicated update-only authorization")
        }
        if (op == Authorization.OP_WORKER_UPDATE) {
            val installed = when (lookup) {
                is Lookup.Failed -> return InstallDecision.Fail("could not look up the installed Minion Worker: ${lookup.reason}")
                Lookup.Absent -> return InstallDecision.Refuse("the Minion Worker is not installed")
                is Lookup.Visible -> lookup.app
            }
            val pin = listOf(releaseSigner.lowercase())
            return when {
                releaseSigner.isEmpty() || signers.map { it.lowercase() } != pin || installed.signers.map { it.lowercase() } != pin ->
                    InstallDecision.Refuse("the installed Minion Worker and the update must both have Minion's release certificate")
                installed.versionCode <= 0 || versionCode <= installed.versionCode ->
                    InstallDecision.Refuse("a Minion Worker upgrade needs an installed build and a higher version code")
                else -> InstallDecision.Install
            }
        }
        if (packageName == CONTROLLER) {
            val installed = (lookup as? Lookup.Visible)?.app
            return when {
                releaseSigner.isEmpty() || signers.map { it.lowercase() } != listOf(releaseSigner.lowercase()) ->
                    InstallDecision.Refuse("a controller upgrade must be signed with Minion's release certificate")
                installed == null -> InstallDecision.Refuse("the controller is not installed")
                versionCode <= installed.versionCode -> InstallDecision.Refuse("a controller upgrade needs a higher version code")
                else -> InstallDecision.Install
            }
        }
        if (signers.isEmpty()) return InstallDecision.Refuse("the APK has no signer")
        val installed = when (lookup) {
            is Lookup.Failed -> return InstallDecision.Fail("could not look up the installed $packageName: ${lookup.reason}")
            Lookup.Absent -> return if (intent != INTENT_UPDATE_ONLY) InstallDecision.Install
                else InstallDecision.Refuse("$packageName is not installed on this device; this request accepts only an update")
            is Lookup.Visible -> lookup.app
        }
        if (!sameSigner(signers, lineage, installed.signers)) {
            return InstallDecision.Refuse("the APK is signed with another key than the installed app")
        }
        if (versionCode < installed.versionCode) {
            return InstallDecision.Refuse("refusing a downgrade from version code ${installed.versionCode} to $versionCode")
        }
        if (versionCode == installed.versionCode) {
            return when (intent) {
                INTENT_REINSTALL -> InstallDecision.Install
                // Gate B #5, as the ordinary installer (Gate A #10): "already installed" only for the very bytes installed.
                INTENT_INSTALL -> when {
                    apkSha256 != null && installed.apkSha256 != null && apkSha256.lowercase() == installed.apkSha256.lowercase() ->
                        InstallDecision.AlreadyInstalled
                    apkSha256 != null && installed.apkSha256 != null -> InstallDecision.Conflict(
                        "version code ${installed.versionCode} of $packageName is installed with other bytes from the same signer; " +
                            "install it again with reinstall to replace it", "same_version_conflict")
                    else -> InstallDecision.Conflict(
                        "version code ${installed.versionCode} of $packageName is installed; whether it is this APK is unknown; " +
                            "install it again with reinstall to replace it", "same_version_unknown")
                }
                else -> InstallDecision.Refuse("already installed at this version; this request accepts only an update")
            }
        }
        return InstallDecision.Install
    }

    /** The same signers, or one signer whose verified rotation lineage contains the installed one. */
    fun sameSigner(signers: List<String>, lineage: List<String>, installed: List<String>): Boolean {
        val a = signers.map { it.lowercase() }.sorted()
        val b = installed.map { it.lowercase() }.sorted()
        if (a == b) return true
        if (a.size != 1 || b.size != 1 || lineage.isEmpty()) return false
        val l = lineage.map { it.lowercase() }
        return b[0] in l && a[0] in l
    }
}

/** Managed package operations (AND-12): which packages and actions the controller acts on. */
object PackageRules {
    /** Packages the controller never hides or disables: itself, the Minion app and the platform's core. */
    val PROTECTED = setOf("cc.nasz.minion", "cc.nasz.minion.controller", "android", "com.android.systemui",
        "com.android.settings", "com.android.phone", "com.android.providers.settings", "com.google.android.gms",
        "com.android.vending", "com.android.packageinstaller", "com.google.android.packageinstaller",
        "com.android.permissioncontroller", "com.google.android.permissioncontroller")

    fun protected(packageName: String) = packageName in PROTECTED

    /**
     * Disable and enable: a device owner has no general per-package disable and enable on Android (it hides
     * instead); both are reported as unsupported by this backend, with the reason, until a backend implements both
     * and verifies the reversal (Codex verdict 5, D21).
     */
    @Suppress("UNUSED_PARAMETER")
    fun supported(action: String, system: Boolean): Boolean = when (action) {
        "list", "power", "hide", "unhide" -> true
        else -> false
    }
}

/**
 * Gate B #15: what MATCH_UNINSTALLED_PACKAGES returns. A package with FLAG_INSTALLED is installed; one without it is
 * installed but hidden by the device owner, or uninstalled with its data retained (then it counts as absent).
 */
object PackageState {
    const val INSTALLED = "installed"
    const val HIDDEN = "hidden"
    const val RETAINED = "retained_uninstalled"

    fun of(flagInstalled: Boolean, hiddenByOwner: Boolean?): String = when {
        flagInstalled -> INSTALLED
        hiddenByOwner == true -> HIDDEN
        else -> RETAINED
    }

    fun present(state: String) = state != RETAINED
}
