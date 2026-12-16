package cc.nasz.minion

import android.annotation.SuppressLint
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.os.Build
import android.os.IBinder
import android.os.Looper
import android.os.Parcel
import android.os.ParcelFileDescriptor
import cc.nasz.minion.shared.ControllerContract
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * The app's side of the Minion controller (android/controller, ControllerContract): a separate package with
 * its own UID that holds device owner on a fully managed device. The app binds its service (signature
 * permission) and moves bytes and statements: a job's read-only file descriptor in, the controller's signed
 * facts out, the Hub's authorization in, the controller's signed result out. The app never acts with the
 * controller's authority, and its terminals cannot either: the controller verifies the Hub's signature.
 * Calls block and must not run on the main thread.
 */
internal class ControllerClient private constructor(context: Context) {
    private val app = context.applicationContext
    @Volatile private var binder: IBinder? = null
    @Volatile private var bound = false
    private var latch = CountDownLatch(1)

    private val conn = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, service: IBinder) {
            binder = service
            latch.countDown()
        }

        override fun onServiceDisconnected(name: ComponentName) {
            binder = null
        }

        override fun onBindingDied(name: ComponentName) {
            binder = null
            synchronized(this@ControllerClient) {
                runCatching { app.unbindService(this) }
                bound = false
            }
        }
    }

    /** The controller package is installed (null: not installed) and signed with Minion's release key. */
    fun installed(): Boolean? = try {
        @Suppress("DEPRECATION")
        val info = if (Build.VERSION.SDK_INT >= 33) {
            app.packageManager.getPackageInfo(ControllerContract.CONTROLLER_PACKAGE,
                PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
        } else app.packageManager.getPackageInfo(ControllerContract.CONTROLLER_PACKAGE, PackageManager.GET_SIGNING_CERTIFICATES)
        info.signingInfo?.apkContentsSigners.orEmpty().map { UpdateChecks.sha256(it.toByteArray()) } == listOf(BuildConfig.SIGNING_CERT_SHA256)
    } catch (_: PackageManager.NameNotFoundException) {
        null
    } catch (_: Exception) {
        false
    }

    private fun service(): IBinder? {
        check(Looper.myLooper() != Looper.getMainLooper()) { "controller calls block" }
        binder?.takeIf { it.isBinderAlive }?.let { return it }
        if (installed() != true) return null
        synchronized(this) {
            if (!bound) {
                latch = CountDownLatch(1)
                val intent = Intent().setComponent(ComponentName(ControllerContract.CONTROLLER_PACKAGE, ControllerContract.CONTROLLER_SERVICE))
                bound = runCatching { app.bindService(intent, conn, Context.BIND_AUTO_CREATE) }.getOrDefault(false)
                if (!bound) return null
            }
        }
        latch.await(5, TimeUnit.SECONDS)
        return binder
    }

    private fun call(code: Int, write: Parcel.() -> Unit = {}): String? {
        val b = service() ?: return null
        val data = Parcel.obtain()
        val reply = Parcel.obtain()
        return try {
            data.writeInterfaceToken(ControllerContract.DESCRIPTOR)
            data.write()
            if (!b.transact(code, data, reply, 0)) null else reply.readString()
        } catch (_: Exception) {
            null
        } finally {
            data.recycle()
            reply.recycle()
        }
    }

    fun status(): String? = call(ControllerContract.TX_STATUS)

    /** Hands the job's staged copy over read-only; the controller copies it once and signs the facts. */
    fun stage(jobId: String, generation: Int, file: File, size: Long, sha256: String, intent: String): String? {
        val pfd = runCatching { ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY) }.getOrNull() ?: return null
        return pfd.use {
            call(ControllerContract.TX_STAGE) {
                writeString(jobId); writeInt(generation); writeParcelable(it, 0); writeLong(size); writeString(sha256); writeString(intent)
            }
        }
    }

    fun commit(jobId: String, generation: Int, authorization: String): String? =
        call(ControllerContract.TX_COMMIT) { writeString(jobId); writeInt(generation); writeString(authorization) }

    fun job(jobId: String): String? = call(ControllerContract.TX_JOB) { writeString(jobId) }

    fun cancel(jobId: String): String? = call(ControllerContract.TX_CANCEL) { writeString(jobId) }

    fun packages(request: String): String? = call(ControllerContract.TX_PACKAGES) { writeString(request) }

    /** The device control bridge token of this Worker start, or the error code ("" without device control). */
    fun bridgeStart(launchToken: String): Pair<String?, String> {
        val answer = call(ControllerContract.TX_BRIDGE_START) { writeString(launchToken) } ?: return null to ""
        val o = runCatching { cc.nasz.minion.shared.MiniJson.obj(answer) }.getOrNull() ?: return null to ""
        val token = o["token"] as? String
        if (token != null) return token to ""
        val code = o["code"] as? String ?: ""
        return null to if (code == "not_available") "" else code
    }

    /** One bridge connection: a socket-pair end the controller serves; null when it has none. */
    fun bridgeConnect(): ParcelFileDescriptor? {
        val b = service() ?: return null
        val data = Parcel.obtain()
        val reply = Parcel.obtain()
        return try {
            data.writeInterfaceToken(ControllerContract.DESCRIPTOR)
            if (!b.transact(ControllerContract.TX_BRIDGE_CONNECT, data, reply, 0)) return null
            reply.readString()
            @Suppress("DEPRECATION")
            if (reply.dataAvail() > 0) reply.readParcelable(ParcelFileDescriptor::class.java.classLoader) else null
        } catch (_: Exception) {
            null
        } finally {
            data.recycle()
            reply.recycle()
        }
    }

    fun bridgeStop() { call(ControllerContract.TX_BRIDGE_STOP) }

    /** The Worker's share mode, so that sharing turned on disables device control (fail closed). */
    fun bridgeShare(mode: String?) { call(ControllerContract.TX_BRIDGE_SHARE) { writeString(mode.orEmpty()) } }

    // Make this device hands-off (DESIGN-15). Each answer is the controller's JSON, null when it did not answer.
    fun handsoffSetup(on: Boolean): String? = call(ControllerContract.TX_HANDSOFF_SETUP) { writeString(if (on) "1" else "0") }
    fun handsoffShell(step: String): String? = call(ControllerContract.TX_HANDSOFF_SHELL) { writeString(step) }
    fun handsoffEnroll(hub: String, rootB64: String, binding: String): String? =
        call(ControllerContract.TX_HANDSOFF_ENROLL) { writeString(hub); writeString(rootB64); writeString(binding) }
    fun handsoffConfirm(authorization: String): String? = call(ControllerContract.TX_HANDSOFF_CONFIRM) { writeString(authorization) }

    /** The effective state (AND-11). */
    fun state(): ControllerStatus.State {
        val installed = installed()
        val enrolled = runCatching { File(stateDir(app), "controller/enrolled.json").takeIf { it.isFile }?.readText() }.getOrNull()
        return ControllerStatus.of(installed != null, installed == true, if (installed == true) status() else null, enrolled)
    }

    companion object {
        @SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: ControllerClient? = null

        fun get(context: Context): ControllerClient =
            instance ?: synchronized(this) { instance ?: ControllerClient(context).also { instance = it } }
    }
}
