package cc.nasz.minion

import cc.nasz.minion.Registration.Provider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneOffset

// G12b: the Android sign-in of epic E2 (self-registration), as the embedded Worker reports it on its local socket.
class RegistrationTest {
    private val utc = ZoneOffset.UTC
    private val qr = List(21) { y -> List(21) { x -> (x + y) % 2 == 0 } }
    private val device = Registration(
        state = Registration.AWAITING_LOGIN, method = Registration.DEVICE, address = "https://idp.example/device",
        addressComplete = "https://idp.example/device?user_code=WDJB-MJHT", signInCode = "WDJB-MJHT",
        signInExpiresAt = "2026-12-05T10:09:30Z", qr = qr,
    )
    private val page = Registration(
        state = Registration.AWAITING_LOGIN, method = Registration.PAGE, address = "https://hub.example/register/8f3k2m", qr = qr,
    )
    private val waiting = Registration(
        state = Registration.AWAITING_APPROVAL, account = "alice@example.com", confirmationCode = "482-107",
        approveUrl = "https://hub.example/register/8f3k2m",
    )

    // The optional Hub key goes to worker up as one --hub-fingerprint=<key> argument, with a registration and with an
    // invitation code; an empty key adds nothing.
    @Test
    fun theHubKeyIsPassedAsTheHubFingerprint() {
        val key = "apple banana cherry delta echo fox"
        val (args, _) = NativeWorker.provisioning("https://hub.example", null, "all", true, register = true, hubKey = "  $key ")
        assertEquals(
            listOf("worker", "up", "--configure-only", "--non-interactive-share", "all", "--accept-usage",
                "--server", "https://hub.example", "--register", "--hub-fingerprint=$key"),
            args,
        )
        val (codeArgs, input) = NativeWorker.provisioning("https://hub.example", "MN-7K3Q-9FXT", "all", true, hubKey = key)
        assertEquals("--hub-fingerprint=$key", codeArgs.last())
        assertEquals("MN-7K3Q-9FXT", input)
        val (plain, _) = NativeWorker.provisioning("https://hub.example", null, "all", true, register = true, hubKey = " ")
        assertEquals(false, plain.any { it.startsWith("--hub-fingerprint") })
    }

    @Test
    fun theAppStartsTheRegistrationWithTheHubAddressOnly() {
        val (args, input) = NativeWorker.provisioning("https://hub.example", null, "all", true, register = true)
        assertEquals(
            listOf("worker", "up", "--configure-only", "--non-interactive-share", "all", "--accept-usage",
                "--server", "https://hub.example", "--register"),
            args,
        )
        assertNull(input)
        for ((code, server) in listOf(Pair("MN-7K3Q-9FXT", "https://hub.example"), Pair(null, null))) {
            assertThrows(IllegalArgumentException::class.java) { NativeWorker.provisioning(server, code, "all", true, register = true) }
        }
        // A registration completes with the Hub saved; the Worker continues it from its resume record.
        assertTrue(NativeWorker.provisioned(null, completed = true, configured = true, paired = false, registers = true))
        assertFalse(NativeWorker.provisioned(null, completed = false, configured = true, paired = false, registers = true))
    }

    @Test
    fun bothMethodsShowTheirSignIn() {
        val viaDevice = device.screen(television = false, zone = utc)
        assertEquals("Waiting for sign-in", viaDevice.status)
        assertEquals(
            "Sign in to register this Worker.\nOpen this address in a browser on any device and enter the code:\n\nhttps://idp.example/device",
            viaDevice.text,
        )
        assertEquals("WDJB-MJHT", viaDevice.code)
        assertEquals("Waiting for sign-in (the code is valid until 10:09 AM)...", viaDevice.after)
        // The browser opens the address with the code in it when the provider sent one.
        assertEquals("https://idp.example/device?user_code=WDJB-MJHT", viaDevice.open)
        assertFalse(viaDevice.qr)
        assertEquals("https://idp.example/device", device.copy(addressComplete = "").screen(false, utc).open)

        val viaPage = page.screen(television = false, zone = utc)
        assertEquals("Sign in to register this Worker.\nOpen this address in a browser on any device:\n\nhttps://hub.example/register/8f3k2m",
            viaPage.text)
        assertEquals("", viaPage.code)
        assertEquals("Waiting for sign-in...", viaPage.after)
        assertEquals("https://hub.example/register/8f3k2m", viaPage.open)

        // The Hub changed the request to its page: said in one line while the page sign-in waits.
        val changed = page.follow(device)
        assertTrue(changed.screen(false, utc).text.startsWith(
            "The sign-in at the identity provider's device page is not available for this request; sign in on a Hub page instead.\n\n"))
        assertTrue(page.follow(changed).changedToPage)
        assertFalse(page.follow(null).changedToPage)
        assertFalse(page.follow(page).changedToPage)
        assertFalse(waiting.follow(changed).changedToPage)
        // Only an http or https address goes to the browser.
        assertEquals("", page.copy(address = "intent://hub.example/register/8f3k2m").screen(false, utc).open)
    }

