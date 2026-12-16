# Android app updates

Back to the [README](../../README.md).

The Minion app on Android updates itself. The Hub sends the update, the Worker inside the app downloads and verifies
it, and the app installs it with Android's PackageInstaller. On Android 12 and newer Minion requests a
silent update if the verified candidate and device meet Android's requirements. Android can still refuse
or require confirmation. An automatic update uses the Hub policy and waits for idle sessions.

## Before the first update

Install the first APK by hand, as before: from a PC `adb install -r minion-android-<version>.apk`, or open the APK on
the device. The **Copy the ADB command** block of **Workers > Add worker** gives the exact command. Updates keep the
pairing and the sessions' state.

A silent update needs **Install unknown apps** allowed for Minion. While it is missing, the Minion screen shows
**Allow Minion to install apps**, whatever the update setting, and the device panel of the Worker page names it as
the layer that blocks a silent update. If nobody allowed it, Android shows its own setting and then its confirmation
in the same flow the first time Minion installs. From a PC, this command does the same:
`adb shell appops set cc.nasz.minion REQUEST_INSTALL_PACKAGES allow`. A dedicated device needs none of this
([Dedicated Android devices](android-dedicated-devices.md)).

## What happens during an update

```
 Hub: Update (or auto)        Worker in the app                      App (Kotlin)              Android
 ─────────────────────        ─────────────────                      ────────────              ───────
 worker_update vX.Y.Z  ─────► download minion-android-X.Y.Z.apk
                              verify the Sigstore signature of the
                              release and the APK's SHA-256
                              stage it in the app's private storage
                              wait until no client is attached and
                              no agent is busy (unless Update now)
                              hold new sessions, hand over  ───────► run apk-verify again,
                                                                     check package, version
                                                                     code and the pinned
                                                                     signing certificate,
                                                                     record the session id,
                                                                     stream + hash into a
                                                                     PackageInstaller session ─► install, stop the app
                                                                                                 MY_PACKAGE_REPLACED
                                                                     reconcile the result,
                                                                     start the Worker again  ◄──
 Version column: X.Y.Z ◄───── reconnect; kept sessions restored
```

The Workers page and the Minion screen show each step:

- downloading and verifying the signed release, then verified;
- waiting until the terminal sessions are idle (no client attached, no agent busy), with the reason;
- waiting for Android's 60 s gap between silent updates;
- installing on the device, after which the app restarts;
- waiting for Android's confirmation: Android asks on the device (Android 10 or 11, or when Android does not allow
  this update silently). Its confirmation opens once when the Minion screen is open and unlocked, otherwise from one
  notification ("Confirm the Minion update ..."). A confirmation already shown is never shown again by itself;
- the outcome (below). The Version column shows the new version once the Worker reconnects.

**Sessions restart.** Installing a new APK stops every process of the app: tmux, every shell and every program
running in them. Sessions marked **Keep after restart** come back with their name, folder and start command, but
not the programs that were running. The Hub shows this beside the buttons, with no second confirmation: "Update
installs when no client is attached and no agent is busy; Update now installs at once. The app restarts: the
programs in its N sessions end; kept sessions come back." **Update now** also advances an update that already waits
for an idle moment, without downloading it again. New sessions are held only around the install itself.

## When the device is locked

If Android aborts an eligible silent install with "Permission denied" while the
device is locked and before showing a prompt, Minion can wait until the next
normal unlock to try once more. This wait frees the terminal sessions. The retry
checks the current lock state, signed update, permissions, idle state and update
policy again. Restarting Minion does not grant another retry.

The retry does not open a confirmation prompt. If Android still needs approval,
the Hub reports `silent_retry_requires_confirmation`. A declined or cancelled
request does not trigger a retry. Managed recovery takes precedence on an
enrolled device. These rules apply to the Worker already running on the device.

## Recovery on a managed device

With **Automatic** updates, an enrolled [Minion controller](android-dedicated-devices.md)
can finish a Worker upgrade if Android refuses the silent install with
`INSTALL_FAILED_ABORTED: Permission denied` before showing a prompt. The Worker,
controller and Hub must all support managed Worker updates. An open prompt, a
cancellation or a refusal by the person at the device stops recovery.

