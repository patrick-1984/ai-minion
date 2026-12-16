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
) {
    val final: Boolean get() = state in FINAL

    companion object {
        const val STAGED = "staged"
        const val COMMITTING = "committing"
        val FINAL = setOf("installed", "already_installed", "failed", "refused", "cancelled")
    }
}

class JobStore(private val file: File) {
    private val jobs = LinkedHashMap<String, ControllerJob>()
    private val usedOps = LinkedHashMap<String, Long>()

    init { load() }

    @Synchronized fun get(id: String): ControllerJob? = jobs[id]
    @Synchronized fun all(): List<ControllerJob> = jobs.values.toList()

    @Synchronized fun put(j: ControllerJob, now: Long) {
        jobs[j.id] = j.copy(updatedAt = now)
        // Bounded: the finished jobs beyond the newest 50 go.
        val finished = jobs.values.filter { it.final }.sortedBy { it.updatedAt }
        for (old in finished.dropLast(KEEP)) jobs.remove(old.id)
        save()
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
                    j.str("result"), j.str("result_sig"), j.long("staged_at_elapsed"), j.long("updated_at"))
            }
            o.obj("used_ops")?.forEach { (k, v) -> usedOps[k] = (v as? Long) ?: 0L }
        }
    }

    private fun save() {
        val list = jobs.values.map {
            linkedMapOf<String, Any?>("id" to it.id, "generation" to it.generation, "state" to it.state, "nonce" to it.nonce,
                "facts" to it.facts, "facts_sig" to it.factsSig, "staged" to it.staged, "session" to it.sessionId,
                "code" to it.code, "reason" to it.reason, "result" to it.result, "result_sig" to it.resultSig,
                "staged_at_elapsed" to it.stagedAtElapsed, "updated_at" to it.updatedAt)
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
