package cc.nasz.minion

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.nio.file.Files

class UpdateChecksTest {
    @get:Rule val temp = TemporaryFolder()

    private val pin = "569c16bc870b076f5d5257883930163e9e3c6f95d5027c1214f813dbc695121f"
    private val other = "0".repeat(64)
    private val digest = "a".repeat(64)

    private fun pending(path: String = "/x/update/minion-android-0.24.0.apk", code: Long = 2_400_999, sha: String = digest) =
        PendingApk(path, code, sha, "0.24.0", "v0.24.0", "u1", approved = false)

    private fun facts(
        pkg: String? = "cc.nasz.minion", code: Long = 2_400_999, signers: List<String> = listOf(pin), multiple: Boolean = false,
    ) = ArchiveFacts(pkg, code, signers, multiple, 35)

    @Test fun sha256IsLowercaseHex() {
        assertEquals("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", UpdateChecks.sha256("abc".toByteArray()))
    }

    @Test fun policyDefaultsToAutomatic() {
        assertEquals(UpdatePolicy.AUTOMATIC, UpdatePolicy.of(null))
        assertEquals(UpdatePolicy.AUTOMATIC, UpdatePolicy.of("nonsense"))
        assertEquals(UpdatePolicy.ASK, UpdatePolicy.of("ask"))
        assertEquals(UpdatePolicy.OFF, UpdatePolicy.of("off"))
    }

    @Test fun pathMustBeAnApkDirectlyInTheUpdateFolder() {
        val dir = temp.newFolder("state", "update")
        val apk = File(dir, "minion-android-0.24.0.apk").apply { writeText("x") }
        assertNull(UpdateChecks.pathProblem(apk.path, dir))
        assertNotNull(UpdateChecks.pathProblem("minion.apk", dir))
        assertNotNull(UpdateChecks.pathProblem("", dir))
        assertNotNull(UpdateChecks.pathProblem(File(dir, "minion.zip").path, dir))
        assertNotNull(UpdateChecks.pathProblem(File(dir, ".hidden.apk").path, dir))
        assertNotNull(UpdateChecks.pathProblem("${dir.path}/../update/minion.apk", dir))
        assertNotNull(UpdateChecks.pathProblem(File(temp.root, "outside.apk").path, dir))
        val sub = File(dir, "sub").apply { mkdirs() }
        assertNotNull(UpdateChecks.pathProblem(File(sub, "minion.apk").path, dir))
    }

    @Test fun symlinkedApkIsRefused() {
        val dir = temp.newFolder("update")
        val real = temp.newFile("elsewhere.apk")
        val link = File(dir, "minion.apk")
        Files.createSymbolicLink(link.toPath(), real.toPath())
        assertNotNull(UpdateChecks.pathProblem(link.path, dir))
    }

    // On Android /data/user/0 is a link to /data/data: the Worker and the app
    // may name the same folder either way.
    @Test fun linkedParentFolderIsTheSameFolder() {
        val real = temp.newFolder("data", "cc.nasz.minion", "state", "update")
        val user0 = File(temp.root, "user0")
        Files.createSymbolicLink(user0.toPath(), File(temp.root, "data").toPath())
        val viaLink = File(user0, "cc.nasz.minion/state/update")
        File(real, "m.apk").writeText("x")
        assertNull(UpdateChecks.pathProblem(File(real, "m.apk").path, viaLink))
        assertNull(UpdateChecks.pathProblem(File(viaLink, "m.apk").path, real))
    }

    @Test fun requestNeedsIdTagDigestCodePackageAndPath() {
        val dir = temp.newFolder("update", "apk")
        val ok = pending(path = File(dir, "m.apk").path)
        val app = "cc.nasz.minion"
        assertNull(UpdateChecks.pendingProblem(ok, dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(sha256 = "abc"), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(sha256 = digest.uppercase()), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(versionCode = 0), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(id = " "), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(tag = ""), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(packageName = "com.other"), dir, app))
        assertNotNull(UpdateChecks.pendingProblem(ok.copy(path = File(dir.parentFile, "m.apk").path), dir, app))
        assertEquals("u1|2400999|$digest", ok.key)
    }

