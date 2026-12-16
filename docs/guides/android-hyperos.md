# Android on Xiaomi HyperOS: setup and recovery

Back to the [README](../../README.md).

This page is for a Minion Worker on a Xiaomi, Redmi or POCO phone or tablet with HyperOS (or MIUI). HyperOS adds
its own app limits on top of Android's battery rules. Do the setup below once on the device, then manage the device
from the Hub. The [Android README](../../android/README.md) describes the app itself.

## Setup, once on the device

1. **Join the Hub.** Scan the invitation QR code or type the code (see
   [Pairing](pairing.md#scan-the-qr-code-with-the-android-app)). Joining asks for nothing but the camera when you
   scan. Approve the device on the Hub.
2. **Battery.** On the Minion screen, press **Battery: allow Minion to run unrestricted** and allow it. The
   button is shown only while Android still optimizes Minion's battery use. It opens Android's exemption request,
   or the battery optimization settings when Android has no request page (or for a copy installed from Google
   Play). If you refuse, Minion keeps working and does not ask again; screen-off reachability can then be worse.
3. **HyperOS settings.** On a Xiaomi device the Minion screen shows **HyperOS: keep Minion running**. It shows these
   three steps:
   1. **Autostart**: in Minion's app settings turn on Autostart.
   2. **Battery saver**: choose **No restrictions** for Minion.
   3. **Recents**: open Recents, long-press Minion and lock it, so that clearing Recents does not close it.

   Android does not tell apps these vendor settings, so the Minion screen and the Hub show them as unknown, even
   after you set them.
4. **Optional: notifications.** **Allow notifications** on the Minion screen lets Minion show one notification
   when Android asks to confirm an install. Without it Minion still runs and installs; a pending confirmation then
   waits in the app and on the Hub.
5. **On the Hub (administrator):** open the device's Worker page and press **Make unattended** in the
   **Unattended** panel (see [Unattended preset](android-apps.md#the-unattended-preset)). The device then keeps its
   wake lock on battery as well, hides Pause work and Disconnect from its main screen, allows hidden sessions,
   shares diagnostics with its owner and administrators and is updated automatically from the Hub.

You do not need Developer options, USB debugging, **Install via USB**, a Mi account or a connected PC for any of
this. Leave Play Protect in its normal state. Minion installs apps and its own updates with Android's
PackageInstaller, never through adb, so the HyperOS **Install via USB** switch does not affect them.

## What the Minion screen tells you

The **Power** line shows the facts Android reports: battery use (unrestricted, optimized or unknown), charging,
device idle, background restricted and keep-awake (whether Minion holds its wake lock), then the last network
change and the last Hub heartbeat. On a Xiaomi device it adds "HyperOS autostart and Recents lock: unknown (Android
does not report them)". The Hub shows the same facts in the device panel of the Worker page, also while the
device is offline (last known).

Minion holds one partial wake lock while the Worker runs: on an Unattended device on battery and charger, on other
devices only while charging. It renews it every five minutes (each hold lasts at most ten minutes) and releases it
on Stop, on Disconnect, when a start fails and when the device stops being eligible.

## Recovery

Start on the Hub: the Worker page shows the last disconnect (the transport reason the Hub saw, and the confirmed
cause or "unknown"), the device panel and the **Diagnostics** panel with the last hour of connection and app
records ([Troubleshooting](troubleshooting.md#android-diagnostics)). Then find the case below.

| What you see | Cause | What to do |
| --- | --- | --- |
| Offline after the screen turned off, back when the screen turns on | Android or HyperOS suspended Minion or its network | Do steps 2 and 3 of the setup. Make the device Unattended so the wake lock is held on battery too. Screen on, unlock, charger changes, network changes and a stale link each trigger a reconnect check by themselves. |
| Offline after clearing Recents or a cleaner app | HyperOS stopped the app | Lock Minion in Recents (setup step 3) and turn on Autostart. |
| Offline after an Android force-stop (Settings > Force stop) | Android delivers no start to a force-stopped app | Open Minion once on the device. Diagnostics record the force-stop. |
| Offline after a restart until someone unlocks | The device waits for its first unlock; Minion's credentials are only readable after it | Unlock the device once. Minion then connects without being opened. |
| "Android refused a start in the background" on the Minion screen | Android blocked the service start | Minion retries with a growing delay and starts when the app is opened. Do setup steps 2 and 3. |
| Connected, but takes no new work | **Pause work** is on | Press **Resume work** on the Worker's page in the Hub, or on the device. |
| Offline, the Minion screen says "Disconnected from the Hub on this device" | **Disconnect from the Hub (privacy)** was pressed | Only the device can undo it: press **Resume connection** on the Minion screen. |
| Stays stopped after a restart | Automatic start was disabled (an old saved choice survives updates) | Press **Enable: start now and after every restart** on the Minion screen. |
| An install or an update waits for "Android's confirmation" | Android requires a person for this install on an ordinary device | Open Minion on the unlocked device (the confirmation opens once) or tap the notification. A device with the Minion controller installs without it ([Dedicated Android devices](android-dedicated-devices.md)). |
| An update is "blocked by Android" or "aborted by Android (cause unknown)" | Play Protect or HyperOS stopped the install | Read the blocking package and reason in `minion worker_update_status`, then press **Update** again on the Hub. Minion never repeats a confirmation by itself. |
| Offline on a new network with a Hub address override | The saved IP address is wrong here | Minion falls back to the Hub's name by itself after a network change or repeated failures. To remove the override, press **Clear Hub address override and reconnect**. |

Remove the device from the Hub only when you mean to: a plain disconnect never erases the enrollment, and the
Worker page says whether the Worker reconnects by itself or needs an enrollment action.

See also [Installing Android apps](android-apps.md), [Android app updates](android-updates.md) and the
[Android README](../../android/README.md).

Back to the [README](../../README.md).
