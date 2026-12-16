package cc.nasz.minion

import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * The self-registration of epic E2 as the embedded Worker reports it on its local socket (the member registration
 * of worker_status): the identity providers to choose from, the sign-in (the provider's device page with a sign-in
 * code, or a Hub page), then the account, the confirmation code and the state. The app starts it with
 * `worker up --register` ("Sign in to a Hub"), or with an invitation code that belongs to a pre-registration, and
 * reads everything else from the socket. It holds no secret: the sign-in code is valid only together with a sign-in
 * of the person at the identity provider.
 *
 * Pure Kotlin, so that what the screen shows is unit tested without Android; NativeWorker reads it from the socket.
 */
internal data class Registration(
    /** awaiting_login or awaiting_approval while it waits, then rejected, expired or stopped. */
    val state: String,
    /** The identity providers to choose from (awaiting_login, when the Hub offers several). */
    val providers: List<Provider> = emptyList(),
    /** device or page. */
    val method: String = "",
    /** The address to open: the provider's device page or the Hub page. */
    val address: String = "",
    /** The provider's address with the sign-in code in it, when it sent one. */
    val addressComplete: String = "",
    val signInCode: String = "",
    /** When the sign-in code expires (RFC 3339), "" when not known. */
    val signInExpiresAt: String = "",
    /** The QR code of the sign-in address: rows of modules, true is dark, without the quiet zone. */
    val qr: List<List<Boolean>> = emptyList(),
    /** The account that signed in (awaiting_approval). */
    val account: String = "",
    val confirmationCode: String = "",
    /** The registration page of the request, where a Hub user approves their own request. */
    val approveUrl: String = "",
    /** Why the last sign-in was refused while the request waits for another one. */
    val refused: String = "",
    /** Why the registration stopped. */
    val error: String = "",
    /** The identity provider of the sign-in, "" when the Hub did not say (D7). */
    val providerName: String = "",
    /** When the request ends unless approved (RFC 3339), "" when not known; distinct from [signInExpiresAt]. */
    val requestExpiresAt: String = "",
    /** The Hub changed this request from the device sign-in to the Hub page (kept by [follow]). */
    val changedToPage: Boolean = false,
) {
    data class Provider(val id: String, val name: String)

    /** What the screen shows of a registration. */
    data class Screen(
        /** The status line. */
        val status: String,
        /** What to do, with the address to open. */
        val text: String,
        /** The sign-in code or the confirmation code, in large type; "" for none. */
        val code: String = "",
        /** The line under the code: what the Worker waits for. */
        val after: String = "",
        /** Show the QR code of the sign-in address (a television). */
        val qr: Boolean = false,
        /** The address the app opens in the browser (a phone or tablet); "" for none. */
        val open: String = "",
        /** The person chooses an identity provider. */
        val choose: Boolean = false,
    )

    /** Whether the registration waits for a sign-in or an approval. */
    val waiting: Boolean get() = state == AWAITING_LOGIN || state == AWAITING_APPROVAL

    /** The address of the sign-in to open and to put in the QR code; "" when no sign-in is shown. */
    val signInAddress: String
        get() = if (state == AWAITING_LOGIN && providers.isEmpty() && method.isNotEmpty()) addressComplete.ifBlank { address } else ""

    /** The status line of the app while the running Worker reports this registration. */
    val status: String
        get() = when (state) {
            AWAITING_LOGIN -> if (providers.isNotEmpty()) "Choose an identity provider" else "Waiting for sign-in"
            AWAITING_APPROVAL -> "Awaiting Hub approval"
            REJECTED -> "Registration rejected"
            EXPIRED -> "Registration expired"
            else -> "Registration stopped"
        }

    /**
     * This registration as the next one after [previous]: a request that the Hub changed from the device sign-in
     * to the Hub page says so while it waits for that sign-in, as the command line does.
     */
    fun follow(previous: Registration?): Registration {
        val changed = state == AWAITING_LOGIN && method == PAGE && previous != null && previous.state == AWAITING_LOGIN &&
            (previous.method == DEVICE || previous.changedToPage)
        return if (changed == changedToPage) this else copy(changedToPage = changed)
    }

    /**
     * What the screen shows: on a phone or tablet the app opens the sign-in address in the browser and shows the
     * sign-in code; on a television (no browser to sign in with) it shows the address, the sign-in code and the QR
     * code in large type, to be scanned with a phone. Then the account, the confirmation code and the state. The
     * screen stays, so the validity of the sign-in code is a time of day in [zone].
     */
    fun screen(television: Boolean, zone: ZoneId): Screen {
        val refusal = if (refused.isBlank()) "" else "The sign-in was refused: ${refusalText(refused)}.\n\n"
        return when (state) {
            AWAITING_LOGIN -> when {
                providers.isNotEmpty() -> Screen(
                    status, refusal + "This Hub offers several identity providers. Choose the one to sign in with: " +
                        providers.joinToString(", ") { it.name } + ".",
                    choose = true,
                )
                // A Worker that continues its request after a restart knows only the state until the Hub answers.
                method.isEmpty() -> Screen(status, refusal + "Waiting for the Hub to show the sign-in...")
                else -> {
                    val open = signInAddress.takeIf(::browsable).orEmpty()
                    val how = if (television) "Scan the QR code with a phone, or open this address in a browser on any device"
                        else "Open this address in a browser on any device"
                    val change = if (changedToPage) "The sign-in at the identity provider's device page is not available for " +
                        "this request; sign in on a Hub page instead.\n\n" else ""
                    val device = method == DEVICE
                    val valid = if (device) validUntil(zone) else ""
                    Screen(
                        status,
                        refusal + change + "Sign in" + (if (providerName.isBlank()) "" else " with $providerName") + " to register this Worker.\n" + how + (if (device) " and enter the code:" else ":") +
                            "\n\n" + address,
                        code = if (device) signInCode else "",
                        after = if (valid.isEmpty()) "Waiting for sign-in..." else "Waiting for sign-in (the code is valid until $valid)...",
                        qr = television && qr.isNotEmpty(),
                        open = if (television) "" else open,
                    )
                }
            }
            AWAITING_APPROVAL -> Screen(
                status,
                approvalLines(zone) + "Confirmation code:",
                code = confirmationCode,
                after = "Waiting for approval. A Hub admin approves it under \"Registration requests\"." +
                    (if (approveUrl.isBlank()) "" else "\nWith a Hub account of your own you can approve it at $approveUrl\n" +
                        "(you will be asked for the confirmation code above).") +
                    requestDeadline(zone).let { if (it.isEmpty()) "" else "\nThe request expires $it unless it is approved." },
            )
            // AND-30: an ended request says how to recover; joining again is offered on the same screen.
            else -> Screen(status, "The registration ended (${stateText(state)})." + (if (error.isBlank()) "" else "\n$error") +
                "\n" + RECOVERY)
        }
    }

    // D7: who signed in, with which provider, and an honest owner line: the Hub decides the owner at approval, and an
    // administrator may assign the device to another user than the account that signed in.
    private fun approvalLines(zone: ZoneId): String {
        if (account.isBlank()) return ""
        val via = if (providerName.isBlank()) "" else " with $providerName"
        return "Signed in$via as $account.\nOwner: decided by the Hub at approval (usually the Hub user of $account).\n"
    }

    /** When the request expires, as a date and time; "" when it is not known. */
    private fun requestDeadline(zone: ZoneId): String {
        val expires = runCatching { Instant.parse(requestExpiresAt) }.getOrNull() ?: return ""
        return DateTimeFormatter.ofPattern("MMM d, h:mm a", Locale.US).withZone(zone).format(expires)
    }

    /** Until when the sign-in code is valid, as a time of day; "" when it is not known. */
    private fun validUntil(zone: ZoneId): String {
        val expires = runCatching { Instant.parse(signInExpiresAt) }.getOrNull() ?: return ""
        return DateTimeFormatter.ofPattern("h:mm a", Locale.US).withZone(zone).format(expires)
    }

    companion object {
        const val AWAITING_LOGIN = "awaiting_login"
        const val AWAITING_APPROVAL = "awaiting_approval"
        const val REJECTED = "rejected"
        const val EXPIRED = "expired"
        const val STOPPED = "stopped"
        const val DEVICE = "device"
        const val PAGE = "page"
        const val RECOVERY = "Join again below: Sign in to a Hub, Use an invitation code (no camera needed) or Scan QR code."

        /** Only an http or https address goes to the browser. */
        fun browsable(address: String): Boolean =
            address.startsWith("https://", ignoreCase = true) || address.startsWith("http://", ignoreCase = true)

        // The wording of the command line (agent.RegistrationStateText, agent.RegistrationRefusalText).
        fun stateText(state: String): String = when (state) {
            AWAITING_LOGIN -> "waiting for the sign-in"
            AWAITING_APPROVAL -> "waiting for approval on the Hub"
            REJECTED -> "rejected on the Hub"
            EXPIRED -> "expired on the Hub"
            STOPPED -> "stopped"
            else -> state
        }

        fun refusalText(reason: String): String = when (reason) {
            "domain_not_allowed" -> "the e-mail address of the account is not in a domain that may register Workers on this Hub"
            "email_not_verified" -> "the identity provider does not confirm the e-mail address of the account"
            "access_denied" -> "the sign-in was refused at the identity provider"
            "too_many_open_requests" -> "the account has too many registration requests that wait for approval"
            else -> reason
        }
    }
}

/**
 * The hand-off to the browser on a phone or tablet: the app opens each sign-in address once. Back from the browser
 * the app shows the waiting screen and does not open it again; a new address (another sign-in code, or the change to
 * the Hub page) opens once more. The service keeps it, so a new screen (a rotation) does not open it again either.
 */
internal class SignInHandOff {
    private var opened = ""

    /** Whether the app opens [address] now; records it when so. */
    @Synchronized
    fun take(address: String): Boolean {
        if (address.isBlank() || address == opened) return false
        opened = address
        return true
    }
}
