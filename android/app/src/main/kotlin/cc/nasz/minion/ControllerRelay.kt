package cc.nasz.minion

import android.annotation.SuppressLint
import android.content.Context
import android.os.SystemClock
import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.str
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors

/**
 * Relays the Hub's package operations (device_packages, AND-12) from the Worker to the controller and back:
 * the Worker writes `<state>/controller/ops/<op id>.json` with the Hub's signed authorization, this relay hands
 * it to the controller and writes `<op id>.result.json` with the controller's signed result
 * (internal/worker/agent/app_controller.go). It also publishes the controller's effective state into the
 * device status (`controller`, AND-11), on service start and when it changes.
 */
internal class ControllerRelay private constructor(context: Context) {
    private val app = context.applicationContext
    private val work = Executors.newSingleThreadExecutor()
    private val opsDir = File(stateDir(app), "controller/ops")
    @Volatile private var nextState = 0L
    @Volatile var state: ControllerStatus.State = ControllerStatus.State(ControllerStatus.ABSENT)
        private set
    /** Called (any thread) when [state] changed. */
    @Volatile var onChange: (() -> Unit)? = null
    private var published = ""

    /** From the Worker service tick. */
    fun poll() = work.execute {
        runCatching { relayOps() }
        // The Hub's Make hands-off button (DESIGN-15): show the screen or the notification.
        runCatching { HandsOffRequests.poll(app) }
        val now = SystemClock.elapsedRealtime()
        if (now >= nextState) {
            nextState = now + STATE_EVERY
            runCatching { publishState() }
        }
    }

    /** Reads the state again at the next poll (the enrollment answer arrived, a package changed). */
    fun refresh() { nextState = 0 }

    @Volatile private var shareMode: String? = null
    @Volatile private var sentShare: String? = "\u0000"

    /** The Worker's share mode as last reported: sharing turned on disables device control (fail closed, D18). */
    fun observeShare(mode: String?) {
        shareMode = mode
        if (mode != sentShare) work.execute { runCatching { sendShare() } }
    }

    /**
     * After the controller restarted: its share state is gone, so it is sent again at once, before the relayed
     * connection, from the calling thread (Gate B #21).
     */
    fun resendShare() {
        val mode = shareMode
        ControllerClient.get(app).bridgeShare(mode)
        sentShare = mode
    }

    private fun sendShare() {
        val mode = shareMode
        if (mode == sentShare || !state.dcAvailable) return
        ControllerClient.get(app).bridgeShare(mode)
        sentShare = mode
        nextState = 0
    }

    private fun relayOps() {
        val requests = opsDir.listFiles { f -> f.isFile && f.name.endsWith(".json") && !f.name.endsWith(".result.json") && !f.name.startsWith(".") }
            ?: return
        for (f in requests.sortedBy { it.lastModified() }) {
            val id = f.name.removeSuffix(".json")
            val result = File(opsDir, "$id.result.json")
            if (result.exists() || f.length() > 64 * 1024) continue
            val rq = runCatching { MiniJson.obj(f.readText(Charsets.UTF_8)) }.getOrNull() ?: continue
            if (rq.str("op_id") != id) continue
            val auth = rq["authorization"] as? Map<*, *>
            val request = MiniJson.write(linkedMapOf("op_id" to id, "action" to rq.str("action"), "package" to rq.str("package"),
                "authorization" to auth))
            val client = ControllerClient.get(app)
            val answer = client.packages(request) ?: MiniJson.write(linkedMapOf("op_id" to id, "action" to rq.str("action"),
                "package" to rq.str("package"), "outcome" to "unsupported",
                "reason_code" to if (client.installed() == null) "controller_not_enrolled" else "controller_unreachable",
                "reason" to if (client.installed() == null) "this device has no Minion controller" else "the controller did not answer"))
            val tmp = File(opsDir, ".$id.result.tmp")
            tmp.writeText(answer, Charsets.UTF_8)
            tmp.renameTo(result)
        }
    }

    private fun publishState() {
        val s = ControllerClient.get(app).state()
        val text = MiniJson.write(s.json())
        if (text != published && DeviceStatus.update(app, mapOf("controller" to JSONObject(s.json())))) published = text
        if (s != state) {
            state = s
            onChange?.invoke()
        }
        sendShare()
        // Set up this device (DESIGN-15 item 6): the Hub shows the same list, read-only.
        runCatching {
            val setup = SetupChecklist.json(SetupChecklist.rows(app)).toString()
            if (setup != publishedSetup && DeviceStatus.update(app, mapOf("setup" to JSONObject(setup)))) publishedSetup = setup
        }
    }

    private var publishedSetup = ""

    companion object {
        private const val STATE_EVERY = 30_000L

        @SuppressLint("StaticFieldLeak") // the application context only
        @Volatile private var instance: ControllerRelay? = null

        fun get(context: Context): ControllerRelay =
            instance ?: synchronized(this) { instance ?: ControllerRelay(context).also { instance = it } }
    }
}
