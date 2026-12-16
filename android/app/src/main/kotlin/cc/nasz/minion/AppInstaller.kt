package cc.nasz.minion

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.system.Os
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.nio.charset.StandardCharsets.UTF_8
import java.security.MessageDigest
import java.time.Instant
import java.util.concurrent.Executors

/** What the Minion screen shows about an app install from Minion files. */
internal data class AppInstallView(
    val state: String = "",
    val label: String = "",
    val reason: String = "",
    /** Android waits for a confirmation on this device (the shared handler shows it; no Minion button). */
    val waiting: Boolean = false,
)

/**
 * Installs other apps from the jobs the Worker hands over (app_install,
 * app.install.v1 and app.install.jobs.v1). The Go side is
 * internal/worker/agent/app_install.go; files in `<state>/update/`:
 *
 * - In: `app-install-jobs.json` (schema 2): the dispatched unfinished jobs,
 *   each `id`, `generation`, `path` (the Worker's staged copy under
 *   `app-jobs/`), `rel_path`, `sha256`, `size`, `intent`, `cancel`,
 *   `confirm_deadline_ms`. A job missing from it is withdrawn.
 * - Out: `app-install-status.json` (schema 2): `ready`, `block_reason`,
 *   `sdk_int`, `error` and `jobs` [{`id`, `generation`, `state`, `reason`,
 *   `reason_code`, `package`, `version_code`, `version_name`, `label`,
 *   `signer_sha256`, `installed_version_code`, `new_install`}] (AppJobState).
 *
 * Every job is durable (AND-06): the app keeps its record and its Android
 * mapping (session id, the Worker's generation) in `app-install/jobs.json`,
 * written before every commit. One work thread writes to PackageInstaller,
 * one job at a time; a job waiting for a confirmation on the device does not
 * stop the next one, and the device shows one confirmation at a time. A
 * cancellation, a withdrawal or an expiry abandons only that job's session;
 * no other session is ever swept. The commit callbacks reach
 * [AppInstallStatusReceiver], which stores them before it hands them on
 * (AND-41); recovery at process start applies stored callbacks, then checks
 * the installed package and the live session of every unfinished job and
 * recreates a lost session once (AppJobRules.recover). The confirmation
 * intent Android hands over is kept in memory only, never persisted, and
 * goes to the shared pending-action handler (PendingActions, AND-05): Android's
 * own confirmation, launched once on the resumed screen or opened from one
 * notification per job, without a Minion Install step. The install-source
 * permission is no veto (AND-18): Android shows its own source setting.
 *
 * Every process of the app's user can rewrite the Worker's files, so the app
 * checks again itself: the path is confined to the Worker's staging folder,
 * the APK is copied once into the app's private staging folder and that copy
 * must hash to the job's digest (Package Manager reads and the session gets
 * only that copy), Minion itself is refused, an installed app needs the same
 * signers (or a verified rotation) and no downgrade, and the intent decides
 * about a new app and the same version (AppInstallChecks.decide).
 */
internal class AppInstaller private constructor(context: Context) : PendingActions.Owner {
    private val app = context.applicationContext
    private val work = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private val preferences = app.getSharedPreferences("app_installer", Context.MODE_PRIVATE)
    private val updateDir = File(app.noBackupFilesDir, "state/update")
    private val jobsDir = File(updateDir, WORKER_STAGE_DIR)

    // The app's private copies and records: outside the Minion files folder
    // and the Worker's files, which every session's processes can write.
    private val stageDir = File(app.noBackupFilesDir, "app-install")
    private val stateFile = File(stageDir, "jobs.json")
    private val inbox = CallbackInbox(File(stageDir, "callbacks"))

    @Volatile var view = AppInstallView()
        private set

    /** Called (any thread) when [view] changed. */
    @Volatile var onChange: (() -> Unit)? = null

    // Owned by the work thread.
    private val jobs = LinkedHashMap<String, AppJob>()
    /** Confirmation intents by job id: in memory only. */
    private val confirmations = HashMap<String, Intent>()
    /** Attempts to close a lost session before a recreation, by job id. */
    private val closeAttempts = HashMap<String, Int>()
    private var canInstall = true
    private var lastStatus = ""
    private var lastError = ""
    private var ticking = false
    /** The Hub authorizes managed installs (the hand-off's hub_controller). */
    private var hubController = false

    init {
        work.execute { safely { recover() } }
    }

    // ---- entry points -------------------------------------------------------

    /** From the Worker service tick. */
    fun poll() = work.execute { safely { evaluate() } }

    // PendingActions.Owner: the shared handler launched a job's confirmation, or could not.
    override fun launched(key: String) = work.execute {
        safely {
            val job = jobs.values.firstOrNull { actionKey(it) == key } ?: return@safely
            if (job.state == AppJobState.WAITING) set(job.copy(reason = "Android's confirmation is open on this device"))
            publish()
        }
    }

    override fun unavailable(key: String, problem: String) = work.execute {
        safely {
            val job = jobs.values.firstOrNull { actionKey(it) == key } ?: return@safely
            finish(job, AppJobState.INTERRUPTED, problem, "confirmation_unavailable")
            persist()
            publish()
        }
    }

    /**
     * A commit result from [AppInstallStatusReceiver], already stored in
     * [stored] (null when storing failed: [storeError]). Applied off the
     * broadcast path, on the work thread.
     */
    fun onCallback(record: CallbackRecord, confirm: Intent?, stored: File?, storeError: Throwable?) = work.execute {
        safely {
            if (storeError != null) noteError("could not store an install result: ${storeError.message ?: storeError.javaClass.simpleName}")
            // Gate A #3: the stored callback goes only once the job's new state is stored.
            if (apply(record, confirm) && persist()) inbox.remove(stored)
            stored?.let { delivering.remove(it.name) }
            inFlightSessions.remove(record.session)
            evaluate()
        }
    }

    // ---- hand-off -----------------------------------------------------------

