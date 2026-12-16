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
    private val migrateAsk = Regex("\"migrate_ask\"\\s*:\\s*(true|false)")
    private val filesSend = Regex("\"files_send\"\\s*:\\s*\"([a-z_]{1,32})\"")
    private val filesReceive = Regex("\"files_receive\"\\s*:\\s*\"([a-z_]{1,32})\"")

    /** The Hub's side of file transfer (gate finding 24): send and receive values, "" when the Hub did not say. */
    data class Files(val send: String = "", val receive: String = "")

    fun parseFiles(text: String): Files {
        if (!schema.containsMatchIn(text)) return Files()
        return Files(filesSend.find(text)?.groupValues?.get(1).orEmpty(), filesReceive.find(text)?.groupValues?.get(1).orEmpty())
    }

    /** The Hub's side of file transfer for this app's Worker. */
    fun files(context: Context): Files = try {
        parseFiles(File(stateDir(context), RELATIVE_PATH).readText())
    } catch (_: Exception) {
        Files()
    }

    /** Whether [text] (the file's content) says the device is unattended. */
    fun parseUnattended(text: String): Boolean {
        if (!schema.containsMatchIn(text)) return false
        return unattended.find(text)?.groupValues?.get(1) == "true"
    }

    /**
     * Whether [text] says the Hub migrated this device's legacy Ask (AND-38):
     * an administrator assigned a Hub policy, the Hub stored Manual, and the
     * app's own policy becomes Automatic once.
     */
    fun parseMigrateAsk(text: String): Boolean {
        if (!schema.containsMatchIn(text)) return false
        return migrateAsk.find(text)?.groupValues?.get(1) == "true"
    }

    /** Whether this app's Worker state carries the Hub's Ask migration. */
    fun migrateAsk(context: Context): Boolean = try {
        parseMigrateAsk(File(stateDir(context), RELATIVE_PATH).readText())
    } catch (_: Exception) {
        false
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