    @Test
    fun theBrowserOpensOnceAndTheAppReturnsToTheWaitingScreen() {
        val handOff = SignInHandOff()
        val open = device.screen(false, utc).open
        assertTrue(handOff.take(open))
        // Back from the browser: the same sign-in is on the screen and the browser does not open again.
        assertFalse(handOff.take(device.screen(false, utc).open))
        assertEquals("WDJB-MJHT", device.screen(false, utc).code)
        // After the sign-in the screen shows the account and the confirmation code; nothing opens.
        assertEquals("", waiting.screen(false, utc).open)
        assertFalse(handOff.take(waiting.screen(false, utc).open))
        // A new sign-in address (the change to the Hub page) opens once more.
        assertTrue(handOff.take(page.follow(device).screen(false, utc).open))
        assertFalse(handOff.take(page.screen(false, utc).open))
    }

    @Test
    fun theTelevisionShowsTheAddressTheCodeAndTheQrCode() {
        val tv = device.screen(television = true, zone = utc)
        assertEquals(
            "Sign in to register this Worker.\nScan the QR code with a phone, or open this address in a browser on any device and enter " +
                "the code:\n\nhttps://idp.example/device",
            tv.text,
        )
        assertEquals("WDJB-MJHT", tv.code)
        assertTrue(tv.qr)
        // No browser on a television: the person signs in on a phone.
        assertEquals("", tv.open)
        assertEquals(device.addressComplete, device.signInAddress)

        val tvPage = page.screen(television = true, zone = utc)
        assertTrue(tvPage.text.endsWith("open this address in a browser on any device:\n\nhttps://hub.example/register/8f3k2m"))
        assertEquals("", tvPage.code)
        assertTrue(tvPage.qr)
        assertEquals("", tvPage.open)
        // Without a QR matrix there is nothing to draw.
        assertFalse(device.copy(qr = emptyList()).screen(true, utc).qr)
    }

    @Test
    fun theAccountAndTheConfirmationCodeAreShown() {
        val screen = waiting.screen(television = false, zone = utc)
        assertEquals("Awaiting Hub approval", screen.status)
        assertEquals("Signed in as alice@example.com.\nOwner: decided by the Hub at approval (usually the Hub user of " +
            "alice@example.com).\nConfirmation code:", screen.text)
        assertEquals("482-107", screen.code)
        assertEquals(
            "Waiting for approval. A Hub admin approves it under \"Registration requests\".\n" +
                "With a Hub account of your own you can approve it at https://hub.example/register/8f3k2m\n" +
                "(you will be asked for the confirmation code above).",
            screen.after,
        )
        assertFalse(screen.qr)
        assertEquals(screen, waiting.screen(television = true, zone = utc))
        assertTrue(waiting.waiting)
        // The status line of the app shows the registration of the running Worker.
        val running = WorkerStatusLine.Input(wanted = true, workerAlive = true, reportAvailable = true, state = "connecting")
        assertEquals("Awaiting Hub approval", WorkerStatusLine.of(running.copy(registration = waiting.status)))
        assertEquals("Waiting for sign-in", WorkerStatusLine.of(running.copy(registration = device.status)))
        assertEquals("Paused", WorkerStatusLine.of(running.copy(registration = device.status, paused = true)))
    }

    // D7: the provider, the request's own deadline (not the sign-in code's) and an honest owner line.
    @Test
    fun theProviderAndTheRequestDeadlineAreShown() {
        val withMeta = waiting.copy(providerName = "Example ID", requestExpiresAt = "2026-12-22T10:00:00Z")
        val screen = withMeta.screen(television = false, zone = utc)
        assertTrue(screen.text.startsWith("Signed in with Example ID as alice@example.com.\n"))
        assertTrue(screen.text.contains("Owner: decided by the Hub at approval"))
        assertTrue(screen.after.endsWith("\nThe request expires Dec 22, 10:00 AM unless it is approved."))
        // Without the metadata (an older Hub) nothing is invented.
        assertFalse(waiting.screen(television = false, zone = utc).after.contains("expires"))
    }

