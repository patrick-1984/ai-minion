package cc.nasz.minion

import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import cc.nasz.minion.shared.ControllerContract
import cc.nasz.minion.shared.MiniJson
import java.io.File

/**
 * The link the Minion controller uses during setup (plan item 2: "binds it to the same Hub and device during
 * setup"): bound only with the signature permission, and only the controller package may call it. It keeps
 * the join of the provisioning code (the app joins with it as soon as it can, with the usual defaults and no
 * question) and hands the controller's enrollment statement to the Worker (<state>/controller/enroll.json),
 * which sends it to the Hub once it is connected.
 */
class ControllerLinkService : Service() {
    private val binder = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code == INTERFACE_TRANSACTION) return super.onTransact(code, data, reply, flags)
            data.enforceInterface(ControllerContract.DESCRIPTOR)
            val ok = callerIsController() && when (code) {
                ControllerContract.TX_LINK_JOIN -> ControllerLink.keepJoin(applicationContext, data.readString().orEmpty(), data.readString().orEmpty())
                ControllerContract.TX_LINK_ENROLL -> ControllerLink.writeEnrollment(applicationContext, data.readString().orEmpty())
                ControllerContract.TX_LINK_STATE -> true
                else -> return super.onTransact(code, data, reply, flags)
            }
            reply?.writeString(MiniJson.write(linkedMapOf("ok" to ok, "joined" to ControllerLink.joined(applicationContext))))
            return true
        }

        private fun callerIsController(): Boolean =
            packageManager.getPackagesForUid(Binder.getCallingUid())?.contains(ControllerContract.CONTROLLER_PACKAGE) == true
    }

    override fun onBind(intent: Intent?): IBinder = binder
}

/** The join and enrollment the controller handed over. */
internal object ControllerLink {
    private const val PREFS = "controller_link"

    private fun prefs(context: Context) = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    fun keepJoin(context: Context, hub: String, code: String): Boolean {
        if (!JoinQr.validServer(hub) || InvitationCode.parse(code) == null) return false
        return prefs(context).edit().putString("hub", hub).putString("code", code).commit()
    }

    /** The join to make, or null. */
    fun pendingJoin(context: Context): Pair<String, String>? {
        val p = prefs(context)
        val hub = p.getString("hub", null) ?: return null
        val code = p.getString("code", null) ?: return null
        return hub to code
    }

    fun consumeJoin(context: Context) {
        prefs(context).edit().remove("hub").remove("code").putBoolean("joined", true).commit()
    }

    fun joined(context: Context): Boolean = prefs(context).getBoolean("joined", false)

    fun writeEnrollment(context: Context, statement: String): Boolean = runCatching {
        val o = MiniJson.obj(statement)
        require(o["payload"] is String && o["sig"] is String)
        val dir = File(stateDir(context), "controller")
        if (!dir.isDirectory) check(dir.mkdirs())
        val tmp = File(dir, ".enroll.json.tmp")
        tmp.writeText(MiniJson.write(linkedMapOf("schema" to 1, "statement" to o)), Charsets.UTF_8)
        check(tmp.renameTo(File(dir, "enroll.json")))
        true
    }.getOrDefault(false)

    /** The pending join through [worker], once, when the Worker can enroll (the same path as Scan QR code). */
    fun join(context: Context, worker: WorkerService.LocalBinder) {
        val (hub, code) = pendingJoin(context) ?: return
        if (!worker.snapshot().canEnroll()) return
        consumeJoin(context)
        worker.joinWithCode(hub, code, JoinDefaults.SHARE, JoinDefaults.ACCEPT_USAGE, "")
    }
}