    @Test fun untakenRequestExpires() {
        assertTrue(!UpdateChecks.expired(0, 5_000, taken = false))
        assertTrue(!UpdateChecks.expired(10_000, 5_000, taken = false))
        assertTrue(UpdateChecks.expired(10_000, 10_001, taken = false))
        // Unreadable expiry is parsed as 1 ms after the epoch.
        assertTrue(UpdateChecks.expired(1, 10_001, taken = false))
        // Taken (installing or waiting for a person): the Worker decides.
        assertTrue(!UpdateChecks.expired(10_000, 99_999, taken = true))
    }

    @Test fun verifiedReleaseMustMatchRequestAndFile() {
        val p = pending().copy(size = 1234)
        assertNull(UpdateChecks.verifiedProblem(p, "v0.24.0", 2_400_999, digest.uppercase(), 1234, true, 1234))
        assertTrue(UpdateChecks.verifiedProblem(p, "v0.23.0", 2_400_999, digest, 1234, true, 1234)!!.contains("v0.23.0"))
        assertTrue(UpdateChecks.verifiedProblem(p, "v0.24.0", 2_300_999, digest, 1234, true, 1234)!!.contains("2400999"))
        assertTrue(UpdateChecks.verifiedProblem(p, "v0.24.0", 2_400_999, other, 1234, true, 1234)!!.contains("signed checksums"))
        assertTrue(UpdateChecks.verifiedProblem(p, "v0.24.0", 2_400_999, digest, 1234, false, 1234)!!.contains("another file"))
        assertTrue(UpdateChecks.verifiedProblem(p, "v0.24.0", 2_400_999, digest, 1234, true, 1235)!!.contains("size"))
        assertTrue(UpdateChecks.verifiedProblem(p.copy(size = 9), "v0.24.0", 2_400_999, digest, 1234, true, 1234)!!.contains("size"))
        // A request without a size relies on the signed size.
        assertNull(UpdateChecks.verifiedProblem(p.copy(size = 0), "v0.24.0", 2_400_999, digest, 1234, true, 1234))
    }

    @Test fun archiveMatchingEverythingPasses() {
        assertNull(UpdateChecks.archiveProblem(facts(), pending(), "cc.nasz.minion", 2_300_999, pin))
        assertNull(UpdateChecks.archiveProblem(facts(signers = listOf(pin.uppercase())), pending(), "cc.nasz.minion", 2_300_999, " $pin\n"))
    }

    @Test fun archiveRefusals() {
        val p = pending()
        val installed = 2_300_999L
        assertTrue(UpdateChecks.archiveProblem(null, p, "cc.nasz.minion", installed, pin)!!.contains("cannot read"))
        assertTrue(UpdateChecks.archiveProblem(facts(pkg = "com.evil"), p, "cc.nasz.minion", installed, pin)!!.contains("another app"))
        assertTrue(UpdateChecks.archiveProblem(facts(pkg = null), p, "cc.nasz.minion", installed, pin)!!.contains("another app"))
        assertTrue(UpdateChecks.archiveProblem(facts(code = 2_400_001), p, "cc.nasz.minion", installed, pin)!!.contains("expected"))
        // Same version and downgrade.
        assertTrue(UpdateChecks.archiveProblem(facts(), p, "cc.nasz.minion", 2_400_999, pin)!!.contains("not newer"))
        assertTrue(UpdateChecks.archiveProblem(facts(), p, "cc.nasz.minion", 2_500_999, pin)!!.contains("not newer"))
        assertTrue(UpdateChecks.archiveProblem(facts(signers = listOf(other)), p, "cc.nasz.minion", installed, pin)!!.contains("release key"))
        assertTrue(UpdateChecks.archiveProblem(facts(signers = emptyList()), p, "cc.nasz.minion", installed, pin)!!.contains("exactly one"))
        assertTrue(UpdateChecks.archiveProblem(facts(signers = listOf(pin, other)), p, "cc.nasz.minion", installed, pin)!!.contains("exactly one"))
        assertTrue(UpdateChecks.archiveProblem(facts(multiple = true), p, "cc.nasz.minion", installed, pin)!!.contains("exactly one"))
        assertTrue(UpdateChecks.archiveProblem(facts(), p, "cc.nasz.minion", installed, "")!!.contains("pinned"))
    }

