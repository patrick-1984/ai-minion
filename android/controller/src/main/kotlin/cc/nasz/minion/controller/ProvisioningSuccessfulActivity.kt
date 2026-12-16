// After the setup wizard finished: opens the Minion app once (an activity start from this visible activity),
// so that its service starts and joins the Hub with the code setup handed over. Nothing to tap.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.Activity
import android.content.ComponentName
import android.content.Intent
import android.os.Bundle
import cc.nasz.minion.shared.ControllerContract

class ProvisioningSuccessfulActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Setup.runAsync(applicationContext)
        runCatching {
            startActivity(Intent(Intent.ACTION_MAIN)
                .setComponent(ComponentName(ControllerContract.WORKER_PACKAGE, "${ControllerContract.WORKER_PACKAGE}.MainActivity"))
                .putExtra(ControllerContract.EXTRA_FROM_CONTROLLER, true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }
        finish()
    }
}
