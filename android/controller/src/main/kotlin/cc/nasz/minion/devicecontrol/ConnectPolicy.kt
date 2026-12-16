// Device control: the connection policy of the optional paired path (AND-33, AND-34, AND-35). Pure JVM;
// unit-tested.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.devicecontrol

import java.io.IOException
import java.net.SocketTimeoutException
import javax.net.ssl.SSLException

/**
 * AND-35: what a failed Wireless debugging handshake means. Only a TLS refusal of this device's certificate is a
 * confirmed revocation (pairing gone); an EOF, a reset or any other I/O error is a transient transport failure
 * that keeps the pairing; a timeout means the endpoint did not prove it is adbd.
 */
object HandshakeErrors {
    const val NOT_PAIRED = "not_paired"
    const val TRANSPORT = "transport_error"
    const val UNVERIFIED = "endpoint_unverified"

    private val revocation = listOf("certificate", "unknown_ca", "access_denied", "bad_certificate", "handshake_failure")

    fun classify(e: Throwable): String = when {
        e is SocketTimeoutException -> UNVERIFIED
        e is SSLException && e.message?.lowercase()?.let { m -> revocation.any { it in m } } == true -> NOT_PAIRED
        e is IOException -> TRANSPORT
        else -> TRANSPORT
    }
}

/**
 * AND-34: a port hint that failed is retired for a while (doubling from [baseMs] up to [maxMs]), so the next
 * attempt uses discovery or another record instead of dialling the same dead port; a success clears it.
 */
class HintRetirement(private val baseMs: Long = 5_000, private val maxMs: Long = 300_000) {
    private val until = HashMap<Int, Long>()
    private val backoff = HashMap<Int, Long>()

    @Synchronized fun failed(port: Int, now: Long) {
        val b = ((backoff[port] ?: (baseMs / 2)) * 2).coerceAtMost(maxMs)
        backoff[port] = b
        until[port] = now + b
    }

    @Synchronized fun succeeded(port: Int) {
        until.remove(port)
        backoff.remove(port)
    }

    @Synchronized fun retired(port: Int, now: Long): Boolean = (until[port] ?: 0L) > now
}

/**
 * AND-34 (Gate B #19): which failure of a selected endpoint retires its hint. A refused connection (nothing listens on
 * the port: needs_wifi) retires it too, so a rotated port gives way to the discovered replacement.
 */
object HintFailure {
    fun retires(code: String): Boolean = code == HandshakeErrors.UNVERIFIED || code == HandshakeErrors.TRANSPORT || code == "needs_wifi"
}

/** Gate B #20: a bounded number of automatic retries of a failed discovery start, until [reset]. */
class BoundedRetry(private val max: Int = 6) {
    private var used = 0

    @Synchronized fun take(): Boolean = if (used < max) { used++; true } else false

    /** Re-check B residual 20: the pause before the next retry (5 s, 10 s, 20 s ...), null once all are used. */
    @Synchronized fun nextDelayMs(baseMs: Long = 5_000): Long? = if (used < max) baseMs shl used++ else null

    @Synchronized fun reset() { used = 0 }
}

/** AND-34: discovery restarts after a network change or a failed start, with a growing pause. */
class DiscoveryBackoff(private val baseMs: Long = 2_000, private val maxMs: Long = 300_000) {
    private var next = 0L
    private var pause = baseMs

    /** Whether a restart may run at [now]; each permitted restart doubles the pause until [reset]. */
    @Synchronized fun take(now: Long): Boolean {
        if (now < next) return false
        next = now + pause
        pause = (pause * 2).coerceAtMost(maxMs)
        return true
    }

    @Synchronized fun reset() {
        next = 0
        pause = baseMs
    }
}

/** AND-33: how pairing takes the code. */
object PairingRoute {
    enum class Way { OVERLAY, IN_APP }

    /** The overlay keypad only as a TV convenience where Android allows it; in-app code entry everywhere else. */
    fun choose(television: Boolean, canOverlay: Boolean): Way = if (television && canOverlay) Way.OVERLAY else Way.IN_APP

    /** Whether the screen offers Pair: optional debugging that is not connected and not paired yet. */
    fun offerPair(paired: Boolean, ready: Boolean): Boolean = !paired && !ready
}

/**
 * AND-34: the order of the two transports. With a pairing and a usable TLS endpoint the verified Wireless
 * debugging connection is tried first, so a legacy TV authorization dialog never preempts paired TLS.
 */
object ConnectOrder {
    fun tlsFirst(paired: Boolean, tlsEndpoint: Boolean): Boolean = paired && tlsEndpoint
}
