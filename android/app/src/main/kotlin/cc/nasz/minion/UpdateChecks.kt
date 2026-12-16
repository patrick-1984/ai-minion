package cc.nasz.minion

import java.io.File
import java.nio.file.Files
import java.security.MessageDigest

// Pure checks of the APK self-update, free of Android types so the JVM unit
// tests cover them. ApkUpdater feeds them what Package Manager reports.

/** The device setting: the local veto over updates the Hub requests. */
internal enum class UpdatePolicy(val key: String, val label: String) {
    AUTOMATIC("automatic", "Automatic"),
    ASK("ask", "Ask on this screen"),
    OFF("off", "Off");

    companion object {
        fun of(key: String?): UpdatePolicy = entries.firstOrNull { it.key == key } ?: AUTOMATIC
    }
}

/**
 * apk-request.json: an APK the Go Worker downloaded, verified against the
 * signed release and staged in the app's private storage. The Worker writes
 * it only at an idle moment (or for Update now) and holds new sessions, so
 * its presence is the Worker's approval of the restart. [expiresAt] (epoch
 * ms, 0 none) bounds when the app may take it.
 */
internal data class PendingApk(
    val path: String,
    val versionCode: Long,
    val sha256: String,
    val version: String,
    val tag: String,
    val id: String,
    val approved: Boolean,
    val packageName: String = "cc.nasz.minion",
    val size: Long = 0,
    val expiresAt: Long = 0,
    /** The Worker's commit go-ahead (AND-38): idle again and new sessions held, or Update now. */
    val commitOk: Boolean = false,
    /** When the Worker gave it (epoch ms, 0 unknown). */
    val commitAt: Long = 0,
) {
    /** One install attempt belongs to exactly one staged file. */
    val key: String get() = "$id|$versionCode|$sha256"
}

/** What getPackageArchiveInfo says about the staged APK. */
internal data class ArchiveFacts(
    val packageName: String?,
    val versionCode: Long,
    /** SHA-256 (hex) of the DER encoding of each current signer. */
    val signers: List<String>,
    val multipleSigners: Boolean,
    val targetSdk: Int,
)

internal enum class Step { OFF, BLOCKED, WAIT_APPROVAL, WAIT_IDLE, WAIT_THROTTLE, INSTALL }

/**
 * Whether a person could see and answer the device at one moment: screen on,
 * keyguard, Doze and whether a Minion screen is in front (null: unknown).
 * Journaled with every update step and used to tell an install Android held
 * back in the background from one aborted for an unknown cause.
 */
internal data class DeviceMoment(
    val screenOn: Boolean?, val locked: Boolean?, val idle: Boolean?, val foreground: Boolean?, val deviceLocked: Boolean? = null,
) {
    /** Screen off, locked or Minion not in front: no OS install prompt can reach a person now. */
    val background: Boolean get() = screenOn == false || locked == true || foreground == false

    /** The screen is on and the keyguard is gone. */
    val unlocked: Boolean get() = screenOn != false && locked != true

    val positivelyLocked: Boolean get() = locked == true || deviceLocked == true
    val positivelyUnlocked: Boolean get() = screenOn == true && locked == false && deviceLocked == false

    fun detail(): String = "screen_on=$screenOn locked=$locked idle=$idle foreground=$foreground device_locked=$deviceLocked"
}

internal object UpdateChecks {
    /** Upper bound of an APK we stream into a session (the universal APK is tens of MB). */
    const val MAX_APK_BYTES = 512L shl 20

    /** Our own gap between silent installs; Android's throttle is 30 s of uptime per installer/package. */
    const val SILENT_GAP_MILLIS = 60_000L

    /** Automatic tries of one staged APK before it needs the owner. */
    const val MAX_TRIES = 3

    private val SHA256 = Regex("[0-9a-f]{64}")

