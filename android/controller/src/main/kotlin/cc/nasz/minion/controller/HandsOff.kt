// Make this device hands-off (DESIGN-15 item 1): an existing, set-up device becomes fully managed by the controller
// with nothing erased and without a PC. Android grants device owner on such a device only to `dpm
// set-device-owner` run as the shell user, with no account signed in and one user; the controller runs that itself
// over its own paired loopback adb (device control, setup mode). Only the fixed commands below ever run: never a
// caller's command. The Minion app shows the steps; the rules that read Android's answers are pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.content.Context
import cc.nasz.minion.devicecontrol.BridgeException
import cc.nasz.minion.devicecontrol.DeviceControl
import cc.nasz.minion.shared.MiniJson

/** What stands between this device and device owner, read before anybody signs out. */
data class HandsOffCheck(
    val accounts: List<Pair<String, String>>,
    val users: Int,
    /** Another app's device owner ("" none). */
    val otherOwner: String,
    val profileOwner: Boolean,
    val alreadyOwner: Boolean,
)

object HandsOffRules {
    const val ADMIN = "cc.nasz.minion.controller/.AdminReceiver"
    const val CMD_ACCOUNTS = "dumpsys account"
    const val CMD_USERS = "pm list users"
    const val CMD_POLICY = "dumpsys device_policy"
    const val CMD_OWNER = "dpm set-device-owner $ADMIN"

    private val ACCOUNT = Regex("""Account \{name=([^,}]*), type=([^}]*)\}""")
    private val DEVICE_OWNER = Regex("""Device Owner[^\n]*\n(?:[ \t]+[^\n]*\n)*?[ \t]+admin=ComponentInfo\{([A-Za-z0-9_.]+)/""")
    private val PROFILE_OWNER = Regex("""Profile Owner \(User \d+\)""")

    /** The signed-in accounts of `dumpsys account` (type, name), each once, at most 20. */
    fun accounts(dumpsys: String): List<Pair<String, String>> =
        ACCOUNT.findAll(dumpsys).map { it.groupValues[2].trim() to it.groupValues[1].trim() }.distinct().take(20).toList()

    /** The users of `pm list users` (a work profile is a user too). */
    fun users(list: String): Int = Regex("""UserInfo\{""").findAll(list).count()

    /** The package of the device owner in `dumpsys device_policy`, "" without one. */
    fun deviceOwner(dumpsys: String): String = DEVICE_OWNER.find(dumpsys)?.groupValues?.get(1).orEmpty()

    fun profileOwner(dumpsys: String): Boolean = PROFILE_OWNER.containsMatchIn(dumpsys)

    fun check(accounts: String, users: String, policy: String, ownPackage: String): HandsOffCheck {
        val owner = deviceOwner(policy)
        return HandsOffCheck(accounts(accounts), users(users).coerceAtLeast(1), if (owner == ownPackage) "" else owner,
            profileOwner(policy), owner == ownPackage)
    }

    /** `dpm` said it worked. */
    fun ownerSet(output: String): Boolean = output.contains("Success: Device owner set")

    /** One plain hint for Android's known refusals ("" none: the answer itself is shown). */
    fun ownerHint(output: String): String {
        val o = output.lowercase()
        return when {
            "accounts" in o -> "Android still sees an account on this device: sign out of every account (Mi account included), then try again."
            "several users" in o || "multiple users" in o -> "Android allows this only with one user: remove the other users and the work profile, then try again."
            "already set" in o || "already provisioned" in o || "device owner is already" in o ->
                "Another app is already the device owner of this device."
            "securityexception" in o || "not allowed" in o || "permission" in o ->
                "On HyperOS also turn on \"USB debugging (Security settings)\" in Developer options, then try again."
            else -> ""
        }
    }
}

object HandsOff {
    private fun shell(context: Context, command: String): String {
        val dc = DeviceControl.get(context)
        // A pairing made before (device control off) is reused: the setup mode is turned on here, not only by the
        // pairing screen (gate re-check finding 1).
        if (!dc.enabled && !dc.setup) dc.setSetup(true)
        val (_, out) = dc.setupShell(command)
        return out
    }

    private fun error(code: String, reason: String) = MiniJson.write(linkedMapOf("ok" to false, "code" to code, "reason" to reason))

    /** The preflight: accounts, users, owners. JSON for the app. */
    fun check(context: Context): String {
        if (!DeviceControl.available) return error("not_available", "device control is not in this controller build")
        if (Owner.isDeviceOwner(context)) return MiniJson.write(linkedMapOf("ok" to true, "already_owner" to true))
        return try {
            val c = HandsOffRules.check(shell(context, HandsOffRules.CMD_ACCOUNTS), shell(context, HandsOffRules.CMD_USERS),
                shell(context, HandsOffRules.CMD_POLICY), context.packageName)
            MiniJson.write(linkedMapOf("ok" to true, "already_owner" to c.alreadyOwner, "other_owner" to c.otherOwner,
                "profile_owner" to c.profileOwner, "users" to c.users,
                "accounts" to c.accounts.map { linkedMapOf("type" to it.first, "name" to it.second) }))
        } catch (e: BridgeException) {
            error(e.code, e.message ?: e.code)
        } catch (e: Exception) {
            error("internal", e.message ?: e.javaClass.simpleName)
        }
    }

    /** `dpm set-device-owner` for this controller. JSON: ok, output, hint. */
    fun makeOwner(context: Context): String {
        if (!DeviceControl.available) return error("not_available", "device control is not in this controller build")
        if (Owner.isDeviceOwner(context)) return MiniJson.write(linkedMapOf("ok" to true))
        return try {
            val out = shell(context, HandsOffRules.CMD_OWNER).trim().take(2000)
            val ok = Owner.isDeviceOwner(context) || HandsOffRules.ownerSet(out)
            MiniJson.write(linkedMapOf("ok" to ok, "output" to out, "hint" to if (ok) "" else HandsOffRules.ownerHint(out)))
        } catch (e: BridgeException) {
            error(e.code, e.message ?: e.code)
        } catch (e: Exception) {
            error("internal", e.message ?: e.javaClass.simpleName)
        }
    }
}