    private fun readHandoff(): List<HandoffJob>? {
        val file = File(updateDir, HANDOFF_FILE)
        if (!file.isFile || file.length() > 1024 * 1024) return null
        return runCatching {
            val json = JSONObject(file.readText(UTF_8))
            if (json.optInt("schema", 0) != 2) return null
            hubController = json.optBoolean("hub_controller", false)
            val list = json.optJSONArray("jobs") ?: JSONArray()
            (0 until list.length()).mapNotNull { i ->
                val o = list.optJSONObject(i) ?: return@mapNotNull null
                val id = o.optString("id")
                if (id.isBlank()) null else HandoffJob(
                    id = id, generation = o.optInt("generation", 0), path = o.optString("path"),
                    relPath = o.optString("rel_path"), sha256 = UpdateChecks.normalizeDigest(o.optString("sha256")),
                    size = o.optLong("size", 0),
                    intent = AppInstallChecks.intentOf(o.optString("intent"), o.optBoolean("allow_new", false)),
                    cancel = o.optBoolean("cancel", false), confirmDeadlineMs = o.optLong("confirm_deadline_ms", DEFAULT_CONFIRM),
                    unattended = o.optBoolean("unattended", false),
                    authorization = o.optJSONObject("controller_authorization")?.toString().orEmpty(),
                    source = o.optString("source"),
                )
            }
        }.getOrNull()
    }

    // ---- the work loop ------------------------------------------------------

    private fun evaluate() {
        canInstall = app.packageManager.canRequestPackageInstalls()
        // Stored callbacks no live delivery applies right now (a process that died first left them).
        for ((file, record) in synchronized(delivering) { inbox.pending().filter { it.first.name !in delivering } }) {
            if (apply(record, null) && persist()) inbox.remove(file)
        }
        val handoff = readHandoff()
        val byId = handoff.orEmpty().associateBy { it.id }
        val now = System.currentTimeMillis()
        // Withdrawn, cancelled or expired jobs: only their own session goes.
        for (job in jobs.values.toList()) {
            if (job.final) continue
            val h = byId[job.id]
            when {
                // A recreation in progress: the old session is closed again
                // until Android confirms it inactive; the Worker's
                // replacement generation is taken below.
                job.state == AppJobState.CLOSING && h != null && h.generation == job.generation && !h.cancel ->
                    closeForRecreation(job, job.sessionId)
                job.state in RECREATING && h != null && h.generation > job.generation -> Unit
                handoff != null && (h == null || h.generation > job.generation) -> withdraw(job, AppJobState.CANCELLED,
                    "the Worker withdrew the job", "withdrawn")
                h != null && h.cancel -> withdraw(job, AppJobState.CANCELLED, "cancelled", "cancelled_by_caller")
                h != null && AppJobRules.confirmationExpired(job, h.confirmDeadlineMs, now) -> withdraw(job, AppJobState.EXPIRED,
                    "nobody confirmed the install on the device in time", "confirmation_expired")
                job.state == AppJobState.INSTALLING && job.committed && !job.managed && job.committedAt > 0 &&
                    now - job.committedAt > RESULT_TIMEOUT -> noResult(job)
            }
        }
        // Managed jobs (AND-05): the Hub's authorization goes to the controller, its outcome comes back.
        for (job in jobs.values.toList()) {
            if (job.managed && !job.final) advanceManaged(job, byId[job.id])
        }
        // New jobs (or a new generation of one) are taken.
        for (h in handoff.orEmpty()) {
            val known = jobs[h.id]
            if (known != null && known.generation >= h.generation) continue
            if (known != null && !known.final && known.sessionId >= 0) abandon(known.sessionId)
            // The one replacement of a recreated job keeps its confirmation
            // deadline and is marked as recreated.
            val replacing = known != null && known.state in RECREATING
            set(AppJob(h.id, h.generation, if (h.cancel) AppJobState.CANCELLED else AppJobState.QUEUED,
                reason = if (h.cancel) "cancelled before it started" else "", updatedAt = now,
                waitingSince = if (replacing) known!!.waitingSince else 0, recreated = replacing))
        }
        // One writer: start the queued jobs in hand-off order, one at a time.
        for (h in handoff.orEmpty()) {
            val job = jobs[h.id] ?: continue
            if (job.state != AppJobState.QUEUED || h.cancel) continue
            if (AppJobRules.packageBusy(jobs.values, job.id, job.packageName)) continue
            start(job, h)
        }
        prune(byId.keys, now)
        persist()
        publish()
        scheduleTick()
    }

    /** Keeps evaluating on its own while jobs run, independent of the service tick. */
    private fun scheduleTick() {
        val busy = jobs.values.any { !it.final }
        if (!busy || ticking) return
        ticking = true
        main.postDelayed({
            work.execute {
                ticking = false
                safely { evaluate() }
            }
        }, TICK)
    }

    private fun start(queued: AppJob, h: HandoffJob) {
        var job = set(queued.copy(state = AppJobState.CHECKING, reason = "", reasonCode = ""))
        publish()
        // No veto for a missing install-source permission (AND-18): Android asks for it in its own flow.
        val request = PendingAppInstall(h.id, h.path, h.relPath, h.sha256, h.size,
            allowNew = h.intent != AppInstallChecks.INTENT_UPDATE_ONLY, intent = h.intent)
        AppInstallChecks.requestProblem(request, jobsDir)?.let {
            finish(job, AppJobState.REFUSED, it, "refused_by_check")
            return
        }
        // AND-05 managed path, D11: an eligible controller installs under its own authority; an explicitly
        // unattended job without one is refused before anything shows on the device.
        val local = h.source == "local"
        val controllerReady = !local && (hubController || h.unattended) && ControllerClient.get(app).state().ready
        when (ManagedRoute.route(h.unattended, hubController, controllerReady, local)) {
            ManagedRoute.Route.REFUSE -> {
                finish(job, AppJobState.REFUSED, ManagedRoute.REQUIRED_REASON, ManagedRoute.REQUIRED_CODE)
                return
            }
            ManagedRoute.Route.MANAGED -> {
                stageManaged(job, h)
                return
            }
            ManagedRoute.Route.ORDINARY -> Unit
        }
        val staged = stagedCopy(job.id)
        // One copy of the APK, the bytes the Worker hashed, is what is
        // checked, reported and installed.
        val stageProblem = try {
            ensureStageDir()
            AppInstallChecks.stage(File(h.path), h.size, h.sha256, staged)
        } catch (e: Exception) {
            finish(job, AppJobState.FAILED, "could not copy the APK: ${e.message ?: e.javaClass.simpleName}", "staging_failed")
            return
        }
        stageProblem?.let {
            finish(job, AppJobState.REFUSED, it, "refused_by_check")
            return
        }
        val facts = archiveFacts(staged)
        val lookup = facts?.packageName?.takeIf { it.isNotBlank() }?.let(::installedApp) ?: InstalledLookup.Absent
        val installed = (lookup as? InstalledLookup.Visible)?.app
        job = set(job.copy(
            packageName = facts?.packageName.orEmpty(), versionCode = facts?.versionCode ?: 0,
            versionName = facts?.versionName.orEmpty(), label = facts?.label.orEmpty(),
            signer = facts?.let { AppInstallChecks.signerText(it.signers) }.orEmpty(),
            installedCode = installed?.versionCode ?: 0, newInstall = lookup == InstalledLookup.Absent, sha256 = h.sha256,
        ))
        if (AppJobRules.packageBusy(jobs.values, job.id, job.packageName)) {
            // Another job of the same package is with Android: this one waits.
            staged.delete()
            set(job.copy(state = AppJobState.QUEUED, reason = "waits for the other install of ${job.packageName}",
                reasonCode = "waiting_for_package"))
            return
        }
        // Gate A #10: the installed APK's own digest, only where the version is the same (the one case it decides).
        val identified = (lookup as? InstalledLookup.Visible)?.takeIf { it.app.versionCode == facts?.versionCode }
            ?.let { InstalledLookup.Visible(it.app.copy(apkSha256 = installedApkSha(job.packageName))) } ?: lookup
        when (val d = AppInstallChecks.decide(facts, app.packageName, identified, h.intent, h.sha256)) {
            is AppInstallChecks.Decision.Refuse -> finish(job, AppJobState.REFUSED, d.reason, "refused_by_check")
            is AppInstallChecks.Decision.Conflict -> finish(job, AppJobState.REFUSED, d.reason, d.code)
            is AppInstallChecks.Decision.Fail -> finish(job, AppJobState.FAILED, d.reason, "lookup_failed")
            AppInstallChecks.Decision.AlreadyInstalled ->
                finish(job, AppJobState.ALREADY_INSTALLED, "version code ${job.versionCode} from the same signer is installed already",
                    "already_installed")
            AppInstallChecks.Decision.Install -> install(job, h, staged, requireNotNull(facts))
        }
    }

