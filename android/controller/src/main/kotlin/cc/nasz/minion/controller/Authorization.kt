// The Hub's authorization of one controller operation (proto.ControllerAuthorization,
// internal/controllerauth): a JSON payload signed by the Hub's operational key (purpose controller-op) with
// that key's Hub certificate. The controller accepts it only when the certificate verifies against the Hub
// root it pinned at enrollment and is in its window, the signature verifies, the payload has exactly the
// expected shape, it is within its validity (with the clock tolerance) and it names this controller's key.
// The caller then matches the operation against its own record (an install's facts, a package operation).
// Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.long
import cc.nasz.minion.shared.str
import cc.nasz.minion.shared.strings
import java.util.Base64

/** The payload of an authorization (proto.ControllerOpPayload). */
data class OpPayload(
    val op: String,
    val workerId: String,
    val binding: String,
    val keyId: String,
    val id: String,
    val generation: Int,
    val nonce: ByteArray,
    val packageName: String,
    val versionCode: Long,
    val signers: List<String>,
    val sha256: String,
    val size: Long,
    val intent: String,
    val action: String,
    val issuedAtMs: Long,
    val ttlMs: Long,
    val actor: String,
)

sealed class Verdict {
    data class Ok(val payload: OpPayload) : Verdict()
    data class Refused(val reason: String) : Verdict()
}

object Authorization {
    const val OP_INSTALL = "install"
    const val OP_WORKER_UPDATE = "worker_update"
    const val OP_PACKAGES = "packages"
    /** The Hub's confirmation of an enrollment (Make this device hands-off commits its Hub root with it). */
    const val OP_ENROLLED = "enrolled"
    const val CLOCK_SKEW_MS = 10 * 60_000L
    const val MAX_TTL_MS = 5 * 60_000L
    const val WORKER_UPDATE_TTL_MS = 2 * 60_000L
    private const val MAX_PAYLOAD = 8 * 1024
    private val KEYS = setOf("v", "op", "worker_id", "binding", "key_id", "id", "generation", "nonce", "package",
        "version_code", "signers", "sha256", "size", "intent", "action", "issued_at_ms", "ttl_ms", "actor")
    private val HEX64 = Regex("^[0-9a-f]{64}$")
    private val ID = Regex("^[A-Za-z0-9._:-]{1,64}$")
    private val PACKAGE = Regex("^[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+$")
    val ACTIONS = setOf("list", "hide", "unhide", "disable", "enable", "power")
    val PACKAGE_ACTIONS = setOf("hide", "unhide", "disable", "enable")

    fun validPackage(s: String) = s.length <= 255 && PACKAGE.matches(s)
    fun validDigest(s: String) = HEX64.matches(s)

    /**
     * Verifies [json] (the authorization as the Worker relays it: payload, sig and hub_cert in base64) against
     * the pinned [root] at [nowMs] for the controller key [keyId].
     */
    fun verify(json: String, root: ByteArray, keyId: String, nowMs: Long): Verdict {
        val o = try { MiniJson.obj(json) } catch (_: Exception) { return Verdict.Refused("the authorization cannot be read") }
        val payload = b64(o.str("payload")) ?: return Verdict.Refused("the authorization has no payload")
        val sig = b64(o.str("sig")) ?: return Verdict.Refused("the authorization has no signature")
        val certBytes = b64(o.str("hub_cert")) ?: return Verdict.Refused("the authorization has no Hub certificate")
        if (payload.size > MAX_PAYLOAD) return Verdict.Refused("the authorization is too large")
        val cert = HubCert.parse(certBytes) ?: return Verdict.Refused("the Hub certificate is malformed")
        if (!cert.verifiedBy(root)) return Verdict.Refused("the Hub certificate is not from the Hub this controller trusts")
        if (!cert.validAt(nowMs)) return Verdict.Refused("the Hub certificate is outside its validity")
        if (!Ed25519.verify(cert.op, Ed25519.signedMessage("controller-op", payload), sig)) {
            return Verdict.Refused("the Hub's signature does not verify")
        }
        val p = decode(String(payload, Charsets.UTF_8)) ?: return Verdict.Refused("the authorization's payload is malformed")
        val expired = if (p.op == OP_WORKER_UPDATE) !workerUpdateUnexpired(p, nowMs)
            else nowMs > p.issuedAtMs + p.ttlMs + CLOCK_SKEW_MS
        if (nowMs < p.issuedAtMs - CLOCK_SKEW_MS || expired) {
            return Verdict.Refused("the authorization expired")
        }
        if (p.keyId != keyId) return Verdict.Refused("the authorization is for another controller")
        return Verdict.Ok(p)
    }

