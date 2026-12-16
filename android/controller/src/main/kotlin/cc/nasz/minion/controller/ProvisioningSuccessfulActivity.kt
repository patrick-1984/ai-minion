// After the setup wizard finished: setup continues (Setup.kt); it opens the Minion app once the signed app is
// installed and both handoffs are made, until the app confirms the pairing with the intended Hub (Codex verdict 5
// finding 3). Nothing to tap.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.Activity
import android.os.Bundle

class ProvisioningSuccessfulActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Setup.runAsync(applicationContext)
        finish()
    }
}
