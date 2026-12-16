// The controller's device admin receiver, protected by BIND_DEVICE_ADMIN (only the system reaches it). On a
// provisioning flow without the Android 12+ activities, setup runs from the provisioning-complete callback.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.admin.DeviceAdminReceiver
import android.app.admin.DevicePolicyManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.PersistableBundle

class AdminReceiver : DeviceAdminReceiver() {
    override fun onProfileProvisioningComplete(context: Context, intent: Intent) {
        Setup.remember(context, extrasOf(intent))
        Setup.runAsync(context)
    }

    companion object {
        @Suppress("DEPRECATION")
        fun extrasOf(intent: Intent?): Map<String, String?> {
            val b: PersistableBundle? = if (Build.VERSION.SDK_INT >= 33) {
                intent?.getParcelableExtra(DevicePolicyManager.EXTRA_PROVISIONING_ADMIN_EXTRAS_BUNDLE, PersistableBundle::class.java)
            } else {
                intent?.getParcelableExtra(DevicePolicyManager.EXTRA_PROVISIONING_ADMIN_EXTRAS_BUNDLE)
            }
            b ?: return emptyMap()
            return b.keySet().associateWith { k -> b.getString(k) }
        }
    }
}