    @Test fun selfSignedNeedsExactlyThePin() {
        assertTrue(UpdateChecks.selfSigned(listOf(pin), pin))
        assertTrue(!UpdateChecks.selfSigned(listOf(other), pin))
        assertTrue(!UpdateChecks.selfSigned(listOf(pin, other), pin))
        assertTrue(!UpdateChecks.selfSigned(emptyList(), pin))
        assertTrue(!UpdateChecks.selfSigned(listOf(""), ""))
    }

    // AND-20: API 31/32, 33, 34, 35, 36 and 37 take incoming target floors 29, 30, 31, 33, 34 and 35; later
    // releases are unknown, never guessed.
    @Test fun silentTargetSdkFollowsAndroid() {
        assertEquals(0, UpdateChecks.silentTargetSdk(29))
        assertEquals(0, UpdateChecks.silentTargetSdk(30))
        assertEquals(29, UpdateChecks.silentTargetSdk(31))
        assertEquals(29, UpdateChecks.silentTargetSdk(32))
        assertEquals(30, UpdateChecks.silentTargetSdk(33))
        assertEquals(31, UpdateChecks.silentTargetSdk(34))
        assertEquals(33, UpdateChecks.silentTargetSdk(35))
        assertEquals(34, UpdateChecks.silentTargetSdk(36))
        assertEquals(35, UpdateChecks.silentTargetSdk(37))
        assertNull(UpdateChecks.silentTargetSdk(38))
    }

    // AND-38: the restart impact is shown inline instead of a confirmation.
    @Test fun restartImpact() {
        assertTrue(UpdateChecks.restartImpact(2).contains("2 terminal sessions end"))
        assertTrue(UpdateChecks.restartImpact(1).contains("1 terminal session end"))
        assertTrue(UpdateChecks.restartImpact(0).startsWith("Installing restarts Minion;"))
    }

    @Test fun throttle() {
        assertEquals(0, UpdateChecks.throttleWait(0, -1, 100_000, 7))
        assertEquals(40_000, UpdateChecks.throttleWait(100_000, 7, 120_000, 7))
        assertEquals(0, UpdateChecks.throttleWait(100_000, 7, 160_000, 7))
        assertEquals(0, UpdateChecks.throttleWait(100_000, 7, 200_000, 7))
        // Another boot, or uptime that went back (a reboot without a boot count).
        assertEquals(0, UpdateChecks.throttleWait(100_000, 6, 120_000, 7))
        assertEquals(0, UpdateChecks.throttleWait(100_000, -1, 50_000, -1))
    }

    private fun decide(
        policy: UpdatePolicy = UpdatePolicy.AUTOMATIC, selfSigned: Boolean = true, sdk: Int = 34,
        sessions: Int = 0, approved: Boolean = false, user: Boolean = false, wait: Long = 0,
    ) = UpdateChecks.decide(policy, selfSigned, sdk, sessions, approved, user, wait).first

    @Test fun decisions() {
        assertEquals(Step.INSTALL, decide())
        // Off is the local veto, also over the button.
        assertEquals(Step.OFF, decide(policy = UpdatePolicy.OFF, user = true))
        assertEquals(Step.BLOCKED, decide(selfSigned = false, user = true))
        assertEquals(Step.WAIT_APPROVAL, decide(policy = UpdatePolicy.ASK))
        assertEquals(Step.INSTALL, decide(policy = UpdatePolicy.ASK, user = true))
        // AND-18: Android 10/11 go straight to the OS confirmation, no Minion approval step first.
        assertEquals(Step.INSTALL, decide(sdk = 30))
        assertEquals(Step.INSTALL, decide(sdk = 29))
        // The silent-update throttle only where Android updates silently.
        assertEquals(Step.INSTALL, decide(sdk = 30, wait = 5_000))
        assertEquals(Step.WAIT_IDLE, decide(sessions = 2))
        assertEquals(Step.WAIT_IDLE, decide(sessions = -1))
        assertEquals(Step.INSTALL, decide(sessions = 2, approved = true))
        assertEquals(Step.INSTALL, decide(sessions = 2, user = true))
        assertEquals(Step.WAIT_THROTTLE, decide(wait = 5_000))
        // Gate A #20: an approval is no scheduling exemption; the gap holds it, then it installs.
        assertEquals(Step.WAIT_THROTTLE, decide(policy = UpdatePolicy.ASK, wait = 47_000, user = true, sdk = 36))
        assertEquals(Step.INSTALL, decide(policy = UpdatePolicy.ASK, wait = 0, user = true, sdk = 36))
        assertEquals(Step.INSTALL, decide(wait = 5_000, user = true, sdk = 30))
    }

