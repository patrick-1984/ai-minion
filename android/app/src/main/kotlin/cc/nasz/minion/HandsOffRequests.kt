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
 * The Hub's "Make hands-off" button (device_handsoff, DESIGN-15): the Worker writes `controller/handsoff-open.json`;
 * this app opens the screen when one of its screens is in front, or posts a notification whose tap opens it, and
 * answers what reached the person in `handsoff-open-ack.json` (screen_opened, notified, notification_unavailable,
 * ready). A request nobody saw opens the screen the next time Minion is opened. Never a background activity start.
 */
internal object HandsOffRequests {
    private const val PREFS = "handsoff"
    private const val HANDLED = "open_handled"
    private const val PENDING = "open_pending"
    private const val OPEN_FILE = "handsoff-open.json"
    private const val ACK_FILE = "handsoff-open-ack.json"
    private const val CHANNEL = "handsoff"
    private const val NOTIFICATION_ID = 4242

    /** From the Worker service tick (a background thread). */
    fun poll(context: Context) {
        val app = context.applicationContext
        val req = HandsOffActivity.readCtl(app, OPEN_FILE)?.let { runCatching { MiniJson.obj(it) }.getOrNull() } ?: return
        val id = req.str("id")
        val p = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        if (id.isEmpty() || p.getString(HANDLED, "") == id) return
        p.edit().putString(HANDLED, id).apply()
        if (ControllerClient.get(app).state().ready) {
            ack(app, id, "ready")
            return
        }
        val front = AppForeground.resumed
        if (front is HandsOffActivity && !front.isFinishing) {
            ack(app, id, "screen_opened")
            return
        }
        if (front != null && !front.isFinishing) {
            front.runOnUiThread {
                runCatching { front.startActivity(Intent(front, HandsOffActivity::class.java)) }
            }
            p.edit().putString(PENDING, id).apply()
            return // the screen answers screen_opened itself (opened)
        }
        p.edit().putString(PENDING, id).apply()
        ack(app, id, if (notify(app)) "notified" else "notification_unavailable")
    }

    /** The hands-off screen opened: a waiting Hub request is answered and done. */
    fun opened(context: Context) {
        val app = context.applicationContext
        val p = app.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val id = p.getString(PENDING, "").orEmpty()
        if (id.isEmpty()) return
        p.edit().remove(PENDING).apply()
        ack(app, id, "screen_opened")
        runCatching { app.getSystemService(NotificationManager::class.java).cancel(NOTIFICATION_ID) }
    }

    /** Minion was opened: a Hub request nobody saw yet opens the screen (once). */
    fun takePending(context: Context): Boolean =
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(PENDING, "").orEmpty().isNotEmpty()

    private fun ack(context: Context, id: String, delivery: String) {
        runCatching {
            HandsOffActivity.writeCtl(context, ACK_FILE,
                MiniJson.write(linkedMapOf("schema" to 1, "id" to id, "delivery" to delivery, "at" to Instant.now().toString())))
        }
    }

    private fun notify(context: Context): Boolean {
        if (!PendingActions.notificationFacts(context).deliverable) return false
        return runCatching {
            val manager = context.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "Make this device hands-off", NotificationManager.IMPORTANCE_HIGH))
            val open = PendingIntent.getActivity(context, NOTIFICATION_ID, Intent(context, HandsOffActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            manager.notify(NOTIFICATION_ID, Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.notification_icon)
                .setContentTitle("Make this device hands-off")
                .setContentText("Your Hub asks: tap to set it up, then installs need nobody at the device.")
                .setContentIntent(open)
                .setAutoCancel(true)
                .build())
        }.isSuccess
    }
}