    // ---- the managed path (AND-05, plan Operation flow item 4) ------------------

    /**
     * Hands the Worker's staged copy to the controller read-only; the controller copies it once, decides with
     * its own view of the installed packages and signs the facts it read. The facts wait for the Hub's
     * authorization (the Worker asks the Hub); nothing is shown on the device.
     */
    private fun stageManaged(job: AppJob, h: HandoffJob) {
        val answer = ControllerClient.get(app).stage(job.id, job.generation, File(h.path), h.size, h.sha256, h.intent)
        if (answer == null) {
            finish(job.copy(managed = true), AppJobState.FAILED, "the device's Minion controller did not answer", "controller_unreachable")
            return
        }
        applyControllerJob(job.copy(managed = true), answer)
    }

    /** One step of a managed job: commit with the Hub's authorization, then poll the controller's outcome. */
    /** When the controller stopped answering a managed job, by job id (re-check B residual 04). */
    private val controllerSilentSince = HashMap<String, Long>()

    private fun advanceManaged(job: AppJob, h: HandoffJob?) {
        val client = ControllerClient.get(app)
        val answer = when {
            job.committed || job.state == AppJobState.INSTALLING -> client.job(job.id) ?: return silent(job)
            job.state == AppJobState.CHECKING && job.facts.isNotEmpty() && h != null && h.generation == job.generation &&
                h.authorization.isNotEmpty() && !h.cancel && ManagedRoute.authorizationMatches(h.authorization, job.facts) ->
                client.commit(job.id, job.generation, h.authorization) ?: return silent(job)
            else -> return
        }
        controllerSilentSince.remove(job.id)
        applyControllerJob(job, answer)
    }

    /** No answer from the controller: bounded, then the job fails with the reason instead of blocking the queue. */
    private fun silent(job: AppJob) {
        val now = System.currentTimeMillis()
        val since = controllerSilentSince.getOrPut(job.id) { now }
        if (ManagedRoute.silentTooLong(since, now)) {
            controllerSilentSince.remove(job.id)
            finish(job, AppJobState.FAILED, "the device's Minion controller stopped answering; the outcome is unknown",
                "controller_unreachable")
        }
    }

    /** Takes a controller answer (a job or a refusal) into [job]. */
    private fun applyControllerJob(job: AppJob, answer: String) {
        val o = runCatching { JSONObject(answer) }.getOrNull()
        if (o == null) {
            finish(job, AppJobState.FAILED, "the controller's answer cannot be read", "controller_unreadable")
            return
        }
        val code = o.optString("code")
        val reason = o.optString("reason")
        val state = o.optString("state")
        if (state.isEmpty()) {
            // A refusal of the call itself.
            when {
                ManagedRoute.restage(code, reason) -> set(job.copy(state = AppJobState.QUEUED, facts = "", reason = reason, reasonCode = code))
                // Re-check B residual 11: an authorization of earlier facts is no refusal of the job.
                ManagedRoute.staleAuthorization(code, reason) -> Unit
                code == "controller_busy" -> Unit
                code == "digest_mismatch" || code == "authorization_refused" || code == "caller_refused" ->
                    finish(job, AppJobState.REFUSED, reason.ifEmpty { "the controller refused the install" }, code.ifEmpty { "refused_by_check" })
                else -> finish(job, AppJobState.FAILED, reason.ifEmpty { "the controller could not install it" }, code.ifEmpty { "controller_failed" })
            }
            return
        }
        val facts = o.optJSONObject("facts")
        val result = o.optJSONObject("result")
        var j = job.copy(managed = true, facts = facts?.toString() ?: job.facts, result = result?.toString() ?: job.result)
        // The facts the controller read itself are what the app reports.
        (factsPayload(result) ?: factsPayload(facts))?.let { p ->
            j = j.copy(packageName = p.optString("package").ifEmpty { j.packageName },
                versionCode = p.optLong("version_code").takeIf { it > 0 } ?: j.versionCode,
                versionName = p.optString("version_name").ifEmpty { j.versionName },
                signer = p.optJSONArray("signers")?.let { a -> (0 until a.length()).map { a.optString(it) }.sorted().joinToString(",") }
                    ?.ifEmpty { null } ?: j.signer,
                installedCode = p.optLong("installed_version_code").takeIf { it > 0 } ?: j.installedCode)
        }
        val final = ManagedRoute.finalState(state)
        when {
            final != null -> {
                finish(j.copy(committed = j.committed || state == "installed"), final, reason, code, abandonSession = false)
            }
            state == "committing" -> set(j.copy(state = AppJobState.INSTALLING, committed = true,
                committedAt = j.committedAt.takeIf { it > 0 } ?: System.currentTimeMillis(), reason = "the controller is installing it", reasonCode = ""))
            state == "staged" -> if (j.state != AppJobState.CHECKING || j.reasonCode != AWAITING) {
                set(j.copy(state = AppJobState.CHECKING, reason = "waits for the Hub's authorization of the managed install", reasonCode = AWAITING))
            } else set(j)
        }
    }

