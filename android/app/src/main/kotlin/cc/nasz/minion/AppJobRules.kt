package cc.nasz.minion

import java.io.File

// Pure rules of the app install jobs (AND-06, AND-41), free of Android types
// so the JVM unit tests cover them. AppInstaller feeds them what
// PackageInstaller and Package Manager report.

/** States of a job as the app reports them to the Worker (app-install-status.json). */
internal object AppJobState {
    const val QUEUED = "queued"
    const val CHECKING = "checking"
    const val INSTALLING = "installing"
    const val WAITING = "needs_confirmation_on_device"
    const val INSTALLED = "installed"
    const val ALREADY_INSTALLED = "already_installed"
    const val REFUSED = "refused"
    const val FAILED = "failed"
    const val DECLINED = "declined"
    const val CANCELLED = "cancelled"
    const val EXPIRED = "expired"
    const val INTERRUPTED = "interrupted"
    /** Recreation (D3): the lost session is being closed; then it is closed and the Worker is asked for a replacement. */
    const val CLOSING = "closing_session"
    const val RECREATE = "recreate_requested"

    val FINAL = setOf(INSTALLED, ALREADY_INSTALLED, REFUSED, FAILED, DECLINED, CANCELLED, EXPIRED, INTERRUPTED)

    fun final(state: String) = state in FINAL
}

/** One dispatched job of app-install-jobs.json (the Worker's hand-off). */
internal data class HandoffJob(
    val id: String,
    val generation: Int,
    /** The Worker's staged copy of the APK. */
    val path: String,
    val relPath: String,
    val sha256: String,
    val size: Long,
    val intent: String,
    val cancel: Boolean,
    val confirmDeadlineMs: Long,
    /** Only the Minion controller may install it (an explicitly unattended job, D11). */
    val unattended: Boolean = false,
    /** The Hub's authorization of the controller's facts for this generation (JSON), "" none yet. */
    val authorization: String = "",
    /** hub (a Hub admission) or local (a gesture in the Minion files browser, AND-02). */
    val source: String = "",
)

/** The actual SessionParams mode used for a personal Hub update-only job. */
internal enum class PersonalUpdateMode { PLATFORM_DEFAULT, USER_ACTION_REQUIRED, USER_ACTION_NOT_REQUIRED }

/** Redacted facts of a personal app update: no app identifiers, paths, or OS strings. */
internal data class PersonalUpdateFacts(
    val api: Int,
    val targetSdk: Int?,
    val installedCode: Long,
    val candidateCode: Long,
    val installerMatches: Boolean?,
    val updateOwnerPresent: Boolean?,
    val updateOwnerMatches: Boolean?,
    val sourcePermission: Boolean,
    val updatePermission: Boolean,
    val eligible: Boolean,
) {
    fun detail(session: Int, generation: Int, mode: PersonalUpdateMode, device: DeviceMoment): String =
        "session=$session generation=$generation sdk=$api target_sdk=$targetSdk installed_code=$installedCode candidate_code=$candidateCode " +
            "installer_matches=$installerMatches update_owner_present=$updateOwnerPresent update_owner_matches=$updateOwnerMatches " +
            "source_permission=$sourcePermission update_permission=$updatePermission eligible=$eligible requested=${mode.name.lowercase()} ${device.detail()}"
}

/**
 * The app's record of one job: what it reports and the Android mapping it
 * persists before the commit (session id and the Worker's generation).
 */