The Hub checks the release again and transfers the signed APK through Minion files.
The administrator who selected Automatic must still be allowed to manage updates,
write files and install apps. The controller accepts a separate, short-lived
authorization for that exact upgrade. Ordinary app installation permission alone
cannot upgrade Minion. The Worker waits for idle before handing the update to
the controller. The Hub checks the controller's signed result and the Worker's
reconnection on the requested build before recording success.

If the device is still running an earlier version that cannot install the first
upgrade, this recovery path is unavailable until the updated Worker and controller
are installed and enrolled. Use **Device controller** on the Worker page to check
enrollment.

## Outcomes

An attempt is reconciled after a restart (stored results, the session Android still holds, the installed version)
before anything is cleaned up, on the device and in the Worker. A refusal is never inferred from elapsed time.

| Outcome | Meaning | Next |
|---|---|---|
| `installed` | the new version is installed | |
| `declined` | declined in Android's confirmation (`declined_on_device`) | press **Update** again |
| `cancelled` | cancelled on the device or from the Hub | press **Update** again |
| `interrupted` | the attempt was cut off (for example by a restart) | press **Update** again |
| `os_blocked` | blocked by Android: a verifier such as Play Protect or a device policy; the blocking package is named | check what blocked it on the device, then retry the update |
| `os_permission_denied` | Android refused the installation | check the automatic update and managed app job on the Worker page |
| `aborted_unknown` | aborted by Android with no named cause | retry the update from the Hub |
| `incompatible` | this build cannot install on the device | choose another release |
| `failed` | another failure, with the reason | retry the update from the Hub |

`minion worker_update_status --worker-id <id> --json` shows the state with `reason_code`, `next_action`, the
installer of record (`installer`) and update owner (`update_owner`) of the app, and the attempt: its id, state,
Android's status and message, the blocking package, whether a confirmation was requested and whether it appeared.
`app_install_status` reports the installer and update owner too. The state `waiting_approval` means the legacy Ask
setting of the device waits for **Install update** on the Minion screen; it is never reported as an Android
confirmation.
The state `up_to_date` (with the attempt id) means the release is, or carries, the build the app already runs:
nothing was installed and nothing failed. `worker_update` then answers `up_to_date: true` with a reason such as
"up to date: v0.35.4 (release v0.35.5 carries this build)"; the Worker page and **Update all outdated** show
"Already up to date", and the Hub's automatic update counts the attempt as done.

## Who controls updates

