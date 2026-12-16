package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

// AND-06 and AND-41: the rules of the durable install jobs and the callback inbox.
class AppJobRulesTest {
    @get:Rule val temp = TemporaryFolder()

    private fun job(state: String, session: Int = 7, committed: Boolean = false, recreated: Boolean = false, id: String = "j1") =
        AppJob(id, 1, state, packageName = "org.example", versionCode = 2, signer = "ab", sessionId = session,
            committed = committed, recreated = recreated)

    private fun cb(status: Int, session: Int = 7, job: String = "j1") = CallbackRecord(session, session, job, 1, status, "msg", 1000)

    @Test fun callbackRecordRoundTrips() {
        val r = CallbackRecord(12, 12, "job-1", 3, -1, "line one\nline two", 42, other = "com.example.verifier")
        val back = CallbackRecord.decode(r.encode())!!
        assertEquals(r.copy(message = "line one line two"), back)
        // A record of the earlier eight-line format still reads (no other package).
        val old = r.copy(other = "").encode().substringBeforeLast('\n')
        assertEquals("", CallbackRecord.decode(old)!!.other)
        assertNull(CallbackRecord.decode("garbage"))
    }

    // A cold receiver start stores the callback; recovery finds it, and it goes once applied.
    @Test fun inboxKeepsCallbacksUntilRemoved() {
        val inbox = CallbackInbox(File(temp.root, "callbacks"))
        val f1 = inbox.persist(cb(0))
        inbox.persist(cb(3, session = 8, job = "j2"))
        File(temp.root, "callbacks/cb-0-0-0.txt").writeText("unreadable")
        val pending = inbox.pending()
        assertEquals(listOf(7, 8), pending.map { it.second.session })
        inbox.remove(f1)
        assertEquals(listOf(8), inbox.pending().map { it.second.session })
    }

    // A full disk (or any I/O failure) is thrown to the receiver, which reports it.
    @Test fun inboxReportsAFailedStore() {
        val blocker = temp.newFile("not-a-folder")
        val inbox = CallbackInbox(File(blocker, "callbacks"))
        assertTrue(runCatching { inbox.persist(cb(0)) }.isFailure)
    }

    @Test fun callbacksMapToStates() {
        val installing = job(AppJobState.INSTALLING, committed = true)
        assertEquals(AppJobRules.Callback.To(AppJobState.INSTALLED), AppJobRules.callback(installing, cb(0), false))
        assertEquals(AppJobRules.Callback.Waiting, AppJobRules.callback(installing, cb(-1), true))
        assertEquals(AppJobRules.Callback.LostConfirmation, AppJobRules.callback(installing, cb(-1), false))
        // AND-03/AND-05: a bare abort is an abort with an unknown cause, never a human refusal.
        val aborted = AppJobRules.callback(installing, cb(3), false) as AppJobRules.Callback.To
        assertEquals(AppJobState.FAILED, aborted.state)
        assertEquals("aborted_unknown", aborted.reasonCode)
        // Android's own decline in its confirmation is a decline.
        val declined = AppJobRules.callback(installing, cb(3).copy(message = "User rejected permissions"), false) as AppJobRules.Callback.To
        assertEquals(AppJobState.DECLINED, declined.state)
        assertEquals("declined_on_device", declined.reasonCode)
        // A block by Android or a verifier names the blocking package.
        val blocked = AppJobRules.callback(installing, cb(2).copy(other = "com.android.vending"), false) as AppJobRules.Callback.To
        assertEquals(AppJobState.REFUSED, blocked.state)
        assertEquals("os_blocked", blocked.reasonCode)
        assertTrue(blocked.reason.contains("com.android.vending"))
        val incompatible = AppJobRules.callback(installing, cb(7), false) as AppJobRules.Callback.To
        assertEquals("incompatible", incompatible.reasonCode)
        val failed = AppJobRules.callback(installing, cb(6), false) as AppJobRules.Callback.To
        assertTrue(failed.state == AppJobState.FAILED && failed.reason.contains("storage") && failed.reason.contains("msg"))
    }

    @Test fun onlyOrdinaryHubUpdateOnlyGetsThePersonalModeMarker() {
        val remote = HandoffJob("job", 1, "/staged/file.apk", "file.apk", "", 1,
            AppInstallChecks.INTENT_UPDATE_ONLY, cancel = false, confirmDeadlineMs = 0, source = "hub")
        fun mode(h: HandoffJob = remote, api: Int = 36, silent: Boolean = true) = AppJobRules.personalUpdateMode(h, api, silent)

        assertEquals(PersonalUpdateMode.USER_ACTION_NOT_REQUIRED, mode())
        assertEquals(PersonalUpdateMode.USER_ACTION_REQUIRED, mode(silent = false))
        assertEquals(PersonalUpdateMode.PLATFORM_DEFAULT, mode(api = 30))
        assertEquals(null, mode(remote.copy(source = "local")))
        assertEquals(null, mode(remote.copy(source = "")))
        assertEquals(null, mode(remote.copy(intent = AppInstallChecks.INTENT_INSTALL)))
        assertEquals(null, mode(remote.copy(intent = AppInstallChecks.INTENT_REINSTALL)))
        assertEquals(null, mode(remote.copy(unattended = true)))
    }

