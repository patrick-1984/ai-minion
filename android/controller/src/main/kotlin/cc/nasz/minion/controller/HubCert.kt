// The Hub certificate (internal/identity/hubcert.go): the Hub's root key certifies its operational key for a
// time window. The controller pins the root at enrollment (the provisioning QR code) and accepts an
// authorization only from an operational key the pinned root certified. Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import java.nio.ByteBuffer

class HubCert private constructor(
    val root: ByteArray,
    val op: ByteArray,
    val serial: Long,
    val notBeforeMs: Long,
    val notAfterMs: Long,
    private val payload: ByteArray,
    private val signature: ByteArray,
) {
    /** The root signature (purpose hub-cert) verifies with the pinned [pinnedRoot], which is the cert's root. */
    fun verifiedBy(pinnedRoot: ByteArray): Boolean =
        pinnedRoot.contentEquals(root) && Ed25519.verify(root, Ed25519.signedMessage("hub-cert", payload), signature)

    /** The Worker's wall-clock rule: not_before - 1 h <= now <= not_after. */
    fun validAt(nowMs: Long): Boolean = nowMs >= notBeforeMs - TOLERANCE_MS && nowMs <= notAfterMs

    companion object {
        const val SIZE = 153
        private const val PAYLOAD = 89
        private const val TOLERANCE_MS = 3_600_000L

        /** Parses a 153-byte wire certificate; null when it is malformed. */
        fun parse(b: ByteArray): HubCert? {
            if (b.size != SIZE || b[0].toInt() != 1) return null
            val buf = ByteBuffer.wrap(b)
            val root = b.copyOfRange(1, 33)
            val op = b.copyOfRange(33, 65)
            val serial = buf.getLong(65)
            val nb = buf.getLong(73)
            val na = buf.getLong(81)
            if (root.contentEquals(op) || serial < 1 || na <= nb) return null
            return HubCert(root, op, serial, nb, na, b.copyOfRange(0, PAYLOAD), b.copyOfRange(PAYLOAD, SIZE))
        }
    }
}
