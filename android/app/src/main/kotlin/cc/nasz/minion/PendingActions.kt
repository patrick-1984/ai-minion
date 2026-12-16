package cc.nasz.minion

import android.annotation.SuppressLint
import android.app.KeyguardManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Handler
import android.os.Looper
import java.security.SecureRandom

/**
 * One OS-supplied confirmation that waits for a person (AND-05 ordinary path,
 * AND-03): the self-update's or an app install job's
 * STATUS_PENDING_USER_ACTION intent. [key] names the attempt and its session
 * ("update:<id>:<session>", "app:<job>:<session>"); [token] is the random
 * value the notification carries back, so the exported launcher never accepts
 * a confirmation (or any intent) from its caller.
 */
internal data class PendingActionInfo(
    val key: String,
    val title: String,
    val token: String,
    val since: Long,
    /** Launched once already (consumed): never launched again. */
    val launched: Boolean = false,
    /** The notification was posted while notifications could reach a person. */
    val notified: Boolean = false,
    /** Why it could not be launched or notified ("" none). */
    val problem: String = "",
)

/** The pure rules of the shared pending-action handler. */
internal object PendingActionRules {
    /** The one action to launch when the Minion screen is resumed: the oldest one not launched yet, only when unlocked. */
    fun onResume(actions: Collection<PendingActionInfo>, unlocked: Boolean): PendingActionInfo? =
        if (!unlocked) null else actions.filter { !it.launched }.minByOrNull { it.since }

    /** The action a notification tap names: only a live action not launched yet, by its exact token. */
    fun byToken(actions: Collection<PendingActionInfo>, token: String?): PendingActionInfo? =
        if (token.isNullOrEmpty()) null else actions.firstOrNull { it.token == token && !it.launched }

    /**
     * What a resume launches: with a notification token only the action it
     * names (a stale or consumed token launches nothing, never another job's
     * confirmation); without one, the oldest action not launched yet.
     */
    fun toLaunch(actions: Collection<PendingActionInfo>, token: String?, unlocked: Boolean): PendingActionInfo? = when {
        !unlocked -> null
        !token.isNullOrEmpty() -> byToken(actions, token)
        else -> onResume(actions, true)
    }

    /** Whether to post (or post again) the notification of [a]: not launched, not delivered yet. */
    fun shouldNotify(a: PendingActionInfo, deliverable: Boolean): Boolean = !a.launched && !a.notified && deliverable

    /** A stable notification id per action, apart from the Worker's own (1) and the old shared ids (2, 3). */
    fun notificationId(key: String): Int = 1000 + (key.hashCode() and 0x7fff)
}

/**
 * The shared OS-result / pending-action handler of the self-update and the app
 * install jobs. It launches the matching OS-supplied intent once when the
 * Minion screen is resumed and the device unlocked; otherwise it posts one
 * actionable notification per action, whose tap opens exactly that action.
 * The Minion screen is the in-app fallback on resume. A launched action is
 * consumed; the owner clears it when the attempt ends. No background
 * activity start, no relaunch of a consumed action. The intents live in
 * memory only: after a process death the owners reconcile their sessions.
 */
internal object PendingActions {
    const val ACTION_OPEN = "cc.nasz.minion.action.PENDING_INSTALL_ACTION"
    const val EXTRA_TOKEN = "cc.nasz.minion.extra.PENDING_TOKEN"
    const val CHANNEL = "install_actions"
    private val OLD_CHANNELS = listOf("updates", "app_installs")

    /** Told when an action was launched (true) or could not be shown ([problem]). */
    interface Owner {
        fun launched(key: String)
        fun unavailable(key: String, problem: String)
    }

    private class Entry(var info: PendingActionInfo, val intent: Intent, val owner: Owner)

    private val main = Handler(Looper.getMainLooper())
    private val random = SecureRandom()
    private val entries = LinkedHashMap<String, Entry>()
    @Volatile private var launcher: ((Intent) -> Boolean)? = null
    @SuppressLint("StaticFieldLeak") // the application context only
    @Volatile private var app: Context? = null
    /** Called (any thread) when an action came, went, was launched or notified. */
    @Volatile var onChange: (() -> Unit)? = null

