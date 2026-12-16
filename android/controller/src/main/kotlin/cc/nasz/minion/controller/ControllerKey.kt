// The controller's own key (plan item 4: "Bind the controller key ... during enrollment"): an ECDSA P-256 key
// in the Android Keystore of the controller's UID, made once during setup. It signs the controller's facts,
// results and enrollment statement (Statements.kt); the private key never leaves the Keystore.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec

object ControllerKey {
    private const val ALIAS = "minion-controller-v1"
    private const val STORE = "AndroidKeyStore"

    private fun store(): KeyStore = KeyStore.getInstance(STORE).apply { load(null) }

    /** Makes the key once; true when it exists afterwards. */
    @Synchronized fun ensure(): Boolean {
        if (store().containsAlias(ALIAS)) return true
        val gen = KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, STORE)
        gen.initialize(KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
            .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
            .setDigests(KeyProperties.DIGEST_SHA256)
            .build())
        gen.generateKeyPair()
        return store().containsAlias(ALIAS)
    }

    fun exists(): Boolean = runCatching { store().containsAlias(ALIAS) }.getOrDefault(false)

    /** The public key as X.509 SubjectPublicKeyInfo (DER); null without a key. */
    fun publicKey(): ByteArray? = runCatching { store().getCertificate(ALIAS)?.publicKey?.encoded }.getOrNull()

    fun keyId(): String = publicKey()?.let(Statements::keyId).orEmpty()

    /** Signs [payload] for [purpose] (SHA256withECDSA over "minion/v1/<purpose>" 0x00 payload). */
    fun sign(purpose: String, payload: ByteArray): Signed {
        val key = store().getKey(ALIAS, null) as PrivateKey
        val s = Signature.getInstance("SHA256withECDSA")
        s.initSign(key)
        s.update(Statements.message(purpose, payload))
        return Signed(payload, s.sign())
    }
}
