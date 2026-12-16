package cc.nasz.minion.devicecontrol

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.EOFException
import java.net.InetAddress
import java.net.SocketException
import java.net.SocketTimeoutException
import javax.net.ssl.SSLException
import javax.net.ssl.SSLHandshakeException

class ConnectPolicyTest {
    // AND-35: transport EOF versus a real revocation.
    @Test fun handshakeErrors() {
        assertEquals(HandshakeErrors.TRANSPORT, HandshakeErrors.classify(EOFException()))
        assertEquals(HandshakeErrors.TRANSPORT, HandshakeErrors.classify(SocketException("Connection reset")))
        assertEquals(HandshakeErrors.TRANSPORT, HandshakeErrors.classify(SSLException("Read error: connection closed by peer")))
        assertEquals(HandshakeErrors.NOT_PAIRED, HandshakeErrors.classify(SSLHandshakeException("Received fatal alert: certificate_unknown")))
        assertEquals(HandshakeErrors.NOT_PAIRED, HandshakeErrors.classify(SSLHandshakeException("Received fatal alert: bad_certificate")))
        assertEquals(HandshakeErrors.UNVERIFIED, HandshakeErrors.classify(SocketTimeoutException()))
    }

    // AND-34: a failed hint rests with a growing pause and comes back after a success.
    @Test fun hintRetirement() {
        val h = HintRetirement(baseMs = 1_000, maxMs = 4_000)
        assertFalse(h.retired(5555, 0))
        h.failed(5555, 0)
        assertTrue(h.retired(5555, 999))
        assertFalse(h.retired(5555, 1_001))
        h.failed(5555, 2_000)
        assertTrue(h.retired(5555, 3_999))
        h.failed(5555, 10_000); h.failed(5555, 20_000)
        assertFalse(h.retired(5555, 24_001)) // capped at 4 s
        h.succeeded(5555)
        assertFalse(h.retired(5555, 20_000))
    }

    @Test fun discoveryBackoff() {
        val b = DiscoveryBackoff(baseMs = 100, maxMs = 400)
        assertTrue(b.take(0))
        assertFalse(b.take(50))
        assertTrue(b.take(100))
        assertFalse(b.take(250))
        assertTrue(b.take(300))
        b.reset()
        assertTrue(b.take(301))
    }

    // AND-34: a retired manual port gives way to discovery; several records of this device resolve to the one
    // that verified last; a stale port is never chosen while retired.
    @Test fun endpointChoice() {
        val own = setOf(InetAddress.getByName("192.168.1.5"))
        val a = AdbService("a", own.toList(), 40001)
        val b = AdbService("b", own.toList(), 40002)
        assertEquals(EndpointChoice.Port(39000, "manual"), EndpointChooser.choose(39000, listOf(a), own))
        assertEquals(EndpointChoice.Port(40001, "nsd"), EndpointChooser.choose(39000, listOf(a), own, retired = { it == 39000 }))
        assertTrue(EndpointChooser.choose(null, listOf(a, b), own) is EndpointChoice.Ambiguous)
        assertEquals(EndpointChoice.Port(40002, "nsd"), EndpointChooser.choose(null, listOf(a, b), own, lastVerified = 40002))
        assertEquals(EndpointChoice.Port(40002, "nsd"), EndpointChooser.choose(null, listOf(a, b), own, retired = { it == 40001 }))
        assertEquals(EndpointChoice.None, EndpointChooser.choose(null, listOf(a), own, retired = { true }))
    }

    // AND-33 and AND-34: in-app pairing unless a TV allows the overlay; paired TLS before the legacy dialog.
    @Test fun pairingAndOrder() {
        assertEquals(PairingRoute.Way.IN_APP, PairingRoute.choose(television = false, canOverlay = true))
        assertEquals(PairingRoute.Way.IN_APP, PairingRoute.choose(television = true, canOverlay = false))
        assertEquals(PairingRoute.Way.OVERLAY, PairingRoute.choose(television = true, canOverlay = true))
        assertTrue(PairingRoute.offerPair(paired = false, ready = false))
        assertFalse(PairingRoute.offerPair(paired = true, ready = false))
        assertTrue(ConnectOrder.tlsFirst(paired = true, tlsEndpoint = true))
        assertFalse(ConnectOrder.tlsFirst(paired = true, tlsEndpoint = false))
        assertFalse(ConnectOrder.tlsFirst(paired = false, tlsEndpoint = true))
    }
}
