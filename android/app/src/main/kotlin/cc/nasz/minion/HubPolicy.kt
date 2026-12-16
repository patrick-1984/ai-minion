package cc.nasz.minion

import android.content.Context
import java.io.File

/**
 * The Hub's policy for this device (contract C1), kept by the Worker in
 * `<state>/device/hub-policy.json`:
 * `{"schema":1,"unattended":true,"updated_at":"..."}`.
 * An administrator assigns the Unattended preset on the Worker page in the
 * Hub; there is no local toggle. A missing, unreadable or unknown file means
 * not unattended.
 */
object HubPolicy {
    const val RELATIVE_PATH = "device/hub-policy.json"

    private val schema = Regex("\"schema\"\\s*:\\s*1\\s*[,}]")
    private val unattended = Regex("\"unattended\"\\s*:\\s*(true|false)")

    /** Whether [text] (the file's content) says the device is unattended. */
    fun parseUnattended(text: String): Boolean {
        if (!schema.containsMatchIn(text)) return false
        return unattended.find(text)?.groupValues?.get(1) == "true"
    }

    /** Whether the Worker's state directory [stateDir] says unattended. */
    fun isUnattended(stateDir: File): Boolean = try {
        parseUnattended(File(stateDir, RELATIVE_PATH).readText())
    } catch (_: Exception) {
        false
    }

    /** Whether this app's Worker state says unattended (the wake lock and the primary screen read it). */
    fun unattended(context: Context): Boolean = isUnattended(stateDir(context))
}
