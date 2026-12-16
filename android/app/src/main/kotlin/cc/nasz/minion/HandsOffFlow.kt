package cc.nasz.minion

import cc.nasz.minion.shared.MiniJson
import cc.nasz.minion.shared.bool
import cc.nasz.minion.shared.long
import cc.nasz.minion.shared.obj
import cc.nasz.minion.shared.str

/**
 * Make this device hands-off (DESIGN-15 item 1): which step the screen shows, from facts only. An existing device
 * becomes fully managed by the Minion controller with nothing erased and without a PC: the Hub's one-time code,
 * the controller (installed or updated over an older one), device control paired, Android's preconditions read
 * before anybody signs out, `dpm set-device-owner` run by the controller itself, the enrollment the Hub confirms.
 * One action per step; nothing to tick or confirm in Minion. Pure Kotlin.
 */
internal object HandsOffFlow {
    enum class Step { INTRO, HUB_CODE, CONTROLLER, DEVICE_CONTROL, CHECK, ACCOUNTS, OWNER, ENROLL, READY, BLOCKED }

    /** The Hub's answer (handsoff-code.json), null while there is none for the current request. */
    data class Code(
        val result: String, val reason: String, val binding: String, val hubRoot: String, val expiresAtMs: Long,
        val apk: String, val apkError: String,
    ) {
        fun usable(nowMs: Long): Boolean = result == "ok" && binding.isNotEmpty() && hubRoot.isNotEmpty() && nowMs < expiresAtMs
    }

    /** The controller's preflight answer (accounts, users, owners). */
    data class Check(
        val ok: Boolean, val reason: String, val alreadyOwner: Boolean, val otherOwner: String, val profileOwner: Boolean,
        val users: Int, val accounts: List<Pair<String, String>>,
    )

    data class Facts(
        val code: Code?,
        /** The release-signed controller is installed, and it serves the hands-off steps. */
        val controllerInstalled: Boolean,
        val controllerSupportsHandsOff: Boolean,
        val deviceOwner: Boolean,
        /** The controller is enrolled (the Hub confirmed it) and the Hub answered enrolled: ready. */
        val ready: Boolean,
        /** Device control can connect: paired (Wireless debugging) or connected. */
        val deviceControlPaired: Boolean,
        val check: Check?,
        val nowMs: Long,
        val setupStarted: Boolean = false,
    )

    data class View(val step: Step, val reason: String = "")

    fun step(f: Facts): View {
        if (f.ready) return View(Step.READY)
        if (!f.setupStarted) return View(Step.INTRO)
        val code = f.code ?: return View(Step.HUB_CODE)
        when (code.result) {
            "unsupported", "refused" -> return View(Step.BLOCKED, code.reason.ifEmpty { "the Hub cannot make this device hands-off" })
            "failed" -> return View(Step.HUB_CODE, code.reason)
        }
        if (!code.usable(f.nowMs)) return View(Step.HUB_CODE)
        if (!f.controllerInstalled || !f.controllerSupportsHandsOff) return View(Step.CONTROLLER, code.apkError)
        if (f.deviceOwner) return View(Step.ENROLL)
        if (!f.deviceControlPaired) return View(Step.DEVICE_CONTROL)
        val c = f.check ?: return View(Step.CHECK)
        if (!c.ok) return View(Step.CHECK, c.reason)
        if (c.alreadyOwner) return View(Step.ENROLL)
        blocker(c)?.let { return View(Step.BLOCKED, it) }
        if (c.accounts.isNotEmpty()) return View(Step.ACCOUNTS)
        return View(Step.OWNER)
    }

    /** What Android allows only to change by hand, said before anybody signs out of anything ("" none). */
    fun blocker(c: Check): String? = when {
        c.otherOwner.isNotEmpty() -> "Another app (${c.otherOwner}) is the device owner of this device, so Android allows no second one."
        c.profileOwner || c.users > 1 -> "Android allows this only with one user on the device: remove the other users and the work " +
            "profile (Settings > Users), then open this screen again."
        else -> null
    }

    fun code(text: String?, requestId: String): Code? {
        val o = text?.let { runCatching { MiniJson.obj(it) }.getOrNull() } ?: return null
        if (o.str("request_id") != requestId) return null
        return Code(o.str("result"), o.str("reason"), o.str("binding"), o.str("hub_root"), o.long("expires_at_ms"), o.str("apk"),
            o.str("apk_error"))
    }

    fun check(text: String?): Check? {
        val o = text?.let { runCatching { MiniJson.obj(it) }.getOrNull() } ?: return null
        @Suppress("UNCHECKED_CAST")
        val accounts = (o["accounts"] as? List<Any?>).orEmpty().mapNotNull { a ->
            (a as? Map<String, Any?>)?.let { (it["type"] as? String).orEmpty() to (it["name"] as? String).orEmpty() }
        }
        return Check(o.bool("ok"), o.str("reason"), o.bool("already_owner"), o.str("other_owner"), o.bool("profile_owner"),
            o.long("users").toInt(), accounts)
    }

    /** The controller serves the hands-off steps (a v0.35.5 controller does not: it is updated first). */
    fun supportsHandsOff(status: String?): Boolean =
        status?.let { runCatching { MiniJson.obj(it) }.getOrNull() }?.let { it.long("handsoff") >= 1 } == true

    fun deviceOwner(status: String?): Boolean =
        status?.let { runCatching { MiniJson.obj(it) }.getOrNull() }?.bool("device_owner") == true

    /** Device control is paired or connected (the controller's status). */
    fun paired(status: String?): Boolean {
        val dc = status?.let { runCatching { MiniJson.obj(it) }.getOrNull() }?.obj("device_control") ?: return false
        return dc.bool("paired") || dc.str("state") == "READY"
    }

    /** A friendly name for an account type in the list (the type itself otherwise). */
    fun accountLabel(type: String, name: String): String {
        val kind = when (type) {
            "com.google" -> "Google"
            "com.xiaomi" -> "Mi account"
            else -> type
        }
        return if (name.isEmpty()) kind else "$kind: $name"
    }
}
