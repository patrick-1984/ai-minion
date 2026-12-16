package cc.nasz.minion

import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import org.json.JSONObject
import java.time.Instant

/**
 * Reads the install facts from Android (AND-18, AND-20, AND-21) and publishes
 * the effective capabilities in the C2 device status: `install`
 * {source_permission, capabilities{new_app, existing_app, self_update}
 * {state, reason, layer, next_action, at}}, `package` {installer,
 * update_owner, target_sdk, version_code}, `notifications` {permission,
 * channel_enabled, pending_action} and `os` {api, build}. Written on service
 * start and whenever a fact changes; an unknown fact is absent.
 */
internal object InstallFactsReader {
    @Volatile private var written = ""
    /** When each capability got its current state (the timestamp of AND-18), by name. */
    private val since = HashMap<String, Pair<String, Long>>()

    fun read(context: Context, policy: UpdatePolicy, selfSigned: Boolean, sourcePermission: Boolean?, incomingTarget: Int?): InstallFacts {
        val pm = context.packageManager
        val name = context.packageName
        val source = runCatching { if (Build.VERSION.SDK_INT >= 30) pm.getInstallSourceInfo(name) else null }.getOrNull()
        val installer = if (Build.VERSION.SDK_INT >= 30) source?.installingPackageName else null
        val owner = if (Build.VERSION.SDK_INT >= 34) source?.updateOwnerPackageName else null
        val updatePermission = if (Build.VERSION.SDK_INT >= 31) {
            runCatching { context.checkSelfPermission("android.permission.UPDATE_PACKAGES_WITHOUT_USER_ACTION") == PackageManager.PERMISSION_GRANTED }
                .getOrNull()
        } else false
        val target = runCatching { context.applicationInfo.targetSdkVersion }.getOrNull()
        return InstallFacts(Build.VERSION.SDK_INT, sourcePermission, updatePermission, selfSigned, policy, installer, owner, name,
            target, incomingTarget)
    }

    /** Minion's own package facts: installer of record from API 30, update owner from 34 (absent when unknown). */
    fun packageJson(f: InstallFacts): JSONObject {
        val json = JSONObject()
        f.installer?.let { json.put("installer", it) }
        f.updateOwner?.let { json.put("update_owner", it) }
        f.targetSdk?.let { json.put("target_sdk", it) }
        return json
    }

    fun eligibilityJson(e: SelfUpdateEligibility): JSONObject {
        val json = JSONObject().put("api", e.api).put("self", e.self).put("reason", e.reason)
        e.silent?.let { json.put("silent", it) }
        e.installer?.let { json.put("installer", it) }
        e.updateOwner?.let { json.put("update_owner", it) }
        e.permission?.let { json.put("permission", it) }
        e.sourcePermission?.let { json.put("source_permission", it) }
        e.incomingTarget?.let { json.put("incoming_target", it) }
        e.installedTarget?.let { json.put("installed_target", it) }
        e.targetFloor?.let { json.put("target_floor", it) }
        return json
    }

    /**
     * Publishes the facts when they changed. [versionCode] is the installed
     * version code; [pending] the actions of the shared handler.
     */
    @Synchronized
    fun publish(
        context: Context, f: InstallFacts, notifications: NotificationFacts, versionCode: Long, pending: List<PendingActionInfo>,
        askMigrated: Boolean = false,
    ) {
        val now = System.currentTimeMillis()
        val caps = JSONObject()
        for ((name, c) in InstallCapabilities.all(f)) {
            val key = c.state + "|" + c.reason
            val at = since[name]?.takeIf { it.first == key }?.second ?: now.also { since[name] = key to now }
            val o = JSONObject().put("state", c.state).put("reason", c.reason).put("layer", c.layer)
                .put("at", Instant.ofEpochMilli(at).toString())
            if (c.nextAction.isNotEmpty()) o.put("next_action", c.nextAction)
            if (c.detail.isNotEmpty()) o.put("detail", c.detail)
            caps.put(name, o)
        }
        val install = JSONObject().put("capabilities", caps).put("backend", f.backend)
        f.sourcePermission?.let { install.put("source_permission", it) }
        // AND-37/38: the app's own update setting (a legacy "ask" makes the Hub's effective policy Manual until an
        // administrator's assignment migrates it) and whether the Hub's Ask migration was applied here.
        install.put("update_policy", f.policy.key).put("ask_migrated", askMigrated)
        install.put("self_update_eligibility", eligibilityJson(InstallCapabilities.eligibility(f)))
        val pkg = packageJson(f).put("version_code", versionCode)
        val notes = JSONObject()
        notifications.permission?.let { notes.put("permission", it) }
        notifications.channelEnabled?.let { notes.put("channel_enabled", it) }
        if (notifications.television) notes.put("television", true)
        val waiting = pending.filter { !it.launched }
        notes.put("pending_action", JSONObject().put("available", pending.isNotEmpty()).put("waiting", waiting.size)
            .put("notified", waiting.count { it.notified }).put("deliverable", notifications.deliverable))
        val os = JSONObject().put("api", f.api).put("build", Build.DISPLAY.orEmpty().take(120))
        val text = install.toString() + pkg + notes + os
        if (text == written) return
        if (DeviceStatus.update(context, mapOf("install" to install, "package" to pkg, "notifications" to notes, "os" to os))) {
            written = text
        }
    }
}