    /** The restart impact of installing an update, shown inline (AND-38). */
    fun restartImpact(sessions: Int): String = when {
        sessions > 0 -> "Installing restarts Minion: the programs running in $sessions terminal " +
            (if (sessions == 1) "session end" else "sessions end") + "; kept sessions come back with their windows and folders."
        else -> "Installing restarts Minion; kept sessions come back with their windows and folders."
    }

    fun hex(bytes: ByteArray): String = bytes.joinToString("") { "%02x".format(it.toInt() and 0xff) }

    fun sha256(bytes: ByteArray): String = hex(MessageDigest.getInstance("SHA-256").digest(bytes))

    fun normalizeDigest(value: String): String = value.trim().lowercase()

    fun validDigest(value: String): Boolean = SHA256.matches(value)

    /** Why a request cannot be used at all, or null. [stageDir] is <state>/update/apk. */
    fun pendingProblem(pending: PendingApk, stageDir: File, expectedPackage: String): String? {
        if (pending.id.isBlank()) return "the update request has no id"
        if (pending.tag.isBlank()) return "the update request has no release tag"
        if (!validDigest(pending.sha256)) return "the update request has no valid SHA-256"
        if (pending.versionCode <= 0) return "the update request has no version code"
        if (pending.packageName != expectedPackage) return "the update request is for another app (${pending.packageName})"
        return pathProblem(pending.path, stageDir)
    }

    /**
     * A request the app did not take before its expiry is left to the Worker,
     * which withdraws it; once taken (reported as installing or waiting for a
     * confirmation) it stays valid until the Worker removes it.
     */
    fun expired(expiresAt: Long, now: Long, taken: Boolean): Boolean = !taken && expiresAt > 0 && now > expiresAt

    /**
     * What `worker apk-verify` authenticated (Sigstore over the staged
     * checksums.txt, offline) must be exactly what the request names and what
     * the open file holds.
     */
    fun verifiedProblem(
        pending: PendingApk, tag: String, versionCode: Long, sha256: String, size: Long, sameFile: Boolean, fileSize: Long,
    ): String? {
        if (tag != pending.tag) return "the signed release is ${tag.ifBlank { "unknown" }}, the request names ${pending.tag}"
        if (versionCode != pending.versionCode) return "the signed release has version code $versionCode, the request ${pending.versionCode}"
        if (normalizeDigest(sha256) != pending.sha256) return "the staged APK is not the one the signed checksums list"
        if (!sameFile) return "the signed check covered another file"
        if (size != fileSize || pending.size > 0 && pending.size != fileSize) return "the staged APK has another size than the signed release"
        return null
    }

    /**
     * The staged file must be a plain .apk directly inside the update folder:
     * no symlink, no "..", no other folder of the app.
     */
    fun pathProblem(path: String, updateDir: File): String? {
        if (path.isBlank() || !path.startsWith("/")) return "the staged update path is not absolute"
        val file = File(path)
        if (!file.name.endsWith(".apk") || file.name.startsWith(".")) return "the staged update is not an .apk file"
        if (path.split('/').any { it == "." || it == ".." }) return "the staged update path is not plain"
        // Compare the folders resolved (on Android /data/user/0 is a link to
        // /data/data), and refuse a link as the file itself.
        val parent = runCatching { file.parentFile?.canonicalFile }.getOrNull() ?: return "the staged update path cannot be resolved"
        val dir = runCatching { updateDir.canonicalFile }.getOrNull() ?: return "the update folder cannot be resolved"
        if (parent != dir) return "the staged update is outside the app's update folder"
        if (Files.isSymbolicLink(file.toPath())) return "the staged update is a link"
        return null
    }

