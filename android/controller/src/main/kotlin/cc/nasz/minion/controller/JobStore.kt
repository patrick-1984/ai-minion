// The controller's durable record (plan Operation flow item 4: "keeps the ID and result across restarts"):
// every managed install job by its id (facts, nonce, the private copy, the session, the signed result) and the
// ids of the package operations it ran (an authorization is used once). One JSON file in the controller's
// private storage, written through a temporary file and a rename. Pure Kotlin (java.io).
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.long
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str
import java.io.File
import java.util.Base64

data class ControllerJob(
    val id: String,
    val generation: Int,
    /** staged, committing, installed, already_installed, failed, refused, cancelled. */
    val state: String,
    val nonce: String = "",
    val facts: String = "",
    val factsSig: String = "",
    val staged: String = "",
    val sessionId: Int = -1,
    val code: String = "",
    val reason: String = "",
    val result: String = "",
    val resultSig: String = "",
    val stagedAtElapsed: Long = 0,
    val updatedAt: Long = 0,
    /** The version code installed before the commit (0: none), read just before it. */
    val installedBefore: Long = 0,
    /** SHA-256 of the installed base.apk before the commit ("" none or unknown). */
    val shaBefore: String = "",
    /** Wall-clock ms when session.commit() returned; 0 while only prepared (Gate B #4). */
    val committedAt: Long = 0,
    /** The operation that may commit this staged package and labels all of its signed results. */
    val op: String = Authorization.OP_INSTALL,
) {
    val final: Boolean get() = state in FINAL

    companion object {
        const val STAGED = "staged"
        const val COMMITTING = "committing"
        val FINAL = setOf("installed", "already_installed", "failed", "refused", "cancelled", "interrupted")
    }
}

class JobStore(private val file: File) {
    private val jobs = LinkedHashMap<String, ControllerJob>()
    private val usedOps = LinkedHashMap<String, Long>()

    init { load() }

    @Synchronized fun get(id: String): ControllerJob? = jobs[id]
    @Synchronized fun all(): List<ControllerJob> = jobs.values.toList()

    @Synchronized fun put(j: ControllerJob, now: Long) {
        val previous = LinkedHashMap(jobs)
        jobs[j.id] = j.copy(updatedAt = now)
        // Bounded: the finished jobs beyond the newest 50 go.
        val finished = jobs.values.filter { it.final }.sortedBy { it.updatedAt }
        for (old in finished.dropLast(KEEP)) jobs.remove(old.id)
        try {
            save()
        } catch (e: Exception) {
            jobs.clear()
            jobs.putAll(previous)
            throw e
        }
    }

    /** Marks package operation [id] used until [expiresAt]; false when it was used already. */
    @Synchronized fun useOp(id: String, expiresAt: Long, now: Long): Boolean {
        usedOps.entries.removeAll { it.value < now }
        if (usedOps.containsKey(id)) return false
        usedOps[id] = expiresAt
        save()
        return true
    }

    private fun load() {
        if (!file.isFile) return
        runCatching {
            val o = MiniJson.obj(file.readText(Charsets.UTF_8))
            (o["jobs"] as? List<*>)?.forEach { x ->
                @Suppress("UNCHECKED_CAST") val j = x as? Map<String, Any?> ?: return@forEach
                val id = j.str("id")
                if (id.isEmpty()) return@forEach
                jobs[id] = ControllerJob(id, j.long("generation").toInt(), j.str("state"), j.str("nonce"), j.str("facts"),
                    j.str("facts_sig"), j.str("staged"), j.long("session").toInt(), j.str("code"), j.str("reason"),
                    j.str("result"), j.str("result_sig"), j.long("staged_at_elapsed"), j.long("updated_at"), j.long("installed_before"),
                    j.str("sha_before"), j.long("committed_at"), j.str("op").ifBlank { Authorization.OP_INSTALL })
            }
            o.obj("used_ops")?.forEach { (k, v) -> usedOps[k] = (v as? Long) ?: 0L }
        }
    }

    private fun save() {
        val list = jobs.values.map {
            linkedMapOf<String, Any?>("id" to it.id, "generation" to it.generation, "state" to it.state, "nonce" to it.nonce,
                "facts" to it.facts, "facts_sig" to it.factsSig, "staged" to it.staged, "session" to it.sessionId,
                "code" to it.code, "reason" to it.reason, "result" to it.result, "result_sig" to it.resultSig,
                "staged_at_elapsed" to it.stagedAtElapsed, "updated_at" to it.updatedAt, "installed_before" to it.installedBefore,
                "sha_before" to it.shaBefore, "committed_at" to it.committedAt, "op" to it.op)
        }
        val text = MiniJson.write(linkedMapOf("schema" to 1, "jobs" to list, "used_ops" to LinkedHashMap<String, Any?>(usedOps)))
        file.parentFile?.mkdirs()
        val tmp = File(file.parentFile, ".${file.name}.tmp")
        tmp.writeText(text, Charsets.UTF_8)
        check(tmp.renameTo(file)) { "could not store the controller's jobs" }
    }

