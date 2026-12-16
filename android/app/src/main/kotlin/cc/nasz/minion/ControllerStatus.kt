package cc.nasz.minion

import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.bool
import cc.nasz.minion.shared.long
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str

/**
 * The effective state of the optional Minion controller (AND-11: separate states, never a missing bridge
 * read as an owner's choice), from what the app can see: whether the controller package is installed and
 * signed with Minion's release key, whether its service answered, what it reported (device owner, enrolled
 * with a provisioning code, setup finished) and the Hub's answer to its enrollment (enrolled.json). Each state
 * has its reason and the shortest next action. Pure Kotlin.
 */
internal object ControllerStatus {
    const val ABSENT = "absent"
    const val FOREIGN = "unsupported_build"
    const val UNREACHABLE = "unreachable"
    const val UNPROVISIONED = "unprovisioned"
    const val SETUP = "setting_up"
    const val UNENROLLED = "unenrolled"
    const val REVOKED = "revoked"
    const val READY = "ready"

    data class State(
        val state: String, val reason: String = "", val nextAction: String = "", val deviceOwner: Boolean = false,
        /** The optional paired adb path in the controller (D18): in its build, enabled, its status line. */
        val dcAvailable: Boolean = false, val dcEnabled: Boolean = false, val dcLine: String = "",
        /** The enrolled device owner handles Hub-authorized Worker upgrades. */
        val workerUpdate: Boolean = false,
    ) {
        val ready: Boolean get() = state == READY
        /** One line for the Minion screen. */
        fun line(): String = when (state) {
            ABSENT -> ""
            READY -> "Device controller: ready (device owner; installs need nobody at the device)"
            else -> "Device controller: ${state.replace('_', ' ')}" + if (reason.isNotEmpty()) " - $reason" else ""
        }
        fun json(): Map<String, Any?> = linkedMapOf<String, Any?>("state" to state, "reason" to reason,
            "next_action" to nextAction, "device_owner" to deviceOwner).apply {
            if (workerUpdate) put("worker_update", 1)
        }
    }

    /**
     * [installed] the package is there, [signedLikeMinion] with Minion's release key, [status] the controller's
     * TX_STATUS answer (null: no answer), [enrolledFile] the Worker's enrolled.json text (null: none yet).
     */
    fun of(installed: Boolean, signedLikeMinion: Boolean, status: String?, enrolledFile: String?): State {
        val base = ofController(installed, signedLikeMinion, status, enrolledFile)
        val dc = status?.let { runCatching { MiniJson.obj(it) }.getOrNull() }?.obj("device_control") ?: return base
        return base.copy(dcAvailable = dc.bool("available"), dcEnabled = dc.bool("enabled"), dcLine = dc.str("line"))
    }

    private fun ofController(installed: Boolean, signedLikeMinion: Boolean, status: String?, enrolledFile: String?): State {
        if (!installed) return State(ABSENT)
        if (!signedLikeMinion) return State(FOREIGN, "the controller is not signed with Minion's release key", "Remove it")
        val s = status?.let { runCatching { MiniJson.obj(it) }.getOrNull() }
            ?: return State(UNREACHABLE, "the controller did not answer", "Nothing: Minion asks it again")
        val owner = s.bool("device_owner")
        if (!owner) return State(UNPROVISIONED, "the controller is not the device owner yet",
            "Make this device hands-off (Minion: Set up this device)")
        if (!s.bool("enrolled")) return State(UNPROVISIONED, s.str("reason").ifEmpty { "the device is not hands-off yet" },
            "Make this device hands-off (Minion: Set up this device)", true)
        if (!s.bool("setup_done")) return State(SETUP, s.str("reason").ifEmpty { "setup is not finished" }, "Nothing: setup continues by itself", true)
        val e = enrolledFile?.let { runCatching { MiniJson.obj(it) }.getOrNull() }
            ?: return State(UNENROLLED, "the Hub has not confirmed the controller yet", "Nothing: the Worker sends it once connected", true)
        return when (e.str("result")) {
            "enrolled" -> State(READY, deviceOwner = true, workerUpdate = s.long("worker_update") >= 1)
            "refused" -> {
                val code = e.str("code")
                val state = if (code == "controller_already_enrolled" || code == "controller_binding_invalid") REVOKED else UNENROLLED
                State(state, e.str("reason").ifEmpty { "the Hub refused the controller" },
                    "Make this device hands-off again (Minion: Set up this device)", true)
            }
            else -> State(UNENROLLED, "the Hub has not confirmed the controller yet", "Nothing: the Worker sends it once connected", true)
        }
    }
}