    private fun recover(state: String, committed: Boolean = true, live: Boolean = false, installed: Boolean = false,
        ui: Boolean = false, recreated: Boolean = false) = SelfUpdateRules.recover(state, committed, live, installed, ui, recreated)

    // AND-03: process replacement, lost callbacks and pending prompts: reconcile, never guess, never prompt twice.
    @Test fun selfUpdateRecovery() {
        // The update replaced the app: installed, whatever the state.
        assertEquals(SelfUpdateRules.Recovery.Installed, recover(ApkUpdater.INSTALLING, installed = true))
        assertEquals(SelfUpdateRules.Recovery.Installed, recover(ApkUpdater.NEEDS_CONFIRMATION, installed = true, ui = true))
        // A committed session Android still holds: wait for its result.
        assertEquals(SelfUpdateRules.Recovery.Wait, recover(ApkUpdater.INSTALLING, live = true))
        // Died while streaming, never committed: no Android decision was possible, so it runs again.
        assertEquals(SelfUpdateRules.Recovery.Retry, recover(ApkUpdater.INSTALLING, committed = false, live = true))
        // Committed, gone, not installed, no stored result: interrupted (remote Retry), not a refusal.
        val lost = recover(ApkUpdater.INSTALLING, live = false) as SelfUpdateRules.Recovery.Final
        assertEquals(ApkUpdater.INTERRUPTED, lost.state)
        assertEquals("session_lost", lost.code)
        // Android's confirmation was shown and its session lives: it may still be open; wait, never relaunch.
        assertEquals(SelfUpdateRules.Recovery.Wait, recover(ApkUpdater.NEEDS_CONFIRMATION, live = true, ui = true))
        // Shown, then the session went without a result: an ambiguous abort, final, never looped.
        val abandoned = recover(ApkUpdater.NEEDS_CONFIRMATION, live = false, ui = true) as SelfUpdateRules.Recovery.Final
        assertEquals(ApkUpdater.ABORTED, abandoned.state)
        assertFalse(abandoned.abandon)
        // Never shown (the intent died with the process): one more attempt, then interrupted.
        assertEquals(SelfUpdateRules.Recovery.Retry, recover(ApkUpdater.NEEDS_CONFIRMATION, live = true))
        val twice = recover(ApkUpdater.NEEDS_CONFIRMATION, live = true, recreated = true) as SelfUpdateRules.Recovery.Final
        assertEquals(ApkUpdater.INTERRUPTED, twice.state)
        assertTrue(twice.abandon)
        // Waiting and final states are kept as they are.
        assertEquals(SelfUpdateRules.Recovery.Keep, recover(ApkUpdater.WAITING_IDLE, committed = false))
        assertEquals(SelfUpdateRules.Recovery.Keep, recover(ApkUpdater.DECLINED, committed = false))
        // Gate A #14: a terminal outcome is immutable, also when a later unrelated upgrade installed the version,
        // on every cold start.
        for (state in listOf(ApkUpdater.OS_BLOCKED, ApkUpdater.DECLINED, ApkUpdater.ABORTED, ApkUpdater.INTERRUPTED)) {
            repeat(2) { assertEquals(state, SelfUpdateRules.Recovery.Keep, recover(state, committed = true, installed = true, ui = true)) }
        }
    }

    // Gate A #7: only a go-ahead given after this process reported the prepared attempt ready counts.
    @Test fun goAheadAfterPreparation() {
        assertTrue(SelfUpdateRules.commitGranted(commitOk = true, commitAt = 2_000, readyAt = 1_000))
        assertFalse(SelfUpdateRules.commitGranted(commitOk = true, commitAt = 900, readyAt = 1_000))
        assertFalse(SelfUpdateRules.commitGranted(commitOk = true, commitAt = 2_000, readyAt = 0))
        assertFalse(SelfUpdateRules.commitGranted(commitOk = false, commitAt = 2_000, readyAt = 1_000))
    }

