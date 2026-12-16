// Ed25519 signature verification (RFC 8032, section 5.1.7, cofactorless like Go's crypto/ed25519): the
// controller verifies the Hub's certificate and authorizations with it on every Android version it supports,
// without a third-party library. Pure Kotlin (BigInteger); verification only, never secret data.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import java.math.BigInteger
import java.security.MessageDigest

object Ed25519 {
    private val P: BigInteger = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(19))
    private val L: BigInteger = BigInteger.ONE.shiftLeft(252).add(BigInteger("27742317777372353535851937790883648493"))
    private val D: BigInteger = BigInteger.valueOf(-121665).multiply(inv(BigInteger.valueOf(121666))).mod(P)
    private val SQRT_M1: BigInteger = BigInteger.valueOf(2).modPow(P.subtract(BigInteger.ONE).shiftRight(2), P)
    private val TWO_D: BigInteger = D.shiftLeft(1).mod(P)

    private class Point(val x: BigInteger, val y: BigInteger, val z: BigInteger, val t: BigInteger)

    private val NEUTRAL = Point(BigInteger.ZERO, BigInteger.ONE, BigInteger.ONE, BigInteger.ZERO)
    private val B: Point = run {
        val y = BigInteger.valueOf(4).multiply(inv(BigInteger.valueOf(5))).mod(P)
        val x = recoverX(y, 0) ?: error("no base point")
        Point(x, y, BigInteger.ONE, x.multiply(y).mod(P))
    }

    private fun inv(v: BigInteger): BigInteger = v.modPow(P.subtract(BigInteger.valueOf(2)), P)

    private fun add(p: Point, q: Point): Point {
        val a = p.y.subtract(p.x).multiply(q.y.subtract(q.x)).mod(P)
        val b = p.y.add(p.x).multiply(q.y.add(q.x)).mod(P)
        val c = p.t.multiply(TWO_D).multiply(q.t).mod(P)
        val d = p.z.shiftLeft(1).multiply(q.z).mod(P)
        val e = b.subtract(a)
        val f = d.subtract(c)
        val g = d.add(c)
        val h = b.add(a)
        return Point(e.multiply(f).mod(P), g.multiply(h).mod(P), f.multiply(g).mod(P), e.multiply(h).mod(P))
    }

    private fun mul(s: BigInteger, point: Point): Point {
        var q = NEUTRAL
        var p = point
        for (i in 0 until s.bitLength()) {
            if (s.testBit(i)) q = add(q, p)
            p = add(p, p)
        }
        return q
    }

    private fun equal(p: Point, q: Point): Boolean =
        p.x.multiply(q.z).subtract(q.x.multiply(p.z)).mod(P).signum() == 0 &&
            p.y.multiply(q.z).subtract(q.y.multiply(p.z)).mod(P).signum() == 0

    private fun recoverX(y: BigInteger, sign: Int): BigInteger? {
        if (y >= P) return null
        val y2 = y.multiply(y)
        val x2 = y2.subtract(BigInteger.ONE).multiply(inv(D.multiply(y2).add(BigInteger.ONE))).mod(P)
        if (x2.signum() == 0) return if (sign == 1) null else BigInteger.ZERO
        var x = x2.modPow(P.add(BigInteger.valueOf(3)).shiftRight(3), P)
        if (x.multiply(x).subtract(x2).mod(P).signum() != 0) x = x.multiply(SQRT_M1).mod(P)
        if (x.multiply(x).subtract(x2).mod(P).signum() != 0) return null
        if (x.testBit(0) != (sign == 1)) x = P.subtract(x)
        return x
    }

    private fun littleEndian(b: ByteArray): BigInteger = BigInteger(1, b.reversedArray())

    private fun decode(b: ByteArray): Point? {
        if (b.size != 32) return null
        val v = littleEndian(b)
        val sign = if (v.testBit(255)) 1 else 0
        val y = v.clearBit(255)
        val x = recoverX(y, sign) ?: return null
        return Point(x, y, BigInteger.ONE, x.multiply(y).mod(P))
    }

    /** Verifies [sig] (64 bytes) over [msg] with the public key [pub] (32 bytes). */
    fun verify(pub: ByteArray, msg: ByteArray, sig: ByteArray): Boolean {
        if (pub.size != 32 || sig.size != 64) return false
        val a = decode(pub) ?: return false
        val rBytes = sig.copyOfRange(0, 32)
        val r = decode(rBytes) ?: return false
        val s = littleEndian(sig.copyOfRange(32, 64))
        if (s >= L) return false
        val h = littleEndian(MessageDigest.getInstance("SHA-512").run {
            update(rBytes); update(pub); update(msg); digest()
        }).mod(L)
        return equal(mul(s, B), add(r, mul(h, a)))
    }

    /** The Minion signing layout: "minion/v1/" + purpose + 0x00 + data (internal/identity/sign.go). */
    fun signedMessage(purpose: String, data: ByteArray): ByteArray =
        "minion/v1/$purpose".toByteArray(Charsets.US_ASCII) + byteArrayOf(0) + data
}