internal data class AppJob(
    val id: String,
    val generation: Int,
    val state: String,
    val reason: String = "",
    val reasonCode: String = "",
    val packageName: String = "",
    val versionCode: Long = 0,
    val versionName: String = "",
    val label: String = "",
    val signer: String = "",
    val installedCode: Long = 0,
    val newInstall: Boolean = false,
    /** The PackageInstaller session, -1 none. */
    val sessionId: Int = -1,
    /** The session was committed (Android owns the outcome). */
    val committed: Boolean = false,
    /** Wall-clock ms of the commit, of the confirmation request, of the last change. */
    val committedAt: Long = 0,
    val waitingSince: Long = 0,
    val updatedAt: Long = 0,
    /** A lost session was recreated once already. */
    val recreated: Boolean = false,
    /** Installed by the Minion controller (device owner) instead of the app (AND-05 managed path). */
    val managed: Boolean = false,
    /** The controller's signed facts (JSON {payload, sig}) waiting for the Hub's authorization. */
    val facts: String = "",
    /** The controller's signed result (JSON {payload, sig}). */
    val result: String = "",
    /** SHA-256 of the job's APK (the bytes the Worker hashed; Recheck A 10). */
    val sha256: String = "",
    /** Absent on older jobs, the ordinary interactive paths, and managed jobs. */
    val personalUpdateMode: PersonalUpdateMode? = null,
) {
    val final get() = AppJobState.final(state)
    val silentPersonalUpdate get() = !managed && personalUpdateMode == PersonalUpdateMode.USER_ACTION_NOT_REQUIRED
}

/** The minimal record of a PackageInstaller callback, persisted by the receiver before anything else (AND-41). */
internal data class CallbackRecord(
    val session: Int,
    val ourSession: Int,
    val jobId: String,
    val generation: Int,
    val status: Int,
    val message: String,
    val at: Long,
    /** EXTRA_OTHER_PACKAGE_NAME: the package Android names as blocking or conflicting ("" none). */
    val other: String = "",
) {
    /** One line per field; the message on one line, bounded; the other package as an optional ninth line. */
    fun encode(): String = listOf("v1", session, ourSession, jobId.replace('\n', ' '), generation, status, at,
        message.replace('\n', ' ').replace('\r', ' ').take(500), other.replace('\n', ' ').replace('\r', ' ').take(200))
        .joinToString("\n")

    companion object {
        fun decode(text: String): CallbackRecord? {
            val f = text.split('\n')
            if (f.size < 8 || f[0] != "v1") return null
            return runCatching {
                CallbackRecord(f[1].toInt(), f[2].toInt(), f[3], f[4].toInt(), f[5].toInt(), f[7], f[6].toLong(), f.getOrElse(8) { "" })
            }.getOrNull()
        }
    }
}

/**
 * The receiver's inbox: one file per callback, written (temporary file and
 * rename) before the receiver hands the callback on, and removed only after
 * the job's new state is stored. A callback that arrives while no process
 * holds the jobs (a cold receiver start, a death right after it) is applied
 * at the next recovery.
 */
internal class CallbackInbox(private val dir: File) {
    /** Persists [r]; throws on a full disk or another I/O error (the caller reports it). */
    fun persist(r: CallbackRecord): File {
        if (!dir.isDirectory) check(dir.mkdirs() || dir.isDirectory) { "cannot create the callback folder" }
        val target = File(dir, "cb-${r.at}-${r.session}-${System.nanoTime()}.txt")
        val temp = File(dir, ".${target.name}.tmp")
        try {
            temp.writeText(r.encode(), Charsets.UTF_8)
            check(temp.renameTo(target)) { "cannot store the callback" }
        } finally {
            temp.delete()
        }
        return target
    }

    /** The stored callbacks, oldest first; unreadable files are removed. */
    fun pending(): List<Pair<File, CallbackRecord>> {
        val files = dir.listFiles { f -> f.isFile && f.name.startsWith("cb-") && f.name.endsWith(".txt") }.orEmpty()
        return files.sortedBy { it.name }.mapNotNull { f ->
            val r = runCatching { CallbackRecord.decode(f.readText(Charsets.UTF_8)) }.getOrNull()
            if (r == null) {
                f.delete()
                null
            } else f to r
        }
    }

    fun remove(f: File?) {
        f?.delete()
    }
}

