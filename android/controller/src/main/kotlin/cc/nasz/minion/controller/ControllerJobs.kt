// Managed installs and package operations under the controller's device owner authority (plan Operation flow
// item 4, AND-05 managed path, AND-12, AND-16): the controller copies the job's bytes once from the read-only
// file descriptor the app hands over, reads the facts itself and signs them; it commits only with the Hub's
// authorization of exactly those facts (verified against the pinned Hub root) and streams the same private
// copy into the session; it keeps every job and its signed result across restarts and reconciles a committed
// job with the session and the installed package. A package operation runs only with its own Hub
// authorization, once. Nothing here asks a person anything.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ApplicationInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.BatteryManager
import android.os.Build
import android.os.ParcelFileDescriptor
import android.os.PowerManager
import android.os.SystemClock
import cc.nasz.minion.shared.ControllerContract
import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.security.MessageDigest
import java.security.SecureRandom

class ControllerJobs private constructor(context: Context) {
    private val app = context.applicationContext
    private val store = JobStore(File(app.noBackupFilesDir, "jobs.json"))
    private val stageDir = File(app.noBackupFilesDir, "stage")
    private val random = SecureRandom()

    private val inbox = inbox(app)

    init {
        // Stored callbacks first, then inference from sessions and packages.
        for ((file, c) in inbox.pending()) {
            onResult(c.tag, c.generation, c.session, c.status, c.message)
            file.delete()
        }
        reconcile()
    }

    /** The receiver's entry: [stored] (by the receiver, before this instance existed) is applied, then forgotten. */
    fun deliver(c: CallbackInbox.Callback, stored: File?) {
        onResult(c.tag, c.generation, c.session, c.status, c.message)
        stored?.delete()
    }

    private fun now() = System.currentTimeMillis()

    private fun error(code: String, reason: String) = MiniJson.write(linkedMapOf("code" to code, "reason" to reason))

    private fun root(): ByteArray? = Setup.extras(app)?.hubRoot ?: Setup.adoptedRoot(app)

    // ---- status -------------------------------------------------------------------------------------------

    fun status(): String {
        synchronized(this) { reconcile() }
        val setup = Setup.state(app)
        if (!setup.done && setup.extras.isNotEmpty()) Setup.runAsync(app)
        val owner = Owner.isDeviceOwner(app)
        val extras = Setup.extras(app)
        val adopted = setup.adoptCommitted
        val root = extras?.hubRoot ?: Setup.adoptedRoot(app)
        val m = linkedMapOf<String, Any?>(
            "device_owner" to owner, "user" to Owner.user(), "version_code" to BuildConfig.VERSION_CODE,
            "key_id" to ControllerKey.keyId(), "enrolled" to (owner && (extras != null || adopted) && ControllerKey.exists()),
            "setup_done" to (setup.done || adopted), "hub_root" to (root?.let(::b64) ?: ""), "hub" to (extras?.hub ?: Setup.adoptedHub(app)),
            // DESIGN-15: this controller can make an existing device hands-off (adoption transactions).
            "handsoff" to 1, "adoption_pending" to (setup.adoptRoot.isNotEmpty() && !adopted),
            "worker_update" to 1,
            "device_control" to deviceControl(),
            "reason" to when {
                !owner -> "the controller is not the device owner of this device"
                extras == null && !adopted -> if (setup.adoptRoot.isNotEmpty()) "waiting for the Hub to confirm the controller"
                    else "the device is not hands-off yet"
                !setup.done && !adopted -> setup.error.ifEmpty { "setup is not finished" }
                else -> ""
            },
        )
        return MiniJson.write(m)
    }

    /** The optional paired adb path's state for the app's screen and notification (D18). */
    private fun deviceControl(): Map<String, Any?> {
        val dc = cc.nasz.minion.devicecontrol.DeviceControl
        if (!dc.available) return linkedMapOf("available" to false)
        val c = dc.get(app)
        return linkedMapOf("available" to true, "enabled" to c.enabled, "line" to c.statusLine(), "paired" to c.paired,
            "setup" to c.setup, "state" to c.state.name)
    }