    /** Strict decoding of the payload: exactly the known members and the shape of its operation. */
    fun decode(text: String): OpPayload? {
        val o = try { MiniJson.obj(text) } catch (_: Exception) { return null }
        if (!KEYS.containsAll(o.keys) || o.long("v") != 1L) return null
        val p = OpPayload(
            op = o.str("op"), workerId = o.str("worker_id"), binding = o.str("binding"), keyId = o.str("key_id"),
            id = o.str("id"), generation = o.long("generation").toInt(), nonce = b64(o.str("nonce")) ?: ByteArray(0),
            packageName = o.str("package"), versionCode = o.long("version_code"), signers = o.strings("signers"),
            sha256 = o.str("sha256"), size = o.long("size"), intent = o.str("intent"), action = o.str("action"),
            issuedAtMs = o.long("issued_at_ms"), ttlMs = o.long("ttl_ms"), actor = o.str("actor"),
        )
        if (p.workerId.isEmpty() || p.binding.isEmpty() || !validDigest(p.keyId) || !ID.matches(p.id) ||
            p.issuedAtMs <= 0 || p.ttlMs <= 0 || p.ttlMs > MAX_TTL_MS) return null
        return when (p.op) {
            OP_INSTALL, OP_WORKER_UPDATE -> p.takeIf {
                installOperationAllowed(it.op, it.packageName, it.intent) && it.nonce.size == 16 &&
                    (it.op != OP_WORKER_UPDATE || it.ttlMs <= WORKER_UPDATE_TTL_MS) &&
                    validPackage(it.packageName) && it.versionCode > 0 && it.signers.isNotEmpty() &&
                    it.signers.size <= 8 && it.signers.all(::validDigest) && validDigest(it.sha256) && it.size > 0
            }
            OP_PACKAGES -> p.takeIf {
                it.action in ACTIONS && (it.packageName.isEmpty() || validPackage(it.packageName)) &&
                    (it.action !in PACKAGE_ACTIONS || it.packageName.isNotEmpty())
            }
            OP_ENROLLED -> p.takeIf { it.packageName.isEmpty() && it.action.isEmpty() && it.sha256.isEmpty() }
            else -> null
        }
    }

    /** The staged package and intent select the only operation allowed to commit that copy. */
    fun stagedInstallOperation(packageName: String, intent: String): String =
        if (packageName == InstallRules.WORKER && intent == InstallRules.INTENT_UPDATE_ONLY) OP_WORKER_UPDATE else OP_INSTALL

    fun installOperationAllowed(op: String, packageName: String, intent: String): Boolean = when (op) {
        OP_INSTALL -> packageName != InstallRules.WORKER
        OP_WORKER_UPDATE -> packageName == InstallRules.WORKER && intent == InstallRules.INTENT_UPDATE_ONLY
        else -> false
    }

    /** A Worker update must reach commit within the permit's signed lifetime. */
    fun workerUpdateUnexpired(p: OpPayload, nowMs: Long): Boolean =
        p.op == OP_WORKER_UPDATE && p.ttlMs in 1..WORKER_UPDATE_TTL_MS && nowMs <= p.issuedAtMs + p.ttlMs

    /** An install authorization matches the operation and facts this controller signed for the job. */
    fun matchesInstall(p: OpPayload, f: Facts, stagedOp: String = OP_INSTALL): Boolean =
        p.op == stagedOp && installOperationAllowed(p.op, f.packageName, p.intent) && f.deviceOwner && p.keyId == f.keyId &&
            p.id == f.jobId && p.generation == f.generation && p.nonce.contentEquals(f.nonce) &&
            p.packageName == f.packageName && p.versionCode == f.versionCode && p.signers == f.signers &&
            p.sha256 == f.sha256 && p.size == f.size

    private fun b64(s: String): ByteArray? = if (s.isEmpty()) null else runCatching { Base64.getDecoder().decode(s) }.getOrNull()
}