internal object AppJobRules {
    /**
     * Whether the installed APK is provably the job's bytes (Recheck A 10): both
     * digests known and equal; an unavailable digest (split APKs, unreadable)
     * is never a match.
     */
    fun installedIdentical(want: String?, have: String?): Boolean =
        !want.isNullOrBlank() && !have.isNullOrBlank() && UpdateChecks.normalizeDigest(want) == UpdateChecks.normalizeDigest(have)

    // PackageInstaller status codes (the public constants).
    const val STATUS_PENDING_USER_ACTION = -1
    const val STATUS_SUCCESS = 0
    const val STATUS_FAILURE_ABORTED = 3
    const val SILENT_UPDATE_REQUIRES_CONFIRMATION = "silent_update_requires_confirmation"
    const val SILENT_UPDATE_INELIGIBLE = "silent_update_ineligible"

    fun personalUpdateMode(h: HandoffJob, api: Int, silent: Boolean): PersonalUpdateMode? = when {
        h.source != "hub" || h.intent != AppInstallChecks.INTENT_UPDATE_ONLY || h.unattended -> null
        api < 31 -> PersonalUpdateMode.PLATFORM_DEFAULT
        silent -> PersonalUpdateMode.USER_ACTION_NOT_REQUIRED
        else -> PersonalUpdateMode.USER_ACTION_REQUIRED
    }

    /** Only an allowlisted category reaches the diagnostics journal, never the Android message or package. */
    fun callbackCategory(r: CallbackRecord): String = when {
        r.status == STATUS_PENDING_USER_ACTION -> "pending_user_action"
        InstallOutcome.permissionDenied(r.status, r.message) -> "permission_denied"
        else -> InstallOutcome.of(r.status, r.message, "", cancelRequested = false).code
    }

    /** What a callback does to its job. */
    sealed class Callback {
        /** Not this job's session or generation, or a repeat: nothing. */
        object Ignore : Callback()
        data class To(val state: String, val reason: String = "", val reasonCode: String = "", val abandon: Boolean = false) : Callback()
        /** Android asks on the device; the confirmation intent is in memory. */
        object Waiting : Callback()
        /** Android asked, but the confirmation intent is gone (a replayed callback): recreate once or interrupt. */
        object LostConfirmation : Callback()
    }

    /**
     * The effect of a callback on [job]. A finished job takes only a late
     * success (an install Android committed before the cancellation or the
     * expiry reached it); a repeated callback is ignored.
     */
    fun callback(job: AppJob?, r: CallbackRecord, hasConfirmIntent: Boolean): Callback {
        if (job == null || r.ourSession < 0 || r.ourSession != r.session || r.session != job.sessionId) return Callback.Ignore
        if (r.jobId.isNotEmpty() && r.jobId != job.id) return Callback.Ignore
        if (job.silentPersonalUpdate && (!job.committed || r.jobId != job.id || r.generation != job.generation)) return Callback.Ignore
        if (job.final) {
            return if (r.status == STATUS_SUCCESS && job.state in setOf(AppJobState.CANCELLED, AppJobState.EXPIRED, AppJobState.INTERRUPTED))
                Callback.To(AppJobState.INSTALLED, reasonCode = "installed_after_cancel")
            else Callback.Ignore
        }
        if (job.silentPersonalUpdate) {
            if (r.status == STATUS_PENDING_USER_ACTION) {
                return Callback.To(AppJobState.REFUSED, "Android requires confirmation for this update; no confirmation was opened",
                    SILENT_UPDATE_REQUIRES_CONFIRMATION, abandon = true)
            }
            if (InstallOutcome.permissionDenied(r.status, r.message)) {
                return Callback.To(AppJobState.REFUSED, "Android refused the silent update with Permission denied", "os_permission_denied")
            }
        }
        return when (r.status) {
            STATUS_PENDING_USER_ACTION -> when {
                job.state == AppJobState.WAITING && !hasConfirmIntent -> Callback.Ignore
                hasConfirmIntent -> Callback.Waiting
                else -> Callback.LostConfirmation
            }
            // The shared OS-result mapping (AND-03, AND-05): a bare abort is never a human refusal.
            else -> {
                val o = InstallOutcome.of(r.status, r.message, r.other, cancelRequested = false)
                when (o.kind) {
                    InstallOutcome.INSTALLED -> Callback.To(AppJobState.INSTALLED)
                    InstallOutcome.DECLINED -> Callback.To(AppJobState.DECLINED, o.reason, o.code)
                    InstallOutcome.CANCELLED -> Callback.To(AppJobState.CANCELLED, o.reason, o.code)
                    InstallOutcome.OS_BLOCKED -> Callback.To(AppJobState.REFUSED, o.reason, o.code)
                    else -> Callback.To(AppJobState.FAILED, o.reason, o.code)
                }
            }
        }
    }