    // ---- managed install ----------------------------------------------------------------------------------

    /** Copies the job's bytes once, reads and signs the facts. */
    @Synchronized fun stage(jobId: String, generation: Int, pfd: ParcelFileDescriptor, size: Long, sha256: String, intent: String): String {
        pfd.use {
            if (!Owner.isDeviceOwner(app)) return error(ControllerContract.CODE_NOT_OWNER, "the controller is not the device owner")
            if (root() == null || !ControllerKey.exists()) return error(ControllerContract.CODE_NOT_ENROLLED, "the controller is not enrolled")
            if (!Regex("^[A-Za-z0-9._:-]{1,64}$").matches(jobId) || size <= 0 || size > MAX_APK || !Authorization.validDigest(sha256)) {
                return error(ControllerContract.CODE_STAGING, "invalid job")
            }
            store.get(jobId)?.let { j ->
                if (j.generation == generation && j.state == ControllerJob.STAGED) return jobJson(j)
                if (j.state == ControllerJob.COMMITTING) return error(ControllerContract.CODE_BUSY, "the job is being installed")
                if (j.op == Authorization.OP_WORKER_UPDATE && j.generation == generation && j.final &&
                    j.code != "stale" && j.code != "superseded") return jobJson(j)
            }
            if (store.all().count { it.state == ControllerJob.STAGED } >= MAX_STAGED) {
                // Bounded storage: the oldest staged job that never got an authorization goes.
                store.all().filter { it.state == ControllerJob.STAGED }.minByOrNull { it.updatedAt }?.let { old ->
                    retireStage(old, "superseded", "replaced by newer jobs")
                }
            }
            stageDir.mkdirs()
            val file = File(stageDir, "$jobId.apk")
            val digest = MessageDigest.getInstance("SHA-256")
            var total = 0L
            FileInputStream(it.fileDescriptor).use { input ->
                FileOutputStream(file).use { out ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        total += n
                        if (total > size) break
                        digest.update(buf, 0, n)
                        out.write(buf, 0, n)
                    }
                    out.fd.sync()
                }
            }
            if (total != size || hex(digest.digest()) != sha256) {
                file.delete()
                return error(ControllerContract.CODE_DIGEST, "the bytes the app handed over do not have the job's digest")
            }
            val archive = archive(file)
            if (archive == null) {
                file.delete()
                return finishNow(ControllerJob(jobId, generation, "refused"), "refused", ControllerContract.CODE_REFUSED, "Android cannot read the APK", sha256)
            }
            val op = Authorization.stagedInstallOperation(archive.packageName, intent)
            val staged = ControllerJob(jobId, generation, ControllerJob.STAGED, staged = file.path, op = op)
            when (val d = InstallRules.decide(archive.packageName, archive.versionCode, archive.signers, archive.lineage,
                lookup(archive.packageName), intent, BuildConfig.SIGNING_CERT_SHA256, sha256, op)) {
                is InstallDecision.Refuse -> return finishNow(staged, "refused", ControllerContract.CODE_REFUSED, d.reason, sha256, archive)
                is InstallDecision.Fail -> return finishNow(staged, "failed", "lookup_failed", d.reason, sha256, archive)
                InstallDecision.AlreadyInstalled -> return finishNow(staged, "already_installed", "already_installed", "", sha256, archive)
                is InstallDecision.Conflict -> return finishNow(staged, "refused", d.code, d.reason, sha256, archive)
                InstallDecision.Install -> Unit
            }
            val nonce = ByteArray(16).also(random::nextBytes)
            val facts = Facts(jobId, generation, nonce, archive.packageName, archive.versionCode, archive.versionName, archive.signers,
                sha256, size, ControllerKey.keyId(), true)
            val signed = ControllerKey.sign(Statements.PURPOSE_FACTS, Statements.facts(facts))
            val job = staged.copy(nonce = b64(nonce), facts = b64(signed.payload), factsSig = b64(signed.sig),
                stagedAtElapsed = SystemClock.elapsedRealtime())
            store.put(job, now())
            return jobJson(job)
        }
    }

    private fun retireStage(job: ControllerJob, code: String, reason: String) {
        if (job.op == Authorization.OP_WORKER_UPDATE) {
            finishNow(job, "cancelled", code, reason, factsOf(job)?.sha256.orEmpty())
        } else {
            File(job.staged).delete()
            store.put(job.copy(state = "cancelled", code = code, reason = reason, staged = ""), now())
        }
    }

    /** Commits a staged job with the Hub's authorization of exactly its facts. */
    @Synchronized fun commit(jobId: String, generation: Int, authorization: String): String {
        val job = store.get(jobId) ?: return error(ControllerContract.CODE_UNKNOWN_JOB, "the controller has no such job")
        if (job.final || job.state == ControllerJob.COMMITTING) return jobJson(job)
        if (job.generation != generation) return error(ControllerContract.CODE_UNKNOWN_JOB, "another hand-off of the job")
        val root = root()?.takeIf { ControllerKey.exists() }
            ?: return error(ControllerContract.CODE_NOT_ENROLLED, "the controller is not enrolled")
        if (!Owner.isDeviceOwner(app)) return error(ControllerContract.CODE_NOT_OWNER, "the controller is not the device owner")
        val facts = factsOf(job) ?: return error(ControllerContract.CODE_UNKNOWN_JOB, "the job's facts are gone")
        // The copy is fresh only within this boot and a bounded time; else it is copied and authorized again.
        val age = SystemClock.elapsedRealtime() - job.stagedAtElapsed
        if (age < 0 || age > STAGE_TTL_MS) {
            retireStage(job, "stale", "the copy is too old; it is copied again")
            return error(ControllerContract.CODE_AUTHORIZATION, "the copy is too old; hand the job over again")
        }
        val p = when (val v = Authorization.verify(authorization, root, ControllerKey.keyId(), now())) {
            is Verdict.Refused -> return error(ControllerContract.CODE_AUTHORIZATION, v.reason)
            is Verdict.Ok -> v.payload
        }
        if (!Authorization.matchesInstall(p, facts, job.op)) {
            return error(ControllerContract.CODE_AUTHORIZATION, "the Hub authorized another job, other bytes or another copy")
        }
        val archive = archive(File(job.staged))
            ?: return finishNow(job, "failed", ControllerContract.CODE_STAGING, "the private copy is gone", facts.sha256)
        if (archive.packageName != facts.packageName || archive.versionCode != facts.versionCode || archive.signers != facts.signers) {
            return finishNow(job, "refused", ControllerContract.CODE_DIGEST, "the private copy no longer matches the authorized APK", facts.sha256)
        }
        when (val d = InstallRules.decide(archive.packageName, archive.versionCode, archive.signers, archive.lineage,
            lookup(archive.packageName), p.intent, BuildConfig.SIGNING_CERT_SHA256, facts.sha256, job.op)) {
            is InstallDecision.Refuse -> return finishNow(job, "refused", ControllerContract.CODE_REFUSED, d.reason, facts.sha256, archive)
            is InstallDecision.Fail -> return finishNow(job, "failed", "lookup_failed", d.reason, facts.sha256, archive)
            InstallDecision.AlreadyInstalled -> return finishNow(job, "already_installed", "already_installed", "", facts.sha256, archive)
            is InstallDecision.Conflict -> return finishNow(job, "refused", d.code, d.reason, facts.sha256, archive)
            InstallDecision.Install -> Unit
        }
        return try {
            Installer.commit(app, File(job.staged), facts.packageName, facts.sha256, job.id, job.generation) { session ->
                // Recheck the installed Worker and device owner after streaming, just before commit.
                val before = if (job.op == Authorization.OP_WORKER_UPDATE) {
                    val current = lookup(facts.packageName)
                    val decision = InstallRules.decide(archive.packageName, archive.versionCode, archive.signers, archive.lineage,
                        current, p.intent, BuildConfig.SIGNING_CERT_SHA256, facts.sha256, job.op)
                    if (!Owner.isDeviceOwner(app)) throw WorkerUpdateRefused("the controller is no longer the device owner")
                    when (decision) {
                        is InstallDecision.Refuse -> throw WorkerUpdateRefused(decision.reason)
                        is InstallDecision.Fail -> throw WorkerUpdateRefused(decision.reason)
                        else -> check(decision == InstallDecision.Install)
                    }
                    (current as Lookup.Visible).app
                } else Installed(installedVersion(facts.packageName) ?: 0, emptyList(), installedApkSha(facts.packageName))
                // Prepared: persisted before the commit, committedAt still 0 (Gate B #4).
                store.put(job.copy(state = ControllerJob.COMMITTING, sessionId = session, installedBefore = before.versionCode,
                    shaBefore = before.apkSha256.orEmpty()), now())
                if (job.op == Authorization.OP_WORKER_UPDATE && !Authorization.workerUpdateUnexpired(p, now())) {
                    throw WorkerUpdateRefused("the Worker update authorization expired before commit", ControllerContract.CODE_AUTHORIZATION)
                }
            }
            // Android owns the outcome once commit returns. If the timestamp write fails, the durable prepared
            // record and Android's session still allow recovery; reporting a failed install here would be premature.
            store.get(jobId)?.takeIf { it.state == ControllerJob.COMMITTING }?.let { runCatching { store.put(it.copy(committedAt = now()), now()) } }
            jobJson(store.get(jobId)!!)
        } catch (_: Installer.DigestMismatch) {
            finishNow(job, "refused", ControllerContract.CODE_DIGEST, "the bytes streamed into the session do not have the authorized digest", facts.sha256)
        } catch (e: WorkerUpdateRefused) {
            finishNow(job, "refused", e.code, e.message.orEmpty(), facts.sha256)
        } catch (e: Exception) {
            finishNow(job, "failed", "session_failed", "could not hand the APK to Android: ${e.message ?: e.javaClass.simpleName}", facts.sha256)
        }
    }

    private class WorkerUpdateRefused(reason: String, val code: String = ControllerContract.CODE_REFUSED) : Exception(reason)

    @Synchronized fun job(jobId: String): String {
        // Gate B #4: every poll settles a lost result, not only the start of the process.
        reconcile()
        return store.get(jobId)?.let(::jobJson) ?: error(ControllerContract.CODE_UNKNOWN_JOB, "the controller has no such job")
    }

    @Synchronized fun cancel(jobId: String): String {
        val job = store.get(jobId) ?: return error(ControllerContract.CODE_UNKNOWN_JOB, "the controller has no such job")
        if (job.state == ControllerJob.STAGED) {
            File(job.staged).delete()
            return finishNow(job, "cancelled", "cancelled_by_caller", "cancelled", factsOf(job)?.sha256.orEmpty())
        }
        return jobJson(job)
    }

    /** A commit result (InstallResultReceiver). */
    @Synchronized fun onResult(jobId: String, generation: Int, session: Int, status: Int, message: String) {
        val job = store.get(jobId) ?: return
        if (job.final || job.generation != generation || (job.sessionId >= 0 && session >= 0 && job.sessionId != session)) return
        if (job.op == Authorization.OP_WORKER_UPDATE &&
            (job.state != ControllerJob.COMMITTING || job.sessionId < 0 || job.sessionId != session)) return
        val facts = factsOf(job)
        when (status) {
            PackageInstaller.STATUS_SUCCESS -> {
                if (job.op != Authorization.OP_WORKER_UPDATE || facts != null && installedOutcome(job, facts) == "installed") {
                    finishNow(job, "installed", "", "", facts?.sha256.orEmpty())
                } else {
                    finishNow(job, "interrupted", "installed_apk_unverified", "Android reported success but the authorized Minion Worker APK could not be verified",
                        facts?.sha256.orEmpty())
                }
            }
            // A device owner's install never needs a person; if Android asks anyway, nothing is shown.
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                runCatching { app.packageManager.packageInstaller.abandonSession(session) }
                finishNow(job, "failed", "user_action_required", "Android asked for a person although the controller is device owner", facts?.sha256.orEmpty())
            }
            else -> finishNow(job, "failed", "android_status_$status", message.take(300), facts?.sha256.orEmpty())
        }
    }

    /**
     * At start and on every poll (Gate B #4): jobs in COMMITTING are settled. A session that was only prepared is
     * abandoned (only that one); a committed session that is gone, or still there past the result timeout, is settled
     * from the installed package and its bytes, never claimed without proof.
     */
    @Synchronized private fun reconcile() {
        // Re-check B new 1: callbacks Android delivered but nobody applied yet come first.
        for ((file, c) in inbox.pending()) {
            onResult(c.tag, c.generation, c.session, c.status, c.message)
            file.delete()
        }
        for (job in store.all()) {
            if (job.state != ControllerJob.COMMITTING) continue
            val live = Installer.sessionLive(app, job.sessionId)
            val facts = factsOf(job)
            val step = Recovery.committing(job.committedAt, live, now(), live && Installer.sessionCommitted(app, job.sessionId))
            when (step) {
                Recovery.Step.WAIT -> continue
                Recovery.Step.ADOPT_COMMITTED -> store.put(job.copy(committedAt = now()), now())
                Recovery.Step.ABANDON_PREPARED -> {
                    if (live) runCatching { app.packageManager.packageInstaller.abandonSession(job.sessionId) }
                    finishNow(job, "interrupted", "not_committed", "the install was prepared but never committed; install it again",
                        facts?.sha256.orEmpty())
                }
                Recovery.Step.INFER, Recovery.Step.TIMED_OUT -> {
                    if (step == Recovery.Step.TIMED_OUT && job.op == Authorization.OP_WORKER_UPDATE) {
                        runCatching { app.packageManager.packageInstaller.abandonSession(job.sessionId) }
                    }
                    if (facts != null && installedOutcome(job, facts) == "installed") {
                        finishNow(job, "installed", "", "", facts.sha256)
                    } else {
                        finishNow(job, "interrupted", "no_android_result", "Android sent no install result; the outcome is unknown",
                            facts?.sha256.orEmpty())
                    }
                }
            }
        }
    }

    private fun installedOutcome(job: ControllerJob, facts: Facts): String =
        Recovery.outcome(job.installedBefore, installedVersion(facts.packageName), facts.versionCode, job.shaBefore,
            installedApkSha(facts.packageName), facts.sha256, workerUpdate = job.op == Authorization.OP_WORKER_UPDATE)

    private fun finishNow(job: ControllerJob, state: String, code: String, reason: String, sha256: String, archive: Archive? = null): String {
        val facts = factsOf(job)
        val pkg = archive?.packageName ?: facts?.packageName.orEmpty()
        val r = ResultStatement(op = job.op, id = job.id, generation = job.generation, keyId = ControllerKey.keyId(),
            outcome = state, code = code, message = reason, packageName = pkg, versionCode = archive?.versionCode ?: facts?.versionCode ?: 0,
            signers = archive?.signers ?: facts?.signers.orEmpty(), sha256 = sha256,
            installedVersionCode = if (pkg.isNotEmpty()) installedVersion(pkg) ?: 0 else 0, atMs = now())
        val payload = Statements.result(r)
        // A Worker terminal result is only useful as proof. Keep its callback for replay if signing fails.
        val signed = if (job.op == Authorization.OP_WORKER_UPDATE) ControllerKey.sign(Statements.PURPOSE_RESULT, payload)
            else runCatching { ControllerKey.sign(Statements.PURPOSE_RESULT, payload) }.getOrNull()
        val done = job.copy(state = state, code = code, reason = reason, staged = "", result = signed?.let { b64(it.payload) }.orEmpty(),
            resultSig = signed?.let { b64(it.sig) }.orEmpty())
        store.put(done, now())
        if (job.staged.isNotEmpty()) File(job.staged).delete()
        return jobJson(done)
    }

    private fun jobJson(j: ControllerJob): String {
        val m = linkedMapOf<String, Any?>("id" to j.id, "generation" to j.generation, "state" to j.state, "code" to j.code, "reason" to j.reason)
        if (j.facts.isNotEmpty()) m["facts"] = linkedMapOf("payload" to j.facts, "sig" to j.factsSig)
        if (j.result.isNotEmpty()) m["result"] = linkedMapOf("payload" to j.result, "sig" to j.resultSig)
        return MiniJson.write(m)
    }

    private fun factsOf(j: ControllerJob): Facts? = runCatching {
        if (j.facts.isEmpty()) return null
        val o = MiniJson.obj(String(JobStore.decode(j.facts), Charsets.UTF_8))
        Facts(o.str("job_id"), (o["generation"] as Long).toInt(), JobStore.decode(o.str("nonce")), o.str("package"),
            o["version_code"] as Long, o.str("version_name"), (o["signers"] as List<*>).map { it as String }, o.str("sha256"),
            o["size"] as Long, o.str("key_id"), o["device_owner"] as Boolean)
    }.getOrNull()

    // ---- package operations (AND-12) ----------------------------------------------------------------------

    @Synchronized fun packages(request: String): String {
        val rq = runCatching { MiniJson.obj(request) }.getOrNull() ?: return packagesResult("", "", "", "failed", ControllerContract.CODE_AUTHORIZATION, "unreadable request")
        val opId = rq.str("op_id")
        val action = rq.str("action")
        val pkg = rq.str("package")
        val root = root() ?: return packagesResult(opId, action, pkg, "unsupported", ControllerContract.CODE_NOT_ENROLLED, "the controller is not enrolled")
        if (!Owner.isDeviceOwner(app)) return packagesResult(opId, action, pkg, "unsupported", ControllerContract.CODE_NOT_OWNER, "the controller is not the device owner")
        val auth = rq.obj("authorization")?.let(MiniJson::write)
            ?: return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_AUTHORIZATION, "no authorization")
        val p = when (val v = Authorization.verify(auth, root, ControllerKey.keyId(), now())) {
            is Verdict.Refused -> return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_AUTHORIZATION, v.reason)
            is Verdict.Ok -> v.payload
        }
        if (p.op != Authorization.OP_PACKAGES || p.id != opId || p.action != action || p.packageName != pkg) {
            return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_AUTHORIZATION, "the Hub authorized another operation")
        }
        if (!store.useOp(opId, p.issuedAtMs + p.ttlMs + Authorization.CLOCK_SKEW_MS, now())) {
            return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_AUTHORIZATION, "this authorization was used already")
        }
        val dpm = Owner.dpm(app)!!
        val admin = Owner.admin(app)
        return when (action) {
            "list" -> packagesResult(opId, action, pkg, "ok", "", "", list = inventory())
            "power" -> packagesResult(opId, action, pkg, "ok", "", "", power = power())
            else -> {
                val info = packageInfo(pkg)?.takeIf { PackageState.present(stateOf(it)) }
                    ?: return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_NOT_INSTALLED, "$pkg is not installed")
                val system = (info.applicationInfo?.flags ?: 0) and ApplicationInfo.FLAG_SYSTEM != 0
                if (PackageRules.protected(pkg)) {
                    return packagesResult(opId, action, pkg, "refused", ControllerContract.CODE_PROTECTED, "$pkg is protected", effective = describe(info))
                }
                if (!PackageRules.supported(action, system)) {
                    return packagesResult(opId, action, pkg, "unsupported", ControllerContract.CODE_UNSUPPORTED,
                        "a device owner cannot $action an app on Android; hide or unhide it instead", effective = describe(info))
                }
                val ok = runCatching {
                    when (action) {
                        "hide" -> dpm.setApplicationHidden(admin, pkg, true)
                        "unhide" -> dpm.setApplicationHidden(admin, pkg, false)
                        else -> false
                    }
                }.getOrDefault(false)
                val after = packageInfo(pkg)
                val eff = after?.let(::describe)
                val applied = when (action) {
                    "hide" -> eff?.get("hidden") == true
                    "unhide" -> eff?.get("hidden") == false
                    else -> false
                }
                if (ok && applied) packagesResult(opId, action, pkg, "ok", "", "", effective = eff)
                else packagesResult(opId, action, pkg, "failed", ControllerContract.CODE_PLATFORM, "Android did not apply it", effective = eff)
            }
        }
    }

    private fun packagesResult(opId: String, action: String, pkg: String, outcome: String, code: String, reason: String,
                               effective: Map<String, Any?>? = null, list: Pair<List<Map<String, Any?>>, Boolean>? = null,
                               power: Map<String, Any?>? = null): String {
        val m = linkedMapOf<String, Any?>("op_id" to opId, "action" to action)
        if (pkg.isNotEmpty()) m["package"] = pkg
        if (outcome == "ok" || outcome == "failed") m["backend"] = "device_owner"
        m["outcome"] = outcome
        if (code.isNotEmpty()) m["reason_code"] = code
        if (reason.isNotEmpty()) m["reason"] = reason
        effective?.let { m["effective"] = it }
        list?.let { m["packages"] = it.first; if (it.second) m["truncated"] = true }
        power?.let { m["power"] = it }
        // Gate B #7: the complete result as the controller observed it, canonical bytes, and their digest in the signed
        // statement; the Hub believes only what these bytes say (CanonicalResult).
        val canonical = CanonicalResult.bytes(m)
        // Re-check B new 4: relayed once. The answer holds the canonical bytes (and the op id the Worker matches
        // the answer with), not a structured copy of the same result.
        val out = linkedMapOf<String, Any?>("op_id" to opId, "verified" to false, "canonical" to b64(canonical))
        if (opId.isNotEmpty() && ControllerKey.exists()) {
            runCatching {
                ControllerKey.sign(Statements.PURPOSE_RESULT, Statements.result(ResultStatement(op = Authorization.OP_PACKAGES, id = opId,
                    keyId = ControllerKey.keyId(), outcome = outcome, code = code, packageName = pkg, atMs = now(),
                    resultSha256 = CanonicalResult.digest(canonical))))
            }.getOrNull()?.let { out["controller"] = it.toMap() }
        }
        return MiniJson.write(out)
    }

    @SuppressLint("QueryPermissionsNeeded")
    private fun inventory(): Pair<List<Map<String, Any?>>, Boolean> {
        @Suppress("DEPRECATION")
        val all = if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getInstalledPackages(PackageManager.PackageInfoFlags.of(PackageManager.MATCH_UNINSTALLED_PACKAGES.toLong()))
        } else app.packageManager.getInstalledPackages(PackageManager.MATCH_UNINSTALLED_PACKAGES)
        // Re-check B residual 15: uninstalled packages with retained data are not listed (they are not installed);
        // hidden ones are, with their state.
        val present = all.filter { PackageState.present(stateOf(it)) }.sortedBy { it.packageName }
        // Re-check B new 4: bounded by the encoded size of the canonical result, with an explicit truncation.
        val (fit, cut) = CanonicalResult.fit(present.take(MAX_LISTED).map(::describe), CanonicalResult.INVENTORY_BUDGET)
        return fit to (cut || present.size > MAX_LISTED)
    }

    private fun describe(info: PackageInfo): Map<String, Any?> {
        val dpm = Owner.dpm(app)
        val hidden = runCatching { dpm?.isApplicationHidden(Owner.admin(app), info.packageName) }.getOrNull()
        val m = linkedMapOf<String, Any?>("package" to info.packageName, "version_code" to info.longVersionCode)
        info.versionName?.takeIf { it.isNotEmpty() }?.let { m["version_name"] = it.take(100) }
        hidden?.let { m["hidden"] = it }
        m["state"] = stateOf(info)
        info.applicationInfo?.let { a ->
            m["enabled"] = a.enabled
            if (a.flags and ApplicationInfo.FLAG_SYSTEM != 0) m["system"] = true
        }
        return m
    }

    private fun power(): Map<String, Any?> {
        val m = linkedMapOf<String, Any?>()
        val battery = app.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        if (battery != null) {
            val level = battery.getIntExtra(BatteryManager.EXTRA_LEVEL, -1)
            val scale = battery.getIntExtra(BatteryManager.EXTRA_SCALE, -1)
            if (level >= 0 && scale > 0) m["battery_percent"] = (level * 100L / scale).toInt()
            m["charging"] = battery.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0
        }
        app.getSystemService(PowerManager::class.java)?.let { pm ->
            m["power_save"] = pm.isPowerSaveMode
            m["device_idle"] = pm.isDeviceIdleMode
            m["interactive"] = pm.isInteractive
        }
        return m
    }

    // ---- Package Manager ----------------------------------------------------------------------------------

    data class Archive(val packageName: String, val versionCode: Long, val versionName: String, val signers: List<String>, val lineage: List<String>)

    @Suppress("DEPRECATION")
    private fun archive(file: File): Archive? = runCatching {
        val info = if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getPackageArchiveInfo(file.path, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else app.packageManager.getPackageArchiveInfo(file.path, PackageManager.GET_SIGNING_CERTIFICATES)
        info ?: return null
        Archive(info.packageName, info.longVersionCode, info.versionName.orEmpty(), signers(info), lineage(info))
    }.getOrNull()

    private fun lookup(pkg: String): Lookup = try {
        val info = packageInfo(pkg, signing = true)?.takeIf { PackageState.present(stateOf(it)) }
        if (info == null) Lookup.Absent else Lookup.Visible(Installed(info.longVersionCode, signers(info), installedApkSha(pkg)))
    } catch (e: Exception) {
        Lookup.Failed(e.message ?: e.javaClass.simpleName)
    }

    /** Installed, hidden by the device owner, or uninstalled with retained data (Gate B #15). */
    private fun stateOf(info: PackageInfo): String {
        val installed = (info.applicationInfo?.flags ?: 0) and ApplicationInfo.FLAG_INSTALLED != 0
        val hidden = runCatching { Owner.dpm(app)?.isApplicationHidden(Owner.admin(app), info.packageName) }.getOrNull()
        return PackageState.of(installed, hidden)
    }

    /** SHA-256 of an installed single-APK package's base.apk; null for split APKs or an unreadable file (Gate B #5). */
    private fun installedApkSha(pkg: String): String? = runCatching {
        val info = packageInfo(pkg)?.takeIf { PackageState.present(stateOf(it)) }?.applicationInfo ?: return null
        if (!info.splitSourceDirs.isNullOrEmpty()) return null
        val digest = MessageDigest.getInstance("SHA-256")
        FileInputStream(File(info.sourceDir)).use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                digest.update(buf, 0, n)
            }
        }
        hex(digest.digest())
    }.getOrNull()

    @Suppress("DEPRECATION")
    private fun packageInfo(pkg: String, signing: Boolean = false): PackageInfo? {
        val flags = PackageManager.MATCH_UNINSTALLED_PACKAGES.toLong() or (if (signing) PackageManager.GET_SIGNING_CERTIFICATES.toLong() else 0L)
        return try {
            if (Build.VERSION.SDK_INT >= 33) app.packageManager.getPackageInfo(pkg, PackageManager.PackageInfoFlags.of(flags))
            else app.packageManager.getPackageInfo(pkg, flags.toInt())
        } catch (_: PackageManager.NameNotFoundException) {
            null
        }
    }

    private fun installedVersion(pkg: String): Long? = packageInfo(pkg)?.takeIf { PackageState.present(stateOf(it)) }?.longVersionCode

    private fun signers(info: PackageInfo): List<String> =
        info.signingInfo?.apkContentsSigners.orEmpty().map { hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) }

    private fun lineage(info: PackageInfo): List<String> {
        val s = info.signingInfo ?: return emptyList()
        if (s.hasMultipleSigners()) return emptyList()
        return s.signingCertificateHistory.orEmpty().map { hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) }
    }

    companion object {
        const val MAX_APK = 512L * 1024 * 1024
        const val MAX_STAGED = 4
        const val MAX_LISTED = 2000
        const val STAGE_TTL_MS = 15 * 60_000L

        @SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: ControllerJobs? = null

        fun inbox(context: Context) = CallbackInbox(File(context.applicationContext.noBackupFilesDir, "callbacks"))

        fun get(context: Context): ControllerJobs =
            instance ?: synchronized(this) { instance ?: ControllerJobs(context).also { instance = it } }
    }
}
