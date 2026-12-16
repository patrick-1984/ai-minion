package cc.nasz.minion

/**
 * What the main screen says about file transfer (AND-22): the actual Send
 * and Receive state of this device and the layer that restricts it, instead
 * of one tick that collapsed the directional modes. A normal enrollment
 * sends and receives; an explicit restriction saved on the device is kept
 * and shown. The Hub can narrow it further with its own policy, which this
 * device does not see.
 */
object FileTransferStatus {
    /** The mode value the app shows for a settings file it cannot read. */
    const val UNREADABLE = "unreadable"

    /** One choice of the Change file transfer dialog: label and saved value. */
    data class Choice(val label: String, val mode: String)

    val CHOICES = listOf(
        Choice("Send and receive", NativeWorker.FILE_TRANSFER_ON),
        Choice("Send only", NativeWorker.FILE_TRANSFER_SEND_ONLY),
        Choice("Receive only", NativeWorker.FILE_TRANSFER_RECEIVE_ONLY),
        Choice("Off", NativeWorker.FILE_TRANSFER_OFF),
    )

    /** Whether files may leave ([send]) or arrive ([receive]) under [mode]; "" is the default (both). */
    fun send(mode: String): Boolean = mode == "" || mode == NativeWorker.FILE_TRANSFER_ON || mode == NativeWorker.FILE_TRANSFER_SEND_ONLY
    fun receive(mode: String): Boolean = mode == "" || mode == NativeWorker.FILE_TRANSFER_ON || mode == NativeWorker.FILE_TRANSFER_RECEIVE_ONLY

    /** The index of [mode] in [CHOICES]; an unreadable or unknown value selects none (-1). */
    fun choiceIndex(mode: String): Int = CHOICES.indexOfFirst { it.mode == (mode.ifEmpty { NativeWorker.FILE_TRANSFER_ON }) }

    // The values of the Hub's side of one direction (hub-policy.json files_send / files_receive, gate finding 24).
    const val HUB_ALLOWED = "allowed"
    const val HUB_ADMINS_ONLY = "admins_only"
    const val HUB_OFF = "hub_off"
    const val HUB_WORKER_OFF = "worker_off"

    /**
     * The status lines: the effective Send and Receive (this device's setting and the Hub's side together), then
     * the layer that restricts each direction. [unavailable] is why this device cannot transfer files at all (the
     * Worker's own check), "" when it can. [hubSend] and [hubReceive] are the Hub's side as the Hub stated it; ""
     * when the Hub did not say (an older Hub), and then only the device's side is known.
     */
    fun lines(mode: String, unavailable: String, hubSend: String = "", hubReceive: String = ""): List<String> {
        if (unavailable.isNotBlank()) {
            return listOf("Send: off  Receive: off", "This device cannot transfer files ($unavailable).")
        }
        val send = effective(send(mode), hubSend)
        val receive = effective(receive(mode), hubReceive)
        val out = mutableListOf("Send: $send  Receive: $receive")
        when (mode) {
            UNREADABLE -> out.add("Off because this device's settings file cannot be read; choose a setting to repair it.")
            NativeWorker.FILE_TRANSFER_SEND_ONLY -> out.add("Receive is off by this device's setting (send only).")
            NativeWorker.FILE_TRANSFER_RECEIVE_ONLY -> out.add("Send is off by this device's setting (receive only).")
            NativeWorker.FILE_TRANSFER_OFF -> out.add("Off by this device's setting.")
        }
        hubLine("Send", send(mode), hubSend)?.let(out::add)
        hubLine("Receive", receive(mode), hubReceive)?.let(out::add)
        if (hubSend.isEmpty() || hubReceive.isEmpty()) out.add("The Hub's file transfer policy can narrow this further.")
        return out
    }

    // The effective state of one direction: off when this device refuses it, else what the Hub allows.
    private fun effective(local: Boolean, hub: String): String = when {
        !local -> "off"
        hub == HUB_OFF || hub == HUB_WORKER_OFF -> "off"
        hub == HUB_ADMINS_ONLY -> "administrators only"
        else -> "on"
    }

    // Why the Hub restricts a direction this device allows; null when it does not.
    private fun hubLine(direction: String, local: Boolean, hub: String): String? = if (!local) null else when (hub) {
        HUB_OFF -> "$direction is off by the Hub's file transfer policy."
        HUB_WORKER_OFF -> "$direction is off by the Hub's file transfer setting for this device."
        HUB_ADMINS_ONLY -> "$direction is allowed for Hub administrators only (the Hub's file transfer policy)."
        else -> null
    }

    private fun onOff(value: Boolean) = if (value) "on" else "off"
}
