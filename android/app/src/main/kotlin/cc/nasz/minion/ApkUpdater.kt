package cc.nasz.minion

import android.annotation.SuppressLint
import android.app.ActivityManager
import android.app.KeyguardManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.provider.Settings
import android.system.Os
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.nio.charset.StandardCharsets.UTF_8
import java.security.MessageDigest
import java.time.Instant
import java.time.OffsetDateTime
import java.util.concurrent.Executors

/** What the Minion screen shows about updates. */
internal data class UpdateView(
    val policy: UpdatePolicy = UpdatePolicy.AUTOMATIC,
    /** Install unknown apps is allowed for Minion (a fact, never a gate: AND-18). */
    val canInstall: Boolean = true,
    val selfSigned: Boolean = true,
    /** The attempt state, "" without a staged update (see [ApkUpdater] for the list). */
    val state: String = "",
    val version: String = "",
    val reason: String = "",
    /** The Install update button: the owner may start a staged install the policy holds (Ask, a busy session). */
    val offer: Boolean = false,
    val sessions: Int = -1,
    val lastResult: String = "",
    /** The signed candidate the Worker staged ("" none): its attempt key, bound by actions on it (D14). */
    val requestKey: String = "",
    /** The Worker still holds the request (the candidate is staged now). */
    val requestPresent: Boolean = false,
)

/**
 * The Kotlin half of the APK self-update (docs: minion-android-update DESIGN
 * section 2.6 with the review corrections). The Go side is
 * internal/worker/agent/selfupdate_apk.go; files in `<state>/update/`:
 *
 * - In: `apk-pending.json` (`id`, `tag`, `version`, `version_code`, `package`,
 *   `path` in `apk/`, `sha256`, `size`, `now`, `approved`, `expires_at`). The
 *   Worker writes it at an idle moment (or for Update now), holds new sessions
 *   meanwhile and removes it to withdraw. The app must take it (report any
 *   attempt state for its id) before `expires_at`.
 * - Out: `apk-status.json`, rewritten when it changes: `ready` and
 *   `block_reason` (the update block the Hub shows), `app_version_code`,
 *   `package` (installer of record from API 30 and update owner from API 34,
 *   absent when unknown), `eligibility` (whether Android can update Minion
 *   silently, apart from any outcome, AND-20) and `attempt` {`id`, `state`,
 *   `final`, `reason`, `reason_code`, the OS status and message, the blocking
 *   package, whether Android's UI was requested and appeared, an explicit
 *   cancellation, the timestamps and the installed version}. The Worker ends
 *   the update when `final` is true. Outcomes also go to `apk-history.jsonl`
 *   (last 50).
 *
 * AND-03: the session id is stored before anything is written to the session
 * and the commit is recorded before it happens; a result is stored by the
 * receiver before it is applied (self-update/callbacks) and applied again at
 * the next start when the process died first. At start the attempt is
 * reconciled (installed version, live session, stored results) before any
 * session is abandoned. Outcomes stay apart (InstallOutcome): installed,
 * declined in Android's confirmation, cancelled, interrupted, blocked by
 * Android, aborted without a named cause, incompatible. Only an attempt that
 * Android could not have decided yet (never committed, or whose confirmation
 * was never shown) runs again by itself; every other ambiguous end stays
 * visible for a remote Retry and never brings the prompt back.
 *
 * Every process of the app's user can rewrite those files, so the request's
 * digest is not trusted alone: `worker apk-verify` (a fresh process of the
 * installed libminion.so) authenticates the staged checksums.txt offline, the
 * bytes streamed into the session must hash to that digest, and the APK must
 * carry the pinned release certificate and a strictly higher version code.
 */
internal class ApkUpdater private constructor(context: Context) : PendingActions.Owner {
    private val app = context.applicationContext
    private val work = Executors.newSingleThreadExecutor()
    private val preferences = app.getSharedPreferences("updater", Context.MODE_PRIVATE)
    private val updateDir = File(app.noBackupFilesDir, "state/update")
    private val stageDir = File(updateDir, "apk")
    private val native = NativeWorker(app)
    private val inbox = inbox(app)

    @Volatile var view = UpdateView()
        private set

    /** Called (any thread) when [view] changed. */
    @Volatile var onChange: (() -> Unit)? = null

    // Owned by the work thread.
    private var attempt: Attempt? = null
    private var liveSessions = -1
    private var active = false
    private var canInstall = true
    private var selfSigned = true
    private var installedCode = 0L
    private var lastStatus = ""
    private var requestPresent = false
    /** The device was unlocked while a background commit was in flight (work thread). */
    private var unlockSeen = false
    /** A store of the attempt failed since the flag was last cleared (Gate A #3: a stored result is kept then). */
    private var saveFailed = false
    /** The committed session was missing at the last check (AND-03: lost only when two checks agree). */
    private var sessionGone = false
    /** targetSdk of the staged incoming APK, once read (AND-20). */
    @Volatile var incomingTarget: Int? = null
        private set

    init {
        work.execute { safely { reconcile() } }
    }

    // ---- entry points -------------------------------------------------------

    /** From the Worker service tick (every 4 s): the newest status report. */
    fun poll(report: JSONObject?, active: Boolean) {
        val sessions = report?.optInt("sessions", -1) ?: -1
        work.execute {
            safely {
                this.active = active
                liveSessions = sessions
                evaluate(requestedNow = false)
            }
        }
    }

    /** The screen opened or came back from Settings: re-read readiness. */
    fun refresh() = work.execute { safely { evaluate(requestedNow = false) } }

    /**
     * The Minion screen is in front: an attempt Android held back in the
     * background runs again now (a person is there), else as [refresh].
     */
    fun opened() = work.execute { safely { if (!wake(SelfUpdateRules.Wake.SCREEN_OPENED)) evaluate(requestedNow = false) } }

    /** The screen turned on or the device was unlocked: the one automatic try of a held-back attempt. */
    fun unlocked() = work.execute {
        safely {
            if (attempt?.silentRetry == SelfUpdateRules.SilentRetry.QUEUED) evaluate(requestedNow = false)
            else wake(SelfUpdateRules.Wake.UNLOCKED)
        }
    }

    fun setPolicy(policy: UpdatePolicy) {
        // Gate A #12: stored at once, on the caller's thread, so the final decision before a commit sees it even
        // while the work thread prepares an APK; the evaluation follows.
        gate.set(policy)
        work.execute { safely { evaluate(requestedNow = false) } }
    }

    /** The Install update button: starts a staged install the policy holds. */
    fun installNow(key: String? = null) = work.execute {
        safely {
            // An action bound to one signed candidate never starts another one (D14); the binding is checked again
            // against the request read in the evaluation, so a replacement never inherits it (Recheck A 19).
            if (key != null && attempt?.key != key) return@safely
            evaluate(requestedNow = true, boundKey = key)
        }
    }

