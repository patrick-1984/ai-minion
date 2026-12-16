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
