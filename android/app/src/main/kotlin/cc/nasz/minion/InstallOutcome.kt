package cc.nasz.minion

/**
 * The one mapping of a PackageInstaller result onto an outcome (AND-03,
 * shared with the app install jobs, AND-05). It keeps apart what Android
 * really reports: installed, an explicit decline in Android's confirmation,
 * a cancellation Minion asked for, an abort whose cause Android does not
 * name, a block by Android or a verifier (with the blocking package when
 * Android names it), an incompatible APK, and the other failures. A human
 * refusal is never inferred from elapsed time or from a bare abort.
 */
internal object InstallOutcome {
    // PackageInstaller status codes (the public constants).
    const val PENDING_USER_ACTION = -1
    const val SUCCESS = 0
    const val FAILURE = 1
    const val FAILURE_BLOCKED = 2
    const val FAILURE_ABORTED = 3
    const val FAILURE_INVALID = 4
    const val FAILURE_CONFLICT = 5
    const val FAILURE_STORAGE = 6
    const val FAILURE_INCOMPATIBLE = 7
    const val FAILURE_TIMEOUT = 8

    const val INSTALLED = "installed"
    const val DECLINED = "declined"
    const val CANCELLED = "cancelled"
    const val ABORTED = "aborted_unknown"
    const val OS_BLOCKED = "os_blocked"
    const val INCOMPATIBLE = "incompatible"
    const val FAILED = "failed"

    /** [kind] is one of the outcome names above, [code] the stable reason code, [reason] one line. */
    data class Result(val kind: String, val code: String, val reason: String)

    fun permissionDenied(status: Int?, message: String): Boolean = status == FAILURE_ABORTED &&
        message.trim().let { it.equals("INSTALL_FAILED_ABORTED: Permission denied", ignoreCase = true) ||
            it.equals("Permission denied", ignoreCase = true) }

    /**
     * [cancelRequested]: Minion abandoned the session itself (a local or Hub
     * cancellation, a withdrawal). [other] is EXTRA_OTHER_PACKAGE_NAME.
     */
    fun of(status: Int, message: String, other: String, cancelRequested: Boolean): Result {
        val detail = message.replace('\n', ' ').take(200)
        val suffix = if (detail.isBlank()) "" else ": $detail"
        return when (status) {
            SUCCESS -> Result(INSTALLED, "installed", "")
            FAILURE_ABORTED -> when {
                cancelRequested -> Result(CANCELLED, "cancelled", "cancelled before Android finished it")
                // AOSP reports the decline in its confirmation as "User rejected permissions".
                detail.contains("user rejected", ignoreCase = true) || detail.contains("user declined", ignoreCase = true) ->
                    Result(DECLINED, "declined_on_device", "declined in Android's confirmation on this device")
                else -> Result(ABORTED, "aborted_unknown", "Android aborted the install without naming a cause$suffix")
            }
            FAILURE_BLOCKED -> Result(OS_BLOCKED, "os_blocked",
                "blocked by Android, a verifier or a device policy" + (if (other.isBlank()) "" else " ($other)") + suffix)
            FAILURE_INCOMPATIBLE -> Result(INCOMPATIBLE, "incompatible", "incompatible with this device$suffix")
            FAILURE_CONFLICT -> Result(FAILED, "android_conflict",
                "conflicts with the installed app (signer or version)" + (if (other.isBlank()) "" else " ($other)") + suffix)
            FAILURE_INVALID -> Result(FAILED, "android_invalid", "the APK is invalid$suffix")
            FAILURE_STORAGE -> Result(FAILED, "android_storage", "not enough storage$suffix")
            FAILURE_TIMEOUT -> Result(FAILED, "android_timeout", "Android's install timed out$suffix")
            else -> Result(FAILED, "android_status_$status", "install failed (status $status)$suffix")
        }
    }
}
