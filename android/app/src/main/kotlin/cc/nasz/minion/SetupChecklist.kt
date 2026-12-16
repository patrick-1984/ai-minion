package cc.nasz.minion

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import org.json.JSONArray
import org.json.JSONObject

/**
 * "Set up this device" (DESIGN-15 item 6): one list of everything a dedicated device needs, each with its state
 * and one button to the exact system screen. Rows Android reports are verified; rows Android cannot report
 * (HyperOS Autostart and battery saver, the Recents lock) stay unknown until the person marks them done or not on
 * this device. Never a gate: the app works whatever the list says. The Hub shows the same list read-only (the
 * `setup` object of the device status).
 */
internal object SetupChecklist {
    const val INSTALL = "install_unknown_apps"
    const val BATTERY = "battery_unrestricted"
    const val NOTIFICATIONS = "notifications"
    const val AUTOSTART = "autostart"
    const val NO_RESTRICTIONS = "battery_saver_no_restrictions"
    const val RECENTS = "recents_lock"
    const val HANDSOFF = "handsoff"

    const val DONE = "done"
    const val NEEDED = "needed"
    const val UNKNOWN = "unknown"
    const val NOT_AVAILABLE = "not_available"

    /** The rows whose state Android reports (a regression of one of them opens the list again). */
    val VERIFIED = setOf(INSTALL, BATTERY, NOTIFICATIONS, HANDSOFF)

    data class Row(val id: String, val title: String, val state: String, val marked: Boolean = false, val hint: String = "")

    /** The facts the rows rest on; null is unknown. Pure, so the JVM tests cover the rules. */
    data class Facts(
        val installUnknownApps: Boolean?,
        val batteryUnrestricted: Boolean?,
        val notifications: Boolean?,
        val handsOff: Boolean,
        /** The vendor screens exist on this device (HyperOS / MIUI). */
        val autostartScreen: Boolean,
        val noRestrictionsScreen: Boolean,
        val xiaomi: Boolean,
        /** The person's marks by row id: done or not_available. */
        val marks: Map<String, String>,
    )

    private fun verified(v: Boolean?) = when (v) { true -> DONE; false -> NEEDED; null -> UNKNOWN }

    private fun marked(id: String, f: Facts): Row? = f.marks[id]?.takeIf { it == DONE || it == NOT_AVAILABLE }?.let { Row(id, "", it, true) }

    fun rows(f: Facts): List<Row> = buildList {
        add(Row(INSTALL, "Install unknown apps for Minion", verified(f.installUnknownApps)))
        add(Row(BATTERY, "Battery: unrestricted", verified(f.batteryUnrestricted)))
        add(Row(NOTIFICATIONS, "Notifications", verified(f.notifications)))
        if (f.autostartScreen) {
            add(Row(AUTOSTART, "Autostart (HyperOS)", marked(AUTOSTART, f)?.state ?: UNKNOWN, f.marks.containsKey(AUTOSTART)))
        }
        if (f.noRestrictionsScreen) {
            add(Row(NO_RESTRICTIONS, "Battery saver: No restrictions (HyperOS)", marked(NO_RESTRICTIONS, f)?.state ?: UNKNOWN,
                f.marks.containsKey(NO_RESTRICTIONS)))
        }
        if (f.xiaomi) {
            add(Row(RECENTS, "Lock Minion in Recents", marked(RECENTS, f)?.state ?: UNKNOWN, f.marks.containsKey(RECENTS),
                "Open Recents, long-press Minion (or pull its card down) and tap the lock. Not every model has it."))
        }
        add(Row(HANDSOFF, "Make this device hands-off", if (f.handsOff) DONE else NEEDED))
    }

    /** Done (verified or marked) or not on this device. */
    fun complete(r: Row): Boolean = r.state == DONE || r.state == NOT_AVAILABLE

    /** The one main-screen line: "Set up this device: 4 of 7 done". */
    fun summary(rows: List<Row>): String = "Set up this device: ${rows.count(::complete)} of ${rows.size} done"

    /** Verified rows that were done before and are needed now (after an update, a settings change). */
    fun regressed(before: Set<String>, rows: List<Row>): Boolean =
        rows.any { it.id in VERIFIED && it.id in before && it.state == NEEDED }

    fun json(rows: List<Row>): JSONObject = JSONObject().put("rows", JSONArray().apply {
        for (r in rows) put(JSONObject().put("id", r.id).put("title", r.title).put("state", r.state).put("marked", r.marked))
    })

    // ---- Android facts and screens -----------------------------------------------------------------------------

    private const val PREFS = "setup_checklist"

    fun marks(context: Context): Map<String, String> {
        val p = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        return listOf(AUTOSTART, NO_RESTRICTIONS, RECENTS).mapNotNull { id -> p.getString("mark_$id", null)?.let { id to it } }.toMap()
    }

    fun mark(context: Context, id: String, state: String?) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().apply {
            if (state == null) remove("mark_$id") else putString("mark_$id", state)
        }.apply()
    }

    val xiaomi: Boolean get() = Build.MANUFACTURER.lowercase() in setOf("xiaomi", "redmi", "poco")

    fun autostartIntent(): Intent = Intent().setClassName("com.miui.securitycenter", "com.miui.permcenter.autostart.AutoStartManagementActivity")

    fun noRestrictionsIntent(context: Context): Intent = Intent().setClassName("com.miui.powerkeeper", "com.miui.powerkeeper.ui.HiddenAppsConfigActivity")
        .putExtra("package_name", context.packageName).putExtra("package_label", context.getString(R.string.app_name))

    fun appDetails(context: Context): Intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}"))

    private fun resolves(context: Context, intent: Intent): Boolean =
        runCatching { context.packageManager.resolveActivity(intent, PackageManager.MATCH_DEFAULT_ONLY) != null }.getOrDefault(false)

    fun facts(context: Context): Facts {
        val pm = context.getSystemService(PowerManager::class.java)
        return Facts(
            installUnknownApps = runCatching { context.packageManager.canRequestPackageInstalls() }.getOrNull(),
            batteryUnrestricted = runCatching { pm.isIgnoringBatteryOptimizations(context.packageName) }.getOrNull(),
            notifications = PendingActions.notificationFacts(context).permission,
            handsOff = ControllerRelay.get(context).state.ready,
            autostartScreen = xiaomi && resolves(context, autostartIntent()),
            noRestrictionsScreen = xiaomi && resolves(context, noRestrictionsIntent(context)),
            xiaomi = xiaomi,
            marks = marks(context),
        )
    }

    fun rows(context: Context): List<Row> = rows(facts(context))

    // ---- When the list opens by itself ------------------------------------------------------------------------

    /**
     * Whether the main screen opens the list now: once right after the first join, and once after a verified row
     * regressed; never while Android waits for a confirmation. Records what it saw.
     */
    fun shouldOpen(context: Context, joined: Boolean, pendingAction: Boolean, rows: List<Row>): Boolean {
        val p = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val before = p.getStringSet("done", emptySet()).orEmpty()
        val nowDone = rows.filter { it.id in VERIFIED && it.state == DONE }.map { it.id }.toSet()
        val firstJoin = joined && !p.getBoolean("shown_after_join", false)
        val regressed = regressed(before, rows)
        p.edit().putStringSet("done", before.intersect(rows.map { it.id }.toSet()).filter { id -> rows.any { it.id == id && it.state != NEEDED } }.toSet() + nowDone).apply()
        if (pendingAction || (!firstJoin && !regressed)) return false
        if (firstJoin) p.edit().putBoolean("shown_after_join", true).apply()
        return true
    }
}
