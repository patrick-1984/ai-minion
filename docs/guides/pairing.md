# Adding a Worker and choosing what the Hub sees

Back to the [README](../../README.md).

A Worker runs alone (Solo) until you give it a Hub. The way to join it to a Hub is an **invitation code**: the Hub's Add worker page makes a code like `MN-7K3Q-9FXT` and shows the one line to run on the new machine, `minion worker up --server <Hub address> --code <code>` ([invite a Worker with a code](#invite-a-worker-with-a-code)). The code and the Hub check each other in the exchange; the code itself never travels. Without a code, a Worker [registers itself by a sign-in](#register-a-worker-by-a-sign-in) at your identity provider, and the request waits under **Registration requests** until it is approved; a person can also [sign in in the browser first](#register-a-machine-from-the-browser-first), on the Hub's page `/register`, and get a code for a machine that is set up later. A small device that cannot use a code (ESP32, OpenWrt) joins with a [one-time key for a small device](#a-one-time-key-for-a-small-device), and the Worker can still show a [pairing code](#pair-with-a-pairing-code) that you type into the Hub. After that you choose which of the machine's sessions the Hub may see. Install the Worker first: [Linux](../install/worker-linux.md), [macOS](../install/worker-macos.md), [Docker](../install/worker-docker.md), [Windows preview](../install/worker-windows-preview.md).

## Invite a Worker with a code

In the Hub open **Workers**, **Add worker**, and use **Invite with a code**:

- **Name** (optional): the Worker's name and the name of the invitation in the list. The Hub gives the Worker this name whatever name it announces; a second Worker of the same code gets `-2`, `-3` and so on. Without a name the Worker keeps the name it announces.
- **Valid for**: 1 hour unless you choose otherwise. A user may choose up to 1 week; an administrator may also type any validity in hours, days or weeks (`3d`, `6w`) or choose **Unlimited**. The validity only stops new enrollments: a Worker that has enrolled keeps working.
- **Number of machines**: 1 unless you choose more, at most 100 (an administrator: 1 000 000). A code for one machine has the form `MN-XXXX-XXXX`; a code for several machines is longer, `MN-XXXX-XXXX-XXXX`.
- **Kind** (administrators only): **Private** (the Worker joins your space) or **Infrastructure** (a shared Worker that only an administrator can reassign).
- **Approve the Worker at once** (administrators only, off unless you turn it on): a Worker that uses the code is approved without waiting for you, as long as you are an active administrator when it does. Leave it off unless you trust every machine that may get the code.

The page shows the code and the one line with it, with a copy button, and the installer commands of this Hub's release that install `minion` first and pass the code on. Copy the line and run it on the machine that should become a Worker:

```sh
minion worker up --server https://hub.example.com --code MN-7K3Q-9FXT
```

The code is then in the shell history and the process list of that machine. To keep it out of them, run the command without `--code`: in a terminal it asks `Invitation code (press Enter to sign in instead):` on the controlling terminal, also when its standard input is a pipe, as in `curl ... | sh`. For programs and machines without a terminal:

- `--code -` reads the code from the first line of standard input (the Android app hands the code over this way);
- `MINION_CODE_FILE=<file>` reads it from a private file of the user who runs the command; the file is read once and left where it is. The environment variable `MINION_CODE` is refused: a code is never taken from the environment or the config file.

Without a terminal and without one of these (or `--register`), `worker up` stops, names them and changes nothing. The Worker keeps the code in memory only; it writes it nowhere and never prints or logs it. It enrolls with the Hub at the address (the code is the password of a CPace exchange, so the Hub that answers is the Hub that made the code, whatever certificate it shows), prints `Hub checked by invitation code. Registered as <name>. Waiting for approval on the Hub.` with the Hub fingerprint as six words, and is **pending** until its owner or an administrator approves it ([Approve a new Worker](#approve-a-new-worker)), unless the invitation approves it at once. `minion worker status` and `minion worker verify-hub` report the Hub check as `code`.

- **Wrong codes.** A wrong code for one machine retires that code at once; a code for several machines is retired after 1000 wrong guesses. A used-up, expired, revoked or retired code fails, and so does a code after a rotation of the Hub's master key ([Hub identity](hub-identity.md)), which retires every code that can still be used. A re-issue of the Hub certificate leaves codes usable.
- **A lost answer.** When the connection ends after the Hub enrolled the Worker and before the Worker heard it, run the same command again with the same code: the Worker gets its own Worker back, and on a retry it accepts only the Hub it authenticated the first time. The Hub keeps a used code for that for at most 24 hours after its last use. After that, the owner or an administrator issues a new code for that Worker with `minion worker_enrollment_reissue --worker-id <id>` (only for a Worker that never connected); only that Worker's key can use it, and it enrolls nothing new. A Worker that was removed is never admitted again.
- **Show a code again.** The **Invitations** page lists the codes by their first four characters, with their state, kind, uses and validity, and never shows a code. **Show code** on an unused code shows it again to its creator or an administrator, after a new sign-in made for that invitation every time: a local account types its password, an account of an identity provider signs in at the provider again. A session that is merely signed in shows nothing, an API key never gets a code, and every reveal is in the audit log (`invitation.reveal`). **Revoke** ends a code; Workers that enrolled with it keep working.
- **From the command line.** `minion invitation_create` (with `--validity`, `--max-uses`, `--kind`, `--approve-at-once`, `--label`, `--worker-name`), `minion invitation_list` and `minion invitation_revoke` against the Hub ([API keys and MCP](api-keys-and-mcp.md)) do the same; `invitation_create` answers with the code and the line to run. No operation makes an invitation key.

The current Hub's commands show the usage disclosure before the commands
that accept it. Running one with `--accept-usage` (Windows installer
`-AcceptUsage`) accepts monitoring for that enrollment. The Hub administrator
and Worker owner can see metadata for shared and unshared sessions, such as
names, folders, models, timing, token counts and usage limits. This acceptance
grants no access to terminal content or controls. Sharing and personal
bucket choices do not narrow usage coverage.

A new Worker on a Hub that requires usage monitoring waits for local
acceptance if you enroll it without the flag. Run `minion worker config usage`
on the Worker to review the current enrollment and
`minion worker config usage --accept` to accept it. Previously enrolled
Workers keep their console access and can accept from the same command.
Android displays the disclosure and accepts from the app. An older Hub
keeps its previous enrollment behavior.

A Worker older than this release cannot use a code: update it first (the installer commands of the page install the current release). The Hub makes no join token (`mnj1-...`) and no reusable invitation key any more. One made before the upgrade still works until it expires or is revoked, except that a Worker of this release is refused a one-time key, also inside a join token ([one-time key for a small device](#a-one-time-key-for-a-small-device)).

## Register a Worker by a sign-in

A Worker without an invitation code can register itself: the person signs in at the identity provider the Hub uses ([OIDC](oidc.md#workers-that-register-themselves)), and the request waits under **Registration requests** until it is approved. Nothing has to be made on the Hub for each machine. A machine that has not signed in appears nowhere on the Hub.

**On the Hub, once.** An administrator chooses, per identity provider, the e-mail domains whose accounts may register Workers: **Identity & sign-in**, **Domains allowed to register Workers** (one per line; empty turns self-registration through that provider off), or `minion oidc_registration_policy_set --provider-id <id> --domains example.com`. For the provider of the `MINION_OIDC_*` settings the list can also be given as `MINION_OIDC_REGISTRATION_DOMAINS=example.com,example.org`; it then comes before the stored list, which cannot be changed while the variable is set. The same page has the settings of self-registration: how many days a request waits for approval (`registration_pending_days`, 7 unless you change it) and how many open requests one account may hold (`registration_max_open_per_identity`, 5). On a Hub without an identity provider, `registration_local_accounts` lets a local Hub account register a Worker (off unless you turn it on).

**On the machine.** Run the one command with the Hub address and press Enter at the code prompt, or give `--register`, which also works without a terminal:

```sh
minion worker up --server https://hub.example.com --register
```

The Worker must be able to check the Hub: a TLS certificate that this computer trusts for the Hub's address (no redirect, no HTTP proxy in the path), or the Hub fingerprint (`--hub-fingerprint`, [give the Worker the Hub fingerprint](#give-the-worker-the-hub-fingerprint)). Otherwise it stops and asks for an invitation code or the fingerprint (read it with `minion hub identity --words` on the Hub host; the tray's Connect dialog and the Android app's sign-in and invitation-code forms have an optional **Hub key** field for it). A Worker that checked the Hub by its fingerprint shows a Hub page address only at the Hub address it was given: on such a Hub, set `MINION_PUBLIC_URL` to that address when it is not the one the Hub's pages use. When the Hub offers several identity providers, the command asks which one. Then it shows how to sign in, in one of two ways that the Hub chooses:

- **The provider's device page.** When the provider allows the device grant for the Hub's application ([OIDC](oidc.md#workers-that-register-themselves)), the machine shows the provider's address, a sign-in code and a QR code of the address: open it in a browser on any device (a laptop, a phone), enter or confirm the code and sign in. The Hub asks the provider for the code and receives the sign-in from the provider itself; the machine never talks to the provider and never holds a token.
- **The Hub page.** When device login is not set up at the provider, or fails, or the sign-in code expires unused, the machine shows the address of the request's page on the Hub (`https://hub.example.com/register/<id>`) and its QR code instead. The person signs in there with the provider (or with a local Hub account, where that is allowed, only over HTTPS). The page shows nothing of the Hub before the sign-in and makes no Hub session.

In a graphical session the command also opens the address in the default browser (not with `--no-browser`, not from a remote shell); it prints the address in every case. After the sign-in the machine asks nothing more: it shows the account that signed in and a **confirmation code** of six digits (`Confirmation code: 482-107`), and waits for the approval. `worker up` then hands the request to the Worker service and only then says that the window can be closed; `minion worker status` shows the sign-in, the account and the confirmation code at any time. A sign-in whose account may not register (a domain that is not allowed, an e-mail address the provider does not mark as verified, a refusal at the provider) is shown on the machine with its reason, and another account can sign in. A Hub older than this release answers "this Hub must be updated for self-registration".

**Approve.** The menu **Registration requests** lists the requests that wait, with the Worker's name, the account, the source address, the platform, the time and the Worker's fingerprint words; its entry has a count badge, and every page of an administrator shows a line while requests wait. Both refresh themselves.

- An **administrator** sees every request with its confirmation code (compare it with the machine), and approves with one click. The owner of the new Worker is the Hub user the account is linked to; for an account without a Hub user it is this administrator, or another user chosen in the same step.
- A **user** sees only the requests of their own account, which is linked to their Hub user, and approves by typing the confirmation code the machine shows. The Hub never shows that code to a user. After five wrong codes only an administrator can approve the request.
- The **registration page** of a request (the address the machine showed for the Hub page) has the same controls for a signed-in user who may approve it, so a person who registers their own machine finishes on one page.
- From the command line or MCP: `minion registration_request_list`, `minion registration_request_approve --id <id> --worker-fingerprint <52 characters> [--confirmation-code 482-107] [--owner-id <user>]`, `minion registration_request_reject --id <id>`.

An approved Worker is usable at once, with nothing more to do on the machine; it connects and shows `Registered as <name>. Connected.` **Reject** is shown on the machine. A request that nobody decides expires after `registration_pending_days` days. The Worker keeps no secret while it waits and continues the same request after a restart or a lost connection.

The Worker of the [Claude desktop app](claude-desktop.md) registers the same way: its `minion_connect` and `minion_status` tools show the address, the sign-in code and later the account and the confirmation code in the conversation.

The tray ("Connect to a Hub...", **Sign in**) and the Android app ("Sign in to a Hub") run the same registration and show the address, the sign-in code and later the account and the confirmation code; on Android TV they are shown with the QR code on the screen ([tray](tray.md)).

The client and the browser need: the machine reaches the Hub; the browser that signs in reaches the provider (device page) or the Hub (Hub page); the Hub reaches the provider. The guarantees and limits are in [security](../security.md#self-registration).

## Register a machine from the browser first

A person can sign in first and set the machine up later, with a code: useful when opening an address on the machine is awkward, and for a person who may register Workers but has no Hub account or may not make invitations. It works with the identity providers through which Workers may register ([above](#register-a-worker-by-a-sign-in)), with the same domains and the same settings; nothing else is set up on the Hub. A local Hub account does not use it: its holder makes an [invitation code](#invite-a-worker-with-a-code).

**In the browser.** Open `https://hub.example.com/register` (a public page; no Hub session is needed and none is made), type a name for the machine if you like, and choose **Sign in and get a code** (with several providers, one button per provider). After the sign-in at the provider the page shows the account, the code once, and the command with it, to be run within 1 hour:

```sh
minion worker up --server https://hub.example.com --code MN-7K3Q-9FXT
```

The code is for one machine, makes a private Worker and is never approved at once. An account whose e-mail address may not register (a domain that is not allowed, an address the provider does not mark as verified, a refusal at the provider) gets no code and is told why. Each code counts as an open request of the account (`registration_max_open_per_identity`) until it expires or its request is decided. No operation of the API, the command line or MCP makes such a code: an API key carries no sign-in.

**On the machine.** Run the command, or give the code at the prompt, with `--code -` or with `MINION_CODE_FILE`, as for every invitation code. The code checks the Hub (no certificate or Hub fingerprint is needed) and does not make a Worker; it turns into the registration request of the account that signed in. The machine prints `Hub checked by invitation code.`, `Pre-registered by <account>.`, `Registration requested as <name>.` and the confirmation code, and waits for the approval. From here it is a registration like the one above: the request waits under **Registration requests** for `registration_pending_days` days, is approved by an administrator with one click or by the user with the confirmation code, and gets its owner by the same rules; the Worker keeps waiting after a restart or a lost connection. When the answer of the Hub is lost, run the same command again with the same code. A Worker older than v0.28.0 cannot wait for an approval: the Hub tells it to update before it uses the code, and the code stays usable. A code that is not used within its hour expires with its request, and so does one after a rotation of the Hub's master key: sign in again for a new code.

## Pair with a pairing code

Here the Worker shows a code and you type it into the Hub. On the machine that should become a Worker, as the Unix user whose sessions you serve:

```sh
minion worker pair --server https://hub.example.com --hub-fingerprint <the 52 characters from the Hub host>
```

In a terminal without `--hub-fingerprint`, the Worker first asks for the Hub's fingerprint ([give the Worker the Hub fingerprint](#give-the-worker-the-hub-fingerprint)). Then it shows a code like `MN-K7Q4-XY12` and waits. A Worker that runs (`minion worker run`, the service) with a Hub address, no pairing and no invitation key does the same by itself: it prints the code on the console and in the log, and connects as soon as the code is entered, without a restart. In the Hub, open **Workers**, choose **Add worker**, type the code (capital or small letters, with or without hyphens) and, if you like, a name. The Hub and the Worker confirm each other with the code, and the Worker appears in your space as a **private Worker**: it belongs to you. It starts **pending**: see [Approve a new Worker](#approve-a-new-worker).

- The code box shows the **Hub fingerprint** (six words and 52 characters) of the Hub that answered, "confirmed by the pairing code: the Hub shows the same words on Workers > Add worker", and the **Worker fingerprint**. The code itself confirms the Hub: the code is the password of the CPace exchange, whose session id is the hash of both hellos, and the Hub's hello carries its key, so the code entered in your Hub completes only with your Hub's key. Compare the words with the Add worker page if you like; nothing has to be restarted. A Hub older than 0.12.0 answers only after the code was entered, so the box then has no Hub line.
- The code is valid for 10 minutes; a fresh one is shown when it expires or the Hub rejects it. It is printed on the console and in the log, so keep those logs private. (The other deliberately printed secret is the Hub's generated first administrator password, see [security](../security.md#credentials).)
- The Worker does not rely on the Hub's TLS certificate when it pairs: it checks the Hub's fingerprint, and it pins the Hub's identity key (since 0.7.0 the pin is the Hub's root key, and the Hub proves it with a certificate, see [security](../security.md#two-keys-a-sealed-root-and-a-short-lived-operational-key)). A Worker can therefore pair through a proxy or a tunnel whose certificate it does not trust.
- `minion worker join https://hub.example.com --hub-fingerprint <52 characters>` is the same, and also keeps the address and the fingerprint in the Worker's config file so that the Worker service connects to that Hub afterwards. A service that is already running keeps the address it started with: restart it.
- A paired Worker refuses with `already_paired`. `--new-code` creates a new Worker key, wipes the old enrollment, revokes the old identity at its Hub and pairs again, after a confirmation unless you give `--yes`.
- `minion worker setup` does the same inside its wizard.

The pairing handshake has not had an independent cryptographic review yet; see [security](../security.md).

### Give the Worker the Hub fingerprint

Since 0.11.0 a Worker can be told which Hub it may pair with. It then refuses any other Hub before the code is used, whatever answers at the address and whatever certificate it shows. Read the fingerprint **on the Hub host**, not on a web page:

```sh
minion hub identity --words
docker exec <hub container> minion hub identity --words
```

It prints six words (the **Hub fingerprint**), the 52 characters (the full fingerprint) and ready lines for a Worker. The six words are words from the BIP39 English word list (not a BIP39 mnemonic) for the first 66 bits of the fingerprint. A Hub before 0.11 has no `--words`: use the 52 characters that `minion hub identity` prints.

Where a fingerprint is asked, give six words, separated by `-`, spaces or commas, in any letter case, or the 52 characters. The first four letters of each word are enough; a shorter token must be a whole word. The Worker always compares all six words. For copying and automation use the 52 characters.

- **The setting** `hub_fingerprint`: `--hub-fingerprint`, `MINION_HUB_FINGERPRINT` or the config file. A malformed value stops the Worker from starting. `minion worker join` and the setup wizard save it together with the Hub address.
- **The prompt.** `minion worker pair`, `join` and `setup` in a terminal without the setting show "NEW HUB - ENTER ITS FINGERPRINT", before any network check and before anything is changed. Enter alone asks again; `skip` pairs without the check; the end of input aborts.
- **Unattended** (a service or a container without the setting): the Worker still pairs on first use, as before; the code confirms the Hub it is entered in, and `minion worker status` and the Hub show the Hub check as `not verified` (nobody compared the key with the Hub host).

If another Hub answers, the Worker prints "HUB FINGERPRINT DOES NOT MATCH - NOT PAIRED" with the expected and the answering words, stores nothing and ends (exit status 1). Either the value or the address is wrong, or something in between answers in the Hub's place. If you already typed the code in the Hub, remove the pending Worker there that does not show this Worker's fingerprint.

When pairing succeeds, the box "MINION WORKER PAIRED" shows, in this order: the **Owner** ("Not your account? Run: minion worker reset"), the Hub fingerprint as words and 52 characters with "It matched the fingerprint you gave." or "Confirmed by the pairing code ...", the [TLS path](reverse-proxy.md#what-a-worker-reports-behind-a-proxy), and the Worker fingerprint as words and 52 characters. Check the owner line: a correct Hub fingerprint does not prove which account claimed the Worker.

An older Worker treats `--hub-fingerprint` as an unknown flag and ignores `MINION_HUB_FINGERPRINT` without a word.

### Check a paired Worker: `verify-hub`

```sh
minion worker verify-hub <the 52 characters, or the six words>
```

It needs no running Worker. If the value matches the paired Hub, the Hub is recorded as checked. If it does not match, the mismatch is stored (a quarantine): the command prints "HUB FINGERPRINT DOES NOT MATCH - NOT CONNECTING" and exits with status 1, and the Worker does not connect to that Hub, also after restarts. A running Worker of v0.11.0 or later drops its connection within its next poll; the command says so only once that Worker confirmed it, and otherwise tells you to check `minion worker status`. A running older Worker cannot apply the check: the command then changes nothing and asks you to stop it first (`minion worker down`). A Worker that is not paired exits with status 1.

The quarantine ends only with `verify-hub <the 52 characters>` of the paired key (six words are not enough here) or with `--forget` below. The setting `hub_fingerprint` never ends it, also when it names the paired key.

On a paired Worker the setting `hub_fingerprint` is compared in the same way at every start. A value that names the key this Worker was checked with, or any key the Hub moved through since by verified signed master-key rotations, still connects and logs a warning to update the setting.

To give up a disputed pairing, remove it (like `ssh-keygen -R`) and pair again:

```sh
minion worker verify-hub --forget --pinned <the 52 characters of the pinned key>
```

`--pinned` must name the pinned key exactly (`minion worker status` shows it). The Worker never trusts that key again by itself: the removal is recorded in the state directory, `invite_key` is removed from the config file, and a start does not enroll again from an invitation key that is still configured (a mounted `MINION_INVITE_KEY_FILE`, `--invite-key`); it stops with a message instead. Pair again with `minion worker pair --hub-fingerprint <value>`, or run `minion worker reset` before you enroll with a new invitation code.

### If pairing is interrupted

Pairing is **idempotent per pairing code and Worker key**. If the connection ends after the Hub accepted the code but before the Worker recorded the result (a lost answer, a crash of the Worker), the Worker keeps the code and the Hub identity it authenticated, and on the next start says `Resuming an interrupted pairing with the same code.` above the same code. Enter the same code again, as the same user who entered it the first time, before it expires (10 minutes). The Hub returns the Worker it already created (same id, name and approval state; audit `worker.pair_resume`) instead of failing with `already_paired`. Only a Worker that holds the same key can resume, a wrong code counts against five attempts, and a Worker that finds a different Hub identity answering refuses it.

If the 10 minutes have passed, the Hub has the Worker but the Worker has no pin. The owner (or an administrator) then opens the Worker from the **Workers** list and uses **Re-issue pairing** on its page (shown only while the Worker has never connected), or `minion hub worker repair-pairing <worker>` (the operation `worker_pairing_reissue`). It opens a **10-minute window** in which the Worker's next new code completes the pairing for the same Worker row. It is offered only for a Worker that has **never connected**; for any other Worker, or one that was removed, it answers `conflict`. Run `minion worker pair` on the Worker (or wait for its fresh code) and type the new code in the Hub. If the Worker's key itself is lost, remove the Worker in the Hub and enroll the new key. The Worker's own message for this case is: `The Hub already knows this Worker key. Ask the owner to use Re-issue pairing for this Worker.`

## A one-time key for a small device

An ESP32 or an OpenWrt router runs the thin Worker, which cannot use an invitation code. In the Hub open **Workers**, **Add worker**, and use **One-time key for a small device (ESP32, OpenWrt)**: an optional name (the device's name), how long the key is valid (1 hour unless you choose otherwise; only an administrator can choose more than **1 week**) and, for an administrator, the kind (private or infrastructure). The key, like `mnk_<fingerprint>.<secret>`, is shown **once**; it enrolls one device and expires. Enter it on the device ([ESP32 and ESPHome](esphome.md), [thin Workers](../../clients/README.md)). The **Invitations** page lists the keys with their state and revokes them. No operation of the API, the command line or MCP makes a key.

A Worker of this release uses a code instead: the Hub refuses a one-time key to a client that says it can use codes, with "use an invitation code". Invitation keys made before the upgrade (one-time and reusable) keep enrolling until they expire, are used up or are revoked, and so does the [infrastructure key file](#the-infrastructure-key-file); a Worker of this release uses such a key with `--invite-key`:

```sh
printf '%s' 'mnk_...' > invite_key
chmod 0600 invite_key
minion worker up --server https://hub.example.com --hub-fingerprint <52 characters> --invite-key ./invite_key --share-existing later
```

Prefer the **file**. `--invite-key` takes the key itself, a file that holds it, or `-` to read it from standard input, and the environment form is `MINION_INVITE_KEY_FILE` (a file; `MINION_INVITE_KEY` holds the key itself). A key given literally on the command line is **visible in the process list** of the machine. The file must be owned by the user who runs the Worker and closed to everyone else. A key left on disk is a credential until it expires or you revoke it: delete the file once the Worker is enrolled, or revoke the key.

The key carries the Hub's identity fingerprint, so a device or Worker that enrolls with it pins the Hub the key names without trusting any TLS certificate. If the Worker also has `hub_fingerprint`, both must name the same Hub, or it stops before anything is sent.

A key does not make a Worker usable by itself: a Worker that enrolls with it is **pending** until you approve it, so a stolen or leaked key cannot operate anything.

### Approve a new Worker

Every new Worker starts **pending**, whichever way it joined: invitation code, pairing code, invitation key or the Hub-wide infrastructure key. The one exception is a Worker that uses an invitation code an administrator made with **Approve the Worker at once** ([invite a Worker with a code](#invite-a-worker-with-a-code)); the audit log names that invitation as what approved it. A Worker that [registered itself](#register-a-worker-by-a-sign-in) is no Worker until its request is approved under **Registration requests**, and is approved with it. A pending Worker may connect, and the Hub shows it as such, but the Hub routes no operation to it (it cannot be a target of any user, key or other Worker), and the calls it makes to the Hub are refused with `worker_pending`. The one thing it may still do is retire itself (`minion worker reset` on its machine, or removing it in the Hub).

The owner of the Worker, or an administrator, approves it:

- **In the Hub:** the **Workers** page shows a *pending approval* badge and a banner. Each pending Worker shows its **fingerprint** (six words and the 52 characters of its key; the Worker console shows the same in its box: compare all six words), the **host name** it announced and the **source address** it enrolled from; compare them with the machine you just started, then choose **Approve**, or **Remove** if you do not recognise it. The Worker reconnects within moments and then receives operations.
- **From the command line:** `minion hub worker approve <fingerprint|id>` (the fingerprint as 52 characters or six words; words match pending Workers only) with `MINION_HUB_URL` and `MINION_API_KEY_FILE` set. The argument is a Worker **id** or a **fingerprint**, and the two need different permissions. An id is approved directly and needs only *manage* (or *operate*) on that Worker, so an administrator's API key with *manage* alone can approve exactly the Worker that automation started, if it knows its id. A fingerprint is first looked up in the Workers list, so that form also needs *read* on the Worker. `minion workers_list --all` shows ids and fingerprints.
- **Through the API:** the operation `worker_approve` (`worker_id`, and optionally the `fingerprint` you looked at; the Hub approves only if it matches). It needs *operate* or *manage* on the Worker; a Worker identity, and an API key bound to that very Worker, can never approve it.

The Worker's log says `this Worker is waiting for approval` while it waits. Both the enrollment and the approval are in the audit log (`worker.enroll` with outcome `pending`, then `worker.approve`).

Workers that existed when you upgraded to 0.6 were approved by the upgrade. Invitation keys of non-admin users that had no expiry now expire 7 days after the upgrade, and reusable keys without a limit allow 10 more enrollments; the Invitations page shows a notice on each key that was limited.

### The infrastructure key file

`MINION_INFRA_INVITE_KEY_FILE` names a file with one Hub-wide key that enrolls infrastructure Workers (owned by `infra_default_owner`, or the first administrator). The Hub keeps it as a row of the invitation list, keyed by the hash of its secret, with an **expiry** (`infra_invite_key_days`, default 30 days from the first load; `0` means none and the Hub warns at every start). The setting applies when the Hub first records a key: changing it later does **not** change the expiry of an existing key. To change the lifetime, set `infra_invite_key_days` **and** rotate the secret in the key file (or revoke the existing key), a **use counter** and a **revocation** that sticks. Restarting the Hub with the same file never resets the expiry or the counter and never undoes a revocation. Administrators see the row in the invitation keys of **Invitations** and revoke it there like any key; to rotate, put a new key in the file. Workers it enrolls are pending like all others. The key is bound to the Hub identity, so a Hub that has no root key yet (a new Hub in the state B0, before the passphrase is set) **refuses to start** while `MINION_INFRA_INVITE_KEY_FILE` is set, and its message tells you to unset it, start the Hub, set the Hub passphrase and set the variable again ([Hub identity](hub-identity.md)). A Hub migrated from 0.6 already has its root and starts with the file.

## When you do not want to rely on the proxy

Everything a browser shows passes through the proxy in front of the Hub. These steps, run on the Hub host, keep it out of adding a Worker.

- **Read the fingerprint:** `minion hub identity --words` (Docker: `docker exec <hub container> minion hub identity --words`).
- **Enter a pairing code on the Hub host**, so that no proxy sees it. The key file is an API key of the user who will own the Worker:

  ```sh
  MINION_API_KEY_FILE=<key file> minion pairing_claim --code MN-XXXX-XXXX \
    --hub-url https://127.0.0.1:8443 --hub-ca-file <data dir>/tls/cert.pem
  ```

  With `MINION_TLS=off` use `--hub-url http://127.0.0.1:8443` and no CA file.
- **Create an invitation code there** (`minion invitation_create --validity 1h`, with the same Hub flags) and give it to the Worker yourself. A proxy that never saw the code cannot answer the code exchange in the Hub's place, so the Worker pins the right Hub without a fingerprint and without a prompt.
- **Approve there:** `minion hub worker approve <the six words from the Worker console>`, with the same Hub flags.

## Choosing what the Hub sees

The Worker decides which of its tmux sessions the Hub may see. There are four settings:

| Choice | Meaning |
| --- | --- |
| `all` | every session, also the ones you create later |
| `select` | exactly the sessions you name |
| `none` | no session |
| `later` | nothing is shared until you choose (the first-run state when you chose "decide later") |

A session that is not shared is **listed by name only** to its owner and the administrators, so that they can choose it. The Hub never shows its content, its task, its state or its history.

Ways to choose (any of them; the last change wins):

- **On the machine:** `minion worker config share all|none|later`, or `minion worker config share select <session>...`, or the setup wizard. The change takes effect at once on the Worker and reaches the Hub within the Worker's poll interval (one second by default, `session_poll_interval`).
- **In the Hub:** open **Workers**, then the Worker's page, choose "All sessions, also new ones", "Only the sessions I choose" or "No session", tick the sessions for the middle choice, and press **Apply sharing**. This is the `share_set` operation; you need the *operate* right on the Worker (the owner and administrators have it; an API key needs it in its scope). Through the API or the command line: `minion share_get --worker-id <id>` and `minion share_set --worker-id <id> --mode select --names work --names build`, with `MINION_HUB_URL` and `MINION_API_KEY_FILE` set ([API keys and MCP](api-keys-and-mcp.md)). Both name the Worker in `--worker-id`, which is required; without a Hub the command is refused rather than sent to the local Worker.
- **Lock it locally:** start the Worker with `--share-lock` (or `MINION_SHARE_LOCK=true`) and the Hub can no longer change the choice: `share_set` is refused. You still change it on the machine. A Worker that is **preview-only** (`--preview-only`, or restricted by the Hub) refuses `share_set` too.

### What the Hub does when a session stops being shared

- It stops showing the session's content at once: snapshots, captures, events and the stored **pipe history** are refused with `not_shared`, also for a reader that was already connected. History is hidden, not erased: if you share the session again, what was stored shows again.
- The Hub keeps each Worker's share rule durably, with a revision that rises with every change, and it hides history by the rule, not by which sessions the Worker happens to list. A restart of the Hub, a reconnect of the Worker, a closed session or an answer that does not mention the session cannot make it visible again.
- A change that was started and whose answer was lost (the connection ended before the Worker answered) returns the error `connection_lost` and may or may not have been made. The Hub then hides what the change would have hidden until the Worker has confirmed its rule, and asks it. Ask for the current state with `share_get` before you repeat the change; repeating it is harmless.
- While the Hub does not know a Worker's rule it hides that Worker's stored history: a Worker whose connection has not yet declared its rule, and a Worker of an older version that declares none. Upgrade such Workers. After a Hub upgrade, the history of Workers that are offline is hidden until they reconnect once.
- `share_get` and `share_set` act only on the Worker that runs them: a Worker refuses a `worker_id` that is not its own, and a Worker with no Hub identity refuses them.

### Who decides at start

`--share-existing all|none|later` (or `MINION_SHARE_EXISTING`, or `share_existing` in the config file) is the operator's explicit word, and the Worker applies it **at every start**, replacing the saved choice, including one made in the Hub. When the value is empty, the saved choice stays, and a choice made in the Hub or with `minion worker config share` survives restarts.

- `minion worker up` (as a service) saves the flag in the config file, so it applies at every restart. To hand the choice to the Hub after the first run, run `minion worker config unset share_existing`.
- `minion worker config share ...` keeps the config file in step, so it never gets undone by a start.
- A foreground Worker or a container applies the value only while it is set: give `MINION_SHARE_EXISTING` on the first start and leave it out afterwards.

## After pairing

- **Workers** in the Hub lists the Worker with its owner, kind and whether it is online, or pending approval. `minion worker status` shows the same from the Worker's side: the connection state, the Hub fingerprint (words and full), the Hub check, the TLS path, the Worker fingerprint and the share choice ([troubleshooting](troubleshooting.md#worker-status-as-json)).
- To end a pairing, remove the Worker in the Hub: it becomes a tombstone, its trust and bound API keys are deleted, and the Worker is told to wipe its pairing. From the machine's side, `minion worker reset` (the Hub is not told: remove the Worker in the Hub as well).
- Rename a Worker on its page in the Hub (**Name**, or `worker_rename`): its owner renames their own Workers, an administrator any Worker. The name keeps the owner prefix and is unique among the owner's Workers; links, grants, keys and sharing name the Worker by its id and keep working. A connected Worker reconnects and `minion worker status` shows the new name.
- Hub administrators can reassign and restrict Workers (to preview only, which refuses every write to a session while it is on).