    /**
     * The defense-in-depth check of the APK against the app: same package,
     * the version the Worker verified, strictly newer than the running app,
     * exactly one signer and that signer is the pinned release certificate.
     */
    fun archiveProblem(
        facts: ArchiveFacts?,
        pending: PendingApk,
        expectedPackage: String,
        installedCode: Long,
        pinned: String,
    ): String? {
        if (facts == null) return "Android cannot read the staged APK"
        if (facts.packageName != expectedPackage) return "the APK is for another app (${facts.packageName ?: "unknown"})"
        if (facts.versionCode != pending.versionCode) {
            return "the APK has version code ${facts.versionCode}, the Worker expected ${pending.versionCode}"
        }
        if (facts.versionCode <= installedCode) {
            return "the APK (version code ${facts.versionCode}) is not newer than this app ($installedCode)"
        }
        val pin = normalizeDigest(pinned)
        if (!validDigest(pin)) return "this app has no pinned signing certificate"
        if (facts.multipleSigners || facts.signers.size != 1) return "the APK must have exactly one signer"
        if (normalizeDigest(facts.signers[0]) != pin) return "the APK is not signed with the Minion release key"
        return null
    }

    /** Whether this app itself carries the pinned certificate (a debug build does not). */
    fun selfSigned(signers: List<String>, pinned: String): Boolean {
        val pin = normalizeDigest(pinned)
        return validDigest(pin) && signers.map(::normalizeDigest) == listOf(pin)
    }

    /**
     * The lowest targetSdk of the incoming APK that Android accepts for an
     * update without user action (AND-20; setRequireUserAction javadoc and
     * AOSP): 29 on Android 12/12L (API 31/32), 30 on 13 (33), 31 on 14 (34),
     * 33 on 15 (35), 34 on 16 (36) and 35 on API 37. 0: never silent (before
     * API 31); null: a later Android release this build has not verified
     * (unknown, never guessed).
     */
    fun silentTargetSdk(sdkInt: Int): Int? = when {
        sdkInt < 31 -> 0
        sdkInt <= 32 -> 29
        sdkInt == 33 -> 30
        sdkInt == 34 -> 31
        sdkInt == 35 -> 33
        sdkInt == 36 -> 34
        sdkInt == 37 -> 35
        else -> null
    }

    /** A self-update qualifies independently of the installer of record. */
    fun commitSilently(facts: InstallFacts, forceUserAction: Boolean, beforePreparation: Boolean = false): Boolean {
        if (forceUserAction) return false
        val eligibility = InstallCapabilities.eligibility(facts)
        // Scheduling can count the silent gap before reading the APK if only its target is unknown.
        return eligibility.silent == true || beforePreparation && eligibility.reason == "incoming_target_unknown" &&
            eligibility.permission == true && eligibility.sourcePermission == true
    }

    /**
     * How long to wait before the next silent commit, from the last one.
     * Uptime restarts at boot, so a record of another boot does not count.
     */
    fun throttleWait(lastUptime: Long, lastBoot: Int, nowUptime: Long, nowBoot: Int, gap: Long = SILENT_GAP_MILLIS): Long {
        if (lastUptime <= 0 || lastBoot != nowBoot || lastUptime > nowUptime) return 0
        return maxOf(0, lastUptime + gap - nowUptime)
    }

