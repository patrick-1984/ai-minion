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

    /**
     * The status lines: Send and Receive, then the layer that restricts a
     * direction. [unavailable] is why this device cannot transfer files at
     * all (the Worker's own check), "" when it can.
     */
    fun lines(mode: String, unavailable: String): List<String> {
        if (unavailable.isNotBlank()) {
            return listOf("Send: off  Receive: off", "This device cannot transfer files ($unavailable).")
        }
        val out = mutableListOf("Send: ${onOff(send(mode))}  Receive: ${onOff(receive(mode))}")
        when (mode) {
            UNREADABLE -> out.add("Off because this device's settings file cannot be read; choose a setting to repair it.")
            NativeWorker.FILE_TRANSFER_SEND_ONLY -> out.add("Receive is off by this device's setting (send only).")
            NativeWorker.FILE_TRANSFER_RECEIVE_ONLY -> out.add("Send is off by this device's setting (receive only).")
            NativeWorker.FILE_TRANSFER_OFF -> out.add("Off by this device's setting.")
        }
        out.add("The Hub's file transfer policy can narrow this further.")
        return out
    }

    private fun onOff(value: Boolean) = if (value) "on" else "off"
}
