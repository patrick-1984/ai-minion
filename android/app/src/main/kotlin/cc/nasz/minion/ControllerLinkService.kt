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

    /** The join to make, or null (kept until the Worker is paired with that Hub). */
    fun pendingJoin(context: Context): Pair<String, String>? {
        val p = prefs(context)
        val hub = p.getString("hub", null) ?: return null
        val code = p.getString("code", null) ?: return null
        return hub to code
    }

    /** The join is confirmed: the Worker is paired with the intended Hub. */
    fun confirmJoin(context: Context) {
        prefs(context).edit().remove("hub").remove("code").remove("attempt_at").putBoolean("joined", true).commit()
    }

    /** Confirmed only once the Worker reported pairing with the intended Hub. */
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

    /**
     * One step of the pending join through [worker] (Codex verdict 5 finding 4): confirmed once the Worker is paired
     * with the intended Hub; otherwise one attempt at a time, again after [ControllerLinkRules.RETRY_MS] while it is
     * not paired (a declined start or an unreachable Hub), with no question to anyone. Serialized by the callers'
     * threads (the service queue and the main thread both go through this synchronized step).
     */
    @Synchronized fun join(context: Context, worker: WorkerService.LocalBinder) {
        val (hub, code) = pendingJoin(context) ?: return
        val v = worker.snapshot()
        val p = prefs(context)
        val now = System.currentTimeMillis()
        when (ControllerLinkRules.step(hub, v.paired, v.hub, v.canEnroll(), v.busy, p.getLong("attempt_at", 0), now)) {
            ControllerLinkRules.Step.CONFIRMED -> confirmJoin(context)
            ControllerLinkRules.Step.ATTEMPT -> {
                p.edit().putLong("attempt_at", now).commit()
                worker.joinWithCode(hub, code, JoinDefaults.SHARE, JoinDefaults.EXPLICIT_USAGE_ACCEPTANCE, "")
            }
            ControllerLinkRules.Step.WAIT -> Unit
        }
    }
}

/** The pending join's next step. Pure Kotlin. */
internal object ControllerLinkRules {
    enum class Step { CONFIRMED, ATTEMPT, WAIT }
    const val RETRY_MS = 60_000L

    fun sameHub(a: String, b: String) = a.trimEnd('/').equals(b.trimEnd('/'), ignoreCase = true)

    fun step(pendingHub: String, paired: Boolean, currentHub: String, canEnroll: Boolean, busy: Boolean, lastAttempt: Long, now: Long): Step = when {
        paired && sameHub(pendingHub, currentHub) -> Step.CONFIRMED
        busy || !canEnroll -> Step.WAIT
        lastAttempt > 0 && now - lastAttempt < RETRY_MS && now >= lastAttempt -> Step.WAIT
        else -> Step.ATTEMPT
    }
}
