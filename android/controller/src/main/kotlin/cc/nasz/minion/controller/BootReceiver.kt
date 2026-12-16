// Finishes an interrupted setup after a reboot (only the system's boot broadcast reaches it).
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_BOOT_COMPLETED) Setup.runAsync(context.applicationContext)
    }
}
