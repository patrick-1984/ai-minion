package cc.nasz.minion.controller

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Base64

// The Go side made these bytes (internal/controllerauth TestGoldenVectors): the controller verifies exactly
// what the Hub signs.
class AuthorizationTest {
    private val root = unhex("79b5562e8fe654f94078b112e8a98ba7901f853ae695bed7e0e3910bad049664")
    private val cert = unhex("0179b5562e8fe654f94078b112e8a98ba7901f853ae695bed7e0e3910bad049664cd14b37f956e953194ff7fb73b3d81dcc561d61a7538094b7c3e1a643ee5f3aa00000000000000070000019b76daa800000001e44e6df400050cb55ff402bf32cc78a7bb54b4b61f794a46074c80a22b68c8f7dc1105572f4c9c817989df7784d7cfb8207aeaef9ecabaa1468a5a9f18e8f34309bf8d7208")
    private val payload = unhex("7b2276223a312c226f70223a22696e7374616c6c222c22776f726b65725f6964223a2230313930643261362d376231652d376333642d396130302d303030303030303030303031222c2262696e64696e67223a22622d31222c226b65795f6964223a2239633363393464383262313738383639303631336461353434386236663832663835303666366230323330623366613236386332643537353864616462626366222c226964223a226a6f622d31222c2267656e65726174696f6e223a312c226e6f6e6365223a224d4445794d7a51314e6a63344f5746695932526c5a673d3d222c227061636b616765223a226f72672e6578616d706c652e6e6f7465706164222c2276657273696f6e5f636f6465223a322c227369676e657273223a5b2266666463633462613162613032396439316662363435656162313536333031306565376263666163366633323133323666346561623239383630316235626365225d2c22736861323536223a2264643337633264373237346637656139383263623833333930633336393138666565396365383838393037336334346236386364633030626462386333653034222c2273697a65223a313233342c22696e74656e74223a22696e7374616c6c222c226973737565645f61745f6d73223a313739373030303030303030302c2274746c5f6d73223a3330303030302c226163746f72223a22757365723a7531227d")
    private val sig = unhex("680854a7ca1028d7b42336775fad890d8b2fe4dd7cd2153dc69041e01779da45e4f92cf1de2abb4327ce61f8363b8ec0d4214294e9bd03938558796601a07b0d")
    private val keyId = "9c3c94d82b1788690613da5448b6f82f8506f6b0230b3fa268c2d5758dadbbcf"
    private val now = 1_797_000_000_000L

    private fun auth(p: ByteArray = payload, s: ByteArray = sig, c: ByteArray = cert): String {
        val b = Base64.getEncoder()
        return "{\"payload\":\"" + b.encodeToString(p) + "\",\"sig\":\"" + b.encodeToString(s) + "\",\"hub_cert\":\"" + b.encodeToString(c) + "\"}"
    }

    @Test fun theHubsAuthorizationVerifies() {
        val v = Authorization.verify(auth(), root, keyId, now + 1_000)
        assertTrue(v.toString(), v is Verdict.Ok)
        val p = (v as Verdict.Ok).payload
        assertEquals("install", p.op)
        assertEquals("job-1", p.id)
        assertEquals("org.example.notepad", p.packageName)
        assertEquals(2L, p.versionCode)
        assertEquals("install", p.intent)
        assertEquals("0123456789abcdef", String(p.nonce))
        assertEquals(1234L, p.size)
    }

    @Test fun anotherRootAKeyTimeOrByteIsRefused() {
        val otherRoot = root.copyOf().also { it[0] = (it[0] + 1).toByte() }
        assertTrue(Authorization.verify(auth(), otherRoot, keyId, now) is Verdict.Refused)
        assertTrue(Authorization.verify(auth(), root, "0".repeat(64), now) is Verdict.Refused)
        assertTrue(Authorization.verify(auth(), root, keyId, now + 300_000 + 600_001) is Verdict.Refused)
        assertTrue(Authorization.verify(auth(), root, keyId, now - 600_001) is Verdict.Refused)
        val changed = payload.copyOf().also { it[it.size - 5] = (it[it.size - 5] + 1).toByte() }
        assertTrue(Authorization.verify(auth(p = changed), root, keyId, now) is Verdict.Refused)
        val badSig = sig.copyOf().also { it[3] = (it[3] + 1).toByte() }
        assertTrue(Authorization.verify(auth(s = badSig), root, keyId, now) is Verdict.Refused)
        val badCert = cert.copyOf().also { it[40] = (it[40] + 1).toByte() }
        assertTrue(Authorization.verify(auth(c = badCert), root, keyId, now) is Verdict.Refused)
        assertTrue(Authorization.verify("{}", root, keyId, now) is Verdict.Refused)
        assertTrue(Authorization.verify("not json", root, keyId, now) is Verdict.Refused)
    }

