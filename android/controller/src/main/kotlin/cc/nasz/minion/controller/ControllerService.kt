// The controller's Binder interface for the Minion app (ControllerContract): bound only with the signature
// permission, and every transaction checks that the caller is the Minion app's package. It moves bytes and
// statements; the authority of every privileged operation is the Hub's signature, which ControllerJobs
// verifies. A process of the app's UID (a terminal) reaching this interface can therefore stage bytes and
// read job states, nothing more.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.Service
import android.content.Intent
import android.os.Binder
import android.os.IBinder
import android.os.Parcel
import android.os.ParcelFileDescriptor
import cc.nasz.minion.shared.ControllerContract
import cc.nasz.minion.shared.MiniJson

class ControllerService : Service() {
    private val binder = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code == INTERFACE_TRANSACTION) return super.onTransact(code, data, reply, flags)
            data.enforceInterface(ControllerContract.DESCRIPTOR)
            val answer = if (!callerIsMinion()) {
                MiniJson.write(linkedMapOf("code" to ControllerContract.CODE_CALLER, "reason" to "only the Minion app may use the controller"))
            } else {
                val jobs = ControllerJobs.get(applicationContext)
                when (code) {
                    ControllerContract.TX_STATUS -> jobs.status()
                    ControllerContract.TX_STAGE -> {
                        val id = data.readString().orEmpty()
                        val gen = data.readInt()
                        @Suppress("DEPRECATION")
                        val pfd = data.readParcelable<ParcelFileDescriptor>(ParcelFileDescriptor::class.java.classLoader)
                        val size = data.readLong()
                        val sha = data.readString().orEmpty()
                        val intent = data.readString().orEmpty()
                        if (pfd == null) MiniJson.write(linkedMapOf("code" to ControllerContract.CODE_STAGING, "reason" to "no file"))
                        else jobs.stage(id, gen, pfd, size, sha, intent)
                    }
                    ControllerContract.TX_COMMIT -> jobs.commit(data.readString().orEmpty(), data.readInt(), data.readString().orEmpty())
                    ControllerContract.TX_JOB -> jobs.job(data.readString().orEmpty())
                    ControllerContract.TX_CANCEL -> jobs.cancel(data.readString().orEmpty())
                    ControllerContract.TX_PACKAGES -> jobs.packages(data.readString().orEmpty())
                    ControllerContract.TX_BRIDGE_START -> {
                        val dc = cc.nasz.minion.devicecontrol.DeviceControl
                        if (!dc.available) MiniJson.write(linkedMapOf("code" to "not_available", "reason" to "device control is not in this controller build"))
                        // Gate B #21: the app's launch-scoped token, so the bridge comes back with the same token after
                        // the controller restarted or was replaced (an older app sends none: a new one is made).
                        else dc.get(applicationContext).startBridge(data.readString().orEmpty())?.let { MiniJson.write(linkedMapOf("token" to it)) }
                            ?: MiniJson.write(linkedMapOf("code" to cc.nasz.minion.devicecontrol.DeviceControl.BRIDGE_START_FAILED,
                                "reason" to "the device control bridge could not start"))
                    }
                    ControllerContract.TX_BRIDGE_CONNECT -> {
                        val dc = cc.nasz.minion.devicecontrol.DeviceControl
                        val pfd = if (dc.available) dc.get(applicationContext).connectBridge() else null
                        reply?.writeString(MiniJson.write(linkedMapOf("ok" to (pfd != null))))
                        if (pfd != null) reply?.writeParcelable(pfd, android.os.Parcelable.PARCELABLE_WRITE_RETURN_VALUE)
                        return true
                    }
                    ControllerContract.TX_BRIDGE_STOP -> {
                        val dc = cc.nasz.minion.devicecontrol.DeviceControl
                        if (dc.available) dc.get(applicationContext).stopBridge()
                        MiniJson.write(linkedMapOf("ok" to true))
                    }
                    ControllerContract.TX_BRIDGE_SHARE -> {
                        val dc = cc.nasz.minion.devicecontrol.DeviceControl
                        if (dc.available) dc.get(applicationContext).observeShare(data.readString().orEmpty().ifEmpty { null })
                        MiniJson.write(linkedMapOf("ok" to true))
                    }
                    ControllerContract.TX_HANDSOFF_SETUP -> {
                        val dc = cc.nasz.minion.devicecontrol.DeviceControl
                        if (dc.available) dc.get(applicationContext).setSetup(data.readString() == "1")
                        MiniJson.write(linkedMapOf("ok" to dc.available))
                    }
                    ControllerContract.TX_HANDSOFF_SHELL -> when (data.readString()) {
                        "check" -> HandsOff.check(applicationContext)
                        "owner" -> HandsOff.makeOwner(applicationContext)
                        else -> MiniJson.write(linkedMapOf("ok" to false, "code" to "bad_request", "reason" to "unknown step"))
                    }
                    ControllerContract.TX_HANDSOFF_ENROLL -> {
                        val (statement, why) = Setup.adopt(applicationContext, data.readString().orEmpty(), data.readString().orEmpty(),
                            data.readString().orEmpty())
                        if (statement != null) MiniJson.write(linkedMapOf("statement" to statement))
                        else MiniJson.write(linkedMapOf("code" to ControllerContract.CODE_NOT_ENROLLED, "reason" to why))
                    }
                    ControllerContract.TX_HANDSOFF_CONFIRM -> {
                        val why = Setup.confirm(applicationContext, data.readString().orEmpty())
                        if (why.isEmpty()) {
                            // Ready: the setup mode of device control ends (Device control itself stays as the owner set it).
                            val dc = cc.nasz.minion.devicecontrol.DeviceControl
                            if (dc.available) dc.get(applicationContext).setSetup(false)
                        }
                        MiniJson.write(linkedMapOf("ok" to why.isEmpty(), "reason" to why))
                    }
                    else -> return super.onTransact(code, data, reply, flags)
                }
            }
            reply?.writeString(answer)
            return true
        }

        private fun callerIsMinion(): Boolean {
            val uid = Binder.getCallingUid()
            return packageManager.getPackagesForUid(uid)?.contains(ControllerContract.WORKER_PACKAGE) == true
        }
    }

    override fun onBind(intent: Intent?): IBinder = binder
}