    /**
     * Offers the OS confirmation of [key]. A repeated offer of the same key is
     * ignored (a replayed callback never brings a consumed prompt back).
     */
    fun offer(context: Context, key: String, title: String, intent: Intent, owner: Owner) {
        app = context.applicationContext
        synchronized(this) {
            if (entries.containsKey(key)) return
            val token = ByteArray(16).also(random::nextBytes).joinToString("") { "%02x".format(it.toInt() and 0xff) }
            entries[key] = Entry(PendingActionInfo(key, title, token, System.currentTimeMillis()), intent, owner)
        }
        main.post { dispatch() }
    }

    /** The attempt ended (or its session went): the action and its notification go. */
    fun clear(context: Context, key: String) {
        val removed = synchronized(this) { entries.remove(key) } ?: return
        cancel(context.applicationContext, removed.info.key)
        onChange?.invoke()
    }

    fun has(key: String): Boolean = synchronized(this) { entries.containsKey(key) }

    fun info(key: String): PendingActionInfo? = synchronized(this) { entries[key]?.info }

    fun snapshot(): List<PendingActionInfo> = synchronized(this) { entries.values.map { it.info } }

    /**
     * The Minion screen is resumed: [launch] starts an activity from it
     * (false when Android refused). [token] is the token of the notification
     * that opened the screen, if any. Re-posts notifications that could not
     * reach a person before (the settings may have changed).
     */
    fun resumed(context: Context, launch: (Intent) -> Boolean, token: String?) {
        app = context.applicationContext
        launcher = launch
        val unlocked = runCatching { !context.getSystemService(KeyguardManager::class.java).isKeyguardLocked }.getOrDefault(true)
        val pick = synchronized(this) { PendingActionRules.toLaunch(entries.values.map { it.info }, token, unlocked) }
        if (pick != null && unlocked) launchNow(pick.key)
        postNotifications()
    }

    fun paused() {
        launcher = null
    }

    private fun dispatch() {
        val target = launcher
        val pick = synchronized(this) { PendingActionRules.onResume(entries.values.map { it.info }, true) }
        val unlocked = runCatching { !app!!.getSystemService(KeyguardManager::class.java).isKeyguardLocked }.getOrDefault(false)
        if (target != null && pick != null && unlocked) launchNow(pick.key)
        postNotifications()
        onChange?.invoke()
    }

    private fun launchNow(key: String) {
        val target = launcher ?: return
        val entry = synchronized(this) {
            val e = entries[key] ?: return
            if (e.info.launched) return
            // Consumed before the start: one launch per action, whatever happens next.
            e.info = e.info.copy(launched = true)
            e
        }
        val shown = runCatching { target(entry.intent) }.getOrDefault(false)
        context()?.let { cancel(it, key) }
        if (shown) entry.owner.launched(key)
        else {
            synchronized(this) { entries[key]?.let { it.info = it.info.copy(problem = "Android could not show the confirmation") } }
            entry.owner.unavailable(key, "Android could not show its install confirmation")
        }
        onChange?.invoke()
    }

    private fun context(): Context? = app