    /** The commit result from [InstallStatusReceiver], already stored in [stored] (null when storing failed). */
    fun onStatus(intent: Intent, stored: File?) = work.execute {
        safely {
            saveFailed = false
            val extras = runCatching { intent.extras?.keySet()?.sorted()?.joinToString(",") }.getOrNull().orEmpty()
            status(
                intent.getIntExtra(InstallStatusReceiver.EXTRA_OUR_SESSION, -1),
                intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -2),
                if (intent.hasExtra(PackageInstaller.EXTRA_STATUS)) intent.getIntExtra(PackageInstaller.EXTRA_STATUS, InstallOutcome.FAILURE) else null,
                intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty(),
                intent.getStringExtra(PackageInstaller.EXTRA_OTHER_PACKAGE_NAME).orEmpty(),
                confirmIntent(intent),
                extras,
            )
            // Gate A #3: the stored result goes only once its outcome is stored; otherwise a later drain applies it.
            if (!saveFailed) inbox.remove(stored)
            stored?.let { delivering.remove(it.name) }
            inFlightSessions.remove(intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -2))
            publish()
        }
    }

    // PendingActions.Owner: the shared handler launched the confirmation, or could not.
    override fun launched(key: String) = work.execute {
        safely {
            val a = attempt ?: return@safely
            if (key != actionKey(a)) return@safely
            setAttempt(a.copy(uiAppeared = true, uiAt = System.currentTimeMillis()))
            publish()
        }
    }

    override fun unavailable(key: String, problem: String) = work.execute {
        safely {
            val a = attempt ?: return@safely
            if (key != actionKey(a)) return@safely
            if (a.sessionId >= 0) runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
            val device = deviceMoment()
            journal("update_confirmation_unavailable", "id=${a.id} session=${a.sessionId} ${device.detail()}")
            if (!a.forceUserAction && SelfUpdateRules.blockedInBackground(null, problem, confirmationUnavailable = true, cancelRequested = a.cancelRequested,
                    background = device.background)) {
                heldBack(a, device)
            } else {
                finish(a, INTERRUPTED, "confirmation_unavailable", problem)
            }
            publish()
        }
    }

    // ---- state --------------------------------------------------------------

    /** The update setting behind its one lock (Recheck A #4, #12). */
    private val gate = PolicyGate({ preferences.getString(POLICY, null) }, { preferences.edit().putString(POLICY, it).commit() })

    private fun policy() = gate.policy()

    private fun pending(): PendingApk? {
        val candidate = readPendingFile() ?: return null
        // Any attempt state written for its id tells the Worker it is taken.
        val taken = attempt?.key == candidate.key
        // Not taken in time: the Worker withdraws it and reports the failure.
        if (UpdateChecks.expired(candidate.expiresAt, System.currentTimeMillis(), taken)) return null
        val problem = UpdateChecks.pendingProblem(candidate, stageDir, app.packageName) ?: return candidate
        val refused = Attempt.of(candidate).copy(state = REFUSED, reason = problem)
        if (attempt?.key != refused.key || attempt?.state != REFUSED) finish(refused, REFUSED, "refused_by_check", problem)
        return null
    }

    private fun readPendingFile(): PendingApk? {
        val file = File(updateDir, REQUEST_FILE)
        if (!file.isFile || file.length() > 64 * 1024) return null
        return runCatching { parsePending(JSONObject(file.readText(UTF_8))) }.getOrNull()
    }

    private fun parsePending(json: JSONObject): PendingApk? {
        val path = json.optString("path")
        if (path.isBlank()) return null
        val expires = json.optString("expires_at")
        return PendingApk(
            path = path,
            versionCode = json.optLong("version_code", 0),
            sha256 = UpdateChecks.normalizeDigest(json.optString("sha256")),
            version = json.optString("version"),
            tag = json.optString("tag"),
            id = json.optString("id"),
            // The Worker writes a request only at an idle moment or for Update
            // now, with new sessions held: its presence approves the restart.
            approved = json.optBoolean("approved", true),
            packageName = json.optString("package"),
            size = json.optLong("size", 0),
            // Unreadable: treated as already expired unless taken.
            expiresAt = if (expires.isBlank()) 0 else
                runCatching { OffsetDateTime.parse(expires).toInstant().toEpochMilli() }.getOrDefault(1),
            commitOk = json.optBoolean("commit_ok", false),
            commitAt = json.optString("commit_at").takeIf { it.isNotBlank() }
                ?.let { runCatching { OffsetDateTime.parse(it).toInstant().toEpochMilli() }.getOrNull() } ?: 0,
        )
    }

    private fun readiness() {
        canInstall = app.packageManager.canRequestPackageInstalls()
        val own = packageInfo()
        installedCode = own?.longVersionCode ?: 0
        selfSigned = UpdateChecks.selfSigned(signers(own), BuildConfig.SIGNING_CERT_SHA256)
    }

    /** Stored results that no live delivery is applying right now (a process that died first left them). */
    private fun drainInbox() {
        val stored = synchronized(delivering) { inbox.pending().filter { it.first.name !in delivering } }
        for ((file, r) in stored) {
            saveFailed = false
            status(r.ourSession, r.session, r.status, r.message, r.other, null, "stored")
            if (!saveFailed) inbox.remove(file)
        }
    }

    /** Recovery must wait for an in-flight result or one whose transition could not be stored. */
    private fun resultPending(sessionId: Int): Boolean = sessionId >= 0 && synchronized(delivering) {
        SelfUpdateRules.deliveringFor(sessionId, inFlightSessions) || inbox.pending().any { it.second.session == sessionId }
    }

    private fun evaluate(requestedNow: Boolean, boundKey: String? = null) {
        migrateAsk()
        readiness()
        drainInbox()
        val p = pending()
        requestPresent = p != null
        var a = attempt
        if (p == null) {
            // The candidate went (withdrawn or never staged): its facts go with it.
            incomingTarget = null
            if (a != null && a.state == NEEDS_CONFIRMATION && a.sessionId >= 0) {
                // The Worker withdrew the update while Android asks: an explicit cancellation of that one session.
                setAttempt(a.copy(cancelRequested = true))
                runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
                finish(a.copy(cancelRequested = true), CANCELLED, "withdrawn", "the Worker withdrew the update request")
            } else if (a != null && (a.state in WAITING || a.state == WAITING_UNLOCK)) {
                PendingActions.cancelNotice(app, noticeKey(a))
                // The Worker withdrew the update (or never staged one): drop a
                // waiting attempt, keep a final outcome for the status screen.
                setAttempt(null)
            }
            publish()
            return
        }
        val userRequested = SelfUpdateRules.approves(requestedNow, boundKey, p.key)
        if (a == null || a.key != p.key) {
            a = Attempt.of(p).copy(createdAt = System.currentTimeMillis())
            setAttempt(a)
            incomingTarget = null
        }
        if (p.versionCode <= installedCode) {
            // A terminal outcome stays as it was (Gate A #14).
            if (a.state !in FINAL) finish(a, INSTALLED, "installed", "")
            publish()
            return
        }
        if (a.committed && (a.state == INSTALLING || a.state == UNKNOWN || a.state == NEEDS_CONFIRMATION)) {
            // AND-03: no time limit infers a loss or a refusal; the session Android lists decides.
            val live = a.sessionId >= 0 && (sessionLive(a.sessionId) || resultPending(a.sessionId))
            if (SelfUpdateRules.lost(a.committed, live, sessionGone, installed = false)) {
                sessionGone = false
                if (a.state == NEEDS_CONFIRMATION && a.uiAppeared) {
                    finish(a, ABORTED, "aborted_after_prompt", "the install ended after Android's confirmation was shown; the cause is unknown")
                } else {
                    finish(a, INTERRUPTED, "session_lost", "Android ended the install session without a result Minion received")
                }
                publish()
                return
            }
            sessionGone = !live
        }
        if (a.state == INSTALLING || a.state == NEEDS_CONFIRMATION || a.state == UNKNOWN || a.state == WAITING_UNLOCK) {
            // WAITING_UNLOCK runs again only by wake(): an unlock or the Minion screen.
            publish()
            return
        }
        // Recheck A #3: the retry limit applies to starting another preparation (below), not to a prepared session.
        val retryable = a.state in WAITING
        if (!retryable && !userRequested) {
            publish()
            return
        }
        if (a.state in FINAL && !userRequested) {
            publish()
            return
        }
        if (!active && !userRequested) {
            // A request of a Worker that is not running is withdrawn at its
            // next start; leave it alone meanwhile.
            publish()
            return
        }
        // A reboot or a missed unlock broadcast is safe: the ordinary poll checks current device state.
        if (a.silentRetry == SelfUpdateRules.SilentRetry.QUEUED && !a.userRequested && !userRequested &&
            policy() != UpdatePolicy.OFF && selfSigned && !deviceMoment().positivelyUnlocked) {
            if (a.state != WAITING_SILENT_UNLOCK) waitForSilentUnlock(a)
            publish()
            return
        }
        val wait = UpdateChecks.throttleWait(
            preferences.getLong(LAST_SILENT, 0), preferences.getInt(LAST_BOOT, -1), SystemClock.uptimeMillis(), bootCount(),
        )
        // A press of Install update stays with the attempt through the gap, go-ahead and confirmation fallback.
        val requested = userRequested || (a.state == READY || a.state == WAITING_THROTTLE || a.forceUserAction ||
            a.silentRetry == SelfUpdateRules.SilentRetry.QUEUED) && a.userRequested
        // Android's silent-update gap applies only to a session that asks for no user action (Gate: interactive retry).
        val silentNext = if (a.state == READY && a.prepared) a.askedSilent
            else UpdateChecks.commitSilently(facts(), a.forceUserAction, beforePreparation = true)
        val (step, reason) = UpdateChecks.decide(
            policy(), selfSigned, Build.VERSION.SDK_INT, liveSessions, p.approved, requested, wait, silentNext,
        )
        val prepared = a.state == READY && a.prepared && a.sessionId >= 0 && sessionLive(a.sessionId)
        val next = SelfUpdateRules.next(prepared, SelfUpdateRules.commitGranted(p.commitOk, p.commitAt, a.readyAt, System.currentTimeMillis()),
            a.tries, requested)
        when {
            step != Step.INSTALL -> {
                // A prepared session that may not be committed now goes; it is prepared again later.
                if (a.prepared && a.sessionId >= 0) runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
                setAttempt(a.copy(state = stateOf(step), reason = reason, reasonCode = step.name.lowercase(),
                    userRequested = requested, prepared = false, readyAt = 0, sessionId = -1))
            }
            // Gate A #7: prepare (verify, copy, sync) first; the Worker is asked for its go-ahead only afterwards.
            next == SelfUpdateRules.Next.PREPARE -> install(p, a, requested)
            // AND-38: the commit happens only with a go-ahead granted after the preparation (idle again, new sessions
            // held, or Update now); an older one (before a restart) or an expired lease does not count.
            next == SelfUpdateRules.Next.COMMIT -> commitPrepared(p, a.copy(userRequested = requested), requested)
            next == SelfUpdateRules.Next.WAIT_GO_AHEAD -> setAttempt(a.copy(userRequested = requested))
            // Automatic preparations used up: the attempt stays as it is for a Hub Retry.
            else -> Unit
        }
        publish()
    }

    /**
     * AND-38: the Hub migrated this device's legacy Ask (an administrator
     * assigned a Hub policy; the Hub stores Manual): the app's policy becomes
     * Automatic once and the migration is acknowledged in the device status.
     * A deliberate Off is never touched.
     */
    private fun migrateAsk() {
        if (preferences.getBoolean(ASK_MIGRATED, false) || !HubPolicy.migrateAsk(app)) return
        // Recheck A #4: one read-modify-write under the setting's lock; an Off chosen meanwhile is never overwritten.
        gate.migrate { policy -> preferences.edit().putBoolean(ASK_MIGRATED, true).putString(POLICY, policy).commit() }
    }

    /** Whether the Hub's Ask migration was applied here (the acknowledgement). */
    fun askMigrated(): Boolean = preferences.getBoolean(ASK_MIGRATED, false)

    private fun stateOf(step: Step) = when (step) {
        Step.OFF -> OFF
        Step.BLOCKED -> BLOCKED
        Step.WAIT_APPROVAL -> WAITING_APPROVAL
        Step.WAIT_IDLE -> WAITING_IDLE
        Step.WAIT_THROTTLE -> WAITING_THROTTLE
        Step.INSTALL -> INSTALLING
    }

    // ---- install ------------------------------------------------------------

    private fun install(p: PendingApk, start: Attempt, userRequested: Boolean) {
        // Reported as preparing at once, before the slower checks.
        var a = start.copy(state = PREPARING, prepared = false, readyAt = 0, reason = "", reasonCode = "", tries = start.tries + 1, userRequested = userRequested,
            sessionId = -1, committed = false, committedAt = 0, uiRequested = false, uiAppeared = false, osStatus = null,
            osMessage = "", blockingPackage = "", cancelRequested = false)
        setAttempt(a)
        publish()
        val installer = app.packageManager.packageInstaller
        // Only sessions of this app that no attempt owns any more (a committed one is never swept).
        abandonOwnSessions(installer, keep = -1)
        val file = File(p.path)
        val verified = native.verifyStagedApk(p.tag)
        if (verified == null) {
            finish(a, REFUSED, "signature_check_failed", "the staged APK did not pass the signature check of release ${p.tag}")
            return
        }
        val sameFile = runCatching {
            File(verified.optString("path")).canonicalFile == file.canonicalFile
        }.getOrDefault(false)
        // The digest the bytes must have: the one the signed checksums gave.
        val authenticated = UpdateChecks.normalizeDigest(verified.optString("sha256"))
        val facts = archiveFacts(file)
        UpdateChecks.archiveProblem(facts, p, app.packageName, installedCode, BuildConfig.SIGNING_CERT_SHA256)?.let {
            finish(a, REFUSED, "refused_by_check", it)
            return
        }
        // AND-20: the candidate's own target, known only once the signed candidate passed its checks.
        incomingTarget = facts?.targetSdk?.takeIf { it > 0 }
        val f = facts()
        val silent = UpdateChecks.commitSilently(f, a.forceUserAction)
        if (a.silentRetry == SelfUpdateRules.SilentRetry.QUEUED && !userRequested && !silent) {
            finish(a, OS_BLOCKED, "silent_retry_ineligible", "Android no longer reports that this update can run without confirmation")
            return
        }
        a = a.copy(askedSilent = silent, targetSdk = incomingTarget ?: 0)
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(app.packageName)
            setInstallReason(PackageManager.INSTALL_REASON_USER)
            // Never setRequestUpdateOwnership on an update (AND-03: initial installs only, and it needs a permission).
            if (Build.VERSION.SDK_INT >= 31) setRequireUserAction(if (silent) PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED
                else PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
        }
        var sessionId = -1
        try {
            FileInputStream(file).use { input ->
                // The size and every byte come from this one open file.
                val length = input.channel.size()
                if (length <= 0 || length > UpdateChecks.MAX_APK_BYTES) {
                    finish(a, REFUSED, "refused_by_check", "the staged APK has an invalid size ($length bytes)")
                    return
                }
                UpdateChecks.verifiedProblem(
                    p, verified.optString("tag"), verified.optLong("version_code", -1), authenticated,
                    verified.optLong("size", -1), sameFile, length,
                )?.let {
                    finish(a, REFUSED, "refused_by_check", it)
                    return
                }
                params.setSize(length)
                sessionId = installer.createSession(params)
                // The session id is durable before anything is written to it (AND-03).
                a = a.copy(sessionId = sessionId)
                if (!setAttempt(a)) error("Minion could not store the update attempt (storage full?)")
                journal("update_session_created", "id=${a.id} session=$sessionId version_code=${a.versionCode} try=${a.tries} " +
                    "user_action=${if (silent) "not_required" else "required"} installer=${f.installer} update_owner=${f.updateOwner} " +
                    "can_request_installs=${f.sourcePermission}")
                installer.openSession(sessionId).use { session ->
                    val digest = MessageDigest.getInstance("SHA-256")
                    session.openWrite("base.apk", 0, length).use { out ->
                        val buffer = ByteArray(64 * 1024)
                        var total = 0L
                        while (true) {
                            val n = input.read(buffer)
                            if (n < 0) break
                            digest.update(buffer, 0, n)
                            out.write(buffer, 0, n)
                            total += n
                        }
                        check(total == length) { "the staged APK changed while it was read" }
                        session.fsync(out)
                    }
                    if (UpdateChecks.hex(digest.digest()) != authenticated) {
                        session.abandon()
                        finish(a.copy(sessionId = -1), REFUSED, "digest_mismatch", "the APK does not match its signed checksum")
                        return
                    }
                }
                // Gate A #7: prepared and synced, not committed: the Worker's go-ahead is asked for only now, and the
                // commit follows in commitPrepared once it is granted after this moment.
                if (!setAttempt(a.copy(state = READY, prepared = true, readyAt = System.currentTimeMillis(),
                        reason = "waits for the Worker's go-ahead (no busy session; new sessions held)",
                        reasonCode = "waiting_commit_go_ahead"))) {
                    installer.abandonSession(sessionId)
                    finish(a.copy(sessionId = -1), FAILED, "persist_failed", "Minion could not store the update attempt (storage full?)")
                    return
                }
            }
        } catch (e: Exception) {
            if (sessionId >= 0 && !a.committed) runCatching { installer.abandonSession(sessionId) }
            finish(a, FAILED, "session_failed", "could not hand the APK to Android: ${e.message ?: e.javaClass.simpleName}")
        }
    }

    /**
     * Commits the prepared session once the Worker granted its go-ahead after
     * the preparation (Gate A #7): the record, the setting (Gate A #12) and the
     * gap are checked once more; the commit is durable before it happens
     * (Gate A #3), or nothing is committed.
     */
    private fun commitPrepared(p: PendingApk, start: Attempt, userRequested: Boolean) = gate.withPolicy { policy ->
        // Recheck A #12: the setting cannot change between this final read and the commit below.
        commitPreparedWith(policy, p, start, userRequested)
    }

    private fun commitPreparedWith(policy: UpdatePolicy, p: PendingApk, start: Attempt, userRequested: Boolean) {
        val installer = app.packageManager.packageInstaller
        val wait = UpdateChecks.throttleWait(
            preferences.getLong(LAST_SILENT, 0), preferences.getInt(LAST_BOOT, -1), SystemClock.uptimeMillis(), bootCount(),
        )
        val (step, reason) = UpdateChecks.decide(policy, selfSigned, Build.VERSION.SDK_INT, liveSessions, p.approved, userRequested, wait,
            start.askedSilent)
        if (step != Step.INSTALL) {
            runCatching { installer.abandonSession(start.sessionId) }
            setAttempt(start.copy(state = stateOf(step), reason = reason, reasonCode = step.name.lowercase(), sessionId = -1,
                prepared = false, readyAt = 0, tries = start.tries - 1, userRequested = userRequested))
            return
        }
        try {
            installer.openSession(start.sessionId).use { session ->
                val silentRetry = start.silentRetry == SelfUpdateRules.SilentRetry.QUEUED && !userRequested
                if (silentRetry) {
                    val f = InstallFactsReader.read(app, policy, selfSigned, app.packageManager.canRequestPackageInstalls(),
                        start.targetSdk.takeIf { it > 0 })
                    if (!start.askedSilent || !UpdateChecks.commitSilently(f, forceUserAction = false)) {
                        session.abandon()
                        finish(start, OS_BLOCKED, "silent_retry_ineligible", "Android no longer reports that this update can run without confirmation")
                        return
                    }
                    if (!SelfUpdateRules.commitGranted(p.commitOk, p.commitAt, start.readyAt, System.currentTimeMillis())) return
                }
                val device = deviceMoment()
                if (silentRetry && !device.positivelyUnlocked) {
                    waitForSilentUnlock(start)
                    return
                }
                val a = start.copy(state = INSTALLING, committed = true, committedAt = System.currentTimeMillis(), reason = "", reasonCode = "",
                    committedInBackground = device.background, committedLocked = !device.unlocked,
                    silentCommitLocked = start.askedSilent && device.positivelyLocked,
                    silentRetry = if (silentRetry) SelfUpdateRules.SilentRetry.SPENT else start.silentRetry)
                if (!setAttempt(a)) {
                    session.abandon()
                    finish(start.copy(sessionId = -1), FAILED, "persist_failed", "Minion could not store the update attempt (storage full?)")
                    return
                }
                if (Build.VERSION.SDK_INT >= 31 && a.askedSilent) {
                    // Android records its throttle before the install ends.
                    preferences.edit().putLong(LAST_SILENT, SystemClock.uptimeMillis()).putInt(LAST_BOOT, bootCount()).commit()
                }
                sessionGone = false
                unlockSeen = false
                journal("update_commit", "id=${a.id} session=${a.sessionId} silent=${a.askedSilent} " +
                    "silent_retry=$silentRetry can_request_installs=$canInstall ${device.detail()}")
                session.commit(statusSender(start.sessionId).intentSender)
            }
        } catch (e: Exception) {
            val a = attempt ?: start
            if (!a.committed) runCatching { installer.abandonSession(start.sessionId) }
            finish(a, FAILED, "session_failed", "could not hand the APK to Android: ${e.message ?: e.javaClass.simpleName}")
        }
    }

    private fun statusSender(sessionId: Int): PendingIntent {
        // Explicit and mutable: Android fills in the status, the session id
        // and the confirmation intent. One request code per session.
        val intent = Intent(app, InstallStatusReceiver::class.java)
            .setAction(InstallStatusReceiver.ACTION)
            .setPackage(app.packageName)
            .putExtra(InstallStatusReceiver.EXTRA_OUR_SESSION, sessionId)
        val mutable = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
        return PendingIntent.getBroadcast(app, sessionId, intent, PendingIntent.FLAG_UPDATE_CURRENT or mutable)
    }

    /** Applies one result (live, with its confirmation intent, or stored, without). */
    private fun status(ours: Int, session: Int, code: Int?, message: String, other: String, confirm: Intent?, extras: String) {
        val device = deviceMoment()
        // Every callback is journaled, also one that no attempt owns any more.
        journal("update_status", "session=$session ours=$ours status=${code ?: "none"} message=${message.replace('\n', ' ').take(160)} " +
            "extras=$extras ${device.detail()}")
        val a = attempt ?: return
        if (ours < 0 || ours != session || session != a.sessionId) return
        if (a.state in FINAL) return
        val withOs = a.copy(osStatus = code, osMessage = message.take(200), blockingPackage = other.take(200))
        val now = System.currentTimeMillis()
        if (code == null) {
            setAttempt(a.copy(state = UNKNOWN, reason = "Android sent no install status", reasonCode = "no_status"))
            return
        }
        if (code == InstallOutcome.PENDING_USER_ACTION) {
            if (SelfUpdateRules.silentRetryRequiresNoPrompt(a.silentRetry, a.userRequested)) {
                finish(withOs.copy(uiRequested = true), OS_BLOCKED, "silent_retry_requires_confirmation",
                    "Android requires confirmation for the silent retry; no confirmation was opened")
                if (!saveFailed) runCatching { app.packageManager.packageInstaller.abandonSession(session) }
                return
            }
            when {
                confirm != null -> {
                    if (!setAttempt(a.copy(state = NEEDS_CONFIRMATION, reason = "Android asks to confirm the update on this device",
                        reasonCode = "confirm_on_device", uiRequested = true, promptedAt = now, osStatus = code))) return
                    // AND-05: the shared handler launches it once (resumed and unlocked) or notifies.
                    PendingActions.offer(app, actionKey(a), "Confirm the Minion update ${a.version.ifBlank { a.versionCode.toString() }}",
                        confirm, this)
                }
                // A replayed result of a request already offered: nothing new.
                a.state == NEEDS_CONFIRMATION -> Unit
                // Android asked, but its intent died with the process that received it.
                else -> recoverAttempt(a.copy(state = NEEDS_CONFIRMATION, uiRequested = true, promptedAt = now))
            }
            return
        }
        val denial = SelfUpdateRules.onDenied(code, message, a.cancelRequested, a.askedSilent, a.committedInBackground || device.background,
            a.uiRequested, a.forceUserAction, lockedAtCommit = a.committed && a.silentCommitLocked && a.promptedAt == 0L,
            silentRetry = a.silentRetry, userRequested = a.userRequested) { ControllerClient.get(app).state().workerUpdate }
        when (denial) {
            SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION -> {
                // Persist the mode switch before consuming the callback. The next evaluation can resume it after a restart.
                if (setAttempt(withOs.copy(state = "new", reason = "Android refused the silent update; waiting to request Android's confirmation",
                    reasonCode = "retry_with_user_action", sessionId = -1, committed = false, prepared = false, readyAt = 0,
                    tries = maxOf(0, a.tries - 1), forceUserAction = true))) {
                    journal("update_retry", "id=${a.id} trigger=user_action_required ${device.detail()}")
                }
                return
            }
            SelfUpdateRules.Denied.HOLD_UNTIL_UNLOCK -> {
                heldBack(withOs, device)
                return
            }
            SelfUpdateRules.Denied.WAIT_FOR_SILENT_RETRY -> {
                waitForSilentUnlock(withOs)
                return
            }
            SelfUpdateRules.Denied.MANAGED_RECOVERY -> {
                finish(withOs, OS_BLOCKED, SelfUpdateRules.OS_PERMISSION_DENIED,
                    "Android refused the silent update. The enrolled controller can install this Minion update.")
                return
            }
            SelfUpdateRules.Denied.FINAL -> {
                val why = "Android refused the update with \"Permission denied\"" +
                    (if (a.forceUserAction) " after Minion requested device confirmation" else "") +
                    if (canInstall) "" else "; allow Minion under Install unknown apps (Minion: Device settings), then retry the update"
                finish(withOs, OS_BLOCKED, SelfUpdateRules.OS_PERMISSION_DENIED, why)
                return
            }
            SelfUpdateRules.Denied.NONE -> Unit
        }
        val o = InstallOutcome.of(code, message, other, a.cancelRequested)
        val state = when (o.kind) {
            InstallOutcome.INSTALLED -> INSTALLED
            InstallOutcome.DECLINED -> DECLINED
            InstallOutcome.CANCELLED -> CANCELLED
            InstallOutcome.ABORTED -> ABORTED
            InstallOutcome.OS_BLOCKED -> OS_BLOCKED
            InstallOutcome.INCOMPATIBLE -> INCOMPATIBLE
            else -> FAILED
        }
        finish(a.copy(osStatus = code, osMessage = message.take(200), blockingPackage = other.take(200)), state, o.code, o.reason)
    }

    @Suppress("DEPRECATION")
    private fun confirmIntent(intent: Intent): Intent? =
        if (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, 1) != PackageInstaller.STATUS_PENDING_USER_ACTION) null
        else if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
        else intent.getParcelableExtra(Intent.EXTRA_INTENT)

    /** A locked denial waits for natural unlock without publishing an action or holding the Worker's sessions. */
    private fun waitForSilentUnlock(a: Attempt) {
        val abandonPrepared = a.prepared && !a.committed && a.sessionId >= 0
        val tries = if (a.committed || abandonPrepared) maxOf(0, a.tries - 1) else a.tries
        if (!setAttempt(a.copy(state = WAITING_SILENT_UNLOCK, reason = "The silent update will run once more when the device is unlocked",
                reasonCode = WAITING_SILENT_UNLOCK, silentRetry = SelfUpdateRules.SilentRetry.QUEUED, tries = tries,
                sessionId = -1, committed = false, prepared = false, readyAt = 0))) return
        if (abandonPrepared) runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
        journal("update_waiting_for_unlock", "id=${a.id} ${deviceMoment().detail()}")
    }

    /**
     * Android held the install back while nobody could answer the device
     * (os_blocked_background): the job stays pending, a notification asks to
     * confirm, and the attempt runs again by [wake] (once by itself on
     * unlock; whenever the Minion screen opens).
     */
    private fun heldBack(a: Attempt, device: DeviceMoment) {
        PendingActions.clear(app, actionKey(a))
        // The automatic try counts only once it was committed on an unlocked device (a relock meanwhile keeps it).
        val spent = SelfUpdateRules.autoTrySpent(a.autoRetried, a.unlockRetry, a.committedLocked)
        val reason = if (spent) "Android held the update back again while Minion was in the background; open Minion (tap its notification) to install it"
            else "Android held the update back while the device was locked or Minion was in the background; it runs again when the device is unlocked or Minion is opened"
        setAttempt(a.copy(state = WAITING_UNLOCK, reason = reason, reasonCode = SelfUpdateRules.OS_BLOCKED_BACKGROUND, sessionId = -1,
            committed = false, prepared = false, readyAt = 0, autoRetried = spent, unlockRetry = false))
        journal("update_held_back", "id=${a.id} auto_retried=$spent os_status=${a.osStatus ?: "none"} ${device.detail()}")
        PendingActions.notice(app, noticeKey(a), "Confirm the Minion update ${a.version.ifBlank { a.versionCode.toString() }}",
            "Android held it back while the device was locked. Tap to install it now.")
        // An unlock that came while Android still held the commit is not lost (Gate: event order).
        if (unlockSeen) {
            unlockSeen = false
            if (!spent) wake(SelfUpdateRules.Wake.UNLOCKED)
        }
    }

    /** Runs a held-back attempt again when [trigger] allows it; true when it did. */
    private fun wake(trigger: SelfUpdateRules.Wake): Boolean {
        val a = attempt ?: return false
        if (a.state != WAITING_UNLOCK) {
            // Remembered while a commit is in flight: its result may still turn into a hold-back.
            if (trigger == SelfUpdateRules.Wake.UNLOCKED && a.state == INSTALLING && a.committed && deviceMoment().unlocked) unlockSeen = true
            return false
        }
        val device = deviceMoment()
        if (!SelfUpdateRules.retryAfterBlock(trigger, a.autoRetried, device.unlocked)) return false
        journal("update_retry", "id=${a.id} trigger=${trigger.name.lowercase()} ${device.detail()}")
        PendingActions.cancelNotice(app, noticeKey(a))
        // The held-back try never reached a decision: it does not count against the automatic tries.
        setAttempt(a.copy(state = "new", reason = "running again now that the device is unlocked", reasonCode = "retry_after_unlock",
            tries = maxOf(0, a.tries - 1), unlockRetry = trigger == SelfUpdateRules.Wake.UNLOCKED,
            committedInBackground = false, committedLocked = false))
        // An approval the owner gave this candidate (legacy Ask's Install update) stays with it.
        evaluate(requestedNow = a.userRequested, boundKey = if (a.userRequested) a.key else null)
        return true
    }

    private fun deviceMoment(): DeviceMoment {
        val power = runCatching { app.getSystemService(PowerManager::class.java) }.getOrNull()
        val keyguard = runCatching { app.getSystemService(KeyguardManager::class.java) }.getOrNull()
        val foreground = runCatching {
            ActivityManager.RunningAppProcessInfo().also { ActivityManager.getMyMemoryState(it) }.importance <=
                ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND
        }.getOrNull()
        return DeviceMoment(
            runCatching { power!!.isInteractive }.getOrNull(),
            runCatching { keyguard?.isKeyguardLocked }.getOrNull(),
            runCatching { power!!.isDeviceIdleMode }.getOrNull(),
            foreground,
            runCatching { keyguard?.isDeviceLocked }.getOrNull(),
        )
    }

    private fun journal(reason: String, detail: String) = AppEvents.record(app, AppEvents.UPDATE, reason, detail)

    private fun noticeKey(a: Attempt) = "update-held:${a.id}"

    /** At process start (also after the update replaced the app): reconcile first, clean up after. */
    private fun reconcile() {
        attempt = Attempt.load(preferences)
        readiness()
        // Results a process that died first stored (AND-41), before any decision.
        drainInbox()
        // Gate A #2: let a known result reach durable state before reconciling its session.
        attempt?.takeUnless { resultPending(it.sessionId) }?.let(::recoverAttempt)
        // Only now: sessions of this app that no live attempt owns.
        abandonOwnSessions(app.packageManager.packageInstaller, keep = attempt?.takeIf { it.state !in FINAL }?.sessionId ?: -1)
        publish()
    }

    private fun recoverAttempt(a: Attempt) {
        val live = a.sessionId >= 0 && sessionLive(a.sessionId)
        if (a.state == INSTALLING && live && SelfUpdateRules.silentRetryRequiresNoPrompt(a.silentRetry, a.userRequested)) {
            val installer = app.packageManager.packageInstaller
            val committed = runCatching { installer.getSessionInfo(a.sessionId)?.isCommitted }.getOrNull()
            if (SelfUpdateRules.silentRetryInterrupted(a.silentRetry, a.userRequested, committed)) {
                finish(a, INTERRUPTED, "silent_retry_interrupted", "Minion stopped before Android committed the last silent retry")
                if (!saveFailed) runCatching { installer.abandonSession(a.sessionId) }
                return
            }
        }
        if (a.state == READY || a.state == PREPARING) {
            // Gate A #7: a prepared session is asked for a fresh go-ahead (one granted before the restart never
            // counts); a lost or unfinished one is prepared again.
            setAttempt(if (a.state == READY && a.prepared && live) a.copy(readyAt = System.currentTimeMillis())
                else a.copy(state = "new", prepared = false, readyAt = 0, sessionId = -1))
            return
        }
        val installed = a.versionCode in 1..installedCode
        when (val r = SelfUpdateRules.recover(a.state, a.committed, live, installed, a.uiAppeared, a.recreated)) {
            SelfUpdateRules.Recovery.Installed -> finish(a, INSTALLED, "installed", "")
            SelfUpdateRules.Recovery.Wait -> setAttempt(a.copy(
                reason = if (a.state == NEEDS_CONFIRMATION) "waiting for Android's confirmation shown on this device" else a.reason))
            SelfUpdateRules.Recovery.Retry -> {
                if (live) runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
                // Back to waiting: the next evaluation installs it again (a new session).
                setAttempt(a.copy(state = "new", reason = "running again after Minion restarted", reasonCode = "recreated",
                    sessionId = -1, committed = false, recreated = true))
            }
            is SelfUpdateRules.Recovery.Final -> {
                if (r.abandon && live) runCatching { app.packageManager.packageInstaller.abandonSession(a.sessionId) }
                finish(a, r.state, r.code, r.reason)
            }
            SelfUpdateRules.Recovery.Keep -> Unit
        }
    }

    private fun sessionLive(id: Int): Boolean =
        runCatching { app.packageManager.packageInstaller.getSessionInfo(id) }.getOrNull() != null

    private fun abandonOwnSessions(installer: PackageInstaller, keep: Int) {
        for (info in runCatching { installer.mySessions }.getOrDefault(emptyList())) {
            // Sessions for other apps belong to AppInstaller.
            val pkg = info.appPackageName
            if (info.sessionId == keep) continue
            if (pkg == null || pkg == app.packageName) runCatching { installer.abandonSession(info.sessionId) }
        }
    }

    private fun finish(a: Attempt, state: String, code: String, reason: String) {
        val done = a.copy(state = state, reason = reason, reasonCode = code, sessionId = -1,
            finishedAt = System.currentTimeMillis(), installedAt = installedCode)
        if (!setAttempt(done)) return
        PendingActions.clear(app, actionKey(a))
        PendingActions.cancelNotice(app, noticeKey(a))
        journal("update_finished", "id=${a.id} state=$state code=$code os_status=${a.osStatus ?: "none"}")
        val result = when (state) {
            INSTALLED -> "Updated to ${a.version.ifBlank { a.versionCode.toString() }}"
            else -> "Update ${a.version.ifBlank { a.versionCode.toString() }} $state${if (reason.isBlank()) "" else ": $reason"}"
        }
        preferences.edit().putString(LAST_RESULT, result).commit()
        history(done)
    }

    /** Stores the attempt; false when Android could not write it (Gate A #3: the caller never commits then). */
    private fun setAttempt(value: Attempt?): Boolean {
        val ok = if (value == null) Attempt.clear(preferences) else value.save(preferences)
        if (ok) {
            attempt = value
        } else {
            // Recheck A 03: memory follows the store; the stored result is kept and applied again later.
            saveFailed = true
        }
        return ok
    }

    private fun actionKey(a: Attempt) = "update:${a.id}:${a.sessionId}"

    // ---- reporting ----------------------------------------------------------

    private fun facts(): InstallFacts = InstallFactsReader.read(app, policy(), selfSigned, canInstall, incomingTarget)

    private fun publish() {
        val a = attempt
        val policy = policy()
        // The button starts a staged install the policy holds; a confirmation is Android's own, launched by the shared handler.
        val offer = requestPresent && a != null && a.state in OFFERED && policy != UpdatePolicy.OFF && selfSigned
        val v = UpdateView(
            policy, canInstall, selfSigned, a?.state.orEmpty(), a?.version.orEmpty(),
            a?.let { reasonLine(it) }.orEmpty(), offer, liveSessions, preferences.getString(LAST_RESULT, null).orEmpty(),
            a?.key.orEmpty(), requestPresent,
        )
        writeStatus(v, a)
        if (v != view) {
            view = v
            onChange?.invoke()
        }
    }

    /** The reason, with where the confirmation is when Android asks (AND-21: a notification that cannot reach anyone). */
    private fun reasonLine(a: Attempt): String {
        if (a.state != NEEDS_CONFIRMATION) return a.reason
        val info = PendingActions.info(actionKey(a)) ?: return a.reason
        return when {
            info.launched -> "Android's confirmation is open on this device"
            info.problem.isNotEmpty() -> "${a.reason}; ${info.problem}"
            info.notified -> "${a.reason} (notification posted)"
            else -> a.reason
        }
    }

    private fun writeStatus(v: UpdateView, a: Attempt?) {
        val block = when {
            v.policy == UpdatePolicy.OFF -> "updates are turned off on this device"
            !v.selfSigned -> "this copy of the app is not signed with the Minion release key; install the release APK by hand"
            else -> ""
        }
        val f = facts()
        val e = InstallCapabilities.eligibility(f)
        val json = JSONObject()
            .put("schema", 1)
            .put("ready", block.isEmpty())
            .put("block_reason", block)
            .put("app_version_code", installedCode)
            .put("app_version", runCatching { packageInfo()?.versionName }.getOrNull().orEmpty())
            .put("sdk_int", Build.VERSION.SDK_INT)
            .put("silent", e.silent == true)
            .put("policy", v.policy.key)
            .put("can_request_installs", v.canInstall)
            .put("self_signed", v.selfSigned)
            .put("last_result", v.lastResult)
            .put("package", InstallFactsReader.packageJson(f))
            .put("eligibility", InstallFactsReader.eligibilityJson(e))
        UpdateChecks.silentTargetSdk(Build.VERSION.SDK_INT)?.let { json.put("silent_target_sdk", it) }
        if (a != null) {
            val att = JSONObject()
                .put("id", a.id).put("state", workerState(a)).put("final", a.state in WORKER_FINAL).put("reason", reasonLine(a))
                .put("reason_code", a.reasonCode).put("app_state", a.state)
                .put("version_code", a.versionCode).put("version", a.version).put("tag", a.tag)
                .put("sha256", a.sha256).put("tries", a.tries)
                .put("session_id", a.sessionId).put("committed", a.committed)
                .put("ui_requested", a.uiRequested).put("ui_appeared", a.uiAppeared)
                .put("cancel_requested", a.cancelRequested).put("user_requested", a.userRequested)
            if (a.state == READY && a.readyAt > 0) att.put("ready_at", Instant.ofEpochMilli(a.readyAt).toString())
            a.osStatus?.let { att.put("os_status", it) }
            if (a.osMessage.isNotEmpty()) att.put("os_message", a.osMessage)
            if (a.blockingPackage.isNotEmpty()) att.put("blocking_package", a.blockingPackage)
            for ((k, t) in listOf("created_at" to a.createdAt, "committed_at" to a.committedAt, "prompted_at" to a.promptedAt,
                "ui_at" to a.uiAt, "finished_at" to a.finishedAt)) {
                if (t > 0) att.put(k, Instant.ofEpochMilli(t).toString())
            }
            if (a.installedAt > 0) att.put("installed_version_code", a.installedAt)
            json.put("attempt", att)
        }
        val text = json.toString()
        if (text == lastStatus) return
        runCatching {
            ensureDir()
            json.put("updated_at", Instant.now().toString())
            atomicWrite(File(updateDir, APP_FILE), json.toString() + "\n")
            lastStatus = text
        }
    }

    /**
     * The attempt state the Worker follows: the legacy Ask waiting for the
     * owner's press is waiting_local_approval (AND-38: never reported as an
     * Android confirmation); the other states are reported as they are.
     */
    private fun workerState(a: Attempt): String = when (a.state) {
        WAITING_APPROVAL -> WAITING_LOCAL_APPROVAL
        // Held back in the background: the Worker keeps the job and releases its session hold, as for a confirmation.
        WAITING_UNLOCK -> NEEDS_CONFIRMATION
        else -> a.state
    }

    private fun history(a: Attempt) = runCatching {
        ensureDir()
        val file = File(updateDir, HISTORY_FILE)
        val line = JSONObject()
            .put("at", Instant.now().toString()).put("id", a.id).put("version_code", a.versionCode)
            .put("version", a.version).put("tag", a.tag).put("sha256", a.sha256)
            .put("state", a.state).put("reason_code", a.reasonCode).put("reason", a.reason)
            .put("ui_appeared", a.uiAppeared).put("app_version_code", installedCode).toString()
        val lines = (if (file.isFile && file.length() < 256 * 1024) file.readLines(UTF_8) else emptyList()) + line
        atomicWrite(file, lines.takeLast(50).joinToString("\n", postfix = "\n"))
    }

    private fun ensureDir() {
        if (!updateDir.isDirectory) {
            check(updateDir.mkdirs() || updateDir.isDirectory)
            Os.chmod(updateDir.path, 448) // 0700
        }
    }

    private fun atomicWrite(target: File, text: String) {
        val temp = File.createTempFile(".${target.name}", ".tmp", target.parentFile)
        try {
            temp.writeText(text, UTF_8)
            Os.chmod(temp.path, 384) // 0600
            check(temp.renameTo(target))
        } finally {
            temp.delete()
        }
    }

    // ---- Package Manager ----------------------------------------------------

    @Suppress("DEPRECATION")
    private fun packageInfo(): PackageInfo? = runCatching {
        if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getPackageInfo(app.packageName,
                PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else {
            app.packageManager.getPackageInfo(app.packageName, PackageManager.GET_SIGNING_CERTIFICATES)
        }
    }.getOrNull()

    @Suppress("DEPRECATION")
    private fun archiveFacts(file: File): ArchiveFacts? = runCatching {
        val info = if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getPackageArchiveInfo(file.path,
                PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else {
            app.packageManager.getPackageArchiveInfo(file.path, PackageManager.GET_SIGNING_CERTIFICATES)
        } ?: return@runCatching null
        ArchiveFacts(
            info.packageName, info.longVersionCode, signers(info),
            info.signingInfo?.hasMultipleSigners() == true, info.applicationInfo?.targetSdkVersion ?: 0,
        )
    }.getOrNull()

    private fun signers(info: PackageInfo?): List<String> {
        // The current signers only, never the rotation history: a key
        // rotation needs a release that pins its successor first.
        val signing = info?.signingInfo ?: return emptyList()
        return signing.apkContentsSigners.orEmpty().map { UpdateChecks.sha256(it.toByteArray()) }
    }

    private fun bootCount(): Int = runCatching {
        Settings.Global.getInt(app.contentResolver, Settings.Global.BOOT_COUNT, -1)
    }.getOrDefault(-1)

    private fun safely(action: () -> Unit) {
        try {
            action()
        } catch (_: Exception) {
            // Never take the Worker service down with an update problem.
        }
    }

    // ---- persisted attempt ---------------------------------------------------

    private data class Attempt(
        val id: String,
        val versionCode: Long,
        val sha256: String,
        val version: String,
        val tag: String,
        val state: String,
        val reason: String = "",
        val tries: Int = 0,
        val sessionId: Int = -1,
        val userRequested: Boolean = false,
        val reasonCode: String = "",
        /** The session was committed (Android owns the outcome). */
        val committed: Boolean = false,
        /** Android asked for user action, and its confirmation was launched on the screen. */
        val uiRequested: Boolean = false,
        val uiAppeared: Boolean = false,
        /** Minion itself cancelled (a withdrawal or an explicit cancellation). */
        val cancelRequested: Boolean = false,
        /** The attempt was run again once after a restart. */
        val recreated: Boolean = false,
        val osStatus: Int? = null,
        val osMessage: String = "",
        val blockingPackage: String = "",
        /** Wall-clock ms; 0 not yet. */
        val createdAt: Long = 0,
        val committedAt: Long = 0,
        val promptedAt: Long = 0,
        val uiAt: Long = 0,
        val finishedAt: Long = 0,
        /** The installed version code when the attempt ended. */
        val installedAt: Long = 0,
        /** The session holds the verified bytes, synced, not committed (Gate A #7). */
        val prepared: Boolean = false,
        /** When this process reported the prepared attempt ready; a go-ahead counts only after it. */
        val readyAt: Long = 0,
        /** The last commit happened while nobody could answer the device (screen off, locked, Minion in the background). */
        val committedInBackground: Boolean = false,
        /** The one automatic run after a hold-back in the background was used. */
        val autoRetried: Boolean = false,
        /** The session asked Android for no user action (silent). */
        val askedSilent: Boolean = false,
        /** Android refused a silent session: every later session of this attempt asks for Android's confirmation. */
        val forceUserAction: Boolean = false,
        /** This run was started by an unlock (the automatic try). */
        val unlockRetry: Boolean = false,
        /** The last commit happened with the screen off or the device locked. */
        val committedLocked: Boolean = false,
        val targetSdk: Int = 0,
        val silentCommitLocked: Boolean = false,
        val silentRetry: SelfUpdateRules.SilentRetry = SelfUpdateRules.SilentRetry.NONE,
    ) {
        val key: String get() = "$id|$versionCode|$sha256"

        /** Stores the attempt; false when Android could not write it (Gate A #3). */
        fun save(p: android.content.SharedPreferences): Boolean {
            return p.edit().putString("a_id", id).putLong("a_code", versionCode).putString("a_sha", sha256)
                .putString("a_version", version).putString("a_tag", tag).putString("a_state", state)
                .putString("a_reason", reason).putInt("a_tries", tries).putInt("a_session", sessionId)
                .putBoolean("a_user", userRequested).putString("a_code_reason", reasonCode).putBoolean("a_committed", committed)
                .putBoolean("a_ui_req", uiRequested).putBoolean("a_ui", uiAppeared).putBoolean("a_cancel", cancelRequested)
                .putBoolean("a_recreated", recreated).putInt("a_os", osStatus ?: Int.MIN_VALUE).putString("a_os_msg", osMessage)
                .putString("a_other", blockingPackage).putLong("a_created", createdAt).putLong("a_committed_at", committedAt)
                .putLong("a_prompted", promptedAt).putLong("a_ui_at", uiAt).putLong("a_finished", finishedAt)
                .putLong("a_installed", installedAt).putBoolean("a_prepared", prepared)
                .putBoolean("a_commit_bg", committedInBackground).putBoolean("a_auto_retried", autoRetried)
                .putBoolean("a_silent", askedSilent).putBoolean("a_user_action", forceUserAction)
                .putBoolean("a_unlock_retry", unlockRetry).putBoolean("a_commit_locked", committedLocked)
                .putInt("a_target_sdk", targetSdk).putBoolean("a_silent_commit_locked", silentCommitLocked)
                .putString("a_silent_retry", silentRetry.name).commit()
        }

        companion object {
            private val KEYS = listOf("a_id", "a_code", "a_sha", "a_version", "a_tag", "a_state", "a_reason", "a_tries", "a_session",
                "a_user", "a_code_reason", "a_committed", "a_ui_req", "a_ui", "a_cancel", "a_recreated", "a_os", "a_os_msg", "a_other",
                "a_created", "a_committed_at", "a_prompted", "a_ui_at", "a_finished", "a_installed", "a_prepared", "a_commit_bg",
                "a_auto_retried", "a_unlock_retry", "a_commit_locked", "a_silent", "a_user_action", "a_target_sdk",
                "a_silent_commit_locked", "a_silent_retry")

            fun of(p: PendingApk) = Attempt(p.id, p.versionCode, p.sha256, p.version, p.tag, "new")

            fun load(p: android.content.SharedPreferences): Attempt? {
                val id = p.getString("a_id", null) ?: return null
                val state = p.getString("a_state", "").orEmpty()
                val session = p.getInt("a_session", -1)
                return Attempt(
                    id, p.getLong("a_code", 0), p.getString("a_sha", "").orEmpty(), p.getString("a_version", "").orEmpty(),
                    p.getString("a_tag", "").orEmpty(), state,
                    p.getString("a_reason", "").orEmpty(), p.getInt("a_tries", 0), session,
                    p.getBoolean("a_user", false), p.getString("a_code_reason", "").orEmpty(),
                    // An attempt of an older build that was installing had committed (it stored no flag).
                    committed = if (p.contains("a_committed")) p.getBoolean("a_committed", false) else state == INSTALLING && session >= 0,
                    uiRequested = p.getBoolean("a_ui_req", false), uiAppeared = p.getBoolean("a_ui", false),
                    cancelRequested = p.getBoolean("a_cancel", false), recreated = p.getBoolean("a_recreated", false),
                    osStatus = p.getInt("a_os", Int.MIN_VALUE).takeIf { it != Int.MIN_VALUE },
                    osMessage = p.getString("a_os_msg", "").orEmpty(), blockingPackage = p.getString("a_other", "").orEmpty(),
                    createdAt = p.getLong("a_created", 0), committedAt = p.getLong("a_committed_at", 0),
                    promptedAt = p.getLong("a_prompted", 0), uiAt = p.getLong("a_ui_at", 0), finishedAt = p.getLong("a_finished", 0),
                    installedAt = p.getLong("a_installed", 0),
                    // readyAt is never restored: a go-ahead granted before a restart does not count (Gate A #7).
                    prepared = p.getBoolean("a_prepared", false),
                    committedInBackground = p.getBoolean("a_commit_bg", false),
                    autoRetried = p.getBoolean("a_auto_retried", false),
                    unlockRetry = p.getBoolean("a_unlock_retry", false),
                    askedSilent = p.getBoolean("a_silent", false),
                    forceUserAction = p.getBoolean("a_user_action", false),
                    committedLocked = p.getBoolean("a_commit_locked", false),
                    targetSdk = p.getInt("a_target_sdk", 0), silentCommitLocked = p.getBoolean("a_silent_commit_locked", false),
                    silentRetry = runCatching { SelfUpdateRules.SilentRetry.valueOf(p.getString("a_silent_retry", "NONE").orEmpty()) }
                        .getOrDefault(SelfUpdateRules.SilentRetry.SPENT),
                )
            }

            fun clear(p: android.content.SharedPreferences): Boolean {
                val edit = p.edit()
                for (k in KEYS) edit.remove(k)
                return edit.commit()
            }
        }
    }

    companion object {
        const val POLICY = "policy"
        private const val LAST_SILENT = "last_silent_uptime"
        private const val LAST_BOOT = "last_silent_boot"
        private const val LAST_RESULT = "last_result"
        const val REQUEST_FILE = "apk-pending.json"
        const val APP_FILE = "apk-status.json"
        const val HISTORY_FILE = "apk-history.jsonl"

        const val WAITING_APPROVAL = "waiting_approval"
        const val WAITING_IDLE = "waiting_idle"
        const val WAITING_THROTTLE = "waiting_throttle"
        const val BLOCKED = "blocked"
        const val OFF = "off"
        const val INSTALLING = "installing"
        const val NEEDS_CONFIRMATION = "needs_confirmation_on_device"
        const val INSTALLED = "installed"
        const val DECLINED = "declined"
        const val CANCELLED = "cancelled"
        const val REFUSED = "refused"
        const val FAILED = "failed"
        const val UNKNOWN = "unknown"
        const val INTERRUPTED = "interrupted"
        const val OS_BLOCKED = "os_blocked"
        const val ABORTED = "aborted_unknown"
        const val INCOMPATIBLE = "incompatible"
        /** Android held the install back while the device was locked or Minion in the background; runs again on unlock. */
        const val WAITING_UNLOCK = "waiting_unlock"
        const val WAITING_SILENT_UNLOCK = "waiting_silent_unlock"
        /** Checked and decided: waits for the Worker's commit go-ahead (AND-38). */
        const val READY = "ready_to_commit"
        /** Verifying the candidate and copying it into a session (no commit yet; Gate A #7). */
        const val PREPARING = "preparing"
        /** What the Worker sees while the legacy Ask waits for the owner's press. */
        const val WAITING_LOCAL_APPROVAL = "waiting_local_approval"
        /** Set once the Hub's Ask migration was applied (AND-38); reported in the device status. */
        const val ASK_MIGRATED = "ask_migrated"

        /** Not started yet (or held): the attempt runs when the policy and the Worker allow it. */
        private val WAITING = setOf("new", WAITING_APPROVAL, WAITING_IDLE, WAITING_THROTTLE, WAITING_SILENT_UNLOCK, BLOCKED, OFF, READY, PREPARING)
        /** Ended: nothing more happens to it without a new request (a remote Retry) or the Install update button. */
        private val FINAL = setOf(INSTALLED, DECLINED, CANCELLED, REFUSED, FAILED, INTERRUPTED, OS_BLOCKED, ABORTED, INCOMPATIBLE)
        /** What ends the Worker's update (it reports the outcome and cleans up). */
        private val WORKER_FINAL = FINAL + setOf(BLOCKED, OFF)
        /**
         * The local Install update button: only the legacy Ask's own approval (D16). Waits for idle or the
         * throttle are the Worker's and Android's schedule; ended attempts need a fresh Hub Retry.
         */
        private val OFFERED = setOf(WAITING_APPROVAL)

        /** Results stored by the receiver that a live delivery applies right now (in this process). */
        internal val delivering: MutableSet<String> = java.util.concurrent.ConcurrentHashMap.newKeySet()
        /** Sessions whose result a receiver is delivering live, also when storing it failed (Recheck A 02). */
        internal val inFlightSessions: MutableSet<Int> = java.util.concurrent.ConcurrentHashMap.newKeySet()

        fun inbox(context: Context) = CallbackInbox(File(context.applicationContext.noBackupFilesDir, "self-update/callbacks"))

        @SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: ApkUpdater? = null

        fun get(context: Context): ApkUpdater =
            instance ?: synchronized(this) { instance ?: ApkUpdater(context).also { instance = it } }
    }
}

/**
 * Receives the commit result; not exported, reached only by our own mutable
 * PendingIntent. It stores the minimal callback first (AND-41: the record
 * outlives a process that dies before the work thread runs; the self-update
 * recovery reads it, see CallbackInbox in AppJobRules.kt) and finishes in a
 * finally block; the work happens off the broadcast path.
 */
class InstallStatusReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != ACTION) return
        val pending = goAsync()
        try {
            val record = CallbackRecord(
                session = intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -2),
                ourSession = intent.getIntExtra(EXTRA_OUR_SESSION, -1), jobId = "", generation = 0,
                status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE),
                message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty(),
                at = System.currentTimeMillis(),
                other = intent.getStringExtra(PackageInstaller.EXTRA_OTHER_PACKAGE_NAME).orEmpty(),
            )
            // Stored and marked as delivered live under one lock: a drain of the inbox never applies it a second time.
            ApkUpdater.inFlightSessions.add(record.session)
            val stored = synchronized(ApkUpdater.delivering) {
                runCatching { ApkUpdater.inbox(context).persist(record) }.getOrNull()?.also { ApkUpdater.delivering.add(it.name) }
            }
            ApkUpdater.get(context).onStatus(intent, stored)
        } catch (_: Exception) {
            // Nothing more can be done on the broadcast path.
        } finally {
            pending.finish()
        }
    }

    companion object {
        const val ACTION = "cc.nasz.minion.INSTALL_STATUS"
        const val EXTRA_OUR_SESSION = "cc.nasz.minion.extra.SESSION"
    }
}

/**
 * The new version starts here after an update (or an adb install -r).
 * Android grants this broadcast a foreground-service start allowance.
 */
class PackageReplacedReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        val pending = goAsync()
        try {
            ApkUpdater.get(context) // records the outcome of the attempt
            // Recovers the app install jobs of the replaced package (AND-06).
            AppInstaller.get(context)
            // Starts whenever Enabled (A124), and a Disabled Worker the update interrupted.
            autostartAfter(context, Autostart.Trigger.PACKAGE_REPLACED)
        } catch (_: Exception) {
            // The next start recovers what this one could not.
        } finally {
            pending.finish()
        }
    }
}
