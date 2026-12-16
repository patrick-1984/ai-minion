// The admin extras of the Hub's provisioning QR code (internal/hub/workers/controller_provisioning.go):
// the Hub, the single-use invitation code, the Hub root the controller pins, the single-use binding secret,
// and the verified source of the signed Worker APK. Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import java.net.URI
import java.util.Base64

data class ProvisioningExtras(
    val hub: String,
    val code: String,
    val hubRoot: ByteArray,
    val binding: String,
    val workerUrl: String,
    val workerSha256: String,
    val signerSha256: String,
    val tag: String,
) {
    fun toMap(): Map<String, String> = linkedMapOf(
        HUB to hub, CODE to code, HUB_ROOT to Base64.getEncoder().encodeToString(hubRoot), BINDING to binding,
        WORKER_URL to workerUrl, WORKER_SHA256 to workerSha256, SIGNER_SHA256 to signerSha256, TAG to tag,
    )

    companion object {
        const val HUB = "minion.hub"
        const val CODE = "minion.code"
        const val HUB_ROOT = "minion.hub_root"
        const val BINDING = "minion.binding"
        const val WORKER_URL = "minion.worker_url"
        const val WORKER_SHA256 = "minion.worker_sha256"
        const val SIGNER_SHA256 = "minion.signer_sha256"
        const val TAG = "minion.tag"
        private val CODE_RE = Regex("^MN-[0-9A-Z]{4}-[0-9A-Z]{4}(-[0-9A-Z]{4})?$")
        private val HEX64 = Regex("^[0-9a-f]{64}$")

        /**
         * The extras of [m], or the reason they cannot be used. [ownSigner] is this controller's release
         * certificate: the QR code must name the same one, so the Worker it installs is signed like the
         * controller Android verified.
         */
        fun parse(m: Map<String, String?>, ownSigner: String): Pair<ProvisioningExtras?, String> {
            val hub = m[HUB].orEmpty().trimEnd('/')
            val code = m[CODE].orEmpty()
            val root = runCatching { Base64.getDecoder().decode(m[HUB_ROOT].orEmpty()) }.getOrNull()
            val binding = m[BINDING].orEmpty()
            val url = m[WORKER_URL].orEmpty()
            val sha = m[WORKER_SHA256].orEmpty().lowercase()
            val signer = m[SIGNER_SHA256].orEmpty().lowercase()
            return when {
                !validHub(hub) -> null to "the provisioning code names no valid Hub address"
                !CODE_RE.matches(code) -> null to "the provisioning code has no invitation code"
                root == null || root.size != 32 -> null to "the provisioning code has no Hub key"
                binding.isEmpty() || binding.length > 128 -> null to "the provisioning code has no enrollment binding"
                !url.startsWith("https://") || runCatching { URI(url).host }.getOrNull().isNullOrEmpty() ->
                    null to "the provisioning code names no https source of the Minion app"
                !HEX64.matches(sha) -> null to "the provisioning code has no digest of the Minion app"
                signer != ownSigner.lowercase() -> null to "the provisioning code names another release signer"
                else -> ProvisioningExtras(hub, code, root, binding, url, sha, signer, m[TAG].orEmpty()) to ""
            }
        }

        fun validHub(value: String): Boolean = runCatching {
            val uri = URI(value)
            val scheme = uri.scheme ?: return false
            scheme in setOf("https", "http", "wss", "ws") && value.startsWith("$scheme://") && !uri.host.isNullOrEmpty() &&
                uri.userInfo == null && uri.rawQuery == null && uri.rawFragment == null
        }.getOrDefault(false)
    }
}
