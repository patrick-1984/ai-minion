package cc.nasz.minion

/**
 * The connection controls of the main screen (AND-09, AND-27): which of the
 * stable, secondary controls show, from the authoritative pause state the
 * Worker reports. Every control runs one separate idempotent command; nothing
 * is inferred from the text on a button. Pure Kotlin, unit tested.
 */
internal object PauseControls {
    const val NONE = "none"
    const val WORK = "work"
    const val HARD = "hard"

    /** The Worker CLI waits up to the pause settle period (15 s) plus 10 s; the app waits longer, then reconciles. */
    const val HARD_PAUSE_TIMEOUT_SECONDS = 30L
    const val WORKER_SETTLE_SECONDS = 15L
    const val WORKER_CLI_WAIT_SECONDS = WORKER_SETTLE_SECONDS + 10L

    data class Buttons(
        val pauseWork: Boolean = false,
        val resumeWork: Boolean = false,
        val disconnect: Boolean = false,
        val resumeConnection: Boolean = false,
        val stop: Boolean = false,
        /** False while a command runs: every control waits for the result. */
        val enabled: Boolean = true,
    )

    /**
     * [mode] is the Worker's pause_mode (none, work, hard); [unattended] the
     * Hub's Unattended preset, which removes the pause controls from the
     * primary screen (Resume always stays: a paused Worker must be resumable).
     */
    fun buttons(mode: String, wanted: Boolean, busy: Boolean, transition: Boolean, unattended: Boolean): Buttons {
        val running = wanted && !busy
        return Buttons(
            pauseWork = running && mode == NONE && !unattended,
            resumeWork = running && mode == WORK,
            disconnect = running && mode == NONE && !unattended,
            resumeConnection = running && mode == HARD,
            stop = wanted || busy,
            enabled = !transition,
        )
    }

    /**
     * The pause mode the report states: pause_mode from a current Worker,
     * else the legacy paused flag.
     */
    fun mode(pauseMode: String?, legacyPaused: Boolean): String = when (pauseMode) {
        NONE, WORK, HARD -> pauseMode
        else -> if (legacyPaused) HARD else NONE
    }

    /** The line that explains a pause and its one recovery action ("" for none). */
    fun explanation(mode: String, pauseError: String, unattended: Boolean): String = when {
        pauseError.isNotEmpty() -> "The saved pause cannot be read ($pauseError), so the Worker stays paused. " +
            "Resume repairs it."
        mode == HARD -> "Disconnected from the Hub on this device. The Hub cannot resume it: press Resume connection here."
        mode == WORK -> "Work is paused: the Worker stays connected and takes no new work. " +
            (if (unattended) "Resume work here or on the Worker's page in the Hub." else "Resume work here or from the Hub.")
        else -> ""
    }
}