    companion object {
        const val KEEP = 50
        fun encode(b: ByteArray): String = Base64.getEncoder().encodeToString(b)
        fun decode(s: String): ByteArray = if (s.isEmpty()) ByteArray(0) else Base64.getDecoder().decode(s)
    }
}

/**
 * The commit callbacks the receiver stored before anything else (AND-41, Codex verdict 5 finding 7): a callback that
 * starts a cold process is applied before recovery infers anything from the session and the installed package.
 */
class CallbackInbox(private val dir: File) {
    data class Callback(val tag: String, val generation: Int, val session: Int, val status: Int, val message: String)

    fun persist(c: Callback): File {
        dir.mkdirs()
        val f = File(dir, "${c.session}-${System.nanoTime()}.json")
        val tmp = File(dir, ".${f.name}.tmp")
        tmp.writeText(MiniJson.write(linkedMapOf("tag" to c.tag, "generation" to c.generation, "session" to c.session,
            "status" to c.status, "message" to c.message)), Charsets.UTF_8)
        check(tmp.renameTo(f))
        return f
    }

    fun pending(): List<Pair<File, Callback>> = dir.listFiles { f -> f.isFile && f.name.endsWith(".json") && !f.name.startsWith(".") }
        .orEmpty().sortedBy { it.name }.mapNotNull { f ->
            runCatching {
                val o = MiniJson.obj(f.readText(Charsets.UTF_8))
                f to Callback(o.str("tag"), o.long("generation").toInt(), o.long("session").toInt(), o.long("status").toInt(), o.str("message"))
            }.getOrNull()
        }
}

/**
 * Recovery of a committed job whose session is gone and whose callback never came (Codex verdict 5 finding 7): only
 * a version that was not installed before and is installed now proves the install; a same-version reinstall or any
 * other case is interrupted (unknown outcome), never claimed as installed.
 */
object Recovery {
    /**
     * Gate B #4/#5: a vanished session proves the install when the version was not there before and is now, or when
     * the installed bytes are now the authorized ones and were not before (a same-version reinstall).
     */
    fun outcome(installedBefore: Long, installedNow: Long?, wanted: Long, shaBefore: String = "", shaNow: String? = null,
                wantedSha: String = "", workerUpdate: Boolean = false): String = when {
        workerUpdate && (installedBefore <= 0 || installedBefore >= wanted) -> "interrupted"
        installedNow == null || installedNow != wanted -> "interrupted"
        // Re-check B new 2: success is never inferred without the installed bytes being the authorized ones.
        shaNow == null || wantedSha.isEmpty() || shaNow != wantedSha -> "interrupted"
        installedBefore != wanted -> "installed"
        shaBefore.isNotEmpty() && shaBefore != wantedSha -> "installed"
        else -> "interrupted"
    }

    enum class Step { WAIT, ABANDON_PREPARED, ADOPT_COMMITTED, INFER, TIMED_OUT }

    /** How long a committed session may stay without a result before the job is settled as unknown. */
    const val RESULT_TIMEOUT_MS = 15 * 60_000L

    /**
     * Gate B #4: a job in COMMITTING. Prepared but never committed (the process died between the two writes):
     * abandon that session; committed and the session gone: infer from the package; committed and still live past
     * [RESULT_TIMEOUT_MS]: settle as unknown; otherwise wait. Checked on every poll, not only at start.
     */
    fun committing(committedAtMs: Long, sessionLive: Boolean, nowMs: Long, sessionCommitted: Boolean = false): Step = when {
        // Re-check B new 1: without the commit marker (process death right after session.commit(), or a record from
        // before the marker) Android's own session state decides: a committed session is adopted, an uncommitted live
        // one abandoned, a gone one inferred (stored callbacks are applied first).
        committedAtMs <= 0 && sessionLive && sessionCommitted -> Step.ADOPT_COMMITTED
        committedAtMs <= 0 && sessionLive -> Step.ABANDON_PREPARED
        !sessionLive -> Step.INFER
        nowMs - committedAtMs > RESULT_TIMEOUT_MS -> Step.TIMED_OUT
        else -> Step.WAIT
    }
}
