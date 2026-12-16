package cc.nasz.minion.controller

import cc.nasz.minion.shared.MiniJson
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.Rule
import java.security.KeyPairGenerator
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import java.util.Base64

class RulesTest {
    @get:Rule val tmp = TemporaryFolder()
    private val a = "a".repeat(64)
    private val b = "b".repeat(64)

    @Test fun installDecisions() {
        val absent = Lookup.Absent
        assertEquals(InstallDecision.Install, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), absent, "install"))
        assertTrue(InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), absent, "update_only") is InstallDecision.Refuse)
        assertTrue(InstallRules.decide("cc.nasz.minion", 2, listOf(a), emptyList(), absent, "install") is InstallDecision.Refuse)
        assertTrue(InstallRules.decide("cc.nasz.minion.controller", 2, listOf(a), emptyList(), absent, "install") is InstallDecision.Refuse)
        // A signed upgrade of the controller itself: the release certificate and a higher version only.
        val ctl = Lookup.Visible(Installed(1, listOf(a)))
        assertEquals(InstallDecision.Install, InstallRules.decide("cc.nasz.minion.controller", 2, listOf(a), emptyList(), ctl, "install", a))
        assertTrue(InstallRules.decide("cc.nasz.minion.controller", 2, listOf(b), emptyList(), ctl, "install", a) is InstallDecision.Refuse)
        assertTrue(InstallRules.decide("cc.nasz.minion.controller", 1, listOf(a), emptyList(), ctl, "reinstall", a) is InstallDecision.Refuse)
        assertTrue(InstallRules.decide("cc.nasz.minion", 9, listOf(a), emptyList(), ctl, "install", a) is InstallDecision.Refuse)
        val v1 = Lookup.Visible(Installed(1, listOf(a)))
        assertEquals(InstallDecision.Install, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), v1, "update_only"))
        assertTrue(InstallRules.decide("org.example.app", 2, listOf(b), emptyList(), v1, "install") is InstallDecision.Refuse)
        // A verified rotation from the installed signer.
        assertEquals(InstallDecision.Install, InstallRules.decide("org.example.app", 2, listOf(b), listOf(a, b), v1, "install"))
        val v2 = Lookup.Visible(Installed(2, listOf(a), apkSha256 = b))
        // Gate B #5: only the very bytes installed are "already installed" (GateBTest covers the conflicts).
        assertEquals(InstallDecision.AlreadyInstalled, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), v2, "install", apkSha256 = b))
        assertEquals(InstallDecision.Install, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), v2, "reinstall"))
        assertTrue(InstallRules.decide("org.example.app", 1, listOf(a), emptyList(), v2, "install") is InstallDecision.Refuse)
        assertTrue(InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), Lookup.Failed("x"), "install") is InstallDecision.Fail)
    }

    @Test fun packageRules() {
        assertTrue(PackageRules.protected("cc.nasz.minion"))
        assertTrue(PackageRules.protected("cc.nasz.minion.controller"))
        assertFalse(PackageRules.protected("org.example.app"))
        assertTrue(PackageRules.supported("hide", false))
        assertFalse(PackageRules.supported("disable", false))
        assertFalse(PackageRules.supported("enable", true))
        assertFalse(PackageRules.supported("enable", false))
    }

    @Test fun managedWorkerUpdateRequiresExistingPinnedPackageAndHigherVersion() {
        val installed = Lookup.Visible(Installed(2, listOf(a), apkSha256 = b))
        fun decide(packageName: String = InstallRules.WORKER, target: Long = 3, signers: List<String> = listOf(a),
            lookup: Lookup = installed, intent: String = InstallRules.INTENT_UPDATE_ONLY, op: String = Authorization.OP_WORKER_UPDATE) =
            InstallRules.decide(packageName, target, signers, listOf(a, b), lookup, intent, a, b, op)

        assertEquals(InstallDecision.Install, decide())
        assertTrue(decide(intent = InstallRules.INTENT_REINSTALL) is InstallDecision.Refuse)
        assertTrue(decide(op = Authorization.OP_INSTALL) is InstallDecision.Refuse)
        assertTrue(decide(packageName = "org.example.app") is InstallDecision.Refuse)
        assertTrue(decide(packageName = InstallRules.CONTROLLER) is InstallDecision.Refuse)
        assertTrue(decide(target = 2) is InstallDecision.Refuse)
        assertTrue(decide(target = 1) is InstallDecision.Refuse)
        assertTrue(decide(lookup = Lookup.Absent) is InstallDecision.Refuse)
        assertTrue(decide(lookup = Lookup.Failed("unavailable")) is InstallDecision.Fail)
        assertTrue(decide(lookup = Lookup.Visible(Installed(2, listOf(b)))) is InstallDecision.Refuse)
        assertTrue(decide(signers = listOf(b)) is InstallDecision.Refuse)
        assertTrue(decide(signers = listOf(a, b)) is InstallDecision.Refuse)
    }

    @Test fun provisioningExtras() {
        val root = Base64.getEncoder().encodeToString(ByteArray(32) { 7 })
        val good = mapOf(ProvisioningExtras.HUB to "https://hub.example.com/", ProvisioningExtras.CODE to "MN-ABCD-EFGH",
            ProvisioningExtras.HUB_ROOT to root, ProvisioningExtras.BINDING to "secret", ProvisioningExtras.WORKER_URL to "https://example.com/w.apk",
            ProvisioningExtras.WORKER_SHA256 to a, ProvisioningExtras.SIGNER_SHA256 to b)
        val (e, why) = ProvisioningExtras.parse(good, b)
        assertEquals("", why)
        assertEquals("https://hub.example.com", e!!.hub)
        assertEquals(e.toMap(), ProvisioningExtras.parse(e.toMap(), b).first!!.toMap())
        assertEquals(null, ProvisioningExtras.parse(good, a).first) // another release signer
        assertEquals(null, ProvisioningExtras.parse(good + (ProvisioningExtras.WORKER_URL to "http://example.com/w.apk"), b).first)
        assertEquals(null, ProvisioningExtras.parse(good + (ProvisioningExtras.HUB_ROOT to "AAAA"), b).first)
        assertEquals(null, ProvisioningExtras.parse(good + (ProvisioningExtras.CODE to "x"), b).first)
        assertEquals(null, ProvisioningExtras.parse(emptyMap(), b).first)
    }

    @Test fun jobsAndUsedOperationsSurviveARestart() {
        val f = tmp.newFile("jobs.json")
        f.delete()
        val s = JobStore(f)
        s.put(ControllerJob("j1", 1, ControllerJob.STAGED, nonce = "n", facts = "f"), 1)
        s.put(ControllerJob("j2", 1, "installed", result = "r", resultSig = "s"), 2)
        s.put(ControllerJob("j3", 1, ControllerJob.COMMITTING, facts = "f", op = Authorization.OP_WORKER_UPDATE), 3)
        assertTrue(s.useOp("op-1", 100, 1))
        assertFalse(s.useOp("op-1", 100, 2))
        val again = JobStore(f)
        assertEquals(ControllerJob.STAGED, again.get("j1")!!.state)
        assertEquals("r", again.get("j2")!!.result)
        assertTrue(again.get("j2")!!.final)
        assertEquals(Authorization.OP_INSTALL, again.get("j1")!!.op)
        val committing = checkNotNull(again.get("j3"))
        assertEquals(Authorization.OP_WORKER_UPDATE, committing.op)
        again.put(committing.copy(state = "installed", result = "worker-result", resultSig = "worker-signature"), 4)
        val terminal = checkNotNull(JobStore(f).get("j3"))
        assertEquals(Authorization.OP_WORKER_UPDATE, terminal.op)
        assertEquals("worker-result", terminal.result)
        assertFalse(again.useOp("op-1", 100, 3))
        // Expired operation ids are forgotten.
        assertTrue(again.useOp("op-1", 300, 200))
    }

    @Test fun failedTerminalWriteLeavesTheCommittingJobForCallbackReplay() {
        val file = tmp.root.resolve("job-store.json")
        val store = JobStore(file)
        val job = ControllerJob("worker-update", 1, ControllerJob.COMMITTING, op = Authorization.OP_WORKER_UPDATE)
        store.put(job, 1)
        tmp.newFolder(".job-store.json.tmp")
        assertTrue(runCatching { store.put(job.copy(state = "installed", result = "signed-result"), 2) }.isFailure)
        assertEquals(ControllerJob.COMMITTING, store.get(job.id)?.state)
        assertEquals(store.get(job.id), JobStore(file).get(job.id))
    }

    // The statements carry exactly the Go wire names, and an ECDSA signature over the Minion layout verifies
    // with the public key the Hub stores (X.509 SubjectPublicKeyInfo).
    @Test fun statementsAndTheirSignature() {
        val facts = Facts("j1", 1, ByteArray(16) { 1 }, "org.example.app", 2, "1.0", listOf(a), b, 10, "k".repeat(64), true)
        val o = MiniJson.obj(String(Statements.facts(facts)))
        assertEquals(setOf("v", "job_id", "generation", "nonce", "package", "version_code", "version_name", "signers", "sha256", "size",
            "key_id", "device_owner"), o.keys)
        val r = MiniJson.obj(String(Statements.result(ResultStatement(op = "install", id = "j1", keyId = "k", outcome = "installed", atMs = 5))))
        assertEquals(setOf("v", "op", "id", "key_id", "outcome", "at_ms"), r.keys)
        val e = MiniJson.obj(String(Statements.enroll("secret", ByteArray(91), ByteArray(32), 7, true)))
        assertEquals(setOf("v", "binding", "key", "hub_root", "package", "version_code", "device_owner"), e.keys)

        val kp = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()
        val payload = Statements.facts(facts)
        val sig = Signature.getInstance("SHA256withECDSA").run { initSign(kp.private); update(Statements.message("controller-facts", payload)); sign() }
        val ok = Signature.getInstance("SHA256withECDSA").run { initVerify(kp.public); update("minion/v1/controller-facts".toByteArray() + byteArrayOf(0) + payload); verify(sig) }
        assertTrue(ok)
        assertEquals(64, Statements.keyId(kp.public.encoded).length)
    }

    @Test fun miniJsonIsStrict() {
        assertEquals(mapOf("a" to listOf(1L, "x", true, null)), MiniJson.parse("""{"a":[1,"x",true,null]}"""))
        for (bad in listOf("""{"a":1,"a":2}""", """{"a":1} x""", """{"a":}""", "[1,]", "\"\u0001\"")) {
            assertTrue(bad, runCatching { MiniJson.parse(bad) }.isFailure)
        }
        val m = linkedMapOf<String, Any?>("s" to "a\"b<", "n" to 3L, "l" to listOf("x"))
        assertEquals(m, MiniJson.parse(MiniJson.write(m)))
    }
}
