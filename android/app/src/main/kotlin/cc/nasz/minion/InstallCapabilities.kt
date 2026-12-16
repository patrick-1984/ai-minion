package cc.nasz.minion

// The effective install capabilities of this device (AND-18, AND-20, AND-21),
// computed from real facts, free of Android types so the JVM unit tests cover
// them. InstallFactsReader (InstallStatus.kt) reads the facts from Android and
// publishes the result in the C2 device status (install, package,
// notifications, os).

/** What Android and the app report about installing on this device; null is unknown. */
internal data class InstallFacts(
    val api: Int,
    /** "Install unknown apps" for Minion (canRequestPackageInstalls). */
    val sourcePermission: Boolean?,
    /** UPDATE_PACKAGES_WITHOUT_USER_ACTION granted (a normal permission of the manifest). */
    val updatePermission: Boolean?,
    /** This copy carries the pinned Minion release certificate. */
    val selfSigned: Boolean,
    val policy: UpdatePolicy,
    /** Installer of record of Minion (API 30+), update owner (API 34+); null unknown or none reported. */
    val installer: String? = null,
    val updateOwner: String? = null,
    val ownPackage: String = "cc.nasz.minion",
    /** targetSdk of the installed build, and of the verified incoming update APK (null until it was read). */
    val targetSdk: Int? = null,
    val incomingTarget: Int? = null,
    /** The install backend: the ordinary PackageInstaller of a normal app (a controller comes later). */
    val backend: String = BACKEND_ORDINARY,
) {
    companion object {
        const val BACKEND_ORDINARY = "ordinary"
    }
}

/**
 * One effective capability: [state] is one of the [InstallCapabilities] states,
 * [reason] a stable reason code, [layer] the layer that decides it, [nextAction]
 * the shortest recovery in words ("" when nothing is to do), [detail] one line
 * for people.
 */
internal data class Capability(
    val state: String,
    val reason: String,
    val layer: String,
    val nextAction: String = "",
    val detail: String = "",
)

/**
 * Whether Android can update Minion without user action (AND-20), reported
 * apart from the outcome of any attempt: the facts it rests on, and [silent]
 * (null when a fact is unknown).
 */
internal data class SelfUpdateEligibility(
    val silent: Boolean?,
    val api: Int,
    /** An app updating itself is its own qualifying case. */
    val self: Boolean = true,
    val installer: String?,
    val updateOwner: String?,
    val permission: Boolean?,
    val sourcePermission: Boolean?,
    val incomingTarget: Int?,
    /** The floor of [api] (0: never silent, null: unverified Android release). */
    val targetFloor: Int?,
    val reason: String,
    /** The installed build's target, reported apart from the incoming one. */
    val installedTarget: Int? = null,
)

/** The notification facts of AND-21; null is unknown. */
internal data class NotificationFacts(
    /** POST_NOTIFICATIONS granted (always true before API 33) and the app's notifications on. */
    val permission: Boolean?,
    /** The install confirmation channel is not muted (null before it exists). */
    val channelEnabled: Boolean?,
    /** A television (no notification shade to rely on). */
    val television: Boolean = false,
) {
    /** Whether a posted notification can reach a person. */
    val deliverable: Boolean get() = permission == true && channelEnabled != false && !television
}

internal object InstallCapabilities {
    const val SILENT = "silent"
    /** Silent for some apps only (the ones Minion installed or owns), Android asks for the others. */
    const val CONDITIONAL = "conditional"
    const val USER_ACTION = "needs_user_action"
    const val BLOCKED = "blocked"
    const val UNKNOWN = "unknown"

    const val LAYER_ANDROID = "android"
    const val LAYER_SETTINGS = "android_settings"
    const val LAYER_DEVICE = "device_setting"
    const val LAYER_SIGNING = "signing"

    const val SOURCE_ACTION = "allow Minion under Install unknown apps (Minion screen: Allow Minion to install apps)"

    /**
     * A new app with the ordinary installer: Android always asks on the device
     * for a first install by a normal app. A missing source permission is no
     * veto: Android shows its own source setting in the same flow.
     */
    fun newApp(f: InstallFacts): Capability = when (f.sourcePermission) {
        false -> Capability(USER_ACTION, "source_permission_missing", LAYER_SETTINGS, SOURCE_ACTION,
            "Android asks for Install unknown apps, then for the install, on the device")
        else -> Capability(USER_ACTION, "first_install_needs_confirmation", LAYER_ANDROID, "confirm the install on the device",
            "Android asks on the device before a normal app installs a new app")
    }

