// Android 12+ provisioning, policy compliance: the controller is device owner now and finishes setup (its key,
// the signed Minion app, the join and the enrollment, Setup.kt) while the setup wizard shows this screen. It
// always answers OK: device owner is in place, and an unfinished setup is retried by itself (an alarm, boot, the app's
// bind) and reported plainly instead of failing the whole enrollment. Nothing to tap.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.controller

import android.app.Activity
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.widget.TextView

class PolicyComplianceActivity : Activity() {
    private lateinit var text: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Setup.remember(this, AdminReceiver.extrasOf(intent))
        text = TextView(this).apply {
            gravity = Gravity.CENTER
            textSize = 18f
            setPadding(48, 48, 48, 48)
            text = "Setting up Minion. This takes a minute; nothing to do here."
        }
        setContentView(text)
        val main = Handler(Looper.getMainLooper())
        Thread({
            val outcome = Setup.run(applicationContext, launch = false)
            main.post {
                text.text = if (outcome.isEmpty()) "Minion is set up." else "Minion setup continues by itself: $outcome"
                setResult(RESULT_OK)
                main.postDelayed({ finish() }, if (outcome.isEmpty()) 500L else 3_000L)
            }
        }, "controller-setup").start()
    }
}
