# Installing Android apps

Back to the [README](../../README.md).

The Minion app on an Android Worker (a phone, a tablet or a TV box) installs other apps for you, without adb. You
copy the APK into the app's **Minion files** folder with [file transfer](file-transfer.md), then press **Install**
on the Hub (or run `minion apps install`). The app checks the APK and installs it with Android's PackageInstaller.
One Install means install: a new app or an update, with no checkbox and no extra question from Minion.

On an ordinary device Android itself may still ask a person to confirm (see
[When Android asks on the device](#when-android-asks-on-the-device)). A dedicated device enrolled with the Hub's
provisioning QR code installs with nobody at the device: see
[Dedicated Android devices](android-dedicated-devices.md).

## How to install an app

```sh
# 1. Copy the APK into Minion files. The Worker id alone needs no session
#    (with an older Hub or app use <android-worker-id>:<session>).
minion files push --target <android-worker-id> ./example.apk

# 2. Install it: a new app, or an update of the installed one.
minion apps install --target <android-worker> example.apk

# Wait for the outcome: exit 0 only when the app is installed.
minion apps install --target <android-worker> example-1.1.apk --wait

# One job, the jobs, the limits and the APK files of a folder.
minion apps status --target <android-worker> --id <job id>
minion apps status --target <android-worker> --dir apps

# Cancel one job.
minion apps cancel --target <android-worker> <job id>
```

- `--target` of `apps` is the Worker's id or its name; `--target` of `files` without a session is the Worker id.
  The path is relative to the Minion files folder (`apps/example.apk` for a file in a subfolder).
- Pushing the same APK twice reuses the identical file; changed bytes get a free name such as `example-1.apk`
  unless you pass `--overwrite`, and the push result names the destination
  ([File transfer](file-transfer.md#from-the-command-line)).
- **Install** installs a new app or updates an installed one (the same signer, a version that is not lower). The
  same version already installed reports `already_installed`. `--update-only` accepts only an update of an app that
  is installed already, `--reinstall` installs the installed version again, and `--allow-new` is the older name of
  the default install (kept for scripts). `--update-only` cannot be combined with the other two.
- The Hub authorizes and audits every install. With `MINION_HUB_URL` and `MINION_API_KEY_FILE` the commands call
  the Hub with that key. Without them, in a session of another Worker, the local Worker sends the request to its
  Hub: it is allowed for a session whose grant has the box **Install apps** (`apps_install`, see
  [Who may install](#who-may-install)). A session on the Android device itself is refused (see
  [Security trade-offs](#security-trade-offs)).
- **MCP**: `minion mcp` offers `app_install` and `app_install_cancel` as write tools (only with writes allowed, and
  subject to the standing allow rules of [`minion claude allow`](claude-code-standing-allow.md)), and
  `app_install_status` (with `id`, `dir` and `cursor`) as a read tool.
- **Web**: on the page of an Android Worker, owners and administrators find **Install an app from Minion files**.
  It lists the folders and `.apk` files of Minion files (**Up one folder**, **More files**) with an **Install**
  button per APK, the install jobs with their phase, cause and next action, and how large an APK can be copied and
  installed now with the free space. While a job runs the panel follows it until it ends.
- **On the device**: **Minion files** on the Minion screen lists the same folder with **Install** (the same queue,
  recorded as a local install) and **Export to Downloads** per APK. See the
  [Android README](../../android/README.md#minion-files).

## Jobs

Every install is a job with an id that survives restarts of the app and Minion updates. Several installs queue
instead of being refused or replacing each other, and a job that waits for a confirmation on the device does not
block the next one. The output always shows the job id, the phase, the cause and the next action.

| Phase | Meaning |
|---|---|
| `queued` | waits for its turn (with its place in the queue) |
| `checking` | the app copies and checks the APK |
| `installing` | Android installs it |
| `waiting_for_android` | Android asks a person on the device to confirm |
| `retry_scheduled` | the job is tried again later |
| `installed` | Android installed the app |
| `already_installed` | the same version was installed already |
| `failed` | Android or the handover failed; the reason says why |
| `cancelled` | cancelled with `minion apps cancel`; a job Android installed before the cancellation reached it reports `installed` |
| `expired` | nobody confirmed the install on the device within 30 minutes, or the app did not take the job within 2 minutes |
| `interrupted` | the app restarted and the job could not be recovered safely |
| `blocked` | a check refused the APK |

The `outcome` field keeps its earlier values for scripts: `installed`, `already_installed`,
`needs_confirmation_on_device` (phase `waiting_for_android`), `installing` (a running phase), `refused` (`blocked`)
and `failed` (`failed`, `cancelled`, `expired`, `interrupted`). The result also carries `reason_code`,
`next_action`, `source` (`hub` or `local`), the deadline, the package, the version code and name, the signer's
SHA-256, the APK's SHA-256 and size, and the installer of record and update owner of the app.

For an update-only job sent from the Hub on a personal device, Minion checks
the installed package, signer, target SDK, permissions and install source. When
it submits an eligible silent upgrade and Android asks for approval instead,
the job stops with `silent_update_requires_confirmation` without opening a
prompt. A silent upgrade that Android refuses with "Permission denied" reports
`os_permission_denied`. If eligibility changes before commit, the job reports
`silent_update_ineligible`. The device journal distinguishes a requested silent
upgrade from one that Android accepted. A normal install can still ask for
confirmation. The stricter `--unattended` option still requires an enrolled
controller.

**Exit status of `install`:** 0 for `installed`, `already_installed`, `needs_confirmation_on_device` and
`installing`; 3 for `refused`; 1 for `failed` or an error; 2 for a usage error. With `--wait` the command waits for
the job (`--timeout`, default 35 minutes): 0 only for `installed` or `already_installed`, 3 for `refused`, 1 for
`failed`, `cancelled`, `expired` or `interrupted`, and 4 when the wait ends first (the id is printed and the job
goes on). `minion apps cancel` exits 0 when the job is cancelled or the cancellation is on its way, 1 when the job
finished otherwise. `--json` prints the result.

A job that waited in the queue, and a lost Android confirmation that is recreated after Minion restarts, go on only
after the Hub confirms again that the person, key or grant that asked may still install apps on the device, for the
same enrollment and the same APK; otherwise the job ends with that reason. A recreated session keeps the original
30-minute deadline and happens at most once. The Worker keeps each final outcome until the Hub has recorded it in
its audit log and sends it again after a reconnect.

## When Android asks on the device

Android installs an app silently only in some cases: an update of an app whose installer of record is Minion (on
Android 12 and newer), or any install by the [Minion controller](android-dedicated-devices.md) of a dedicated
device. Otherwise Android asks once on the device. Minion adds no question of its own:

- When the Minion screen is open and the device unlocked, Android's own confirmation opens once.
- Otherwise Minion shows one notification per job, "Confirm the install of <app>": **Tap to open Android's
  confirmation.** Allow notifications with **Allow notifications** on the Minion screen. Without notifications the
  job still waits in the app and on the Hub; opening Minion opens the confirmation.
- If **Install unknown apps** is not allowed for Minion, Android shows its own setting for it in the same flow.
  **Allow Minion to install apps** on the Minion screen opens it directly whenever it is missing.
- Nobody confirms within 30 minutes: the job ends `expired` ("install it again").

`minion apps status` and the Worker page show the job as waiting for Android's confirmation with these next steps.
The capabilities in the device panel of the Worker page say for new apps, updates of installed apps and Minion's
own update whether Android installs silently, asks a person, is blocked (and by which layer) or is unknown.

## Checks before anything is installed

The Worker:

1. confines the path to the Minion files folder: relative, no `..`, no symbolic link on the way, a regular file
   named `*.apk`, at most 512 MiB;
2. checks the free space: an install needs room for three copies of the APK (four with its upload) besides the
   reserve of file transfers and what other queued installs still need (otherwise "not enough free space", next
   "free space on the device, then install again");
3. computes the file's SHA-256, keeps the job with an immutable copy, and hands it to the app.

The app:

1. copies the APK, from one open of the file, into its private storage and requires the copy to have the SHA-256
   and size of the request (a file changed after the request is refused); every later step reads this copy only,
   so the checks, the audit and the install see the same bytes;
2. reads the copy with Android's package manager: package name, version code, version name, label and signing
   certificate;
3. refuses the Minion app itself (Minion updates itself with its own [update path](android-updates.md));
4. looks up the specific package named by the APK. Minion declares visibility for phone and TV launcher apps to
   check the installed version and signer. It does not collect a list of installed apps. A previous successful install
   alone does not establish visibility. An update-only request stops if Android hides the package; a failed lookup
   is reported as such;
5. for an installed app: requires the same signing certificate (or a rotation the APK's signature lineage proves)
   and a version code at least as high; the same version is installed again only with `--reinstall`;
6. with `--update-only`: refuses an app that is not installed;
7. streams the copy into the install session.

Android itself then refuses an APK with another signer or a lower version than the installed app.

## The Unattended preset

An administrator makes an approved Android Worker unattended with one action: **Make unattended** in the
**Unattended** panel of its Worker page (op `worker_unattended_set`; **Remove Unattended** undoes it). It is one
policy for the whole device. Install, Update, Logs, Files and terminals work without it.
Anyone who may read the Worker sees the same state with `minion worker_unattended --worker-id <id>`
(alias `worker_unattended_panel`): `unattended`, `state` (`applied`, `pending`, `saved`, `unsupported` or empty),
`set_by`, `set_at`, the effective `update_mode` with `update_mode_source`, and the hidden-sessions facts.

- The device keeps its connection with the screen off: the app holds its wake lock on battery as well as on the
  charger ([Android on HyperOS](android-hyperos.md)).
- Pause work and Disconnect are not on the device's main screen, and its notification offers **Open controls**
  instead of Stop.
- Hidden sessions are allowed on that Worker where it has no choice of its own, so its owner can open a session at
  once; a refusal that stays in force (a Hub setting, the Worker's own Refuse) is shown with the result.
- Diagnostics are shared with its owner and administrators ([Troubleshooting](troubleshooting.md#android-diagnostics)).
- Hub updates of the Minion app become automatic unless an explicit Off or Manual is set
  ([Android app updates](android-updates.md#who-controls-updates)).

The Hub stores who assigned it and when, sends it on the Worker's existing connection (frame `hub.policy`, Worker
feature `hub.policy.v1`) and shows whether the device applied it, has it pending, gets it when it connects, or runs
an app too old to take it. The preset can be assigned only to a Worker the Hub has seen connect as Android. The
preset does not make an ordinary device install silently: an install that Android wants confirmed still waits for
a person there, and the job says that the device has no controller.

## Who may install

| Caller | Authority |
|---|---|
| Administrator | every Android Worker |
| Owner | own Android Workers |
| API key | only when its scope names the action `app_install`; a key with "everything", a wildcard or the file actions has none. **Create an automation key for this Worker** on the Worker page makes a key for that Worker only with view, file list and pull, file push and app install |
| Session on another Worker | only through a Control grant with the box **Install apps on** the device (`apps_install`, default off): `minion apps install` (or the MCP tool) in the session, without a Hub API key, goes there through the local Worker. **Send files to target** never implies it. A session without such a grant is refused with `forbidden` |
| Worker identity | none |
| A session on the Android device itself (local socket) | none: the Worker refuses `app_install` that does not come through the Hub |

**Your rights here** on the Worker page shows what you may do on that Worker (view and type in sessions, list and
pull files, push files, install apps), each as the Hub decides it, with the reason of a refusal.

Tick **Install apps on** the device when you add the grant on **Access > Add access** (it needs Control), or later
with **Edit** on the grant's row. Install apps works on the Worker itself: the grant needs no shared session for it.
Pushing into the Worker's Minion files folder without a session (`--target <worker id>`) is for the owner, an
administrator or an API key that names the file actions; a session pushes to `<worker>:<session>` with its grant:

```sh
minion files push --target <android-worker-id>:<session> ./example.apk
minion apps install --target <android-worker> example.apk
```

The action `app_install` implies nothing and nothing implies it: `operate` does not allow an install, and neither
does `file_write`.

**Audit.** The Hub writes every request to its audit log (action `app_install`): the Worker, who asked, the
package, the version code, the signer's SHA-256 and the outcome, by job id, also an outcome that arrives later (a
late success after an expiry is recorded as a correction). File contents are never logged.

## Security trade-offs

- **Installing an app is powerful.** An installed app runs with its own permissions and can start at boot. Give
  `apps_install` only to sessions you would let install software on the device, and API keys the action
  `app_install` only when needed.
- **Updates can be silent.** Whoever may run `app_install` on the Worker can replace an app Minion installed (on a
  dedicated device, any app) with a newer version signed with the same key. The signer check keeps a different key
  out.
- **Sessions on the device itself.** Every terminal session of the Android Worker runs as the Minion app's user
  and can write the app's private files. The Worker refuses an install that does not come through the Hub, and the
  app's own Install uses a key that only the app and its Worker process hold, but do not run untrusted agents in
  sessions of an Android Worker that installs apps. On a dedicated device the controller runs as its own app user,
  and a file a terminal writes never authorizes a managed install.
- **The switch on the device wins.** With **Install unknown apps** turned off for Minion, Android asks for it again
  on the next ordinary install; the Hub cannot turn it back on.
- **Play Protect** may scan an APK or block an install; the job then reports the blocking reason. Leave it on.
- **Uninstalling is manual**: Minion does not remove apps. On a dedicated device `minion device packages hide` hides
  an app ([Package operations](android-dedicated-devices.md#package-operations)).

See also [File transfer](file-transfer.md), [Android app updates](android-updates.md),
[Access: who reaches what](access.md) and the [Android README](../../android/README.md).

Back to the [README](../../README.md).