    /**
     * What to do with a staged, valid APK. [liveSessions] is the Worker's
     * session count (-1 unknown). [userRequested]: the owner pressed Install
     * update on this screen, which is the approval for everything but Off.
     *
     * The install-source permission is no prerequisite (AND-18): without it
     * Android shows its own source setting and confirmation for the attempt,
     * and on Android 10/11 (API 29/30) the attempt goes straight to the OS
     * confirmation, without a Minion approval step first. The silent-update
     * throttle applies only where Android can update silently (API 31+).
     */
    fun decide(
        policy: UpdatePolicy,
        selfSigned: Boolean,
        sdkInt: Int,
        liveSessions: Int,
        approved: Boolean,
        userRequested: Boolean,
        throttleWait: Long,
        /** The session asks for no user action: only then Android's silent-update gap applies. */
        silent: Boolean = true,
    ): Pair<Step, String> = when {
        policy == UpdatePolicy.OFF -> Step.OFF to "updates are turned off on this device"
        !selfSigned -> Step.BLOCKED to "this copy of the app is not signed with the Minion release key"
        // An approval (legacy Ask's press) is no scheduling exemption: Android's silent-update gap still applies.
        userRequested && silent && sdkInt >= 31 && throttleWait > 0 ->
            Step.WAIT_THROTTLE to "waiting ${(throttleWait + 999) / 1000} s before the next silent update"
        userRequested -> Step.INSTALL to ""
        policy == UpdatePolicy.ASK -> Step.WAIT_APPROVAL to "waiting for Install update on this device"
        liveSessions != 0 && !approved ->
            Step.WAIT_IDLE to if (liveSessions < 0) "waiting for the Worker's session list" else
                "waiting until no terminal session runs ($liveSessions running), or approve the restart"
        silent && sdkInt >= 31 && throttleWait > 0 -> Step.WAIT_THROTTLE to "waiting ${(throttleWait + 999) / 1000} s before the next silent update"
        else -> Step.INSTALL to ""
    }
}

/**
 * Recovery of the self-update attempt (AND-03) after a process start or a
 * package replacement, when the confirmation intent of the old process is
 * gone: first the installed version, then the session Android still holds.
 * Never a time-based guess, never a second prompt after one was shown.
 */
internal object SelfUpdateRules {
    sealed class Recovery {
        object Installed : Recovery()
        /** Android still owns the session (committed, or its confirmation was shown and may still be open): wait. */
        object Wait : Recovery()
        /** No Android decision was possible yet (not committed, or no prompt was ever shown): abandon and run again. */
        object Retry : Recovery()
        data class Final(val state: String, val code: String, val reason: String, val abandon: Boolean) : Recovery()
        object Keep : Recovery()
    }

    fun recover(
        state: String, committed: Boolean, sessionLive: Boolean, installed: Boolean, uiAppeared: Boolean, recreated: Boolean,
    ): Recovery {
        // A terminal attempt is immutable: a later, unrelated upgrade never rewrites its outcome (Gate A #14).
        if (state in TERMINAL) return Recovery.Keep
        if (installed && (state == ApkUpdater.INSTALLING || state == ApkUpdater.NEEDS_CONFIRMATION || state == ApkUpdater.UNKNOWN || committed)) {
            return Recovery.Installed
        }
        return when (state) {
            ApkUpdater.INSTALLING, ApkUpdater.UNKNOWN -> when {
                !committed -> Recovery.Retry
                sessionLive -> Recovery.Wait
                else -> Recovery.Final(ApkUpdater.INTERRUPTED, "session_lost",
                    "Android ended the install session without a result Minion received", abandon = false)
            }
            ApkUpdater.NEEDS_CONFIRMATION -> when {
                // Android's own confirmation outlives Minion's process: an answer still reaches the receiver.
                uiAppeared && sessionLive -> Recovery.Wait
                uiAppeared -> Recovery.Final(ApkUpdater.ABORTED, "aborted_after_prompt",
                    "the install ended after Android's confirmation was shown; the cause is unknown", abandon = false)
                !recreated -> Recovery.Retry
                else -> Recovery.Final(ApkUpdater.INTERRUPTED, "confirmation_lost",
                    "Android's confirmation was lost twice when Minion restarted", abandon = sessionLive)
            }
            else -> Recovery.Keep
        }
    }

    /**
     * A committed session that Android no longer lists and that left no
     * result: lost only when two checks apart agree (a result may be on its
     * way between them) and the update is not installed.
     */
    /**
     * Whether the Worker's go-ahead counts (Gate A #7): granted, and after this
     * process reported the prepared attempt ready ([readyAt], never restored
     * across a restart).
     */
    fun commitGranted(commitOk: Boolean, commitAt: Long, readyAt: Long, now: Long = commitAt): Boolean =
        commitOk && readyAt > 0 && commitAt >= readyAt && now - commitAt <= COMMIT_LEASE_MS