    /** What recovery does with an unfinished job after a process start or a package replacement. */
    sealed class Recovery {
        object Installed : Recovery()
        /** Android still owns a committed session: wait for its result. */
        object Wait : Recovery()
        /** Abandon this job's own session (if any) and run the job again from the Worker's staged copy. */
        data class Recreate(val abandon: Int) : Recovery()
        data class Interrupt(val abandon: Int, val reason: String) : Recovery()
        /** Not started yet: it simply runs. */
        object Keep : Recovery()
    }

    /**
     * Recovery of [job]: first the installed package (version code and
     * signer), then the live session. A lost confirmation or an inactive
     * session is recreated once only, when the Worker still hands the job
     * over (its authority stands) and its staged bytes exist (they are
     * verified again when the job runs); otherwise the job ends with a
     * specific reason. Only this job's session is ever abandoned.
     */
    fun recover(
        job: AppJob, installedMatches: Boolean, sessionLive: Boolean, inHandoff: Boolean, stagedExists: Boolean,
        sessionCommitted: Boolean? = null,
    ): Recovery {
        if (job.final) return Recovery.Keep
        if (installedMatches && (job.committed || job.sessionId >= 0)) return Recovery.Installed
        if (job.sessionId < 0 && !job.committed) return Recovery.Keep
        if (job.committed && sessionLive && job.state == AppJobState.INSTALLING &&
            (!job.silentPersonalUpdate || sessionCommitted != false)) return Recovery.Wait
        val abandon = if (sessionLive) job.sessionId else -1
        return when {
            job.silentPersonalUpdate -> Recovery.Interrupt(abandon, "the silent update outcome could not be recovered")
            !inHandoff -> Recovery.Interrupt(abandon, "the Worker withdrew the job while Minion restarted")
            job.recreated -> Recovery.Interrupt(abandon, "the install could not be recovered after Minion restarted")
            !stagedExists -> Recovery.Interrupt(abandon, "the staged copy of the APK is gone")
            else -> Recovery.Recreate(abandon)
        }
    }

    /** A step of closing a lost session before a recreation (D3). */
    enum class Close { Inactive, Retry, GiveUp }

    /** Max attempts to close a lost session before the job ends. */
    const val CLOSE_ATTEMPTS = 5

    /**
     * Whether a lost session is confirmed inactive (Android no longer knows
     * it after it was abandoned), should be closed again, or will not close.
     */
    fun closeStep(sessionLive: Boolean, attempts: Int): Close = when {
        !sessionLive -> Close.Inactive
        attempts >= CLOSE_ATTEMPTS -> Close.GiveUp
        else -> Close.Retry
    }

    /**
     * The one job whose confirmation the device shows (one foreground prompt
     * at a time): the oldest waiting job with a confirmation intent.
     */
    fun promptJob(jobs: Collection<AppJob>, withIntent: Set<String>): AppJob? =
        jobs.filter { it.state == AppJobState.WAITING && it.id in withIntent }.minByOrNull { it.waitingSince }

