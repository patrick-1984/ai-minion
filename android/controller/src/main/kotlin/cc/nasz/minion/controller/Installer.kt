// Commits an APK the controller holds in its own storage to PackageInstaller under its device owner authority
// (silent: Android asks nobody for a device owner's install). The bytes streamed into the session are hashed
// and must have the digest that was authorized; the result comes to InstallResultReceiver.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import java.io.File
import java.io.FileInputStream
import java.security.MessageDigest

object Installer {
    const val ACTION = "cc.nasz.minion.controller.INSTALL_RESULT"
    const val EXTRA_TAG = "cc.nasz.minion.controller.extra.TAG"
    const val EXTRA_GENERATION = "cc.nasz.minion.controller.extra.GENERATION"
    const val TAG_SETUP = "setup"

    class DigestMismatch : Exception("the bytes streamed into the session do not have the authorized digest")

    /**
     * Creates a session for [packageName], streams [file] into it while hashing, checks [sha256] and commits.
     * [beforeCommit] persists the session id before the commit. Returns the session id.
     */
    fun commit(context: Context, file: File, packageName: String, sha256: String, tag: String, generation: Int,
               beforeCommit: (Int) -> Unit): Int {
        val installer = context.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(packageName)
            setInstallReason(PackageManager.INSTALL_REASON_POLICY)
            if (Build.VERSION.SDK_INT >= 31) setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
        }
        var id = -1
        try {
            FileInputStream(file).use { input ->
                val length = input.channel.size()
                params.setSize(length)
                id = installer.createSession(params)
                installer.openSession(id).use { session ->
                    val digest = MessageDigest.getInstance("SHA-256")
                    session.openWrite("base.apk", 0, length).use { out ->
                        val buf = ByteArray(64 * 1024)
                        var total = 0L
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            digest.update(buf, 0, n)
                            out.write(buf, 0, n)
                            total += n
                        }
                        check(total == length) { "the APK changed while it was read" }
                        session.fsync(out)
                    }
                    if (hex(digest.digest()) != sha256) {
                        session.abandon()
                        throw DigestMismatch()
                    }
                    beforeCommit(id)
                    session.commit(sender(context, id, tag, generation).intentSender)
                }
            }
        } catch (e: Exception) {
            if (id >= 0) runCatching { installer.abandonSession(id) }
            throw e
        }
        return id
    }

    private fun sender(context: Context, sessionId: Int, tag: String, generation: Int): PendingIntent {
        val intent = Intent(context, InstallResultReceiver::class.java).setAction(ACTION).setPackage(context.packageName)
            .putExtra(EXTRA_TAG, tag).putExtra(EXTRA_GENERATION, generation)
        val mutable = if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
        return PendingIntent.getBroadcast(context, sessionId, intent, PendingIntent.FLAG_UPDATE_CURRENT or mutable)
    }

    fun sessionLive(context: Context, id: Int): Boolean =
        id >= 0 && runCatching { context.packageManager.packageInstaller.getSessionInfo(id) }.getOrNull() != null

    /** Android reports the session committed (API 29+). */
    fun sessionCommitted(context: Context, id: Int): Boolean =
        id >= 0 && runCatching { context.packageManager.packageInstaller.getSessionInfo(id)?.isCommitted }.getOrNull() == true
}

/** The commit results of the controller's sessions; stored before anything else happens (AND-41). */
class InstallResultReceiver : android.content.BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Installer.ACTION) return
        val pending = goAsync()
        try {
            val tag = intent.getStringExtra(Installer.EXTRA_TAG).orEmpty()
            val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
            val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty()
            val session = intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1)
            if (tag == Installer.TAG_SETUP) Setup.onInstallResult(status, message)
            else {
                // Stored before the jobs load: a cold start applies it before recovery infers anything.
                val c = CallbackInbox.Callback(tag, intent.getIntExtra(Installer.EXTRA_GENERATION, 0), session, status, message)
                val stored = runCatching { ControllerJobs.inbox(context).persist(c) }.getOrNull()
                ControllerJobs.get(context).deliver(c, stored)
            }
        } catch (_: Exception) {
            // Recovery reconciles the job from the session and the installed package.
        } finally {
            pending.finish()
        }
    }
}