    @Test fun silentPersonalUpdateDoesNotOpenOrRecreateAConfirmation() {
        val installing = job(AppJobState.INSTALLING, committed = true)
            .copy(personalUpdateMode = PersonalUpdateMode.USER_ACTION_NOT_REQUIRED)
        for (intentAvailable in listOf(false, true)) {
            val c = AppJobRules.callback(installing, cb(-1), intentAvailable) as AppJobRules.Callback.To
            assertEquals(AppJobState.REFUSED, c.state)
            assertEquals(AppJobRules.SILENT_UPDATE_REQUIRES_CONFIRMATION, c.reasonCode)
            assertTrue(c.abandon)
        }
        val exact = cb(3).copy(message = "INSTALL_FAILED_ABORTED: Permission denied", other = "not-for-the-journal")
        val denied = AppJobRules.callback(installing, exact, false) as AppJobRules.Callback.To
        assertEquals("os_permission_denied", denied.reasonCode)
        assertEquals(AppJobState.REFUSED, denied.state)
        assertFalse(denied.abandon)
        assertFalse(denied.reason.contains(exact.other))
        val different = AppJobRules.callback(installing, cb(3).copy(message = "file: permission denied"), false) as AppJobRules.Callback.To
        assertEquals("aborted_unknown", different.reasonCode)
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(installing, cb(-1).copy(generation = 2), true))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(installing.copy(committed = false), cb(-1), true))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(installing.copy(state = AppJobState.CANCELLED), cb(-1), true))
        assertEquals(AppJobRules.Callback.Waiting, AppJobRules.callback(installing.copy(personalUpdateMode = null), cb(-1), true))
        assertEquals(AppJobRules.Callback.Waiting,
            AppJobRules.callback(installing.copy(personalUpdateMode = PersonalUpdateMode.USER_ACTION_REQUIRED), cb(-1), true))
        assertEquals(AppJobRules.Callback.To(AppJobState.INSTALLED), AppJobRules.callback(installing, cb(0), false))

        fun recover(live: Boolean, committedToAndroid: Boolean? = null) = AppJobRules.recover(installing,
            installedMatches = false, sessionLive = live, inHandoff = true, stagedExists = true, sessionCommitted = committedToAndroid)
        assertTrue(recover(live = false) is AppJobRules.Recovery.Interrupt)
        assertTrue(recover(live = true, committedToAndroid = false) is AppJobRules.Recovery.Interrupt)
        assertEquals(AppJobRules.Recovery.Wait, recover(live = true, committedToAndroid = true))
    }

    @Test fun personalUpdateDiagnosticsUseOnlyTypedFactsAndOutcomeCategories() {
        val facts = PersonalUpdateFacts(api = 36, targetSdk = 34, installedCode = 121, candidateCode = 122,
            installerMatches = true, updateOwnerPresent = false, updateOwnerMatches = false,
            sourcePermission = true, updatePermission = true, eligible = true)
        val detail = facts.detail(7, 1, PersonalUpdateMode.USER_ACTION_NOT_REQUIRED,
            DeviceMoment(false, true, true, false, true))
        for (part in listOf("session=7", "generation=1", "sdk=36", "target_sdk=34", "installed_code=121", "candidate_code=122",
            "installer_matches=true", "update_owner_present=false", "requested=user_action_not_required", "device_locked=true")) {
            assertTrue(detail, detail.contains(part))
        }
        assertEquals("pending_user_action", AppJobRules.callbackCategory(cb(-1).copy(message = "private app description")))
        assertEquals("permission_denied", AppJobRules.callbackCategory(cb(3).copy(message = "Permission denied")))
        assertEquals("os_blocked", AppJobRules.callbackCategory(cb(2).copy(message = "private path", other = "private package")))
    }

    // Another session, another job or a repeated callback changes nothing.
    @Test fun foreignAndRepeatedCallbacksAreIgnored() {
        val installing = job(AppJobState.INSTALLING, committed = true)
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(installing, cb(0, session = 9), false))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(installing, cb(0, job = "other"), false))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(null, cb(0), false))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(job(AppJobState.INSTALLED), cb(0), false))
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(job(AppJobState.FAILED), cb(3), false))
        // The replayed pending-action of a job that already waits keeps its in-memory confirmation.
        assertEquals(AppJobRules.Callback.Ignore, AppJobRules.callback(job(AppJobState.WAITING, committed = true), cb(-1), false))
    }

    // A commit that won the race against a cancellation is a late success, reported accurately.
    @Test fun lateSuccessAfterCancel() {
        val c = AppJobRules.callback(job(AppJobState.CANCELLED), cb(0), false) as AppJobRules.Callback.To
        assertEquals(AppJobState.INSTALLED, c.state)
        assertEquals("installed_after_cancel", c.reasonCode)
    }

    // Process death and replacement: installed facts first, then the live session; one recreation only.
    @Test fun recoveryChecksInstalledThenSessions() {
        val installing = job(AppJobState.INSTALLING, committed = true)
        assertEquals(AppJobRules.Recovery.Installed, AppJobRules.recover(installing, true, false, true, true))
        assertEquals(AppJobRules.Recovery.Wait, AppJobRules.recover(installing, false, true, true, true))
        val waiting = job(AppJobState.WAITING, committed = true)
        assertEquals(AppJobRules.Recovery.Recreate(7), AppJobRules.recover(waiting, false, true, true, true))
        assertEquals(AppJobRules.Recovery.Recreate(-1), AppJobRules.recover(waiting, false, false, true, true))
        val again = AppJobRules.recover(waiting.copy(recreated = true), false, true, true, true)
        assertTrue(again is AppJobRules.Recovery.Interrupt && (again as AppJobRules.Recovery.Interrupt).abandon == 7)
        assertTrue(AppJobRules.recover(waiting, false, false, false, true) is AppJobRules.Recovery.Interrupt)
        assertTrue(AppJobRules.recover(waiting, false, false, true, false) is AppJobRules.Recovery.Interrupt)
        // Not started: it simply runs; finished: untouched.
        assertEquals(AppJobRules.Recovery.Keep, AppJobRules.recover(job(AppJobState.QUEUED, session = -1), false, false, true, true))
        assertEquals(AppJobRules.Recovery.Keep, AppJobRules.recover(job(AppJobState.INSTALLED), true, true, true, true))
    }

    // One foreground prompt: the oldest waiting job that has its confirmation.
    @Test fun onePromptAtATime() {
        val a = job(AppJobState.WAITING, id = "a").copy(waitingSince = 20)
        val b = job(AppJobState.WAITING, id = "b").copy(waitingSince = 10)
        val c = job(AppJobState.INSTALLING, id = "c")
        assertEquals("b", AppJobRules.promptJob(listOf(a, b, c), setOf("a", "b"))!!.id)
        assertEquals("a", AppJobRules.promptJob(listOf(a, b, c), setOf("a"))!!.id)
        assertNull(AppJobRules.promptJob(listOf(c), setOf("c")))
    }

    @Test fun confirmationDeadline() {
        val w = job(AppJobState.WAITING).copy(waitingSince = 1_000)
        assertFalse(AppJobRules.confirmationExpired(w, 30 * 60_000L, 1_000 + 30 * 60_000L))
        assertTrue(AppJobRules.confirmationExpired(w, 30 * 60_000L, 1_001 + 30 * 60_000L))
        assertFalse(AppJobRules.confirmationExpired(job(AppJobState.INSTALLING), 1, Long.MAX_VALUE))
    }

    // Two jobs of one package: the later one waits while the first is with Android.
    @Test fun samePackageWaits() {
        val first = job(AppJobState.WAITING, id = "a")
        assertTrue(AppJobRules.packageBusy(listOf(first), "b", "org.example"))
        assertFalse(AppJobRules.packageBusy(listOf(first), "a", "org.example"))
        assertFalse(AppJobRules.packageBusy(listOf(first.copy(state = AppJobState.INSTALLED)), "b", "org.example"))
        assertFalse(AppJobRules.packageBusy(listOf(first), "b", "org.other"))
    }

    // D3 (Codex verdict 2): a recreation asks the Worker only once the old session is confirmed inactive;
    // a session that does not close ends the job after a few attempts.
    @Test fun recreationWaitsForAnInactiveSession() {
        assertEquals(AppJobRules.Close.Inactive, AppJobRules.closeStep(sessionLive = false, attempts = 1))
        assertEquals(AppJobRules.Close.Retry, AppJobRules.closeStep(sessionLive = true, attempts = 1))
        assertEquals(AppJobRules.Close.GiveUp, AppJobRules.closeStep(sessionLive = true, attempts = AppJobRules.CLOSE_ATTEMPTS))
        // A job being recreated is not final and keeps its deadline anchor.
        val closing = job(AppJobState.RECREATE, session = -1).copy(waitingSince = 1234)
        assertFalse(closing.final)
        assertEquals(AppJobRules.Recovery.Keep, AppJobRules.recover(closing, false, false, true, true))
        assertTrue(AppJobRules.confirmationExpired(closing.copy(state = AppJobState.WAITING), 10, 1234 + 11))
        // The replacement after a recreation cannot be recreated again.
        val replaced = job(AppJobState.WAITING, committed = true, recreated = true)
        assertTrue(AppJobRules.recover(replaced, false, true, true, true) is AppJobRules.Recovery.Interrupt)
    }

    // Recheck A 10: recovery claims an install only for provably identical bytes; an unavailable digest (split
    // APKs, unreadable) is no match.
    @Test fun installedIdenticalNeedsBothDigests() {
        val d = "a".repeat(64)
        assertTrue(AppJobRules.installedIdentical(d, d.uppercase()))
        assertFalse(AppJobRules.installedIdentical(d, "b".repeat(64)))
        assertFalse(AppJobRules.installedIdentical(d, null))
        assertFalse(AppJobRules.installedIdentical("", d))
        assertFalse(AppJobRules.installedIdentical(null, null))
    }
}