    /** Current notification facts of this device (AND-21). */
    fun notificationFacts(context: Context): NotificationFacts {
        val manager = context.getSystemService(NotificationManager::class.java)
        val permission = runCatching {
            val granted = Build.VERSION.SDK_INT < 33 ||
                context.checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) == android.content.pm.PackageManager.PERMISSION_GRANTED
            granted && manager.areNotificationsEnabled()
        }.getOrNull()
        val channel = runCatching { manager.getNotificationChannel(CHANNEL) }.getOrNull()
        val television = runCatching {
            context.getSystemService(android.app.UiModeManager::class.java).currentModeType ==
                android.content.res.Configuration.UI_MODE_TYPE_TELEVISION
        }.getOrDefault(false)
        return NotificationFacts(permission, channel?.let { it.importance != NotificationManager.IMPORTANCE_NONE }, television)
    }

    /** Posts the notifications that are due; an action whose post cannot reach a person stays pending in the app and the Hub. */
    fun postNotifications() {
        val context = app ?: return
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        runCatching {
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "Minion install confirmations", NotificationManager.IMPORTANCE_HIGH))
            for (old in OLD_CHANNELS) manager.deleteNotificationChannel(old)
        }
        val facts = notificationFacts(context)
        val due = synchronized(this) { entries.values.filter { PendingActionRules.shouldNotify(it.info, facts.deliverable) }.map { it.info } }
        var changed = false
        for (a in due) {
            val posted = runCatching {
                val open = PendingIntent.getActivity(
                    context, PendingActionRules.notificationId(a.key),
                    Intent(context, MainActivity::class.java).setAction(ACTION_OPEN).putExtra(EXTRA_TOKEN, a.token)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                    PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
                )
                manager.notify(PendingActionRules.notificationId(a.key), Notification.Builder(context, CHANNEL)
                    .setSmallIcon(R.drawable.notification_icon)
                    .setContentTitle(a.title)
                    .setContentText("Tap to open Android's confirmation.")
                    .setContentIntent(open)
                    .setAutoCancel(true)
                    .setVisibility(Notification.VISIBILITY_PRIVATE)
                    .build())
            }.isSuccess
            // Recorded as delivered only after the post went through.
            synchronized(this) {
                entries[a.key]?.let {
                    it.info = it.info.copy(notified = posted, problem = if (posted) "" else "the notification could not be posted")
                }
            }
            changed = true
        }
        if (!facts.deliverable) {
            synchronized(this) {
                for (e in entries.values) if (!e.info.launched && !e.info.notified) {
                    val why = when {
                        facts.television -> "this TV shows no notification; open Minion to confirm"
                        facts.permission == false -> "notifications are off for Minion; open Minion to confirm"
                        facts.channelEnabled == false -> "Minion's install confirmations are muted; open Minion to confirm"
                        else -> "open Minion to confirm"
                    }
                    if (e.info.problem != why) {
                        e.info = e.info.copy(problem = why)
                        changed = true
                    }
                }
            }
        }
        if (changed) onChange?.invoke()
    }

    /**
     * A notification that opens the Minion screen (no OS intent behind it):
     * used when Android held an install back while nobody could answer the
     * device, so opening Minion runs it again in front. Best effort.
     */
    fun notice(context: Context, key: String, title: String, text: String) {
        val app = context.applicationContext
        runCatching {
            val manager = app.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "Minion install confirmations", NotificationManager.IMPORTANCE_HIGH))
            val open = PendingIntent.getActivity(
                app, PendingActionRules.notificationId(key),
                // A token no action holds: the resumed screen launches no other pending confirmation for this tap.
                Intent(app, MainActivity::class.java).setAction(ACTION_OPEN)
                    .putExtra(EXTRA_TOKEN, ByteArray(16).also(random::nextBytes).joinToString("") { "%02x".format(it.toInt() and 0xff) })
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            manager.notify(PendingActionRules.notificationId(key), Notification.Builder(app, CHANNEL)
                .setSmallIcon(R.drawable.notification_icon)
                .setContentTitle(title)
                .setContentText(text)
                .setContentIntent(open)
                .setAutoCancel(true)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .build())
        }
    }

    /** Removes a [notice]. */
    fun cancelNotice(context: Context, key: String) = cancel(context.applicationContext, key)

    private fun cancel(context: Context, key: String) {
        runCatching { context.getSystemService(NotificationManager::class.java).cancel(PendingActionRules.notificationId(key)) }
    }

    /** Whether [intent] is a notification tap of this handler; returns its token, never anything else from the intent. */
    fun tokenOf(intent: Intent?): String? =
        if (intent?.action == ACTION_OPEN) intent.getStringExtra(EXTRA_TOKEN)?.takeIf { it.length == 32 } else null
}