    // Recheck A 07: the go-ahead is a lease; one the Worker could not take back expires.
    @Test fun goAheadLease() {
        assertTrue(SelfUpdateRules.commitGranted(true, 2_000, 1_000, now = 2_000 + SelfUpdateRules.COMMIT_LEASE_MS))
        assertFalse(SelfUpdateRules.commitGranted(true, 2_000, 1_000, now = 2_001 + SelfUpdateRules.COMMIT_LEASE_MS))
    }

    // Recheck A #3: the retry limit stops only another preparation; a prepared session completes.
    @Test fun preparedSessionCompletesAfterTheRetryLimit() {
        val max = UpdateChecks.MAX_TRIES
        assertEquals(SelfUpdateRules.Next.COMMIT, SelfUpdateRules.next(prepared = true, granted = true, tries = max, userRequested = false))
        assertEquals(SelfUpdateRules.Next.WAIT_GO_AHEAD, SelfUpdateRules.next(prepared = true, granted = false, tries = max, userRequested = false))
        assertEquals(SelfUpdateRules.Next.EXHAUSTED, SelfUpdateRules.next(prepared = false, granted = true, tries = max, userRequested = false))
        assertEquals(SelfUpdateRules.Next.PREPARE, SelfUpdateRules.next(prepared = false, granted = false, tries = max - 1, userRequested = false))
        assertEquals(SelfUpdateRules.Next.PREPARE, SelfUpdateRules.next(prepared = false, granted = false, tries = max, userRequested = true))
    }

    // Recheck A 19: a press bound to candidate A never approves a replacement B.
    @Test fun approvalIsBoundToItsCandidate() {
        assertTrue(SelfUpdateRules.approves(true, "a|1|x", "a|1|x"))
        assertFalse(SelfUpdateRules.approves(true, "a|1|x", "b|2|y"))
        assertTrue(SelfUpdateRules.approves(true, null, "b|2|y"))
        assertFalse(SelfUpdateRules.approves(false, "a|1|x", "a|1|x"))
    }

    // Recheck A #4, #12: the setting, the Ask migration and the commit run one at a time; Off is never overwritten
    // and never lands between the final read and the commit.
    @Test fun policyGateSerializesChanges() {
        var stored: String? = UpdatePolicy.ASK.key
        val gate = PolicyGate({ stored }, { stored = it; true })
        val inCommit = java.util.concurrent.CountDownLatch(1)
        val release = java.util.concurrent.CountDownLatch(1)
        var seenAtCommit: UpdatePolicy? = null
        val committer = Thread {
            gate.withPolicy { p ->
                seenAtCommit = p
                inCommit.countDown()
                release.await()
            }
        }
        committer.start()
        inCommit.await()
        val setter = Thread { gate.set(UpdatePolicy.OFF) }
        setter.start()
        Thread.sleep(50)
        // Off waits until the commit that read Ask returned.
        assertEquals(UpdatePolicy.ASK.key, stored)
        release.countDown()
        committer.join()
        setter.join()
        assertEquals(UpdatePolicy.ASK, seenAtCommit)
        assertEquals(UpdatePolicy.OFF.key, stored)
        // The migration after a deliberate Off keeps Off; Ask becomes Automatic.
        gate.migrate { stored = it; true }
        assertEquals(UpdatePolicy.OFF.key, stored)
        stored = UpdatePolicy.ASK.key
        gate.migrate { stored = it; true }
        assertEquals(UpdatePolicy.AUTOMATIC.key, stored)
    }

    // Gate A #2: a result a cold receiver is delivering holds its attempt or job back from recovery.
    @Test fun inFlightDeliveryHoldsRecoveryBack() {
        assertTrue(SelfUpdateRules.deliveringFor(7, setOf(7, 9)))
        assertFalse(SelfUpdateRules.deliveringFor(8, setOf(7, 9)))
        assertFalse(SelfUpdateRules.deliveringFor(-1, setOf(-1)))
    }

    // AND-03: a committed session is lost only when two checks agree and nothing was installed (no time limit).
    @Test fun lostNeedsTwoChecks() {
        assertFalse(SelfUpdateRules.lost(committed = true, sessionLive = false, goneBefore = false, installed = false))
        assertTrue(SelfUpdateRules.lost(committed = true, sessionLive = false, goneBefore = true, installed = false))
        assertFalse(SelfUpdateRules.lost(committed = true, sessionLive = true, goneBefore = true, installed = false))
        assertFalse(SelfUpdateRules.lost(committed = true, sessionLive = false, goneBefore = true, installed = true))
        assertFalse(SelfUpdateRules.lost(committed = false, sessionLive = false, goneBefore = true, installed = false))
    }