    @Test
    fun theProviderChoiceAndARefusedSignIn() {
        val choice = Registration(
            state = Registration.AWAITING_LOGIN, providers = listOf(Provider("corp", "Company login"), Provider("lab", "Lab Keycloak")),
            refused = "domain_not_allowed",
        )
        val screen = choice.screen(television = true, zone = utc)
        assertTrue(screen.choose)
        assertEquals("Choose an identity provider", screen.status)
        assertEquals(
            "The sign-in was refused: the e-mail address of the account is not in a domain that may register Workers on this Hub.\n\n" +
                "This Hub offers several identity providers. Choose the one to sign in with: Company login, Lab Keycloak.",
            screen.text,
        )
        assertEquals("", choice.signInAddress)
        assertEquals("", screen.open)
        assertFalse(device.screen(false, utc).choose)
        assertEquals("the identity provider does not confirm the e-mail address of the account",
            Registration.refusalText("email_not_verified"))
        assertEquals("the sign-in was refused at the identity provider", Registration.refusalText("access_denied"))
        assertEquals("the account has too many registration requests that wait for approval",
            Registration.refusalText("too_many_open_requests"))
    }

    @Test
    fun resumeAfterAnAppRestart() {
        // A restarted app starts the Worker, which continues its request from the resume record: until the Hub
        // answers it knows the state (and the confirmation code), and the screen waits with it.
        val restarted = Registration(state = Registration.AWAITING_LOGIN)
        assertEquals("Waiting for the Hub to show the sign-in...", restarted.screen(false, utc).text)
        assertEquals("", restarted.screen(false, utc).open)
        val approval = Registration(state = Registration.AWAITING_APPROVAL, confirmationCode = "482-107")
        assertEquals("Confirmation code:", approval.screen(false, utc).text)
        assertEquals("482-107", approval.screen(false, utc).code)
        // The new app opens the browser once on the sign-in the Worker shows again.
        val handOff = SignInHandOff()
        assertTrue(handOff.take(device.follow(restarted).screen(false, utc).open))
        assertFalse(handOff.take(device.screen(false, utc).open))
        // The validity is a time of day of the device; without it the screen only waits.
        assertEquals("Waiting for sign-in (the code is valid until 11:09 AM)...", device.screen(false, ZoneOffset.ofHours(1)).after)
        assertEquals("Waiting for sign-in...", device.copy(signInExpiresAt = "").screen(false, utc).after)
    }

    @Test
    fun aPreRegistrationCodeLeadsToTheWaitingScreen() {
        // The code goes to the Worker on stdin as every invitation code; the Hub answers with a request that waits.
        val (args, input) = NativeWorker.provisioning("https://hub.example", "MN-7K3Q-9FXT", "all", true)
        assertEquals(listOf("--server", "https://hub.example", "--code", "-"), args.takeLast(4))
        assertEquals("MN-7K3Q-9FXT", input)
        // The command completes unpaired, and the app goes on to the waiting screen once the Worker registers.
        assertTrue(NativeWorker.provisioned("MN-7K3Q-9FXT", completed = true, configured = true, paired = false, registers = true))
        assertFalse(NativeWorker.provisioned("MN-7K3Q-9FXT", completed = true, configured = true, paired = false, registers = false))
        assertFalse(NativeWorker.provisioned("MN-7K3Q-9FXT", completed = false, configured = true, paired = false, registers = true))
        assertTrue(NativeWorker.provisioned("MN-7K3Q-9FXT", completed = false, configured = true, paired = true, registers = false))
        val preRegistered = Registration(state = Registration.AWAITING_APPROVAL, account = "alice@example.com", confirmationCode = "482-107")
        assertEquals("Signed in as alice@example.com.\nOwner: decided by the Hub at approval (usually the Hub user of " +
            "alice@example.com).\nConfirmation code:", preRegistered.screen(false, utc).text)
        assertEquals("482-107", preRegistered.screen(false, utc).code)
    }

    @Test
    fun anEndedRegistrationSaysWhy() {
        val rejected = Registration(state = Registration.REJECTED, error = "the registration request was rejected")
        assertEquals("Registration rejected", rejected.status)
        assertEquals("The registration ended (rejected on the Hub).\nthe registration request was rejected\n" + Registration.RECOVERY,
            rejected.screen(false, utc).text)
        assertFalse(rejected.waiting)
        assertEquals("Registration expired", Registration(state = Registration.EXPIRED).status)
        assertEquals("The registration ended (expired on the Hub).\n" + Registration.RECOVERY, Registration(state = Registration.EXPIRED).screen(true, utc).text)
        // AND-30: the recovery names the typed code, which needs no camera.
        assertTrue(Registration.RECOVERY.contains("invitation code (no camera needed)"))
        assertTrue(Registration(state = Registration.STOPPED).screen(false, utc).text.endsWith(Registration.RECOVERY))
        assertEquals("Registration stopped", Registration(state = Registration.STOPPED).status)
    }
}
