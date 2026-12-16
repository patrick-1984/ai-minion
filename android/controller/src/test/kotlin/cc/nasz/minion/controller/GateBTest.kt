package cc.nasz.minion.controller

import cc.nasz.minion.devicecontrol.BoundedRetry
import cc.nasz.minion.devicecontrol.HintFailure
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class GateBTest {
    private val a = "a".repeat(64)
    private val b = "b".repeat(64)

    // Gate B #5: "already installed" only for the installed bytes; other or unknown bytes are a conflict.
    @Test fun sameVersionNeedsIdenticalBytes() {
        val same = Lookup.Visible(Installed(2, listOf(a), apkSha256 = b))
        assertEquals(InstallDecision.AlreadyInstalled, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), same, "install", apkSha256 = b))
        assertEquals("same_version_conflict",
            (InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), same, "install", apkSha256 = a) as InstallDecision.Conflict).code)
        val unknown = Lookup.Visible(Installed(2, listOf(a), apkSha256 = null))
        assertEquals("same_version_unknown",
            (InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), unknown, "install", apkSha256 = b) as InstallDecision.Conflict).code)
        assertEquals(InstallDecision.Install, InstallRules.decide("org.example.app", 2, listOf(a), emptyList(), unknown, "reinstall", apkSha256 = b))
    }

    // Gate B #4: prepared versus committed sessions, bounded missing results, same-version recovery by bytes.
    @Test fun committingSteps() {
        assertEquals(Recovery.Step.ABANDON_PREPARED, Recovery.committing(committedAtMs = 0, sessionLive = true, nowMs = 10))
        // Re-check B new 1: no marker and the session gone is uncertain (inferred from bytes, never "prepared").
        assertEquals(Recovery.Step.INFER, Recovery.committing(committedAtMs = 0, sessionLive = false, nowMs = 10))
        // No marker but Android reports the session committed (death right after commit(), or an old record): adopted.
        assertEquals(Recovery.Step.ADOPT_COMMITTED, Recovery.committing(committedAtMs = 0, sessionLive = true, nowMs = 10, sessionCommitted = true))
        assertEquals(Recovery.Step.INFER, Recovery.committing(committedAtMs = 5, sessionLive = false, nowMs = 10))
        assertEquals(Recovery.Step.WAIT, Recovery.committing(committedAtMs = 5, sessionLive = true, nowMs = 10))
        assertEquals(Recovery.Step.TIMED_OUT, Recovery.committing(committedAtMs = 5, sessionLive = true, nowMs = 6 + Recovery.RESULT_TIMEOUT_MS))
        // A same-version reinstall is proven only by bytes that changed to the authorized ones.
        assertEquals("installed", Recovery.outcome(2, 2, 2, shaBefore = a, shaNow = b, wantedSha = b))
        assertEquals("interrupted", Recovery.outcome(2, 2, 2, shaBefore = b, shaNow = b, wantedSha = b))
        assertEquals("interrupted", Recovery.outcome(2, 2, 2, shaBefore = "", shaNow = b, wantedSha = b))
        assertEquals("interrupted", Recovery.outcome(2, 2, 2, shaBefore = a, shaNow = null, wantedSha = b))
        // Re-check B new 2: a new version is proven only by the authorized bytes, also on the timeout path.
        assertEquals("installed", Recovery.outcome(1, 2, 2, shaBefore = a, shaNow = b, wantedSha = b))
        assertEquals("interrupted", Recovery.outcome(1, 2, 2, shaBefore = a, shaNow = a, wantedSha = b))
        assertEquals("interrupted", Recovery.outcome(1, 2, 2, shaBefore = a, shaNow = null, wantedSha = b))
    }

    // Re-check B new 4: the inventory is bounded by its encoded size, with an explicit truncation, below 1 MiB relayed.
    @Test fun inventoryBudget() {
        val entries = (0 until 2000).map { i ->
            linkedMapOf<String, Any?>("package" to "org.example.package.with.a.long.name.n%05d".format(i), "version_code" to 123456789L,
                "version_name" to "v".repeat(300), "hidden" to false, "state" to "installed", "enabled" to true)
        }
        val (fit, cut) = CanonicalResult.fit(entries, CanonicalResult.INVENTORY_BUDGET)
        assertTrue(cut)
        assertTrue(fit.size in 1 until 2000)
        val bytes = CanonicalResult.bytes(linkedMapOf("op_id" to "x", "action" to "list", "outcome" to "ok", "packages" to fit, "truncated" to true))
        assertTrue(bytes.size <= CanonicalResult.INVENTORY_BUDGET + 200)
        assertTrue(java.util.Base64.getEncoder().encodeToString(bytes).length < 900_000)
        val (all, notCut) = CanonicalResult.fit(entries.take(10), CanonicalResult.INVENTORY_BUDGET)
        assertEquals(10, all.size)
        assertFalse(notCut)
    }

    // Re-check B residual 20: the bounded retries have their own growing pauses.
    @Test fun discoveryRetryDelays() {
        val r = cc.nasz.minion.devicecontrol.BoundedRetry(3)
        assertEquals(5_000L, r.nextDelayMs())
        assertEquals(10_000L, r.nextDelayMs())
        assertEquals(20_000L, r.nextDelayMs())
        assertEquals(null, r.nextDelayMs())
    }

    // Gate B #15: installed, hidden by the device owner, or uninstalled with retained data (absent).
    @Test fun packageStates() {
        assertEquals(PackageState.INSTALLED, PackageState.of(flagInstalled = true, hiddenByOwner = false))
        assertEquals(PackageState.HIDDEN, PackageState.of(flagInstalled = false, hiddenByOwner = true))
        assertEquals(PackageState.RETAINED, PackageState.of(flagInstalled = false, hiddenByOwner = false))
        assertEquals(PackageState.RETAINED, PackageState.of(flagInstalled = false, hiddenByOwner = null))
        assertTrue(PackageState.present(PackageState.HIDDEN))
        assertFalse(PackageState.present(PackageState.RETAINED))
    }

    // Gate B #10: the successor is armed before the attempt; an attempt that dies (before the Worker install) leaves it.
    @Test fun setupArmsBeforeEachAttempt() {
        val events = mutableListOf<String>()
        val died = runCatching {
            SetupRules.attempt(arm = { events += "arm" }, steps = { events += "steps"; throw IllegalStateException("process death") },
                disarm = { events += "disarm" })
        }
        assertTrue(died.isFailure)
        assertEquals(listOf("arm", "steps"), events)
        events.clear()
        assertEquals("waiting", SetupRules.attempt({ events += "arm" }, { "waiting" }, { events += "disarm" }))
        assertEquals(listOf("arm"), events)
        events.clear()
        assertEquals("", SetupRules.attempt({ events += "arm" }, { "" }, { events += "disarm" }))
        assertEquals(listOf("arm", "disarm"), events)
    }

    // Gate B #7: the canonical bytes (shared golden with internal/controllerauth TestCanonicalResultGolden).
    @Test fun canonicalResultGolden() {
        val m = linkedMapOf<String, Any?>("op_id" to "0190d2a6-7b1e-7c3d-9a00-000000000001", "action" to "hide",
            "package" to "org.example.notepad", "backend" to "device_owner", "outcome" to "ok",
            "effective" to linkedMapOf<String, Any?>("package" to "org.example.notepad", "version_code" to 2L, "hidden" to true,
                "state" to "hidden", "enabled" to true),
            "verified" to false, "canonical" to "x", "controller" to mapOf("payload" to "p"))
        val bytes = CanonicalResult.bytes(m)
        assertEquals("{\"op_id\":\"0190d2a6-7b1e-7c3d-9a00-000000000001\",\"action\":\"hide\",\"package\":\"org.example.notepad\"," +
            "\"backend\":\"device_owner\",\"outcome\":\"ok\",\"effective\":{\"package\":\"org.example.notepad\",\"version_code\":2," +
            "\"hidden\":true,\"state\":\"hidden\",\"enabled\":true}}", String(bytes))
        assertEquals("3a48e0c87ae0533a51b2ff748f6139dbe54bcad26aaea028203f1ce94a22a9d0", CanonicalResult.digest(bytes))
        val stmt = String(Statements.result(ResultStatement(op = "packages", id = "x", keyId = "k", outcome = "ok", atMs = 1,
            resultSha256 = CanonicalResult.digest(bytes))))
        assertTrue(stmt.endsWith("\"at_ms\":1,\"result_sha256\":\"3a48e0c87ae0533a51b2ff748f6139dbe54bcad26aaea028203f1ce94a22a9d0\"}"))
    }

    // Gate B #19, #20: a refused port retires its hint; failed discovery starts are retried a bounded number of times.
    @Test fun hintsAndDiscoveryRetries() {
        assertTrue(HintFailure.retires("needs_wifi"))
        assertTrue(HintFailure.retires("endpoint_unverified"))
        assertTrue(HintFailure.retires("transport_error"))
        assertFalse(HintFailure.retires("not_paired"))
        val r = BoundedRetry(2)
        assertTrue(r.take()); assertTrue(r.take()); assertFalse(r.take())
        r.reset()
        assertTrue(r.take())
    }
}
