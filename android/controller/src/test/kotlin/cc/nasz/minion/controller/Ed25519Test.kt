package cc.nasz.minion.controller

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// RFC 8032, section 7.1, tests 1 and 2.
class Ed25519Test {
    private fun h(s: String) = AuthorizationTest.unhex(s.replace(" ", ""))

    @Test fun rfc8032Vectors() {
        val pub1 = h("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
        val sig1 = h("e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b")
        assertTrue(Ed25519.verify(pub1, ByteArray(0), sig1))
        val pub2 = h("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c")
        val sig2 = h("92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00")
        assertTrue(Ed25519.verify(pub2, byteArrayOf(0x72), sig2))
        assertFalse(Ed25519.verify(pub2, byteArrayOf(0x73), sig2))
        assertFalse(Ed25519.verify(pub1, byteArrayOf(0x72), sig2))
        // s >= L is refused (malleability).
        val big = sig1.copyOf().also { for (i in 32 until 64) it[i] = 0xff.toByte() }
        assertFalse(Ed25519.verify(pub1, ByteArray(0), big))
    }
}
