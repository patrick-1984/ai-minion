package cc.nasz.minion

/**
 * Exit evidence of the app and its native children (AND-08), kept small and
 * free of secrets, paths and terminal content. Pure Kotlin, unit tested.
 */
internal object ExitEvidence {
    /** The most characters of a stderr summary. */
    const val SUMMARY_CHARS = 300
    /** How many of the last non-empty lines a summary keeps. */
    const val SUMMARY_LINES = 3

    private val url = Regex("""\b[a-zA-Z][a-zA-Z0-9+.-]*://\S+""")
    private val email = Regex("""\b[\w.+-]+@[\w-]+(\.[\w-]+)+\b""")
    private val path = Regex("""(?<![\w.])/(?:[^\s:"'=,;)\]]+/?)+""")
    private val ipv4 = Regex("""\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b""")
    private val secretPair = Regex("""(?i)\b(token|secret|password|passwd|key|code|cookie|auth|authorization|bearer)(["']?\s*[=:]\s*|\s+)\S+""")
    private val longToken = Regex("""[A-Za-z0-9_+/=-]{24,}""")
    private val control = Regex("""[\u0000-\u0008\u000B-\u001F\u007F]""")

    /** Redacts one piece of text: URLs, e-mail addresses, paths, addresses, secrets and long tokens. */
    fun redact(text: String): String {
        var s = control.replace(text, " ")
        s = url.replace(s, "<url>")
        s = email.replace(s, "<email>")
        s = secretPair.replace(s) { "${it.groupValues[1]}=<redacted>" }
        s = path.replace(s, "<path>")
        s = ipv4.replace(s, "<address>")
        s = longToken.replace(s, "<redacted>")
        return s.trim()
    }

    /** A bounded, redacted summary of a child's stderr tail: its last few non-empty lines. */
    fun stderrSummary(tail: String): String {
        val lines = tail.lines().map { it.trim() }.filter { it.isNotEmpty() }.takeLast(SUMMARY_LINES)
        val joined = lines.joinToString(" | ") { redact(it) }
        return if (joined.length <= SUMMARY_CHARS) joined else "..." + joined.takeLast(SUMMARY_CHARS - 3)
    }

    /** The name of an ApplicationExitInfo reason code (API 30+); "reason_N" for a later one. */
    fun reasonName(reason: Int): String = when (reason) {
        0 -> "unknown"
        1 -> "exit_self"
        2 -> "signaled"
        3 -> "low_memory"
        4 -> "crash"
        5 -> "crash_native"
        6 -> "anr"
        7 -> "initialization_failure"
        8 -> "permission_change"
        9 -> "excessive_resource_usage"
        10 -> "user_requested"
        11 -> "user_stopped"
        12 -> "dependency_died"
        13 -> "other"
        14 -> "freezer"
        15 -> "package_state_change"
        16 -> "package_updated"
        else -> "reason_$reason"
    }

    /** Whether an exit reason is an explicit force-stop by a person (Settings or the task manager). */
    fun forceStop(reason: Int): Boolean = reason == 10 || reason == 11
}

/**
 * The last bytes a child wrote to stderr, kept in memory only (never a file
 * that grows): a drain thread appends, the service reads it when the child ends.
 */
internal class StderrTail(private val capacity: Int = 8 * 1024) {
    private val buffer = ByteArray(capacity)
    private var size = 0
    private var start = 0

    @Synchronized
    fun append(bytes: ByteArray, count: Int) {
        for (i in 0 until count) {
            val at = (start + size) % capacity
            buffer[at] = bytes[i]
            if (size < capacity) size++ else start = (start + 1) % capacity
        }
    }

    @Synchronized
    fun text(): String {
        val out = ByteArray(size)
        for (i in 0 until size) out[i] = buffer[(start + i) % capacity]
        return String(out, Charsets.UTF_8)
    }
}