    /**
     * An update of an installed app: before API 31 Android always asks; from
     * 31 silent when Minion is the installer of record (or the update owner
     * from 34) of that app, asked otherwise.
     */
    fun existingApp(f: InstallFacts): Capability = when {
        f.sourcePermission == false -> Capability(USER_ACTION, "source_permission_missing", LAYER_SETTINGS, SOURCE_ACTION,
            "Android asks for Install unknown apps, then for the update, on the device")
        f.api < 31 -> Capability(USER_ACTION, "android_version", LAYER_ANDROID, "confirm the update on the device",
            "Android ${androidName(f.api)} asks on the device for every update")
        f.updatePermission == false -> Capability(USER_ACTION, "update_permission_missing", LAYER_ANDROID,
            "confirm the update on the device", "Android withheld the update-without-confirmation permission")
        else -> Capability(CONDITIONAL, "silent_for_apps_minion_installed", LAYER_ANDROID, "",
            "silent for apps Minion installed or owns; Android asks for the others")
    }

    /** The silent self-update eligibility (AND-20). */
    fun eligibility(f: InstallFacts): SelfUpdateEligibility {
        val floor = UpdateChecks.silentTargetSdk(f.api)
        // Only the verified candidate's own target counts; the installed build's target never stands in (unknown).
        val incoming = f.incomingTarget
        val (silent, reason) = when {
            f.api < 31 -> false to "android_version"
            floor == null -> null to "android_release_unverified"
            f.updatePermission == false -> false to "update_permission_missing"
            f.sourcePermission == false -> false to "source_permission_missing"
            incoming == null -> null to "incoming_target_unknown"
            incoming < floor -> false to "incoming_target_below_floor"
            f.updatePermission == null || f.sourcePermission == null -> null to "permission_unknown"
            else -> true to "eligible"
        }
        return SelfUpdateEligibility(silent, f.api, true, f.installer, f.updateOwner, f.updatePermission,
            f.sourcePermission, incoming, floor, reason, f.targetSdk)
    }

    /**
     * Minion updating itself: the signed self-update. Off and an unsigned
     * build block it; otherwise the eligibility says whether Android asks.
     */
    fun selfUpdate(f: InstallFacts): Capability {
        if (f.policy == UpdatePolicy.OFF) {
            return Capability(BLOCKED, "updates_off", LAYER_DEVICE, "turn Updates on (Minion screen: Updates)",
                "updates are turned off on this device")
        }
        if (!f.selfSigned) {
            return Capability(BLOCKED, "not_release_signed", LAYER_SIGNING, "install the release-signed Minion APK once",
                "this copy is not signed with the Minion release key")
        }
        val e = eligibility(f)
        return when (e.silent) {
            true -> Capability(SILENT, "eligible", LAYER_ANDROID, "", "Android updates Minion without asking")
            false -> when (e.reason) {
                "source_permission_missing" -> Capability(USER_ACTION, e.reason, LAYER_SETTINGS, SOURCE_ACTION,
                    "Android asks for Install unknown apps, then for the update, on the device")
                "android_version" -> Capability(USER_ACTION, e.reason, LAYER_ANDROID, "confirm the update on the device",
                    "Android ${androidName(f.api)} asks on the device for every update")
                else -> Capability(USER_ACTION, e.reason, LAYER_ANDROID, "confirm the update on the device",
                    "Android asks on the device for this update")
            }
            null -> Capability(UNKNOWN, e.reason, LAYER_ANDROID, "", "Android may ask on the device for this update")
        }
    }

    /** The three capabilities by their C2 names. */
    fun all(f: InstallFacts): Map<String, Capability> =
        linkedMapOf("new_app" to newApp(f), "existing_app" to existingApp(f), "self_update" to selfUpdate(f))

    /**
     * Whether the screen offers the direct system settings action for the
     * source permission: whenever it is missing, independent of the update
     * policy and of the signing (AND-18).
     */
    fun offerSourceAction(f: InstallFacts): Boolean = f.sourcePermission == false

    fun androidName(api: Int) = when (api) {
        29 -> "10"
        30 -> "11"
        else -> "API $api"
    }
}
