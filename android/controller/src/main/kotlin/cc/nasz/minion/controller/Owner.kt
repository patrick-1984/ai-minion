// The controller's authority as Android reports it now (plan AND-05: "Test isDeviceOwnerApp and actual user
// scope within the controller").
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.Context
import android.os.Process
import android.os.UserManager

object Owner {
    fun admin(context: Context) = ComponentName(context, AdminReceiver::class.java)

    fun dpm(context: Context) = context.getSystemService(DevicePolicyManager::class.java)

    /** Device owner of this device, acting in the system user (the user a fully managed device has). */
    fun isDeviceOwner(context: Context): Boolean {
        val dpm = dpm(context) ?: return false
        val system = runCatching { context.getSystemService(UserManager::class.java)?.isSystemUser }.getOrNull() ?: false
        return dpm.isDeviceOwnerApp(context.packageName) && system
    }

    fun user(): Int = Process.myUserHandle().hashCode()
}
