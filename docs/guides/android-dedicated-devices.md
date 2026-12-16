# Dedicated Android devices: the Minion controller

Back to the [README](../../README.md).

An ordinary Android device may ask a person to confirm an app install: Android decides that, not Minion. A
**hands-off** (fully managed) device installs apps from the Hub with nobody at the device: the small **Minion
controller** app is its device owner. A device you already use becomes hands-off from the Minion app itself, with no
PC ([Make an existing device hands-off](#make-an-existing-device-hands-off)); a new device can also be enrolled
during its first setup with a provisioning QR code from the Hub. An ordinary device never needs the controller: diagnostics, file transfer, terminals and ordinary app
installs work without it ([Installing Android apps](android-apps.md)).

## The Minion controller

The controller is a separate signed package, `cc.nasz.minion.controller` ("Minion controller"), published as
`minion-android-controller-X.Y.Z.apk` next to the Minion app and signed with the same release certificate. It has
its own app identity (its own Android user ID), no launcher, no shell and no terminals. It holds the device owner
role, commits managed installs and package operations, and holds the optional adb pairing of
[device control](android-device-control.md). Terminal sessions of the device run as the Minion app and cannot use
the controller's powers or read its keys.

Every privileged action follows one path: the Hub decides who asked (the person, API key or grant), binds a
short-lived signed authorization to the exact APK digest or package operation, the provisioned controller and its
enrollment, and sends it on the Worker's existing connection. The controller verifies the authorization and the
bytes it installs, keeps the job and result across restarts and signs its result for the Hub. A file written by a
terminal can never authorize a managed install.

## Make an existing device hands-off

The way for a device that is already set up and running Minion. Nothing is erased and no PC is needed; the device
keeps its apps and data. You need Android 12 or newer, the Minion app of this release or newer, and a Hub of this
release or newer with the update check on (it names the signed controller APK).

Start it from either side:

- on the Hub, Worker page of the device: **Make hands-off** (the Worker's owner or an administrator, the same
  permission as Install). The device opens **Make this device hands-off**, or shows a notification that opens it;
  the result says which;
- on the device: Minion > **Set up this device** > **Make this device hands-off**. Minion also offers it where an
  install waits for a tap on the device.

The screen shows one step at a time, each with one button; it goes on by itself where nothing is to do:

1. **One-time code from your Hub**: Minion asks its Hub for a single-use enrollment code for this device (24
   hours) and the Hub's key. An older Hub says "update the Hub" here, before anything changes on the device.
2. **Install the Minion controller** (or update an older one): Minion downloads the controller of the Hub's
   release, checks its SHA-256 from the signed checksums, its package and its release signer, and installs it.
   Android asks once to confirm.
3. **Pair device control**: turn on Developer options if needed (About > tap the OS version or Build number 7
   times), then in Developer options > Wireless debugging tap "Pair device with pairing code" and type the code and
   port in the pairing screen, which opens beside Settings. A device paired before skips this step.
4. **Accounts**: Android makes an app the device owner on a device that is already set up only while no account
   is signed in and the device has one user. Minion reads this first. If another app is device owner, or there are
   other users or a work profile, it says so before you sign out of anything. If accounts are signed in, it lists
   them (on HyperOS the Mi account too) and opens Settings > Accounts: sign out for now.
5. **Make hands-off**: the controller runs `dpm set-device-owner cc.nasz.minion.controller/.AdminReceiver` over its
   own paired loopback adb on the device. Android's answer is shown as it is, with a hint for known refusals (on
   HyperOS: also turn on "USB debugging (Security settings)").
6. **Confirmed by your Hub**: the controller makes its key and signs its enrollment with the one-time code; the Hub
   binds the key to this Worker and answers with its signed confirmation, and only then does the controller trust
   that Hub. The screen says **This device is hands-off**.

Then sign back in to your accounts (**Sign back in to your accounts**, also offered when a step stops). Wireless
debugging may stay on for [device control](android-device-control.md) or be turned off: hands-off installs do not
need it. An install that waited for a tap before: install it again from the Hub, it now goes through the controller.

The steps work with session sharing on: the controller uses its adb pairing only for its own fixed setup commands
here, never for sessions. An interrupted setup continues where it stopped when the screen opens again; an expired
one-time code is replaced by itself.

## Enroll a new device with a QR code

For a new device, during its first setup. You need Android 12 or newer, a Hub with the update check on and a public
URL (`MINION_PUBLIC_URL`), and a Hub release that publishes the signed controller APK. A device that is already set
up uses [Make an existing device hands-off](#make-an-existing-device-hands-off) instead.

1. On the Hub, as an administrator, open **Workers > Add worker**. Under **Dedicated Android device (fully
   managed)** press **Make the provisioning QR code**.
2. On the device's first setup (welcome) screen, tap six times and scan the code. Nothing to type.
3. The device downloads the controller, makes it device owner, then installs the Minion app of the same release
   (after checking its SHA-256 from the release's signed checksums and its release signer), hands it the join and
   the enrollment, and opens Minion once after the setup wizard. The Worker joins the Hub approved at once.

The code works once, for 24 hours. It holds the controller's download address and SHA-256, the Minion app's
SHA-256, the release signer, the Hub's address and key, a single-use invitation code (approved at once, owned by the
administrator who made it) and a single-use enrollment secret. **What the code holds** on the result page shows
the same list.

The Hub refuses to make a code, and says why, when the update check is off ("the Hub cannot verify the release's
APKs"), on a development build that serves no release, when the release has no signed controller or app APK, and
when the Hub has no public URL. An existing device owner or a vendor restriction can prevent enrollment.

If a step fails, setup continues by itself: the controller retries after 1, 2, 4, 8 and 16 minutes, then every 30
minutes, after a restart and when the Minion app connects to it. The Minion app keeps the join and retries every
minute until it is paired with that Hub. The setup screen says "Setting up Minion. This takes a minute; nothing
to do here." and then "Minion is set up." or "Minion setup continues by itself: <reason>".

The Android join screen explains usage reporting for shared and unshared sessions. A fresh setup shares terminal sessions.
Turn sharing off on the device before you use [device control](android-device-control.md). Package operations and
managed installs work with sharing on.

## Controller state

The Minion screen shows "Device controller: ready (device owner; installs need nobody at the device)" or the state
with its reason. The device panel of the Worker page shows the row **Device controller**:

| State | Meaning | Next |
| --- | --- | --- |
| not set up | an ordinary device | Make hands-off (Worker page) or Set up this device (Minion), if installs should need nobody at the device |
| unsupported build | the controller is not signed with Minion's release key | remove it |
| unreachable | the controller did not answer | nothing: Minion asks it again |
| unprovisioned | the controller is not the device owner, or not confirmed by the Hub yet | Make this device hands-off |
| setting up | setup is not finished | nothing: setup continues by itself |
| unenrolled | the Hub has not confirmed the controller yet | nothing: the Worker sends it once connected |
| revoked | the Hub refused the controller (for example a second enrollment) | Make this device hands-off again |
| ready | device owner, enrolled, set up and confirmed by the Hub | |

## Managed installs

On a device whose controller is **ready** (and a Hub that manages controllers), every app install from the Hub,
the CLI or MCP goes through the controller: no Android confirmation, no notification, also with the screen locked.
The Worker page's **Install** and `minion apps install` work as on any device. An install you start in the app's
**Minion files** browser on the device stays an ordinary install.

```sh
minion files push --target <android-worker-id> ./example.apk
minion apps install --target <android-worker> example.apk --unattended --wait --json
```

`--unattended` asks for exactly that: the install is done by the device's enrolled controller with nobody at the
device, or refused before anything shows on the device (`controller_required`: "an unattended install needs this
device's Minion controller ... nothing was shown on the device"). It needs a Worker that announces
`android.controller.v1`; an older Hub or Worker refuses it. Without `--unattended`, a device without an eligible
controller installs the ordinary way.

The Hub audit records the job outcome with `controller=verified` when the controller's own signed result was
checked (`controller=unverified` otherwise).

A newer controller is installed the same way (`minion apps install` of the controller APK): only when it is signed
with Minion's release certificate and has a higher version code. The controller can also finish a [managed Worker upgrade](android-updates.md#recovery-on-a-managed-device) when the Hub separately authorizes it. An ordinary install job cannot replace the Worker.

## Package operations

The Worker's owner, an administrator or an API key whose scope names `app_install` can list packages, hide and
unhide them and read the power state, through the controller, with shared sessions and without debugging:

```sh
minion device packages list --target <android-worker>
minion device packages hide org.example.app --target <android-worker>
minion device packages unhide org.example.app --target <android-worker>
minion device power --target <android-worker>
```

- Each operation is signed by the Hub for that device. The result names the backend (`device_owner`), the
  outcome (`ok`, `refused`, `unsupported` or `failed`), a reason code and the effective state of the package
  (hidden or visible, enabled or disabled, system). `--json` prints it.
- Exit status: 0 ok and verified; 3 refused or unsupported; 1 failed, an error, or ok without the controller's
  signed result; 2 usage.
- `disable` and `enable` answer `unsupported` ("a device owner cannot disable an app on Android; hide or unhide it
  instead"): Android gives a device owner no general per-app disable.
- Protected packages are never hidden: Minion, the controller, the Android system, System UI, Settings, Phone,
  Google Play services, the Play Store, the package installer and the permission controller.
- A terminal session is refused: package operations come from the owner or an administrator at the Hub (or their
  API key), never from a session. The op is `device_packages`. A device without an enrolled controller answers
  `unsupported`.

See also [Installing Android apps](android-apps.md), [Android on HyperOS](android-hyperos.md) and the
[Android README](../../android/README.md).

Back to the [README](../../README.md).
