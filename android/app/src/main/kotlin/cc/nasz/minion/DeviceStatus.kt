package cc.nasz.minion

import android.content.Context
import org.json.JSONObject
import java.io.File
import java.time.Instant

/**
 * The Android device status the app hands to the Worker (contract C2):
 * <state>/device/android-status.json, schema 1, every field nullable and an
 * unknown one absent. Several parts of the app own different top-level
 * fields (power, service, pause, dial_override, notifications, install,
 * package, os): each writes only its own through [update], which merges them
 * into the file and replaces it atomically (temporary file, then rename). The
 * Worker watches the file and publishes the changes to the Hub.
 */
internal object DeviceStatus {
    const val FILE = "android-status.json"
    const val SCHEMA = 1

    fun file(context: Context): File = File(File(stateDir(context), "device"), FILE)

    /**
     * Replaces the given top-level fields (a null value removes the field) and
     * sets schema and updated_at. Returns false when the file could not be
     * written; the caller tries again at the next change.
     */
    @Synchronized
    fun update(context: Context, fields: Map<String, Any?>): Boolean = runCatching {
        val target = file(context)
        val dir = target.parentFile!!
        if (!dir.isDirectory) check(dir.mkdirs())
        val current = runCatching { JSONObject(target.readText(Charsets.UTF_8)) }.getOrNull() ?: JSONObject()
        for ((key, value) in fields) {
            if (value == null) current.remove(key) else current.put(key, value)
        }
        current.put("schema", SCHEMA)
        current.put("updated_at", Instant.now().toString())
        val temp = File.createTempFile(".android-status", ".tmp", dir)
        try {
            temp.writeText(current.toString(), Charsets.UTF_8)
            check(temp.renameTo(target))
        } finally {
            temp.delete()
        }
        true
    }.getOrDefault(false)
}

/**
 * The Hub's policy for this device as the Worker last saved it (contract C1):
 * <state>/device/hub-policy.json {"schema":1,"unattended":bool,"updated_at":...}.
 * Absent or unreadable means not unattended.
 */
internal object HubPolicy {
    const val FILE = "hub-policy.json"

    fun unattended(context: Context): Boolean = runCatching {
        val file = File(File(stateDir(context), "device"), FILE)
        if (!file.isFile || file.length() > 64 * 1024) return@runCatching false
        JSONObject(file.readText(Charsets.UTF_8)).optBoolean("unattended", false)
    }.getOrDefault(false)
}