    /**
     * The go-ahead's lease (Recheck A 07): the Worker renews it while it holds new
     * sessions; one it could not take back (a failed write, a restart) expires.
     */
    const val COMMIT_LEASE_MS = 30_000L

    /** What the next evaluation of a decided (Install) attempt does (Recheck A #3). */
    enum class Next { PREPARE, COMMIT, WAIT_GO_AHEAD, EXHAUSTED }

    /**
     * The retry limit applies only to starting another preparation: an already
     * prepared session always completes once the go-ahead is granted.
     */
    fun next(prepared: Boolean, granted: Boolean, tries: Int, userRequested: Boolean): Next = when {
        prepared && granted -> Next.COMMIT
        prepared -> Next.WAIT_GO_AHEAD
        tries < UpdateChecks.MAX_TRIES || userRequested -> Next.PREPARE
        else -> Next.EXHAUSTED
    }

    /** Whether a press of Install update approves [candidate]: bound to the request it named (Recheck A 19). */
    fun approves(userRequested: Boolean, boundKey: String?, candidate: String): Boolean =
        userRequested && (boundKey == null || boundKey == candidate)

    /** The migration of the legacy Ask (AND-38): Ask becomes Automatic; Automatic and a deliberate Off stay. */
    fun migratedPolicy(current: UpdatePolicy): UpdatePolicy = if (current == UpdatePolicy.ASK) UpdatePolicy.AUTOMATIC else current

    /** The reason code of an install Android held back while nobody could answer the device. */
    const val OS_BLOCKED_BACKGROUND = "os_blocked_background"

    /**
     * Whether an install result means Android refused it only because the
     * device was locked, its screen off or Minion in the background (some
     * vendor builds, for example HyperOS, abort a background commit with
     * "INSTALL_FAILED_ABORTED: Permission denied" without asking): an abort
     * naming "Permission denied", or a confirmation that could not be shown,
     * while [background]. A cancellation Minion asked for never counts.
     */
    fun blockedInBackground(status: Int?, message: String, confirmationUnavailable: Boolean, cancelRequested: Boolean, background: Boolean): Boolean =
        background && !cancelRequested && (confirmationUnavailable || permissionDenied(status, message))

    private fun permissionDenied(status: Int?, message: String): Boolean = status == InstallOutcome.FAILURE_ABORTED &&
        message.trim().let { it.equals("INSTALL_FAILED_ABORTED: Permission denied", ignoreCase = true) ||
            it.equals("Permission denied", ignoreCase = true) }

    const val OS_PERMISSION_DENIED = "os_permission_denied"

    /** What an abort naming "Permission denied" leads to. */
    enum class Denied { NONE, RETRY_WITH_USER_ACTION, HOLD_UNTIL_UNLOCK, WAIT_FOR_SILENT_RETRY, MANAGED_RECOVERY, FINAL }

    /** One automatic silent retry of this exact update request. */
    enum class SilentRetry { NONE, QUEUED, SPENT }

    fun silentRetryRequiresNoPrompt(retry: SilentRetry, userRequested: Boolean): Boolean =
        retry == SilentRetry.SPENT && !userRequested

    fun silentRetryInterrupted(retry: SilentRetry, userRequested: Boolean, sessionCommitted: Boolean?): Boolean =
        silentRetryRequiresNoPrompt(retry, userRequested) && sessionCommitted == false