    private fun factsPayload(signed: JSONObject?): JSONObject? = signed?.optString("payload")?.takeIf { it.isNotEmpty() }?.let {
        runCatching { JSONObject(String(java.util.Base64.getDecoder().decode(it), UTF_8)) }.getOrNull()
    }

    private fun updateFacts(job: AppJob, archive: AppArchiveFacts, installedCode: Long, sourceAllowed: Boolean): PersonalUpdateFacts {
        val api = Build.VERSION.SDK_INT
        val source = if (api >= 31) runCatching { app.packageManager.getInstallSourceInfo(job.packageName) }.getOrNull() else null
        val owner = if (api >= 34) source?.updateOwnerPackageName else null
        val updateAllowed = api >= 31 && app.checkSelfPermission("android.permission.UPDATE_PACKAGES_WITHOUT_USER_ACTION") ==
            PackageManager.PERMISSION_GRANTED
        return PersonalUpdateFacts(api, archive.targetSdk, installedCode, job.versionCode,
            installerMatches = source?.let { it.installingPackageName == app.packageName },
            updateOwnerPresent = if (api >= 34) source?.let { !owner.isNullOrEmpty() } else null,
            updateOwnerMatches = if (api >= 34) source?.let { owner == app.packageName } else null,
            sourcePermission = sourceAllowed, updatePermission = updateAllowed,
            eligible = AppInstallChecks.canUpdateSilently(api, app.packageName, source?.installingPackageName,
                owner, installedCode, job.versionCode, archive.targetSdk, sourceAllowed, updateAllowed))
    }

