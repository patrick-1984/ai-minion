# Dedicated Android devices: the Minion controller

Back to the [README](../../README.md).

An ordinary Android device may ask a person to confirm an app install: Android decides that, not Minion. A
**dedicated** (fully managed) device installs apps from the Hub with nobody at the device. It is enrolled once in its
setup wizard with a provisioning QR code from the Hub, and the small **Minion controller** app becomes its device
owner. An ordinary device never needs the controller: diagnostics, file transfer, terminals and ordinary app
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

## Enroll a device

You need: a new or reset device with Android 12 or newer and no data you want to keep, a Hub with the update check
on and a public URL (`MINION_PUBLIC_URL`), and a Hub release that publishes the signed controller APK.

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
when the Hub has no public URL. Minion never resets a device: never reset a device whose data you need. An
existing device owner or a vendor restriction can prevent enrollment.

If a step fails, setup continues by itself: the controller retries after 1, 2, 4, 8 and 16 minutes, then every 30
minutes, after a restart and when the Minion app connects to it. The Minion app keeps the join and retries every
minute until it is paired with that Hub. The setup screen says "Setting up Minion. This takes a minute; nothing
to do here." and then "Minion is set up." or "Minion setup continues by itself: <reason>".

A dedicated device joins like any other: usage monitoring on and terminal sessions shared with the Hub. Turn
sharing off on the device before you use [device control](android-device-control.md); package operations and
managed installs work with sharing on.

## Controller state

The Minion screen shows "Device controller: ready (device owner; installs need nobody at the device)" or the state
with its reason. The device panel of the Worker page shows the row **Device controller**:

| State | Meaning | Next |
| --- | --- | --- |
| not installed | an ordinary device | nothing; only fully managed devices have one |
| unsupported build | the controller is not signed with Minion's release key | remove it |
| unreachable | the controller did not answer | nothing: Minion asks it again |
| unprovisioned | not device owner, or the device was not enrolled with a Minion code | enroll a new or reset device with the Hub's dedicated device QR code |
| setting up | setup is not finished | nothing: setup continues by itself |
| unenrolled | the Hub has not confirmed the controller yet | nothing: the Worker sends it once connected |
| revoked | the Hub refused the controller (for example a second enrollment) | make a new provisioning code for a fresh enrollment |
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
with Minion's release certificate and has a higher version code. Minion itself always updates through its own
signed update path ([Android app updates](android-updates.md)).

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