    /**
     * A denied silent session can use managed recovery or run once with confirmation if Android did
     * not already request it. An originally interactive session can wait for
     * unlock if Android denied it in the background without requesting UI.
     */
    fun onDenied(
        status: Int?, message: String, cancelRequested: Boolean, askedSilent: Boolean, background: Boolean,
        uiRequested: Boolean, forceUserAction: Boolean, lockedAtCommit: Boolean = false,
        silentRetry: SilentRetry = SilentRetry.NONE, userRequested: Boolean = false, controllerReady: () -> Boolean = { false },
    ): Denied = when {
        cancelRequested || !permissionDenied(status, message) -> Denied.NONE
        uiRequested || forceUserAction -> Denied.FINAL
        askedSilent && controllerReady() -> Denied.MANAGED_RECOVERY
        askedSilent && silentRetryRequiresNoPrompt(silentRetry, userRequested) -> Denied.FINAL
        askedSilent && lockedAtCommit && silentRetry == SilentRetry.NONE && !userRequested -> Denied.WAIT_FOR_SILENT_RETRY
        askedSilent -> Denied.RETRY_WITH_USER_ACTION
        background -> Denied.HOLD_UNTIL_UNLOCK
        else -> Denied.FINAL
    }

    /** What may run an attempt held back in the background again. */
    enum class Wake { UNLOCKED, SCREEN_OPENED }

    /**
     * Whether such an attempt runs again now: once by itself when the device
     * is unlocked, and whenever the Minion screen opens on an unlocked device
     * (a person is in front of it; the notification opens it). Never while
     * locked, so the one automatic try is not spent where it cannot work.
     */
    fun retryAfterBlock(trigger: Wake, autoRetried: Boolean, unlocked: Boolean): Boolean =
        unlocked && (trigger == Wake.SCREEN_OPENED || !autoRetried)

    /**
     * Whether the one automatic try is used up after another hold-back: only
     * a run an unlock started that was committed on an unlocked device counts
     * (one that waited, for example for Android's gap, until the device was
     * locked again keeps the try for the next unlock).
     */
    fun autoTrySpent(autoRetried: Boolean, unlockRetry: Boolean, committedLocked: Boolean): Boolean =
        autoRetried || unlockRetry && !committedLocked

    /** Whether a cold receiver is delivering a result of [sessionId] right now (Gate A #2). */
    fun deliveringFor(sessionId: Int, inFlight: Set<Int>): Boolean = sessionId >= 0 && sessionId in inFlight

    /** The states that end an attempt (ApkUpdater's final outcomes). */
    val TERMINAL = setOf(
        ApkUpdater.INSTALLED, ApkUpdater.DECLINED, ApkUpdater.CANCELLED, ApkUpdater.REFUSED, ApkUpdater.FAILED,
        ApkUpdater.INTERRUPTED, ApkUpdater.OS_BLOCKED, ApkUpdater.ABORTED, ApkUpdater.INCOMPATIBLE,
    )

    fun lost(committed: Boolean, sessionLive: Boolean, goneBefore: Boolean, installed: Boolean): Boolean =
        committed && !sessionLive && goneBefore && !installed
}

/**
 * The one lock of the device's update setting (Recheck A #4, #12): a change of the
 * setting, the Ask migration's read-modify-write and the final read of the
 * setting together with the commit run one at a time, so a deliberate Off is
 * never overwritten and never lands between the final check and the commit.
 */
internal class PolicyGate(private val read: () -> String?, private val write: (String) -> Boolean) {
    private val lock = Any()

    fun policy(): UpdatePolicy = synchronized(lock) { UpdatePolicy.of(read()) }

    fun set(policy: UpdatePolicy): Boolean = synchronized(lock) { write(policy.key) }

    /** Applies the Ask migration once ([mark] stores the acknowledgement with the new value); returns the result. */
    fun migrate(mark: (String) -> Boolean): Boolean = synchronized(lock) {
        mark(SelfUpdateRules.migratedPolicy(UpdatePolicy.of(read())).key)
    }

    /** Runs [block] with the setting as it is now; a change waits until [block] returned (the commit included). */
    fun <T> withPolicy(block: (UpdatePolicy) -> T): T = synchronized(lock) { block(UpdatePolicy.of(read())) }
}
