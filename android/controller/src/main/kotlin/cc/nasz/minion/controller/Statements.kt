// The controller's own statements (proto.ControllerFactsPayload, ControllerResultPayload,
// ControllerEnrollPayload): JSON payloads it signs with its key over "minion/v1/<purpose>" 0x00 payload, so
// the Hub can tell what the controller itself read and did. The member names are the Go wire names; the Hub
// decodes them strictly. Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import cc.nasz.minion.shared.MiniJson
import java.security.MessageDigest
import java.util.Base64

/** What the controller read itself from the bytes it copied for a managed install. */
data class Facts(
    val jobId: String,
    val generation: Int,
    val nonce: ByteArray,
    val packageName: String,
    val versionCode: Long,
    val versionName: String,
    val signers: List<String>,
    val sha256: String,
    val size: Long,
    val keyId: String,
    val deviceOwner: Boolean,
)

/** The outcome of an operation as the controller signs it. */
data class ResultStatement(
    val op: String,
    val id: String,
    val generation: Int = 0,
    val keyId: String,
    val outcome: String,
    val code: String = "",
    val message: String = "",
    val status: Int = 0,
    val packageName: String = "",
    val versionCode: Long = 0,
    val signers: List<String> = emptyList(),
    val sha256: String = "",
    val installedVersionCode: Long = 0,
    val atMs: Long,
    /** SHA-256 (hex) of the canonical bytes of the complete package result (Gate B #7), "" for installs. */
    val resultSha256: String = "",
)

/** A payload with the controller's signature over it (proto.ControllerSigned, base64 members). */
data class Signed(val payload: ByteArray, val sig: ByteArray) {
    fun toMap(): Map<String, Any?> = linkedMapOf("payload" to b64(payload), "sig" to b64(sig))
    fun json(): String = MiniJson.write(toMap())
}

object Statements {
    const val PURPOSE_ENROLL = "controller-enroll"
    const val PURPOSE_FACTS = "controller-facts"
    const val PURPOSE_RESULT = "controller-result"

    fun facts(f: Facts): ByteArray = MiniJson.write(linkedMapOf<String, Any?>(
        "v" to 1, "job_id" to f.jobId, "generation" to f.generation, "nonce" to b64(f.nonce), "package" to f.packageName,
        "version_code" to f.versionCode,
    ).apply {
        if (f.versionName.isNotEmpty()) put("version_name", f.versionName.take(100))
        put("signers", f.signers); put("sha256", f.sha256); put("size", f.size); put("key_id", f.keyId)
        put("device_owner", f.deviceOwner)
    }).toByteArray(Charsets.UTF_8)

    fun result(r: ResultStatement): ByteArray {
        val m = linkedMapOf<String, Any?>("v" to 1, "op" to r.op, "id" to r.id)
        if (r.generation != 0) m["generation"] = r.generation
        m["key_id"] = r.keyId
        m["outcome"] = r.outcome
        if (r.code.isNotEmpty()) m["code"] = r.code
        if (r.message.isNotEmpty()) m["message"] = r.message.take(300)
        if (r.status != 0) m["status"] = r.status
        if (r.packageName.isNotEmpty()) m["package"] = r.packageName
        if (r.versionCode != 0L) m["version_code"] = r.versionCode
        if (r.signers.isNotEmpty()) m["signers"] = r.signers
        if (r.sha256.isNotEmpty()) m["sha256"] = r.sha256
        if (r.installedVersionCode != 0L) m["installed_version_code"] = r.installedVersionCode
        m["at_ms"] = r.atMs
        if (r.resultSha256.isNotEmpty()) m["result_sha256"] = r.resultSha256
        return MiniJson.write(m).toByteArray(Charsets.UTF_8)
    }

    fun enroll(binding: String, key: ByteArray, hubRoot: ByteArray, versionCode: Long, deviceOwner: Boolean): ByteArray =
        MiniJson.write(linkedMapOf<String, Any?>("v" to 1, "binding" to binding, "key" to b64(key), "hub_root" to b64(hubRoot),
            "package" to "cc.nasz.minion.controller", "version_code" to versionCode, "device_owner" to deviceOwner))
            .toByteArray(Charsets.UTF_8)

    /** What the key signs: "minion/v1/" + purpose + 0x00 + payload. */
    fun message(purpose: String, payload: ByteArray): ByteArray = Ed25519.signedMessage(purpose, payload)

    fun keyId(spki: ByteArray): String = hex(MessageDigest.getInstance("SHA-256").digest(spki))
}

internal fun b64(b: ByteArray): String = Base64.getEncoder().encodeToString(b)

internal fun hex(b: ByteArray): String = b.joinToString("") { "%02x".format(it) }

/**
 * Gate B #7: the canonical form of a package operation result. The controller writes the complete result object (all
 * members it observed: op_id, action, package, backend, outcome, reason_code, reason, effective, packages, truncated,
 * power; never verified, canonical or controller) once with [MiniJson.write] and relays those exact bytes, base64, as
 * `canonical`; the signed result statement carries their SHA-256 as `result_sha256`. The Hub hashes the relayed bytes,
 * compares the digest, decodes the bytes and believes only them: no re-encoding on either side, so there is nothing
 * to canonicalize twice. Golden bytes: CanonicalResultTest (Kotlin) and internal/controllerauth (Go).
 */
object CanonicalResult {
    private val EXCLUDED = setOf("verified", "canonical", "controller")

    fun bytes(result: Map<String, Any?>): ByteArray =
        MiniJson.write(LinkedHashMap(result.filterKeys { it !in EXCLUDED })).toByteArray(Charsets.UTF_8)

    fun digest(bytes: ByteArray): String = hex(MessageDigest.getInstance("SHA-256").digest(bytes))

    /**
     * Re-check B new 4: the encoded bytes the inventory may take in the canonical result, so that its base64 in the
     * relayed answer, with the signature and the frame's overhead, stays well below the 1 MiB transport frame.
     */
    const val INVENTORY_BUDGET = 600_000

    /** The leading [entries] whose encoded JSON fits in [budget] bytes, and whether some were cut. */
    fun fit(entries: List<Map<String, Any?>>, budget: Int): Pair<List<Map<String, Any?>>, Boolean> {
        var used = 2
        val out = ArrayList<Map<String, Any?>>()
        for (e in entries) {
            val n = MiniJson.write(e).toByteArray(Charsets.UTF_8).size + 1
            if (used + n > budget) return out to true
            used += n
            out += e
        }
        return out to false
    }
}
