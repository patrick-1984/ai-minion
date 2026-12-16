package cc.nasz.minion

import android.app.ActivityManager
import android.app.KeyguardManager
import android.content.Context
import android.os.PowerManager
import android.provider.Settings
import java.io.File
import java.time.Instant

/**
 * The app's diagnostics journal (contract C3): lifecycle, power, package,
 * pause, recovery, exit and self-update records appended to <state>/diag/app-events.jsonl,
 * one JSON object per line (ts, boot_id, seq, kind, reason, detail). The
 * Worker reads it for worker_logs. Callers pass only short codes and redacted
 * details: never secrets, paths or terminal content. Bounded by size: the file
 * rotates to app-events.jsonl.1 when it passes [MAX_BYTES].
 */
internal object AppEvents {
    const val MAX_BYTES = 256 * 1024L
    const val FILE = "app-events.jsonl"
    private const val SEQ = "app_events_seq"
    private const val MAX_DETAIL = 400

    // Kinds of record.
    const val LIFECYCLE = "lifecycle"
    const val POWER = "power"
    const val PACKAGE = "package"
    const val PAUSE = "pause"
    const val RECOVERY = "recovery"
    const val EXIT = "exit"
    const val UPDATE = "update"

    private var seq = -1L
    private var bootId: String? = null

    fun file(context: Context): File = File(File(stateDir(context), "diag"), FILE)

    /** Reads only device-state flags. A failed query stays unknown. */
    fun deviceMoment(context: Context): DeviceMoment {
        val power = runCatching { context.getSystemService(PowerManager::class.java) }.getOrNull()
        val keyguard = runCatching { context.getSystemService(KeyguardManager::class.java) }.getOrNull()
        val foreground = runCatching {
            ActivityManager.RunningAppProcessInfo().also { ActivityManager.getMyMemoryState(it) }.importance <=
                ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND
        }.getOrNull()
        return DeviceMoment(
            runCatching { power?.isInteractive }.getOrNull(),
            runCatching { keyguard?.isKeyguardLocked }.getOrNull(),
            runCatching { power?.isDeviceIdleMode }.getOrNull(),
            foreground,
            runCatching { keyguard?.isDeviceLocked }.getOrNull(),
        )
    }

    /** Appends one record; a failure to write never disturbs the caller. */
    @Synchronized
    fun record(context: Context, kind: String, reason: String, detail: String = "") {
        runCatching {
            val prefs = workerPreferences(context)
            if (seq < 0) seq = prefs.getLong(SEQ, 0)
            seq += 1
            prefs.edit().putLong(SEQ, seq).apply()
            val target = file(context)
            val dir = target.parentFile!!
            if (!dir.isDirectory) dir.mkdirs()
            if (target.length() > MAX_BYTES) {
                val old = File(dir, "$FILE.1")
                old.delete()
                target.renameTo(old)
            }
            target.appendText(line(Instant.now().toString(), boot(context), seq, kind, reason, detail) + "\n")
        }
    }

    /** One journal line (pure, unit tested). */
    fun line(ts: String, bootId: String, seq: Long, kind: String, reason: String, detail: String): String =
        "{\"ts\":${quote(ts)},\"boot_id\":${quote(bootId)},\"seq\":$seq,\"kind\":${quote(kind)}," +
            "\"reason\":${quote(reason)},\"detail\":${quote(detail.take(MAX_DETAIL))}}"

    fun quote(value: String): String {
        val out = StringBuilder("\"")
        for (c in value) {
            when {
                c == '"' -> out.append("\\\"")
                c == '\\' -> out.append("\\\\")
                c == '\n' -> out.append("\\n")
                c == '\r' -> out.append("\\r")
                c == '\t' -> out.append("\\t")
                c < ' ' || c == ' ' || c == ' ' -> out.append(String.format("\\u%04x", c.code))
                else -> out.append(c)
            }
        }
        return out.append('"').toString()
    }

    // The kernel's boot id when readable, else the boot count; the same for every record of one boot.
    private fun boot(context: Context): String {
        bootId?.let { return it }
        val id = runCatching { File("/proc/sys/kernel/random/boot_id").readText().trim() }.getOrNull()
            ?.takeIf { it.isNotEmpty() }
            ?: runCatching { "count-" + Settings.Global.getInt(context.contentResolver, Settings.Global.BOOT_COUNT) }.getOrNull()
            ?: "unknown"
        bootId = id
        return id
    }
}

/** The Worker's state directory, as NativeWorker passes it (MINION_STATE_DIR). */
internal fun stateDir(context: Context): File = File(context.noBackupFilesDir, "state")