    @Test fun theAuthorizationMatchesOnlyItsOwnFacts() {
        val p = (Authorization.verify(auth(), root, keyId, now) as Verdict.Ok).payload
        val f = Facts("job-1", 1, "0123456789abcdef".toByteArray(), "org.example.notepad", 2, "", p.signers, p.sha256, 1234, keyId, true)
        assertTrue(Authorization.matchesInstall(p, f))
        assertFalse(Authorization.matchesInstall(p, f.copy(sha256 = "0".repeat(64))))
        assertFalse(Authorization.matchesInstall(p, f.copy(nonce = ByteArray(16))))
        assertFalse(Authorization.matchesInstall(p, f.copy(generation = 2)))
        assertFalse(Authorization.matchesInstall(p, f.copy(versionCode = 3)))
    }

    @Test fun strictPayloadShape() {
        assertEquals(null, Authorization.decode("{\"v\":1,\"op\":\"shell\"}"))
        val base = String(payload)
        assertEquals(null, Authorization.decode(base.replace("\"actor\"", "\"extra\":1,\"actor\"")))
        assertEquals(null, Authorization.decode(base.replace("\"ttl_ms\":300000", "\"ttl_ms\":3600000")))
        val pk = "{\"v\":1,\"op\":\"packages\",\"worker_id\":\"w\",\"binding\":\"b\",\"key_id\":\"$keyId\",\"id\":\"op-1\"," +
            "\"package\":\"\",\"action\":\"hide\",\"issued_at_ms\":1,\"ttl_ms\":1000}"
        assertEquals(null, Authorization.decode(pk))
        assertTrue(Authorization.decode(pk.replace("\"package\":\"\"", "\"package\":\"org.example.app\"")) != null)
    }

    @Test fun workerUpdateNeedsItsOwnOperationAndExactFacts() {
        val install = String(payload)
        val worker = install.replace("org.example.notepad", InstallRules.WORKER).replace("\"intent\":\"install\"", "\"intent\":\"update_only\"")
        val update = worker.replace("\"op\":\"install\"", "\"op\":\"worker_update\"")
            .replace("\"ttl_ms\":300000", "\"ttl_ms\":120000")
        val p = checkNotNull(Authorization.decode(update))
        val f = Facts(p.id, p.generation, p.nonce, p.packageName, p.versionCode, "", p.signers, p.sha256, p.size, p.keyId, true)
        assertEquals(Authorization.OP_WORKER_UPDATE, Authorization.stagedInstallOperation(f.packageName, p.intent))
        assertEquals(Authorization.OP_INSTALL, Authorization.stagedInstallOperation("org.example.notepad", p.intent))
        assertTrue(Authorization.matchesInstall(p, f, Authorization.OP_WORKER_UPDATE))
        assertFalse(Authorization.matchesInstall(p, f))
        assertFalse(Authorization.matchesInstall(p.copy(op = Authorization.OP_INSTALL), f))
        assertFalse(Authorization.matchesInstall(p, f.copy(sha256 = "0".repeat(64)), Authorization.OP_WORKER_UPDATE))
        assertFalse(Authorization.matchesInstall(p, f.copy(deviceOwner = false), Authorization.OP_WORKER_UPDATE))
        assertEquals(null, Authorization.decode(worker))
        assertEquals(null, Authorization.decode(update.replace(InstallRules.WORKER, "org.example.notepad")))
        assertEquals(null, Authorization.decode(update.replace("update_only", "install")))
        assertEquals(null, Authorization.decode(update.replace("120000", "120001")))
        assertTrue(Authorization.workerUpdateUnexpired(p, now + 120_000))
        assertFalse(Authorization.workerUpdateUnexpired(p, now + 120_001))
        // Changing the type and package in a valid signed install does not authorize an update.
        assertTrue(Authorization.verify(auth(p = update.toByteArray()), root, keyId, now) is Verdict.Refused)
    }

    companion object {
        fun unhex(s: String) = ByteArray(s.length / 2) { s.substring(it * 2, it * 2 + 2).toInt(16).toByte() }
    }
}