    private fun install(start: AppJob, h: HandoffJob, staged: File, archive: AppArchiveFacts) {
        val initial = updateFacts(start, archive, start.installedCode, canInstall)
        val mode = AppJobRules.personalUpdateMode(h, Build.VERSION.SDK_INT, initial.eligible)
        var job = set(start.copy(state = AppJobState.INSTALLING, personalUpdateMode = mode))
        publish()
        val installer = app.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(job.packageName)
            setInstallReason(PackageManager.INSTALL_REASON_USER)
            if (Build.VERSION.SDK_INT >= 31) {
                setRequireUserAction(if (initial.eligible) PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED
                    else PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
            }
        }
        var sessionId = -1
        try {
            FileInputStream(staged).use { input ->
                // The private copy that was checked; the size and every
                // byte come from this one open file.
                val length = input.channel.size()
                if (length != h.size || length <= 0 || length > AppInstallChecks.MAX_APK_BYTES) {
                    finish(job, AppJobState.REFUSED, AppInstallChecks.CHANGED, "refused_by_check")
                    return
                }
                params.setSize(length)
                sessionId = installer.createSession(params)
                // The Android mapping is durable before anything is written
                // to the session (AND-06).
                job = set(job.copy(sessionId = sessionId))
                if (!persist()) error("could not store the install job before writing the session (storage full?)")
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
                        check(total == length) { AppInstallChecks.CHANGED_WHILE_READ }
                        session.fsync(out)
                    }
                    if (UpdateChecks.hex(digest.digest()) != h.sha256) {
                        session.abandon()
                        finish(job.copy(sessionId = -1), AppJobState.REFUSED, AppInstallChecks.DIGEST_MISMATCH, "digest_mismatch")
                        return
                    }
                    // The installed app may have changed while Android copied a large APK.
                    var installedCode = job.installedCode
                    if (h.intent == AppInstallChecks.INTENT_UPDATE_ONLY) {
                        val latest = installedApp(job.packageName)
                        val decision = AppInstallChecks.decide(archive, app.packageName, latest, h.intent, h.sha256)
                        if (decision != AppInstallChecks.Decision.Install) {
                            session.abandon()
                            val reason = when (decision) {
                                is AppInstallChecks.Decision.Refuse -> decision.reason
                                is AppInstallChecks.Decision.Fail -> decision.reason
                                else -> "the installed package changed during staging"
                            }
                            finish(job.copy(sessionId = -1), AppJobState.REFUSED, reason, "refused_by_check")
                            return
                        }
                        installedCode = (latest as? InstalledLookup.Visible)?.app?.versionCode ?: 0
                    }
                    val commitFacts = mode?.let {
                        updateFacts(job, archive, installedCode,
                            runCatching { app.packageManager.canRequestPackageInstalls() }.getOrDefault(false))
                    }
                    if (mode == PersonalUpdateMode.USER_ACTION_NOT_REQUIRED && commitFacts?.eligible != true) {
                        commitFacts?.let { AppEvents.record(app, AppEvents.PACKAGE, "app_update_not_committed",
                            it.detail(sessionId, job.generation, mode, AppEvents.deviceMoment(app))) }
                        session.abandon()
                        finish(job.copy(sessionId = -1), AppJobState.REFUSED,
                            "Android no longer reports that this update can run without confirmation", AppJobRules.SILENT_UPDATE_INELIGIBLE)
                        return
                    }
                    // Right before the commit: the Worker may have withdrawn
                    // or cancelled it.
                    val now = readHandoff()?.firstOrNull { it.id == job.id }
                    if (now == null || now.cancel || now.generation != job.generation) {
                        session.abandon()
                        finish(job.copy(sessionId = -1), AppJobState.CANCELLED, "withdrawn before the commit", "withdrawn")
                        return
                    }
                    job = set(job.copy(committed = true, committedAt = System.currentTimeMillis()))
                    if (!persist()) {
                        // Gate A #3: never a commit whose mapping is not durable.
                        session.abandon()
                        job = set(job.copy(committed = false, committedAt = 0))
                        finish(job.copy(sessionId = -1), AppJobState.FAILED,
                            "could not store the install job before the commit (storage full?)", "persist_failed")
                        return
                    }
                    if (commitFacts != null && mode != null) {
                        AppEvents.record(app, AppEvents.PACKAGE, "app_update_commit",
                            commitFacts.detail(sessionId, job.generation, mode, AppEvents.deviceMoment(app)))
                    }
                    session.commit(statusSender(sessionId, job).intentSender)
                }
            }
        } catch (e: Exception) {
            if (sessionId >= 0 && !job.committed) abandon(sessionId)
            finish(job.copy(sessionId = if (job.committed) sessionId else -1), AppJobState.FAILED,
                "could not hand the APK to Android: ${e.message ?: e.javaClass.simpleName}", "session_failed")
        } finally {
            // The session holds its own copy once written; the Worker keeps
            // its staged copy until the job's result is stored.
            staged.delete()
        }
    }

    private fun statusSender(sessionId: Int, job: AppJob): PendingIntent {
        // Explicit and mutable: Android fills in the status, the session id
        // and the confirmation intent. One request code per session.
        val intent = Intent(app, AppInstallStatusReceiver::class.java)
            .setAction(AppInstallStatusReceiver.ACTION)
            .setPackage(app.packageName)
            .putExtra(AppInstallStatusReceiver.EXTRA_OUR_SESSION, sessionId)
            .putExtra(AppInstallStatusReceiver.EXTRA_JOB, job.id)
            .putExtra(AppInstallStatusReceiver.EXTRA_GENERATION, job.generation)
        val mutable = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
        return PendingIntent.getBroadcast(app, sessionId, intent, PendingIntent.FLAG_UPDATE_CURRENT or mutable)
    }

    /** Applies one callback (live or stored). */
    private fun apply(r: CallbackRecord, confirm: Intent?): Boolean {
        val job = jobs.values.firstOrNull { it.sessionId == r.session && (r.jobId.isEmpty() || it.id == r.jobId) }
        val c = AppJobRules.callback(job, r, confirm != null)
        val mode = job?.personalUpdateMode
        if (mode != null && c != AppJobRules.Callback.Ignore) {
            AppEvents.record(app, AppEvents.PACKAGE, "app_update_callback",
                "session=${r.session} generation=${r.generation} requested=${mode.name.lowercase()} status=${r.status} " +
                    "category=${AppJobRules.callbackCategory(r)} confirmation_intent=${confirm != null} " +
                    "prompt_offered=${c == AppJobRules.Callback.Waiting} blocker_named=${r.other.isNotBlank()} ${AppEvents.deviceMoment(app).detail()}")
        }
        when (c) {
            AppJobRules.Callback.Ignore -> Unit
            AppJobRules.Callback.Waiting -> {
                confirmations[job!!.id] = confirm!!
                val waiting = set(job.copy(state = AppJobState.WAITING, reason = waitingReason(),
                    reasonCode = "confirm_on_device", waitingSince = job.waitingSince.takeIf { it > 0 } ?: System.currentTimeMillis()))
                // AND-05: Android's own confirmation, once, through the shared handler.
                PendingActions.offer(app, actionKey(waiting), "Confirm the install of ${waiting.label.ifBlank { waiting.packageName }}",
                    confirm, this)
            }
            AppJobRules.Callback.LostConfirmation -> recoverOne(job!!.copy(state = AppJobState.WAITING),
                inHandoff = readHandoff()?.any { it.id == job.id && !it.cancel && it.generation == job.generation } == true)
            is AppJobRules.Callback.To -> {
                val current = checkNotNull(job)
                finish(current, c.state, c.reason, c.reasonCode, abandonSession = false)
                if (c.abandon) {
                    // Store the decision before abandoning: Android may send another result for that session.
                    if (!persist()) {
                        jobs[current.id] = current
                        return false
                    }
                    abandon(current.sessionId)
                }
            }
        }
        return true
    }

    private fun withdraw(job: AppJob, state: String, reason: String, code: String) {
        if (job.committed && job.state == AppJobState.INSTALLING) {
            // Android owns a committed session: its result (late success
            // included) is reported as it comes.
            return
        }
        finish(job, state, reason, code)
    }

    private fun noResult(job: AppJob) {
        val installed = job.packageName.isNotBlank() && installedMatches(job)
        if (installed) {
            finish(job, AppJobState.INSTALLED, "", "", abandonSession = false)
        } else if (job.sessionId < 0 || sessionInfo(job.sessionId) == null) {
            finish(job, AppJobState.FAILED, "Android sent no install result", "no_android_result", abandonSession = false)
        }
    }

    /** At process start (and after a package replacement): stored callbacks, then every unfinished job. */
    private fun recover() {
        load()
        importLegacy()
        canInstall = app.packageManager.canRequestPackageInstalls()
        for ((file, record) in synchronized(delivering) { inbox.pending().filter { it.first.name !in delivering } }) {
            if (apply(record, null) && persist()) inbox.remove(file)
        }
        val handoff = readHandoff().orEmpty().filter { !it.cancel }.associateBy { it.id }
        // Gate A #2: a callback a cold receiver is delivering right now is applied by that delivery first; its job
        // is not reconciled before (its session may be gone because Android finished it).
        val inFlight = synchronized(delivering) {
            inbox.pending().filter { it.first.name in delivering }.map { it.second.session }.toSet() + inFlightSessions
        }
        for (job in jobs.values.toList()) {
            // A crash between recording a blocked confirmation and abandoning it must not revive the prompt.
            if (job.final && job.silentPersonalUpdate && job.reasonCode == AppJobRules.SILENT_UPDATE_REQUIRES_CONFIRMATION) {
                abandon(job.sessionId)
            }
            if (job.final) continue
            // A managed job: the controller keeps it across restarts; a committed one is settled by polling it,
            // one waiting for the Hub keeps its facts.
            if (job.managed) continue
            if (!SelfUpdateRules.deliveringFor(job.sessionId, inFlight)) {
                recoverOne(job, inHandoff = handoff[job.id]?.generation == job.generation)
            }
        }
        // Private copies of jobs that no longer run.
        stageDir.listFiles { f -> f.isFile && f.name.endsWith(".apk") }?.forEach { f ->
            val id = f.name.removeSuffix(".apk")
            if (jobs[id]?.state != AppJobState.CHECKING) f.delete()
        }
        persist()
        publish()
        scheduleTick()
    }

    private fun recoverOne(job: AppJob, inHandoff: Boolean) {
        val staged = readHandoff()?.firstOrNull { it.id == job.id }?.path?.let(::File)
        val session = if (job.sessionId >= 0) sessionInfo(job.sessionId) else null
        val decision = AppJobRules.recover(
            job,
            installedMatches = job.packageName.isNotBlank() && installedMatches(job),
            sessionLive = session != null,
            inHandoff = inHandoff,
            stagedExists = staged?.isFile == true,
            sessionCommitted = session?.isCommitted,
        )
        when (decision) {
            AppJobRules.Recovery.Keep -> if (job.state == AppJobState.CHECKING) set(job.copy(state = AppJobState.QUEUED))
            AppJobRules.Recovery.Wait -> set(job.copy(committedAt = System.currentTimeMillis()))
            AppJobRules.Recovery.Installed -> {
                finish(job, AppJobState.INSTALLED, "", "", abandonSession = false)
            }
            is AppJobRules.Recovery.Recreate -> {
                // D3: the old session must be confirmed inactive first; the
                // replacement generation comes from the Worker only after
                // the Hub renewed the authority and the digest was verified.
                // The confirmation deadline (waitingSince) is kept.
                confirmations.remove(job.id)
                PendingActions.clear(app, actionKey(job))
                closeForRecreation(job.copy(state = AppJobState.CLOSING), decision.abandon)
            }
            is AppJobRules.Recovery.Interrupt -> {
                if (decision.abandon >= 0) abandon(decision.abandon)
                finish(job.copy(sessionId = -1), AppJobState.INTERRUPTED, decision.reason, "app_restarted", abandonSession = false)
            }
        }
    }

    /**
     * Abandons the job's old session (this one only) and asks the Worker for
     * a replacement generation once Android confirms the session inactive;
     * while it is not, the job stays closing and is tried again, a few times
     * (AppJobRules.closeStep).
     */
    private fun closeForRecreation(job: AppJob, session: Int) {
        val id = if (session >= 0) session else job.sessionId
        if (id >= 0) abandon(id)
        val live = id >= 0 && sessionInfo(id) != null
        val attempts = (closeAttempts[job.id] ?: 0) + 1
        closeAttempts[job.id] = attempts
        when (AppJobRules.closeStep(live, attempts)) {
            AppJobRules.Close.Inactive -> {
                closeAttempts.remove(job.id)
                set(job.copy(state = AppJobState.RECREATE, sessionId = -1, committed = false, committedAt = 0,
                    reason = "the lost session is closed; waiting for the Worker to recreate the install", reasonCode = "recreate_requested"))
            }
            AppJobRules.Close.Retry -> set(job.copy(state = AppJobState.CLOSING, sessionId = id,
                reason = "closing the lost Android session", reasonCode = "closing_session"))
            AppJobRules.Close.GiveUp -> {
                closeAttempts.remove(job.id)
                finish(job.copy(sessionId = -1), AppJobState.INTERRUPTED, "the lost Android session could not be closed", "session_not_closed",
                    abandonSession = false)
            }
        }
    }

    /**
     * The v1 single attempt (preferences of v0.35 and older): its own session
     * is abandoned when it never finished (the Worker imports its request and
     * history), its staged copy removed. Nothing else is touched.
     */
    private fun importLegacy() {
        if (!preferences.contains("id")) return
        val state = preferences.getString("state", "").orEmpty()
        val session = preferences.getInt("session", -1)
        if (session >= 0 && !AppJobState.final(state) && state != "declined") abandon(session)
        File(stageDir, "staged.apk").delete()
        preferences.edit().remove("id").remove("state").remove("reason").remove("package").remove("code")
            .remove("version").remove("label").remove("signer").remove("installed").remove("new").remove("session").commit()
    }

    private fun installedMatches(job: AppJob): Boolean {
        val found = installedApp(job.packageName) as? InstalledLookup.Visible ?: return false
        if (found.app.versionCode != job.versionCode || job.signer.isBlank() || AppInstallChecks.signerText(found.app.signers) != job.signer) {
            return false
        }
        // Gate A #10, Recheck A 10: the installed APK must provably be the job's bytes; an unavailable digest is no match.
        val want = job.sha256.ifBlank { readHandoff()?.firstOrNull { it.id == job.id }?.sha256.orEmpty() }
        return AppJobRules.installedIdentical(want, installedApkSha(job.packageName))
    }

    /** SHA-256 of an installed single-APK package's base.apk; null for split APKs or an unreadable file. */
    @Suppress("DEPRECATION")
    private fun installedApkSha(packageName: String): String? = runCatching {
        val info = app.packageManager.getApplicationInfo(packageName, 0)
        if (!info.splitSourceDirs.isNullOrEmpty()) return@runCatching null
        val digest = MessageDigest.getInstance("SHA-256")
        FileInputStream(File(info.sourceDir)).use { input ->
            val buffer = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buffer)
                if (n < 0) break
                digest.update(buffer, 0, n)
            }
        }
        UpdateChecks.hex(digest.digest())
    }.getOrNull()

    @Suppress("DEPRECATION")
    private fun sessionInfo(id: Int): PackageInstaller.SessionInfo? =
        runCatching { app.packageManager.packageInstaller.getSessionInfo(id) }.getOrNull()

    /** Abandons this one session (never a sweep). */
    private fun abandon(sessionId: Int) {
        if (sessionId >= 0) runCatching { app.packageManager.packageInstaller.abandonSession(sessionId) }
    }

    /**
     * What a waiting job says before the person acts (AND-05): Android asks on
     * the device; an Unattended device says plainly that this needs a person.
     */
    private fun waitingReason(): String =
        if (HubPolicy.unattended(app)) "Android requires a person to confirm this install on the device (this ordinary device has no controller)"
        else "Android asks to confirm the install on this device"

    private fun actionKey(job: AppJob) = "app:${job.id}:${job.sessionId}"

    private fun finish(job: AppJob, state: String, reason: String, code: String, abandonSession: Boolean = true) {
        // A managed job that the controller has not committed is cancelled there too (only that job).
        if (job.managed && !job.committed && job.result.isEmpty()) runCatching { ControllerClient.get(app).cancel(job.id) }
        // A session waiting for a confirmation is still abandoned; one that
        // Android is installing is not (its result comes as it comes).
        if (abandonSession && job.sessionId >= 0 && (!job.committed || job.state == AppJobState.WAITING)) abandon(job.sessionId)
        confirmations.remove(job.id)
        PendingActions.clear(app, actionKey(job))
        stagedCopy(job.id).delete()
        set(job.copy(state = state, reason = reason, reasonCode = code))
    }

    private fun set(job: AppJob): AppJob {
        val j = job.copy(updatedAt = System.currentTimeMillis())
        jobs[j.id] = j
        return j
    }

    /** Finished jobs stay reported while the Worker hands them over, then a while longer. */
    private fun prune(inHandoff: Set<String>, now: Long) {
        jobs.values.removeAll { it.final && it.id !in inHandoff && now - it.updatedAt > KEEP_FINISHED }
    }

    private fun stagedCopy(id: String) = File(stageDir, "$id.apk")

    // ---- persistence --------------------------------------------------------

    private fun load() {
        if (!stateFile.isFile) return
        runCatching {
            val list = JSONObject(stateFile.readText(UTF_8)).optJSONArray("jobs") ?: return
            for (i in 0 until list.length()) {
                val o = list.optJSONObject(i) ?: continue
                val id = o.optString("id")
                if (id.isBlank()) continue
                jobs[id] = AppJob(
                    id = id, generation = o.optInt("generation"), state = o.optString("state"), reason = o.optString("reason"),
                    reasonCode = o.optString("reason_code"), packageName = o.optString("package"), versionCode = o.optLong("version_code"),
                    versionName = o.optString("version_name"), label = o.optString("label"), signer = o.optString("signer"),
                    installedCode = o.optLong("installed_code"), newInstall = o.optBoolean("new_install"),
                    sessionId = o.optInt("session", -1), committed = o.optBoolean("committed"), committedAt = o.optLong("committed_at"),
                    waitingSince = o.optLong("waiting_since"), updatedAt = o.optLong("updated_at"), recreated = o.optBoolean("recreated"),
                    managed = o.optBoolean("managed"), facts = o.optString("facts"), result = o.optString("result"),
                    sha256 = o.optString("sha256"),
                    personalUpdateMode = PersonalUpdateMode.entries.firstOrNull { it.name == o.optString("personal_update_mode") },
                )
            }
        }.onFailure { noteError("the stored install jobs cannot be read: ${it.message ?: it.javaClass.simpleName}") }
    }

    /** Stores every job; false when it could not (Gate A #3: then nothing is committed and no stored callback goes). */
    private fun persist(): Boolean {
        val list = JSONArray()
        for (j in jobs.values) {
            list.put(JSONObject().put("id", j.id).put("generation", j.generation).put("state", j.state).put("reason", j.reason)
                .put("reason_code", j.reasonCode).put("package", j.packageName).put("version_code", j.versionCode)
                .put("version_name", j.versionName).put("label", j.label).put("signer", j.signer)
                .put("installed_code", j.installedCode).put("new_install", j.newInstall).put("session", j.sessionId)
                .put("committed", j.committed).put("committed_at", j.committedAt).put("waiting_since", j.waitingSince)
                .put("updated_at", j.updatedAt).put("recreated", j.recreated).put("sha256", j.sha256)
                .put("managed", j.managed).put("facts", j.facts).put("result", j.result)
                .put("personal_update_mode", j.personalUpdateMode?.name))
        }
        try {
            ensureStageDir()
            atomicWrite(stateFile, JSONObject().put("schema", 1).put("jobs", list).toString() + "\n")
            return true
        } catch (e: Exception) {
            // Surfaced to the Worker and the Hub (AND-41), never silent.
            noteError("could not store the install jobs: ${e.message ?: e.javaClass.simpleName}")
            return false
        }
    }

    private fun noteError(text: String) {
        lastError = text.take(300)
    }

    // ---- reporting ----------------------------------------------------------

    private fun publish() {
        val prompt = AppJobRules.promptJob(jobs.values, confirmations.keys)
        val shown = prompt ?: jobs.values.lastOrNull()
        val v = AppInstallView(
            shown?.state.orEmpty(), shown?.let { it.label.ifBlank { it.packageName } }.orEmpty(), shown?.let(::reasonLine).orEmpty(),
            prompt != null,
        )
        writeStatus()
        if (v != view) {
            view = v
            onChange?.invoke()
        }
    }

    /** A waiting job's reason with where its confirmation is (AND-21: a notification that cannot reach anyone). */
    private fun reasonLine(job: AppJob): String {
        if (job.state != AppJobState.WAITING) return job.reason
        val info = PendingActions.info(actionKey(job)) ?: return job.reason
        return when {
            info.launched -> job.reason
            info.problem.isNotEmpty() -> "${job.reason}; ${info.problem}"
            info.notified -> "${job.reason} (notification posted)"
            else -> job.reason
        }
    }

    private fun writeStatus() {
        // AND-18: the install-source permission is a fact, never a block; Android asks for it itself.
        val block = ""
        val list = JSONArray()
        for (j in jobs.values) {
            list.put(JSONObject()
                .put("id", j.id).put("generation", j.generation).put("state", j.state).put("reason", reasonLine(j))
                .put("reason_code", j.reasonCode).put("package", j.packageName).put("version_code", j.versionCode)
                .put("version_name", j.versionName).put("label", j.label).put("signer_sha256", j.signer)
                .put("installed_version_code", j.installedCode).put("new_install", j.newInstall)
                .apply {
                    // The controller's signed statements (managed path): the facts while the Hub's authorization is
                    // awaited, the result once final.
                    if (j.facts.isNotEmpty() && !j.final && !j.committed) runCatching { put("controller_facts", JSONObject(j.facts)) }
                    if (j.result.isNotEmpty()) runCatching { put("controller_result", JSONObject(j.result)) }
                })
        }
        val json = JSONObject()
            .put("schema", 2)
            .put("ready", block.isEmpty())
            .put("block_reason", block)
            .put("sdk_int", Build.VERSION.SDK_INT)
            .put("can_request_installs", canInstall)
            .put("error", lastError)
            .put("jobs", list)
        // Minion's own installer of record (API 30+) and update owner (API 34+), absent when unknown (AND-03).
        json.put("package", InstallFactsReader.packageJson(InstallFactsReader.read(app, UpdatePolicy.AUTOMATIC, true, canInstall, null)))
        val text = json.toString()
        if (text == lastStatus) return
        try {
            ensureDir()
            json.put("updated_at", Instant.now().toString())
            atomicWrite(File(updateDir, STATUS_FILE), json.toString() + "\n")
            lastStatus = text
        } catch (e: Exception) {
            noteError("could not report the install jobs: ${e.message ?: e.javaClass.simpleName}")
        }
    }

    private fun ensureDir() {
        if (!updateDir.isDirectory) {
            check(updateDir.mkdirs() || updateDir.isDirectory)
            Os.chmod(updateDir.path, 448) // 0700
        }
    }

    private fun ensureStageDir() {
        if (!stageDir.isDirectory) check(stageDir.mkdirs() || stageDir.isDirectory)
        Os.chmod(stageDir.path, 448) // 0700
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
    private fun archiveFacts(file: File): AppArchiveFacts? = runCatching {
        val pm = app.packageManager
        val info = if (Build.VERSION.SDK_INT >= 33) {
            pm.getPackageArchiveInfo(file.path, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else {
            pm.getPackageArchiveInfo(file.path, PackageManager.GET_SIGNING_CERTIFICATES)
        } ?: return@runCatching null
        val label = runCatching {
            info.applicationInfo?.let {
                it.sourceDir = file.path
                it.publicSourceDir = file.path
                pm.getApplicationLabel(it).toString()
            }
        }.getOrNull().orEmpty().take(100)
        AppArchiveFacts(info.packageName, info.longVersionCode, info.versionName.orEmpty().take(100),
            label.ifBlank { info.packageName.orEmpty() }, signers(info), lineage(info), info.applicationInfo?.targetSdkVersion)
    }.getOrNull()

    /**
     * The installed package (AND-16): visible with its version and signers,
     * absent, unknown (Android may hide it from Minion) or a failed lookup;
     * never every error collapsed to absent.
     */
    @Suppress("DEPRECATION")
    private fun installedApp(packageName: String): InstalledLookup = try {
        val info = if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getPackageInfo(packageName,
                PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else {
            app.packageManager.getPackageInfo(packageName, PackageManager.GET_SIGNING_CERTIFICATES)
        }
        InstalledLookup.Visible(InstalledApp(info.longVersionCode, signers(info)))
    } catch (_: PackageManager.NameNotFoundException) {
        InstalledLookup.notFound(Build.VERSION.SDK_INT)
    } catch (e: Exception) {
        InstalledLookup.Failed(e.message ?: e.javaClass.simpleName)
    }

    private fun signers(info: PackageInfo?): List<String> {
        val signing = info?.signingInfo ?: return emptyList()
        return signing.apkContentsSigners.orEmpty().map { UpdateChecks.sha256(it.toByteArray()) }
    }

    private fun lineage(info: PackageInfo?): List<String> {
        val signing = info?.signingInfo ?: return emptyList()
        if (signing.hasMultipleSigners()) return emptyList()
        return signing.signingCertificateHistory.orEmpty().map { UpdateChecks.sha256(it.toByteArray()) }
    }

    private fun safely(action: () -> Unit) {
        try {
            action()
        } catch (e: Exception) {
            // Never take the Worker service down with an install problem;
            // the error is reported with the jobs.
            noteError("install dispatch error: ${e.message ?: e.javaClass.simpleName}")
            runCatching { writeStatus() }
        }
    }

    companion object {
        const val HANDOFF_FILE = "app-install-jobs.json"
        const val STATUS_FILE = "app-install-status.json"
        const val WORKER_STAGE_DIR = "app-jobs"
        private const val RESULT_TIMEOUT = 10 * 60_000L
        private const val DEFAULT_CONFIRM = 30 * 60_000L
        private const val KEEP_FINISHED = 10 * 60_000L
        private const val TICK = 1_000L
        private const val AWAITING = "awaiting_hub_authorization"
        private val RECREATING = setOf(AppJobState.CLOSING, AppJobState.RECREATE)

        @SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: AppInstaller? = null

        fun get(context: Context): AppInstaller =
            instance ?: synchronized(this) { instance ?: AppInstaller(context).also { instance = it } }

        /** Callbacks the receiver stored that a live delivery applies right now (in this process). */
        internal val delivering: MutableSet<String> = java.util.concurrent.ConcurrentHashMap.newKeySet()
        /** Sessions whose callback a receiver is delivering live, also when storing it failed (Recheck A 02). */
        internal val inFlightSessions: MutableSet<Int> = java.util.concurrent.ConcurrentHashMap.newKeySet()

        /** The receiver's inbox of [context]'s app (AND-41). */
        fun inbox(context: Context) = CallbackInbox(File(context.applicationContext.noBackupFilesDir, "app-install/callbacks"))
    }
}

/**
 * Receives the commit result of an app install; not exported, reached only by
 * our own mutable PendingIntent. It stores the minimal callback before it
 * hands it on and finishes in a finally block (AND-41): a callback that
 * starts a cold process, or one whose process dies right after, is applied
 * by the next recovery. The work happens off the broadcast path.
 */
class AppInstallStatusReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != ACTION) return
        val pending = goAsync()
        try {
            val record = CallbackRecord(
                session = intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -2),
                ourSession = intent.getIntExtra(EXTRA_OUR_SESSION, -1),
                jobId = intent.getStringExtra(EXTRA_JOB).orEmpty(),
                generation = intent.getIntExtra(EXTRA_GENERATION, 0),
                status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE),
                message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty(),
                at = System.currentTimeMillis(),
                other = intent.getStringExtra(PackageInstaller.EXTRA_OTHER_PACKAGE_NAME).orEmpty(),
            )
            // Recheck A 02: in flight before anything else, also when storing it fails: recovery leaves its job alone.
            AppInstaller.inFlightSessions.add(record.session)
            // Stored and marked as delivered live under one lock: a drain of the inbox never applies it a second time.
            val stored = synchronized(AppInstaller.delivering) {
                runCatching { AppInstaller.inbox(context).persist(record) }.also { r -> r.getOrNull()?.let { AppInstaller.delivering.add(it.name) } }
            }
            AppInstaller.get(context).onCallback(record, confirmIntent(intent), stored.getOrNull(), stored.exceptionOrNull())
        } catch (_: Exception) {
            // Nothing more can be done here; recovery applies what was stored.
        } finally {
            pending.finish()
        }
    }

    @Suppress("DEPRECATION")
    private fun confirmIntent(intent: Intent): Intent? =
        if (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, 1) != PackageInstaller.STATUS_PENDING_USER_ACTION) null
        else if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
        else intent.getParcelableExtra(Intent.EXTRA_INTENT)

    companion object {
        const val ACTION = "cc.nasz.minion.APP_INSTALL_STATUS"
        const val EXTRA_OUR_SESSION = "cc.nasz.minion.extra.APP_SESSION"
        const val EXTRA_JOB = "cc.nasz.minion.extra.APP_JOB"
        const val EXTRA_GENERATION = "cc.nasz.minion.extra.APP_GENERATION"
    }
}