**On the Hub, per Worker** (the **App updates** panel of the Worker's page). Administrators choose:

- **Automatic**: the Hub sends each new release; the app installs it when no client is attached and no agent is
  busy.
- **Manual**: one **Update** on the Hub installs it.
- **Off**: the Hub never updates this Worker, through the API as well.

The panel shows everyone who sees the Worker, its owner included, the policy in force and why, for example
"Updates from the Hub now: automatic — from the Unattended preset, by <administrator>". The effective policy is
decided in this order:

1. an explicit **Off** set on the Hub;
2. an explicit **Manual** set on the Hub, or the device's legacy **Ask on this screen** setting until a Hub policy
   is assigned;
3. **Automatic**: set on the Hub, or the [Unattended preset](android-apps.md#the-unattended-preset);
4. Manual, when nothing was assigned.

Assigning a Hub policy or the Unattended preset moves a device's legacy Ask once to Hub Manual and the app to
Automatic, delivered live and confirmed by the app (the panel says whether the app confirmed it). A later policy
change by an administrator replaces the stored Hub choice. Every change is written to the Hub's audit log
(`worker_app_update_set`), and so is every update request (`worker_update`) and, for automatic updates, each send
and result (detail `auto=true`).

**On the device** (the Minion screen, **Updates**):

- **Automatic**: the default.
- **Off**: the app installs nothing and the Worker stops offering updates (`remote_update=off`), at once. The device
  setting always wins over the Hub.
- **Ask on this screen** is the legacy choice: it is offered only while it is still the setting, and the next Hub
  policy moves it as described above.

To turn automatic updates off for one Worker, set **Manual** or **Off** in its **App updates** panel, or **Off** on
the device, which the Hub cannot override.

## Release discovery on the Hub

The Hub finds newer Android builds by itself, also builds newer than the one its own image ships, so a phone gets an
update without a Hub update.

- With the update check on (`update_check`, channel `update_channel`), the Hub lists the published releases (30
  seconds after start, then hourly while any Android Worker's effective policy is Automatic, otherwise daily, and at
  once when the channel or the update check changes), with cached conditional requests. It verifies the signed
  metadata of each APK, never the APK itself, and skips drafts, prereleases, releases without an APK and builds whose
  protocol the Hub does not speak ("update the Hub first").
- It takes the highest verified build in the channel above the build the device runs: from a full `vX.Y.Z`
  release's signed component map, or from an APK-only `android-vX.Y.Z` release. A release that only carries an
  older APK forward is sent as the release that built it. A build published only as such a carried copy is offered
  only to an app that announces `self.update.component.v1`; an older app shows "update the app by hand once".
- Every path uses the same answer: automatic updates, **Update**, **Update all outdated**, the pages and **Add
  worker**.
- With release discovery off, nothing is contacted: an explicit **Update** still sends the Android build that ships
  with the Hub, and automatic updates send nothing.

**Automatic attempts are remembered.** Each attempt is stored per Worker and build, so a Hub restart neither repeats
nor forgets it. A temporary download failure (the release host unreachable, `download_unavailable`) is
retried by itself, after 1 hour, 6 hours and 24 hours, then the attempt is exhausted. An offline device just waits
and uses no retry. Except for managed recovery above, a confirmation on the device, a refusal, a bad signature, a rollback or an unclear outcome is
shown and waits for **Update**. Success is recorded when the device reconnects with the new build. An explicit
**Update**, or a new build, starts a new attempt.

**Update all outdated** updates every outdated Worker, eight at a time; the Hub starts the others as these finish
(an offline Worker waits up to 24 hours) and shows each queued or skipped Worker with the reason.

The **App updates** panel shows **Release check** (last check, channel, next check, or "off (update_check)"),
**Newest for this worker** (the build, or exactly why there is none) and **Automatic update** (the attempt and its
next retry).

## Checks before anything is installed

1. The Worker verifies the release's Sigstore signature: `release.yml` for a `vX.Y.Z` release,
   `android-release.yml` for an APK-only `android-vX.Y.Z` release. It checks the APK's SHA-256 against the signed
   `checksums.txt`. It refuses an older or the same version, and a component build that the signed release does not
   hold.
2. The app runs `minion worker apk-verify` again, offline. It requires exactly those bytes while it streams the APK
   into the install session, the package `cc.nasz.minion`, a higher version code, and exactly one signer: the
   pinned release certificate (`android/signing-cert.sha256`).
3. Android itself refuses an APK with another signer or a lower version code.

## Limits

- A silent update needs Android 12 or newer and Android's eligibility for this app (the device panel reports it for
  Android 12 to API 37, unknown for later releases). Android 10 and 11 always show one system dialog per update.
- Android allows one silent update every 60 seconds; the app waits and says so.
- A device policy that forbids unknown sources blocks updates.
- No downgrade. To go back, release a higher version built from good source and install it, or install it by hand
  with `adb install -r minion-android-<version>.apk`. Uninstalling loses the pairing.
- A debug build, or one signed with another key, cannot update itself.
- Updates need the same signing key forever. Keep the key backup.
- Play Protect may scan or stop an update: the outcome is `os_blocked` with the blocking package. Leave it on.
- The app does not yet count failed Worker starts after an update. If a new version does not start, install a fixed
  version by hand.

To install other apps on the device the same way, see [Installing Android apps](android-apps.md). For a Xiaomi
device see [Android on HyperOS](android-hyperos.md).

Back to the [README](../../README.md).
