# Minion Worker for Android

Minion runs a Worker on the Android device and connects it to a Minion Hub.
The device hosts terminal sessions. Open them from the Hub using an account
authorized to operate this Worker.

## Sideload and connect

1. Download `minion-android-<version>.apk` and verify its digest against the
   signed release checksums. The same APK contains `arm64-v8a` and
   `armeabi-v7a` executables and requires Android 10 (API 29) or newer.
2. Open the APK on the device or run `adb install -r minion-android-<version>.apk`
   against the intended device. Find **Minion Worker** in the phone or Android
   TV launcher.
3. Make an invitation code under **Workers > Add worker** on the Hub and
   choose **Scan QR code** in the app and point the camera at the QR code on
   the Hub page; the app joins at once and the
   Hub page asks you to approve the device right there, with the six words to
   compare ([scan the QR code](../docs/guides/pairing.md#scan-the-qr-code-with-the-android-app)).
   Or choose **Use an invitation code** and type the Hub URL and the code; or
   **Sign in to a Hub**, enter the Hub URL and sign in (on Android TV with the
   QR code). Then approve the Worker on the Hub. The pairing code and the join
   token of earlier releases are retired.
4. To create a shell, enable hidden sessions in **Account > Sessions** if
   your Hub allows that choice. The device's terminal server is private to the
   app. Its sessions count as hidden, and a Hub administrator can disable them.

**Scan QR code** is shown only on a device with a camera (not on an Android
TV without one). It asks for the camera (and, once, for notifications) when
it opens, reads QR codes as soon as the camera runs, and
offers **Use the front camera** / **Use the back camera** when the device has
both. It uses the platform camera API and the ZXing decoder: no Google Play
services. The code goes to the Worker like a typed code; the scan screen
allows no screenshot and keeps no frame. A QR code that is not a Minion
invitation is refused with a message; **Type the code** opens the usual form.
The app opens no links: only its own scanner reads these QR codes.

Joining (scan, invitation code or sign-in) turns usage monitoring on and
shares the device's terminal sessions with the Hub, without a box to tick;
the join screen says so in one line, **What is shared?** shows the details,
and sharing can be changed later on the main screen. Security comes from the
Hub side: a device that joins with an invitation code waits there for
approval (compare its six key words) unless the invitation approves it at
once; a code from the Hub's sign-in page (`/register`) and a sign-in
registration wait under **Registration requests** and are confirmed with
their confirmation code.
On Hubs that support it, the Hub administrator
and Worker owner can see usage for every session, including unshared
sessions. That includes session names, folders, models, timing, token counts
and usage limits. This grants no access to terminal content or controls.
On an existing enrollment, **Review usage monitoring** shows the Hub
fingerprint, registration and owner before you accept locally.

**Pause** disconnects from the Hub and keeps the terminal sessions running.
**Resume** reconnects. Closing the screen leaves a running Worker in the
background: **OK, keep running in the background** and Back (Escape on a
keyboard) move the screen away and say so; they never stop the Worker.

**Starting by itself.** Once a Hub is set up the Worker is **Enabled** by
default: it starts after every device restart (on some devices after the
first unlock), after an app install or update, and when the app is opened.
One line below the status says what happens, for example "Running · starts
automatically" or "Stopped · disabled". Three separate buttons change it:

- **Stop Worker now** disconnects and closes the terminal sessions. The
  Worker stays Enabled, so it starts again after the next restart or app
  update; opening the app does not start it again until then.
- **Disable: do not start after a restart** leaves a running Worker running,
  but after the next device restart it stays stopped and does not talk to the
  Hub (an app update only interrupts a running Worker, which comes back).
- **Enable: start after every restart** turns starting by itself on again and
  starts a stopped Worker at once.

An install that chose **No** to the earlier "Start Minion when this device
turns on?" question, or cleared the checkbox, stays Disabled; every other
install becomes Enabled. Android or the device vendor may suspend or stop the
service; after a system force-stop Android delivers no restart broadcast
until the app is opened, which starts an Enabled Worker. The Worker's Go
connection uses its own TLS and proxy settings.

**Hub address override.** On a network whose DNS cannot resolve the Hub's
name, enter the Hub's IP address (for example `192.0.2.10`) in the optional
**Advanced: Hub address override** field of **Use an invitation code** or
**Sign in to a Hub**. The app takes the hostname from the Hub URL and passes `MINION_HUB_DIAL_ADDRESS=<hostname>=<address>` to the Worker on
every start, so it survives Worker, app and device restarts. Only the dial
address changes, with the same port: TLS SNI, the certificate name check and
the HTTP Host stay the hostname, and other hosts and a configured proxy are
dialled as before. The status screen shows the active override; **Clear Hub
address override** (while the Worker is stopped) and **Forget this Hub**
remove it. Only the Android build of the Worker reads this variable.

## Updates

From v0.24.0 the app updates itself when the Hub sends an update. On Android 12
and newer there is no dialog. Do this once: install the first APK with the
updater by hand (`adb install -r minion-android-<version>.apk`). Then open
Minion and allow **Install unknown apps** for it. The app offers this after the
Hub setup, as **Allow Minion to install updates**. From a PC:
`adb shell appops set cc.nasz.minion REQUEST_INSTALL_PACKAGES allow`.

**Updates: Automatic / Ask on this screen / Off** on the Minion screen
controls what the app does. **Off** also turns remote updates off in the
Worker. An update restarts the app, so every session restarts and only kept
sessions come back. The app installs only an APK that the Worker verified
against the signed release and that is signed with the pinned key in
`signing-cert.sha256`, with a higher version code. See
[Android app updates](../docs/guides/android-updates.md).

## File transfer

The app creates the private folder `Minion files` in the Worker's home
folder (`~/Minion files` in a terminal session, mode 0700, inside the app
sandbox, no storage permission). Every file transfer of this device uses
that folder and nothing outside it: a session working in `Minion files` or
below it sends and receives in its own folder, and every other session,
including one in `~` or a `su` shell elsewhere, sends and receives in
`Minion files` itself. Files pushed to an Android session land there, and
the Hub shows the folder as `Minion files/...`. The checkbox **Allow file
transfer (Minion files folder)** next to **Share terminal sessions with the
Hub** is on by default and runs `minion worker config set file_transfer on`
or `off`. Off refuses every later request with `files_disabled` and stops a
transfer that has not been published yet; the Hub cannot turn it back on.
The line under the checkbox shows the folder path, and a value of
`send_only` or `receive_only` set from a terminal session. When the Worker
finds no safe way to confine transfers on the device, it does not offer
file transfer and the line says **Not supported on this device**.

## Installing other apps

An APK pushed into `Minion files` can be installed on the device without adb:
`minion apps install --target <worker> <path in Minion files>` (add
`--allow-new` for an app that is not installed yet). The first install of an
app asks on the device: the Minion screen shows an **Install <app>** button
(D-pad) and a notification. Updates of apps that Minion installed run
silently on Android 12 and newer. Minion refuses itself, a downgrade and an
APK signed with another key than the installed app. See
[Installing Android apps](../docs/guides/android-apps.md).

## Rooted devices

The Worker, terminal server and initial shells run under the Minion app UID.
If you use a root manager and have granted Minion Worker access there, you
can invoke the manager's elevation command, such as `su`, inside a live
terminal session. Manage or revoke the grant in the root manager. A grant can
apply to every terminal session under the app UID, so give shell access only
to operators you trust with that grant. The same APK works on a device with
no root manager.

## Build and sign

Use JDK 17 on PATH and the Android SDK platform 35 and build-tools 35.0.0.
The Gradle wrapper pins the Gradle version and distribution checksum. Run
these commands from the repository root.

```sh
scripts/android/build-native.sh --fetch-ndk --version v0.17.0 --out /tmp/minion-native
scripts/android/build-apk.sh v0.17.0 /tmp/minion-native /tmp/minion-unsigned.apk
```

The native output directory must be new or empty. The build verifies the
pinned NDK and source archives, then checks the Bionic DNS import and
16 KiB ELF alignment for both Worker executables. The packaging script
compares every packaged native executable with the verified build output.

The release workflow builds the unsigned APK, then signs it in a separate
runner before release checksums are generated. The repository secrets
`MINION_ANDROID_KEYSTORE_BASE64` and `MINION_ANDROID_KEYSTORE_PASSWORD` hold
the dedicated PKCS12 release key and its password. Keep an encrypted owner
backup of the key and password. Installing an update over an existing copy
requires the same signing identity. The certificate SHA-256 is published in
[signing-cert.sha256](signing-cert.sha256).

For a local release signing run, set `MINION_ANDROID_KEYSTORE` and
`MINION_ANDROID_PASSWORD_FILE` to the private input files.

```sh
scripts/android/sign-apk.sh /tmp/minion-unsigned.apk v0.17.0 /tmp/minion-android-0.17.0.apk
scripts/android/verify-apk.sh /tmp/minion-android-0.17.0.apk v0.17.0
```

## Device checks

Before validating a projector or any older Android device, identify its
model and record the API level and application ABIs.

```sh
adb shell getprop ro.product.model
adb shell getprop ro.build.version.sdk
adb shell getprop ro.product.cpu.abilist
adb shell getconf PAGE_SIZE
```

Use the exact signed APK on an ARM64 phone, a true 32-bit ARMv7 device, the
target Android TV, and an ARM64 device or emulator with 16 KiB pages.
Join a scratch Hub by hostname and approve the Worker, create a shell from a
normal opted-in account, then type and read output. Verify the policy denial
with hidden sessions disabled. Use remote-only D-pad navigation on the TV,
confirm key words and the code are shown in full, and finish the pairing.
Test pause, resume, stop, backgrounding, restart after boot and an in-place
same-signer upgrade. If root access has been granted outside the app, verify
a user-entered elevation command inside a pane while a second pane still
starts as the app UID.
