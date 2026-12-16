// Android 12+ provisioning: the controller asks for a fully managed device (dedicated-device enrollment) and
// keeps the QR code's admin extras for setup. No screen of its own.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.Activity
import android.app.admin.DevicePolicyManager
import android.content.Intent
import android.os.Bundle

class ProvisioningModeActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Setup.remember(this, AdminReceiver.extrasOf(intent))
        val result = Intent().putExtra(DevicePolicyManager.EXTRA_PROVISIONING_MODE, DevicePolicyManager.PROVISIONING_MODE_FULLY_MANAGED_DEVICE)
        setResult(RESULT_OK, result)
        finish()
    }
}