    // The tablet's case: HyperOS aborted a background commit with "Permission denied" (status 3), screen off, idle.
    @Test fun permissionDeniedAbortInTheBackgroundIsHeldBack() {
        val msg = "INSTALL_FAILED_ABORTED: Permission denied"
        val asleep = DeviceMoment(screenOn = false, locked = true, idle = true, foreground = false)
        assertTrue(asleep.background)
        assertTrue(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_ABORTED, msg, false, false, asleep.background))
        // Minion behind another app on an unlocked screen is background too.
        assertTrue(DeviceMoment(screenOn = true, locked = false, idle = false, foreground = false).background)
        // A confirmation that could not be shown while locked.
        assertTrue(SelfUpdateRules.blockedInBackground(null, "", true, false, true))
    }

    @Test fun otherAbortsStayUnknownOrDeclined() {
        val msg = "INSTALL_FAILED_ABORTED: Permission denied"
        val front = DeviceMoment(screenOn = true, locked = false, idle = false, foreground = true)
        assertFalse(front.background)
        // In front of a person the abort keeps its own classification.
        assertFalse(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_ABORTED, msg, false, false, front.background))
        assertEquals("aborted_unknown", InstallOutcome.of(InstallOutcome.FAILURE_ABORTED, msg, "", false).code)
        // A cancellation Minion asked for, another message or another status is never held back.
        assertFalse(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_ABORTED, msg, false, true, true))
        assertFalse(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_ABORTED, "User rejected permissions", false, false, true))
        assertFalse(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_BLOCKED, msg, false, false, true))
        assertFalse(SelfUpdateRules.blockedInBackground(InstallOutcome.FAILURE_ABORTED, "", false, false, true))
        // Unknown facts are not taken as background.
        assertFalse(DeviceMoment(null, null, null, null).background)
    }

    @Test fun heldBackAttemptRunsAgainOnceByItself() {
        val unlock = SelfUpdateRules.Wake.UNLOCKED
        val opened = SelfUpdateRules.Wake.SCREEN_OPENED
        // The first unlock runs it again; a later unlock does not.
        assertTrue(SelfUpdateRules.retryAfterBlock(unlock, autoRetried = false, unlocked = true))
        assertFalse(SelfUpdateRules.retryAfterBlock(unlock, autoRetried = true, unlocked = true))
        // Screen on while still locked never spends the one automatic try.
        assertFalse(SelfUpdateRules.retryAfterBlock(unlock, autoRetried = false, unlocked = false))
        assertFalse(DeviceMoment(screenOn = true, locked = true, idle = false, foreground = false).unlocked)
        // Opening Minion (its notification) runs it whenever a person is in front, also after the automatic try.
        assertTrue(SelfUpdateRules.retryAfterBlock(opened, autoRetried = true, unlocked = true))
        assertFalse(SelfUpdateRules.retryAfterBlock(opened, autoRetried = true, unlocked = false))
    }

    @Test fun deviceMomentDetailNamesEveryFact() {
        assertEquals("screen_on=false locked=true idle=true foreground=null device_locked=null",
            DeviceMoment(false, true, true, null).detail())
    }

    @Test fun silentRetryNeedsProvenUnlockEvenAfterScreenOn() {
        val unlocked = DeviceMoment(screenOn = true, locked = false, idle = false, foreground = false, deviceLocked = false)
        assertTrue(unlocked.positivelyUnlocked)
        assertFalse(unlocked.copy(screenOn = false).positivelyUnlocked)
        assertFalse(unlocked.copy(screenOn = null).positivelyUnlocked)
        assertFalse(unlocked.copy(locked = true).positivelyUnlocked)
        assertFalse(unlocked.copy(locked = null).positivelyUnlocked)
        assertFalse(unlocked.copy(deviceLocked = true).positivelyUnlocked)
        assertFalse(unlocked.copy(deviceLocked = null).positivelyUnlocked)
        assertTrue(unlocked.copy(locked = true).positivelyLocked)
        assertTrue(unlocked.copy(deviceLocked = true).positivelyLocked)
        assertFalse(unlocked.copy(screenOn = false).positivelyLocked)
    }

    // Gate: unlock, Android's gap, relock, a locked commit: the next unlock still runs it once.
    @Test fun automaticTryCountsOnlyWhenCommittedUnlocked() {
        assertFalse(SelfUpdateRules.autoTrySpent(autoRetried = false, unlockRetry = false, committedLocked = true))
        assertFalse(SelfUpdateRules.autoTrySpent(autoRetried = false, unlockRetry = true, committedLocked = true))
        assertTrue(SelfUpdateRules.autoTrySpent(autoRetried = false, unlockRetry = true, committedLocked = false))
        // A run the Minion screen started never spends it; a spent try stays spent.
        assertFalse(SelfUpdateRules.autoTrySpent(autoRetried = false, unlockRetry = false, committedLocked = false))
        assertTrue(SelfUpdateRules.autoTrySpent(autoRetried = true, unlockRetry = false, committedLocked = true))
    }

    @Test fun selfUpdateUsesAndroidEligibilityIndependentlyOfInstaller() {
        val eligible = InstallFacts(36, true, true, true, UpdatePolicy.AUTOMATIC,
            installer = "com.google.android.packageinstaller", targetSdk = 35, incomingTarget = 35)
        assertTrue(UpdateChecks.commitSilently(eligible, forceUserAction = false))
        assertTrue(UpdateChecks.commitSilently(eligible.copy(installer = null), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible.copy(api = 30), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible.copy(api = 38), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible.copy(incomingTarget = 33), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible.copy(sourcePermission = false), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible.copy(updatePermission = false), forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(eligible, forceUserAction = true))

        // The silent gap can be scheduled before reading the APK, but only its verified target qualifies a session.
        val unread = eligible.copy(incomingTarget = null)
        assertTrue(UpdateChecks.commitSilently(unread, forceUserAction = false, beforePreparation = true))
        assertFalse(UpdateChecks.commitSilently(unread, forceUserAction = false))
        assertFalse(UpdateChecks.commitSilently(unread, forceUserAction = true, beforePreparation = true))
        assertFalse(UpdateChecks.commitSilently(unread.copy(updatePermission = null), forceUserAction = false, beforePreparation = true))
    }

    @Test fun permissionDeniedRetriesOnceWithUserAction() {
        val msg = "INSTALL_FAILED_ABORTED: Permission denied"
        val abort = InstallOutcome.FAILURE_ABORTED
        fun denied(status: Int? = abort, text: String = msg, cancelled: Boolean = false, silent: Boolean = true,
            background: Boolean = false, prompted: Boolean = false, fallback: Boolean = false) =
            SelfUpdateRules.onDenied(status, text, cancelled, silent, background, prompted, fallback)
        // A silent session: once more at once with Android's confirmation, in front or not.
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied())
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied(background = true))
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied(text = "permission denied"))
        // An originally interactive attempt can wait for unlock. A confirmed fallback denied again is final.
        assertEquals(SelfUpdateRules.Denied.HOLD_UNTIL_UNLOCK, denied(silent = false, background = true))
        assertEquals(SelfUpdateRules.Denied.FINAL, denied(silent = false))
        assertEquals(SelfUpdateRules.Denied.FINAL, denied(silent = false, background = true, fallback = true))
        assertEquals(SelfUpdateRules.Denied.FINAL, denied(background = true, prompted = true))
        assertEquals("os_permission_denied", SelfUpdateRules.OS_PERMISSION_DENIED)
        // Other results keep their classification.
        assertEquals(SelfUpdateRules.Denied.NONE, denied(cancelled = true))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(text = "User rejected permissions"))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(text = "Storage error: permission denied"))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(status = InstallOutcome.FAILURE_BLOCKED))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(status = null))
        // Interrupting and restarting a queued fallback leaves it available for the next evaluation.
        assertEquals(SelfUpdateRules.Recovery.Keep, recover("new", committed = false))
    }

    @Test fun capableControllerRecoversSilentPermissionDenialBeforeAnyPrompt() {
        val abort = InstallOutcome.FAILURE_ABORTED
        val denied = "INSTALL_FAILED_ABORTED: Permission denied"
        var probes = 0
        val capable = { probes++; true }
        fun result(message: String = denied, cancel: Boolean = false, prompted: Boolean = false,
            silent: Boolean = true, fallback: Boolean = false) =
            SelfUpdateRules.onDenied(abort, message, cancel, silent, false, prompted, fallback, controllerReady = capable)

        assertEquals(SelfUpdateRules.Denied.MANAGED_RECOVERY, result())
        assertEquals(SelfUpdateRules.Denied.NONE, result(cancel = true))
        assertEquals(SelfUpdateRules.Denied.NONE, result(message = "User rejected permissions"))
        assertEquals(SelfUpdateRules.Denied.FINAL, result(prompted = true))
        assertEquals(SelfUpdateRules.Denied.FINAL, result(silent = false, fallback = true))
        assertEquals(1, probes)
    }

    @Test fun silentRetryRequiresAnExactLockedDenialAndRunsOnce() {
        val abort = InstallOutcome.FAILURE_ABORTED
        val message = "INSTALL_FAILED_ABORTED: Permission denied"
        val rules = SelfUpdateRules
        val queued = SelfUpdateRules.SilentRetry.QUEUED
        val spent = SelfUpdateRules.SilentRetry.SPENT
        fun denied(status: Int? = abort, text: String = message, cancel: Boolean = false, silent: Boolean = true,
            prompted: Boolean = false, locked: Boolean = true, retry: SelfUpdateRules.SilentRetry = SelfUpdateRules.SilentRetry.NONE,
            user: Boolean = false, controller: Boolean = false) =
            rules.onDenied(status, text, cancel, silent, background = true, uiRequested = prompted, forceUserAction = false,
                lockedAtCommit = locked, silentRetry = retry, userRequested = user, controllerReady = { controller })

        assertEquals(SelfUpdateRules.Denied.WAIT_FOR_SILENT_RETRY, denied())
        assertEquals(SelfUpdateRules.Denied.MANAGED_RECOVERY, denied(controller = true))
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied(locked = false))
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied(user = true))
        assertEquals(SelfUpdateRules.Denied.HOLD_UNTIL_UNLOCK, denied(silent = false))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(cancel = true))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(text = "User rejected permissions"))
        assertEquals(SelfUpdateRules.Denied.NONE, denied(status = InstallOutcome.FAILURE_BLOCKED))
        assertEquals(SelfUpdateRules.Denied.FINAL, denied(prompted = true))
        assertEquals(SelfUpdateRules.Denied.FINAL, denied(retry = spent))
        assertEquals(SelfUpdateRules.Denied.RETRY_WITH_USER_ACTION, denied(retry = spent, user = true))

        // A pending result from a spent automatic attempt is never presented as a prompt.
        assertTrue(rules.silentRetryRequiresNoPrompt(spent, userRequested = false))
        assertFalse(rules.silentRetryRequiresNoPrompt(spent, userRequested = true))
        assertFalse(rules.silentRetryRequiresNoPrompt(queued, userRequested = false))
        assertTrue(rules.silentRetryInterrupted(spent, userRequested = false, sessionCommitted = false))
        assertFalse(rules.silentRetryInterrupted(spent, userRequested = false, sessionCommitted = true))
        assertFalse(rules.silentRetryInterrupted(spent, userRequested = false, sessionCommitted = null))
        assertEquals(SelfUpdateRules.Recovery.Keep, recover(ApkUpdater.WAITING_SILENT_UNLOCK, committed = false))
    }

    // Gate: the confirmation retry after a refused silent session does not wait for the silent-update gap.
    @Test fun silentGapAppliesOnlyToSilentSessions() {
        val wait = 50_000L
        assertEquals(Step.WAIT_THROTTLE, UpdateChecks.decide(UpdatePolicy.AUTOMATIC, true, 36, 0, true, false, wait, silent = true).first)
        assertEquals(Step.INSTALL, UpdateChecks.decide(UpdatePolicy.AUTOMATIC, true, 36, 0, true, false, wait, silent = false).first)
        assertEquals(Step.INSTALL, UpdateChecks.decide(UpdatePolicy.AUTOMATIC, true, 36, 0, true, true, wait, silent = false).first)
    }
}
