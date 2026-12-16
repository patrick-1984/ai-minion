package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// AND-11: separate controller states, each with its reason and next action; a missing controller is not
// read as an owner's choice, and ready needs device owner, an enrollment, a finished setup and the Hub.
class ControllerStatusTest {
    private val ready = """{"device_owner":true,"enrolled":true,"setup_done":true,"reason":""}"""

    @Test fun states() {
        assertEquals(ControllerStatus.ABSENT, ControllerStatus.of(false, false, null, null).state)
        assertEquals("", ControllerStatus.of(false, false, null, null).line())
        assertEquals(ControllerStatus.FOREIGN, ControllerStatus.of(true, false, null, null).state)
        assertEquals(ControllerStatus.UNREACHABLE, ControllerStatus.of(true, true, null, null).state)
        assertEquals(ControllerStatus.UNPROVISIONED, ControllerStatus.of(true, true, """{"device_owner":false}""", null).state)
        assertEquals(ControllerStatus.UNPROVISIONED, ControllerStatus.of(true, true, """{"device_owner":true,"enrolled":false}""", null).state)
        assertEquals(ControllerStatus.SETUP,
            ControllerStatus.of(true, true, """{"device_owner":true,"enrolled":true,"setup_done":false,"reason":"download failed"}""", null).state)
        assertEquals(ControllerStatus.UNENROLLED, ControllerStatus.of(true, true, ready, null).state)
        val ok = ControllerStatus.of(true, true, ready, """{"schema":1,"result":"enrolled"}""")
        assertTrue(ok.ready)
        assertTrue(ok.line().contains("ready"))
        val revoked = ControllerStatus.of(true, true, ready, """{"schema":1,"result":"refused","code":"controller_already_enrolled","reason":"another key"}""")
        assertEquals(ControllerStatus.REVOKED, revoked.state)
        assertFalse(revoked.ready)
        assertTrue(revoked.nextAction.isNotEmpty())
    }

    @Test fun workerUpdateNeedsACapableEnrolledDeviceOwner() {
        val capable = ready.dropLast(1) + ",\"worker_update\":1}"
        val enrolled = """{"schema":1,"result":"enrolled"}"""
        val state = ControllerStatus.of(true, true, capable, enrolled)
        assertTrue(state.ready)
        assertTrue(state.workerUpdate)
        assertEquals(1, state.json()["worker_update"])
        val old = ControllerStatus.of(true, true, ready, enrolled)
        assertTrue(old.ready)
        assertFalse(old.workerUpdate)
        assertFalse(old.json().containsKey("worker_update"))
        assertFalse(ControllerStatus.of(true, true, capable, null).workerUpdate)
        assertFalse(ControllerStatus.of(true, false, capable, enrolled).workerUpdate)
        assertFalse(ControllerStatus.of(true, true, capable.replace("\"device_owner\":true", "\"device_owner\":false"), enrolled).workerUpdate)
    }
}

// AND-05 managed path and D11: an eligible controller takes every job the Hub can authorize; an explicitly
// unattended job without one is refused before Android shows anything; the rest take the ordinary installer.
class ManagedRouteTest {
    @Test fun route() {
        assertEquals(ManagedRoute.Route.MANAGED, ManagedRoute.route(unattended = false, hubController = true, controllerReady = true))
        assertEquals(ManagedRoute.Route.MANAGED, ManagedRoute.route(unattended = true, hubController = true, controllerReady = true))
        assertEquals(ManagedRoute.Route.REFUSE, ManagedRoute.route(unattended = true, hubController = true, controllerReady = false))
        assertEquals(ManagedRoute.Route.REFUSE, ManagedRoute.route(unattended = true, hubController = false, controllerReady = true))
        assertEquals(ManagedRoute.Route.ORDINARY, ManagedRoute.route(unattended = false, hubController = false, controllerReady = true))
        assertEquals(ManagedRoute.Route.ORDINARY, ManagedRoute.route(unattended = false, hubController = true, controllerReady = false))
        // A local Files gesture (no Hub admission) stays ordinary on a managed device.
        assertEquals(ManagedRoute.Route.ORDINARY, ManagedRoute.route(unattended = false, hubController = true, controllerReady = true, local = true))
    }

