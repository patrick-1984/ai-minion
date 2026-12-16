package cc.nasz.minion

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import cc.nasz.minion.shared.ControllerContract
import java.io.File
import java.io.FileInputStream

/**
 * Make this device hands-off, step a (DESIGN-15): installs the Minion controller APK the Worker downloaded from the
 * Hub's verified release (digest checked by the Worker) with Minion's own installer. Before the session the app
 * checks that the file is the controller package signed with Minion's release key; Android then shows its one
 * install confirmation, which this app starts itself while the screen is in front. An older controller is updated
 * in place the same way.
 */
internal object ControllerInstall {
    private const val PREFS = "handsoff"
    private const val LAST_ERROR = "install_error"

    /** Why the last install did not happen ("" none). */
    fun lastError(context: Context): String = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(LAST_ERROR, "").orEmpty()

    private fun setError(context: Context, why: String) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(LAST_ERROR, why.take(300)).apply()
    }

    /** The APK at [apk] is the controller signed like Minion: null, else why not. */
    fun problem(context: Context, apk: File): String? {
        if (!apk.isFile) return "the controller APK is not there yet"
        @Suppress("DEPRECATION")
        val info = runCatching {
            if (Build.VERSION.SDK_INT >= 33) {
                context.packageManager.getPackageArchiveInfo(apk.path, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
            } else context.packageManager.getPackageArchiveInfo(apk.path, PackageManager.GET_SIGNING_CERTIFICATES)
        }.getOrNull() ?: return "the downloaded file is not an APK"
        val signers = info.signingInfo?.apkContentsSigners.orEmpty().map { UpdateChecks.sha256(it.toByteArray()) }
        return when {
            info.packageName != ControllerContract.CONTROLLER_PACKAGE -> "the downloaded APK is not the Minion controller"
            signers != listOf(BuildConfig.SIGNING_CERT_SHA256) -> "the downloaded controller is not signed with Minion's release key"
            else -> null
        }
    }

    /** Installs [apk] (off the main thread); Android's confirmation opens by itself. False with [lastError] when not. */
    fun install(context: Context, apk: File): Boolean {
        val app = context.applicationContext
        problem(app, apk)?.let { setError(app, it); return false }
        setError(app, "")
        val installer = app.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(ControllerContract.CONTROLLER_PACKAGE)
            setInstallReason(PackageManager.INSTALL_REASON_USER)
        }
        var id = -1
        return try {
            id = installer.createSession(params)
            installer.openSession(id).use { session ->
                FileInputStream(apk).use { input ->
                    val length = input.channel.size()
                    session.openWrite("base.apk", 0, length).use { out ->
                        input.copyTo(out, 64 * 1024)
                        session.fsync(out)
                    }
                }
                val result = PendingIntent.getBroadcast(app, id, Intent(app, ControllerInstallReceiver::class.java).setPackage(app.packageName),
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE)
                session.commit(result.intentSender)
            }
            true
        } catch (e: Exception) {
            if (id >= 0) runCatching { installer.abandonSession(id) }
            setError(app, "Android did not take the controller: ${e.message ?: e.javaClass.simpleName}")
            false
        }
    }

    internal fun onResult(context: Context, status: Int, message: String?, confirm: Intent?) {
        when (status) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                // The hands-off screen is in front (the person just tapped Install): Android's own confirmation.
                if (confirm != null) runCatching { context.startActivity(confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
                    .onFailure { setError(context, "open Minion again to see Android's install confirmation") }
            }
            PackageInstaller.STATUS_SUCCESS -> setError(context, "")
            PackageInstaller.STATUS_FAILURE_ABORTED -> setError(context, "the install was cancelled; tap Install the Minion controller again")
            else -> setError(context, "Android did not install the controller: ${message.orEmpty().take(200)}")
        }
        HandsOffEvents.changed()
    }
}

/** Reached only by the app's own explicit PendingIntent of the controller install session. */
class ControllerInstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        @Suppress("DEPRECATION")
        val confirm = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
        else intent.getParcelableExtra(Intent.EXTRA_INTENT)
        ControllerInstall.onResult(context.applicationContext, status, intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE), confirm)
    }
}

/** Tells an open hands-off screen that something changed (any thread). */
internal object HandsOffEvents {
    @Volatile var listener: (() -> Unit)? = null
    fun changed() { listener?.invoke() }
}
