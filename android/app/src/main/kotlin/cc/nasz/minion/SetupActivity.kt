package cc.nasz.minion

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.widget.LinearLayout
import cc.nasz.minion.shared.ControllerContract

/**
 * Device settings for ordinary use, with the managed options below the Android settings. Rows Android cannot
 * report can be marked on the device. Back returns to Minion.
 */
class SetupActivity : SimpleScreen() {
    private lateinit var list: LinearLayout

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(page { p ->
            p.addView(label("Device settings", 28f, android.graphics.Color.WHITE, true))
            p.addView(label("For a new app from your Hub, confirm the install in Android. On the first install, Android may also " +
                "ask you to allow Minion to install apps.", 16f, ink), row(8))
            list = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
            p.addView(list, row(12))
        })
    }

    override fun onResume() {
        super.onResume()
        render()
    }

    @Deprecated("Deprecated in Java")
    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == NOTIFICATION_REQUEST && Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)) {
            openNotificationSettings()
        }
        render()
    }

    private fun render() {
        list.removeAllViews()
        for (r in SetupChecklist.rows(this)) {
            val box = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                background = surface("#20272D", "#3A484D")
                setPadding(dp(16), dp(12), dp(16), dp(12))
            }
            val state = when (r.state) {
                SetupChecklist.DONE -> if (r.marked) "done (marked)" else "done"
                SetupChecklist.NEEDED -> "needed"
                SetupChecklist.NOT_AVAILABLE -> "not on this device"
                else -> "unknown: Android does not report it"
            }
            box.addView(label(r.title, 18f, android.graphics.Color.WHITE, true))
            box.addView(label(state, 15f, if (SetupChecklist.complete(r)) mint else warn), row(2))
            if (r.hint.isNotEmpty()) box.addView(label(r.hint, 15f, ink), row(4))
            action(r)?.let { (text, run) -> box.addView(button(text, run), row(8)) }
            if (r.id !in SetupChecklist.VERIFIED) {
                if (r.state != SetupChecklist.DONE) {
                    box.addView(button("Mark as done") { SetupChecklist.mark(this, r.id, SetupChecklist.DONE); render() }, row(6))
                }
                if (r.state != SetupChecklist.NOT_AVAILABLE) {
                    box.addView(button("Not on this device") { SetupChecklist.mark(this, r.id, SetupChecklist.NOT_AVAILABLE); render() }, row(6))
                }
            }
            list.addView(box, row(10))
        }
        if (intent.getBooleanExtra(OPENED_FROM_SETTINGS, false)) showManagedOptions()
        // The Hub sees the same list (read-only) at the next device status.
        ControllerRelay.get(this).refresh()
    }

    private fun showManagedOptions() {
        val controller = ControllerRelay.get(this).state
        list.addView(button("Managed installs (optional)") { HandsOffActivity.open(this) }, row(16))
        val managedNote = if (controller.ready) "The Minion controller is ready for unattended app installs."
            else "For devices managed by a Minion controller. Personal devices can keep using Android confirmations."
        list.addView(label(managedNote, 15f, ink), row(4))
        if (controller.dcAvailable) {
            list.addView(button("Advanced device control") {
                openFirst(Intent().setClassName(ControllerContract.CONTROLLER_PACKAGE, ControllerContract.DEVICE_CONTROL_ACTIVITY))
            }, row(10))
        }
    }

    /** The one button of a row: the exact system screen (best effort with fallbacks on vendor screens). */
    private fun action(r: SetupChecklist.Row): Pair<String, () -> Unit>? {
        val details = SetupChecklist.appDetails(this)
        return when (r.id) {
            SetupChecklist.INSTALL -> if (r.state == SetupChecklist.DONE) null else "Allow Minion to install apps" to {
                openFirst(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName")),
                    Intent(Settings.ACTION_SECURITY_SETTINGS), details)
                Unit
            }
            SetupChecklist.BATTERY -> if (r.state == SetupChecklist.DONE) null else "Allow unrestricted battery use" to {
                @Suppress("BatteryLife")
                openFirst(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:$packageName")),
                    Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS), details)
                Unit
            }
            SetupChecklist.NOTIFICATIONS -> if (r.state == SetupChecklist.DONE) null else "Allow notifications" to {
                if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                    requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), NOTIFICATION_REQUEST)
                } else openNotificationSettings()
            }
            SetupChecklist.AUTOSTART -> "Open Autostart" to { openFirst(SetupChecklist.autostartIntent(), details); Unit }
            SetupChecklist.NO_RESTRICTIONS -> "Open battery saver" to { openFirst(SetupChecklist.noRestrictionsIntent(this), details); Unit }
            SetupChecklist.RECENTS -> null
            else -> null
        }
    }

    private fun openNotificationSettings() {
        openFirst(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName),
            SetupChecklist.appDetails(this))
    }

    companion object {
        private const val NOTIFICATION_REQUEST = 31
        private const val OPENED_FROM_SETTINGS = "opened_from_settings"

        fun openSettings(activity: Activity) {
            activity.startActivity(Intent(activity, SetupActivity::class.java).putExtra(OPENED_FROM_SETTINGS, true))
        }
    }
}