    @Test fun controllerStates() {
        assertEquals(AppJobState.INSTALLED, ManagedRoute.finalState("installed"))
        assertEquals(AppJobState.REFUSED, ManagedRoute.finalState("refused"))
        assertEquals(null, ManagedRoute.finalState("staged"))
        assertEquals(null, ManagedRoute.finalState("committing"))
        assertTrue(ManagedRoute.restage("authorization_refused", "the copy is too old; hand the job over again"))
        assertFalse(ManagedRoute.restage("authorization_refused", "the Hub's signature does not verify"))
    }
}

// Codex verdict 5 finding 4: the pending join is kept until the Worker is paired with the intended Hub, and retried
// without anyone's action while it is not.
class ControllerLinkRulesTest {
    private val hub = "https://hub.example.com"

    @Test fun steps() {
        assertEquals(ControllerLinkRules.Step.CONFIRMED, ControllerLinkRules.step(hub, true, "$hub/", false, false, 0, 10))
        assertEquals(ControllerLinkRules.Step.ATTEMPT, ControllerLinkRules.step(hub, false, "", true, false, 0, 10))
        assertEquals(ControllerLinkRules.Step.WAIT, ControllerLinkRules.step(hub, false, "", true, false, 5, 10))
        assertEquals(ControllerLinkRules.Step.ATTEMPT, ControllerLinkRules.step(hub, false, "", true, false, 5, 5 + ControllerLinkRules.RETRY_MS))
        assertEquals(ControllerLinkRules.Step.WAIT, ControllerLinkRules.step(hub, false, "", true, true, 0, 10))
        // Paired with another Hub: never confirmed, never replaced.
        assertEquals(ControllerLinkRules.Step.WAIT, ControllerLinkRules.step(hub, true, "https://other.example.com", false, false, 0, 10))
    }
}

// Gate B #21: a connection after the controller restarted starts its bridge again (same launch token) once.
class BridgeRestartTest {
    @Test fun connectOrRestart() {
        var restarts = 0
        var up = false
        val got = BridgeRelay.connectOrRestart(connect = { if (up) "conn" else null }, restart = { restarts++; up = true; true })
        assertEquals("conn", got)
        assertEquals(1, restarts)
        assertEquals("conn", BridgeRelay.connectOrRestart(connect = { "conn" }, restart = { restarts++; true }))
        assertEquals(1, restarts)
        assertEquals(null, BridgeRelay.connectOrRestart<String>(connect = { null }, restart = { false }))
    }
}

// Re-check B residuals 04 and 11.
class ManagedRecheckTest {
    private fun signed(payload: String) = "{\"payload\":\"" + java.util.Base64.getEncoder().encodeToString(payload.toByteArray()) + "\",\"sig\":\"c2ln\"}"

    @Test fun authorizationMustMatchTheCurrentFacts() {
        val facts = signed("""{"v":1,"job_id":"j1","generation":1,"nonce":"bm9uY2Ux","sha256":"aa"}""")
        val auth = signed("""{"v":1,"op":"install","id":"j1","generation":1,"nonce":"bm9uY2Ux","sha256":"aa"}""")
        val older = signed("""{"v":1,"op":"install","id":"j1","generation":1,"nonce":"b2xkbm9uY2U=","sha256":"aa"}""")
        assertTrue(ManagedRoute.authorizationMatches(auth, facts))
        assertFalse(ManagedRoute.authorizationMatches(older, facts))
        assertFalse(ManagedRoute.authorizationMatches("{}", facts))
        assertTrue(ManagedRoute.staleAuthorization("authorization_refused", "the Hub authorized another job, other bytes or another copy"))
        assertFalse(ManagedRoute.staleAuthorization("authorization_refused", "the Hub's signature does not verify"))
    }

    @Test fun silentControllerIsBounded() {
        assertFalse(ManagedRoute.silentTooLong(0, 10))
        assertFalse(ManagedRoute.silentTooLong(1, 1 + ManagedRoute.SILENT_LIMIT_MS))
        assertTrue(ManagedRoute.silentTooLong(1, 2 + ManagedRoute.SILENT_LIMIT_MS))
    }
}
