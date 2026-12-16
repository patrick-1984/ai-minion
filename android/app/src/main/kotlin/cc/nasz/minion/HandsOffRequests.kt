package cc.nasz.minion

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.str
import java.time.Instant

/**
 * A Hub request can acknowledge an already open managed setup screen or offer a quiet notification.
 * The person opens the optional screen from the notification or Device settings.
 */
internal object HandsOffRequests {
    private const val PREFS = "handsoff"
    private const val HANDLED = "open_handled"
    private const val PENDING = "open_pending"
    private const val OPEN_FILE = "handsoff-open.json"
    private const val ACK_FILE = "handsoff-open-ack.json"
    private const val CHANNEL = "managed_setup"
    private const val NOTIFICATION_ID = 4242

    /** From the Worker service tick (a background thread). */
    fun poll(context: Context) {
        val app = context.applicationContext
        val req = HandsOffActivity.readCtl(app, OPEN_FILE)?.let { runCatching { MiniJson.obj(it) }.getOrNull() } ?: return
        val id = req.str("id")
        val p = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        if (id.isEmpty() || p.getString(HANDLED, "") == id) return
        respond(app, id, ControllerClient.get(app).state().ready)
    }

    @Synchronized private fun respond(app: Context, id: String, ready: Boolean) {
        val p = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        if (p.getString(HANDLED, "") == id) return
        p.edit().putString(HANDLED, id).apply()
        if (ready) {
            ack(app, id, "ready")
            return
        }
        val front = AppForeground.resumed
        if (front is HandsOffActivity && !front.isFinishing) {
            ack(app, id, "screen_opened")
            return
        }
        p.edit().putString(PENDING, id).apply()
        ack(app, id, if (notify(app)) "notified" else "notification_unavailable")
    }

    /** The hands-off screen opened: a waiting Hub request is answered and done. */
    @Synchronized fun opened(context: Context) {
        val app = context.applicationContext
        val p = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val id = p.getString(PENDING, "").orEmpty()
        p.edit().remove(PENDING).apply()
        if (id.isNotEmpty()) ack(app, id, "screen_opened")
        runCatching { app.getSystemService(NotificationManager::class.java).cancel(NOTIFICATION_ID) }
    }

    /** Leaving setup clears the reminder without letting this request reappear. */
    @Synchronized fun dismissed(context: Context) {
        val app = context.applicationContext
        app.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().remove(PENDING).apply()
        runCatching { app.getSystemService(NotificationManager::class.java).cancel(NOTIFICATION_ID) }
    }

    private fun ack(context: Context, id: String, delivery: String) {
        runCatching {
            HandsOffActivity.writeCtl(context, ACK_FILE,
                MiniJson.write(linkedMapOf("schema" to 1, "id" to id, "delivery" to delivery, "at" to Instant.now().toString())))
        }
    }

    private fun notify(context: Context): Boolean {
        val facts = PendingActions.notificationFacts(context)
        if (facts.permission != true || facts.television) return false
        return runCatching {
            val manager = context.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "Optional managed setup", NotificationManager.IMPORTANCE_LOW))
            val channel = manager.getNotificationChannel(CHANNEL) ?: return false
            if (channel.importance == NotificationManager.IMPORTANCE_NONE) return false
            val open = PendingIntent.getActivity(context, NOTIFICATION_ID, Intent(context, HandsOffActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            manager.notify(NOTIFICATION_ID, Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.notification_icon)
                .setContentTitle("Optional managed setup")
                .setContentText("Your Hub invited you to review managed installs.")
                .setContentIntent(open)
                .setOnlyAlertOnce(true)
                .setAutoCancel(true)
                .build())
        }.isSuccess
    }
}