    /** Whether a waiting job is past its confirmation deadline. */
    fun confirmationExpired(job: AppJob, deadlineMs: Long, now: Long): Boolean =
        job.state == AppJobState.WAITING && job.waitingSince > 0 && deadlineMs > 0 && now - job.waitingSince > deadlineMs

    /**
     * Whether another unfinished job holds [packageName] (Android installs one
     * session per package at a time): the later job waits.
     */
    fun packageBusy(jobs: Collection<AppJob>, self: String, packageName: String): Boolean =
        packageName.isNotEmpty() && jobs.any {
            it.id != self && !it.final && it.packageName == packageName &&
                it.state in setOf(AppJobState.INSTALLING, AppJobState.WAITING)
        }
}

/**
 * The managed path (AND-05, D11): which installer takes a job, and what a controller's job state means for
 * the app's job. Pure Kotlin.
 */
internal object ManagedRoute {
    enum class Route { ORDINARY, MANAGED, REFUSE }

    /**
     * An eligible controller (device owner, enrolled, set up and confirmed by the Hub) installs every job the
     * Hub can authorize ([hubController]); an explicitly unattended job without one is refused before Android
     * shows anything; every other job takes the ordinary installer.
     */
    fun route(unattended: Boolean, hubController: Boolean, controllerReady: Boolean, local: Boolean = false): Route = when {
        // A local gesture has no Hub admission to authorize: it stays with the ordinary installer (Codex verdict 5).
        local && !unattended -> Route.ORDINARY
        controllerReady && hubController && !local -> Route.MANAGED
        unattended -> Route.REFUSE
        else -> Route.ORDINARY
    }

    /** The app's final state of a controller job state, null while it is not final. */
    fun finalState(controllerState: String): String? = when (controllerState) {
        "installed" -> AppJobState.INSTALLED
        "already_installed" -> AppJobState.ALREADY_INSTALLED
        "refused" -> AppJobState.REFUSED
        "cancelled" -> AppJobState.CANCELLED
        "failed" -> AppJobState.FAILED
        "interrupted" -> AppJobState.INTERRUPTED
        else -> null
    }

    /** A refusal code of the controller that asks for a fresh copy (and so a fresh authorization). */
    fun restage(code: String, reason: String): Boolean = code == "authorization_refused" && reason.contains("too old")

    /** A refusal of an authorization for other facts: wait for the Hub's answer to the current ones (re-check B 11). */
    fun staleAuthorization(code: String, reason: String): Boolean =
        code == "authorization_refused" && reason.contains("another job, other bytes or another copy")

    /**
     * Re-check B residual 11: the hand-off may still carry the Hub's authorization of an earlier copy. It is handed to
     * the controller only when it authorizes the current facts: the same job, generation, nonce and digest.
     */
    fun authorizationMatches(authorization: String, facts: String): Boolean = runCatching {
        val dec = java.util.Base64.getDecoder()
        val a = cc.nasz.minion.shared.MiniJson.obj(String(dec.decode(cc.nasz.minion.shared.MiniJson.obj(authorization)["payload"] as String)))
        val f = cc.nasz.minion.shared.MiniJson.obj(String(dec.decode(cc.nasz.minion.shared.MiniJson.obj(facts)["payload"] as String)))
        a["id"] == f["job_id"] && a["generation"] == f["generation"] && a["nonce"] == f["nonce"] && a["sha256"] == f["sha256"] &&
            a["nonce"] is String
    }.getOrDefault(false)

    /** Re-check B residual 04: how long a managed job may hear nothing from the controller before it fails. */
    const val SILENT_LIMIT_MS = 10 * 60_000L

    fun silentTooLong(silentSince: Long, now: Long): Boolean = silentSince > 0 && now - silentSince > SILENT_LIMIT_MS

    const val REQUIRED_REASON = "an unattended install needs this device's Minion controller (a fully managed device enrolled " +
        "with the Hub's provisioning QR code); nothing was shown on the device"
    const val REQUIRED_CODE = "controller_required"
}
