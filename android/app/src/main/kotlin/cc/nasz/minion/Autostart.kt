package cc.nasz.minion

/**
 * Whether the Worker starts by itself (A122, A124), kept apart from whether it
 * runs now. Pure Kotlin, so the rules are unit tested without Android.
 *
 * - Enabled (the default): the Worker starts after a device restart, after an
 *   app install or update, and when the app opens, unless Stop was pressed
 *   since the last restart or update.
 * - Disabled: nothing starts it by itself. A running Worker keeps running
 *   (also across an app update, which only interrupts it), but after the next
 *   device restart it stays stopped until Enable or Start Worker.
 * - Stop stops it now and leaves Enabled as it was.
 */
internal object Autostart {
    /** Saved choice; the historic key of "Start Minion automatically when this device turns on". */
    const val ENABLED = "boot"
    /** The Worker should run (saved by the service on start, cleared on stop). */
    const val WANTED = "wanted"
    /** Stop was pressed since the last device restart or app update. */
    const val STOPPED_BY_USER = "stopped_by_user"

    /** Where the last stop came from (AND-27): app, notification, system, startup_failed or force_stop. */
    const val LAST_STOP_SOURCE = "last_stop_source"
    /** A start Android refused (AND-28): when, why, and the retry attempt. */
    const val STARTUP_REJECTED_AT = "startup_rejected_at"
    const val STARTUP_REJECTED_REASON = "startup_rejected_reason"
    const val STARTUP_RETRY_ATTEMPT = "startup_retry_attempt"

    object StopSource {
        const val APP = "app"
        const val NOTIFICATION = "notification"
        const val SYSTEM = "system"
        const val STARTUP_FAILED = "startup_failed"
        const val FORCE_STOP = "force_stop"
    }

    /** RETRY: the bounded retry of a start Android refused (AND-28). */
    enum class Trigger { BOOT, PACKAGE_REPLACED, APP_OPENED, RETRY }

    /**
     * A missing choice means the person never chose: Enabled. This is the
     * default of fresh installs and the migration of earlier installs, whose
     * explicit Yes or No (the A112 question or the checkbox) is kept.
     */
    fun enabled(saved: Boolean?): Boolean = saved ?: true

    /**
     * Whether [trigger] starts the Worker. [running] is the saved intent to run
     * for a restart or an update, and the service's live state when the app opens.
     */
    fun shouldStart(trigger: Trigger, enabled: Boolean, running: Boolean, stoppedByUser: Boolean): Boolean =
        when (trigger) {
            // A new boot: nothing runs yet, and an earlier Stop is over.
            Trigger.BOOT -> enabled
            // The update interrupted a running Worker: it comes back even when Disabled.
            Trigger.PACKAGE_REPLACED -> enabled || running
            Trigger.APP_OPENED -> enabled && !running && !stoppedByUser
            // A refused start comes back at the next permitted moment; a Stop since then wins.
            Trigger.RETRY -> (enabled || running) && !stoppedByUser
        }

    /**
     * The condition of the next start (AND-27), published to the Hub: running,
     * app_open_or_restart (Enabled), after_restart_or_update (Stop pressed) or
     * manual_start (Disabled: a visible exception to automatic start).
     */
    fun nextStart(running: Boolean, enabled: Boolean, stoppedByUser: Boolean): String = when {
        running -> "running"
        !enabled -> "manual_start"
        stoppedByUser -> "after_restart_or_update"
        else -> "app_open_or_restart"
    }

    /** The one-line state below the status, for example "Running · starts automatically". */
    fun stateLine(running: Boolean, enabled: Boolean): String = when {
        running && enabled -> "Running · starts automatically"
        running -> "Running · automatic start is off: it will not start after a restart (Enable turns it on)"
        enabled -> "Stopped · starts automatically after restart"
        else -> "Stopped · automatic start is off (Enable turns it on)"
    }

    /** Text of the Stop button: says that Enabled stays. */
    fun stopLabel(enabled: Boolean): String =
        if (enabled) "Stop Worker now (starts again after a restart or update)" else "Stop Worker now"

    /** Text of the Enable button: Enable also starts a stopped Worker. */
    fun enableLabel(running: Boolean): String =
        if (running) "Enable: start after every restart" else "Enable: start now and after every restart"

    const val DISABLE_LABEL = "Disable: do not start after a restart"
}
