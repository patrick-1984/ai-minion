# Device control (on-device adb): Android side and bridge protocol

Design: `docs/minion-android-adb/DESIGN.md` v2 (sections 2-5, 9, 10) with the K0 desk corrections.
This file is the contract between the device control side (Kotlin, `cc.nasz.minion.devicecontrol`, since Release B
in the Minion controller `cc.nasz.minion.controller`, its own app UID) and the Go Worker (WP G1). The Minion app only
relays the bridge socket to the controller; "the app" below means the controller's device control unless it says
the Minion app.

## Build flag (compiled in, off)

| Build | Device control |
|---|---|
| the Minion app (Worker) | Never has device control parts: no provider, no screen, no `SYSTEM_ALERT_WINDOW`, no `libminion_spake2.so`, no adb key. It keeps the bridge socket and relays each connection to the controller (`BridgeRelay.kt`). |
| the Minion controller, release (`scripts/android/build-controller-apk.sh`, `-PminionDeviceControl=true`) | Overlay manifest `controller/src/deviceControl/AndroidManifest.xml` is merged; the SPAKE2 JNI shim is built for `arm64-v8a` and `armeabi-v7a`; the adb key and pairing live in the controller's UID. Still off until the owner enables it on the device. Needs API 31+. |
| the controller, development build without the NDK | `BuildConfig.DEVICE_CONTROL = false`: no device control parts. |

```
./gradlew :controller:assembleRelease -PminionDeviceControl=true [-PminionBoringsslDir=<checkout of 0.20261020.0>]
./gradlew :app:testDebugUnitTest -PminionSpake2HostLib=<host build>/libminion_spake2.so   # host build: see app/src/main/cpp/CMakeLists.txt
```

Flipping the default is a one-line change after the device gate (design 9).

## Transports (legacy adb first, then TLS)

The bridge keeps one verified adb connection and tries, in this order:

1. **Legacy adb on `127.0.0.1:5555`** (`AdbLegacy.kt`, transport `legacy-loopback`). Used where the firmware
   already runs adbd on TCP 5555 (`service.adb.tcp.port=5555`, as on some projectors and TV boxes); Minion never opens,
   enables or changes that port. Works without Wi-Fi and without pairing. Handshake (AOSP `protocol.txt`,
   `client/auth.cpp`, `daemon/auth.cpp`): `CNXN` -> adbd `AUTH TOKEN` (20 random bytes) -> `AUTH SIGNATURE` =
   RSA PKCS#1 v1.5 over the SHA-1 DigestInfo of the raw token (`RSA_sign(NID_sha1, token, 20)`; the token is not
   hashed again), made with the same adb key as the TLS path (`NONEwithRSA` over the 35-byte DigestInfo; raw
   `RSA/ECB/NoPadding` over the EMSA block as fallback). If adbd knows the key it answers `CNXN` (silent). If it
   sends a second `TOKEN`, the app sends `AUTH RSAPUBLICKEY` (`base64(android RSA pubkey struct) + " minion@cc.nasz.minion" + NUL`)
   and the TV shows **"Allow debugging?"**: state `AWAITING_AUTHORIZATION`, calls get `needs_authorization`,
   the app waits up to 120 s for the owner's Allow (tick "Always allow from this computer" so later connections
   are silent). No answer or Deny: `needs_authorization`; the next call asks again (never on a status poll).
   A port that answers `STLS` is not legacy and is left to the TLS path. Cleartext adb on loopback does not leave
   the device; the LAN exposure of 5555 is the firmware's and is reported by the gate (G1/G7), not used by Minion.
2. **Wireless debugging (TLS)** on the connection port (NSD or manual), transport `tls-loopback`, as below. Needs
   Wi-Fi and a pairing. Used only when nothing speaks legacy adb on 5555.

Both transports dial only `127.0.0.1`, never another address, and both run the provenance check (below) on every
new connection before any operation. A legacy endpoint that fails provenance is `endpoint_unverified` and the
bridge then tries TLS; if TLS is not there either, the legacy failure is reported.

## Environment the app sets

| Variable | Who gets it | Value |
|---|---|---|
| `MINION_BINARY` | tmux server, Worker, panes (every start) | `<nativeLibraryDir>/libminion.so` (changes on APK update) |
| `ENV` | same | `r/minion.shrc`: `alias minion='"$MINION_BINARY"'`, then sources `~/.mkshrc` if present |
| `MINION_ADB_BRIDGE_SOCKET` | Worker only, only when the controller has device control and handed out a token | `<noBackupFilesDir>/r/minion/adb-bridge.sock` (the Minion app's relay) |

Token: the controller makes the token; the Minion app writes exactly one line to the Worker's stdin at launch
(before its own local key line) and closes stdin: `MINION_ADB_BRIDGE_TOKEN=<64 lowercase hex>\n`. A new token and
a new socket for every Worker start. Read it only
when `MINION_ADB_BRIDGE_SOCKET` is set. Never log it, never put it in an event. It is not a security boundary
(same uid, design 5); it stops accidental use.

## Socket

Filesystem Unix stream socket, mode 0600 in a 0700 directory, served by the Minion app's relay (`BridgeRelay.kt`),
which accepts only peers with its own uid and hands each connection to the controller as one end of a socket pair
over Binder (`TX_BRIDGE_CONNECT`). The relay holds no secret and decides nothing: the token check, the adb key, the
pairing and the adb connection are the controller's. One operation per connection; the client opens a new connection per call. At most 8 operations at once
(`busy` otherwise).

Frame: `u32 big-endian n` (1 .. 1 MiB + 1), `u8 channel`, `n-1` payload bytes.
Channel 0 = one JSON object (UTF-8), 1 = stdout bytes, 2 = stderr bytes.

### Request (client -> app, first frame, channel 0, within 5 s)

```
{"version":1,"token":"<hex>","op":"status"}
{"version":1,"token":"<hex>","op":"disable","reason":"app|hub|share|local"}
{"version":1,"token":"<hex>","op":"shell","command":"sh -c 'exit 7'","timeout_ms":120000}
{"version":1,"token":"<hex>","op":"screencap","timeout_ms":60000}
{"version":1,"token":"<hex>","op":"input","command":"input keyevent KEYCODE_HOME"}
```

- `shell.command`: the command line the Worker built (`devctl.ShellCommand`: one argument as typed, several each
  quoted). `argv` (a JSON array, same rule) is accepted instead. Runs `shell,v2,raw:` (no PTY), stdin closed.
  `timeout_ms` default 120000, capped at 3600000.
- `input.command`: the Worker's `devctl.InputCommand` line. The app splits it back (bare safe words and `'...'`
  quoting only; anything else is `bad_request`) and accepts only `keyevent KEYCODE_X|N...` (1-8),
  `text <one arg, no control chars>`, `tap X Y`, `swipe X1 Y1 X2 Y2 [MS]` (digits), then re-quotes it.
  `args` (a JSON array without `input`) is accepted instead.
- `screencap`: `exec:screencap -p`, raw PNG on channel 1, `timeout_ms` default 60000.

### Responses (app -> client)

```
status:   {"type":"status","feature_enabled":true,"enabled":true,"state":"READY","port":37123,"port_source":"nsd|manual|legacy",
           "transport":"legacy-loopback|tls-loopback|",
           "key_storage":"android-keystore (TEE)|app-file|","key_warning":"","active_streams":0,
           "last_ok":"<RFC 3339>","last_error":"<error code>","last_error_message":"<text>","provenance_denied":0}
disable:  {"type":"ok"}
ops:      {"type":"started"}  then channel 1/2 frames  then {"type":"exit","code":<remote exit code>}
error:    {"type":"error","code":"<code>","message":"<text for the user>"}   (at any point, then the socket closes)
```

`state`: `UNAVAILABLE`, `OFF`, `UNPAIRED` (no legacy adb and not paired), `PAIRED` (connects on demand: paired,
or legacy adb seen), `AWAITING_AUTHORIZATION` (legacy: "Allow debugging?" is on the TV), `WAITING_WIFI`,
`ENDPOINT_UNVERIFIED`, `READY`. `transport` is set while connected (`legacy-loopback` also while the TV asks);
`port` is 5555 for legacy.

Error codes (the CLI maps all of them to exit 255 with the message): `bad_token`, `bad_request`, `busy`, `bridge_start_failed`,
`not_available`, `disabled`, `shared`, `not_paired`, `needs_authorization` (legacy: confirm the TV dialog),
`needs_wifi`, `ambiguous` (several local adb endpoints;
the message says to enter the connection port), `endpoint_unverified`, `timeout`, `internal`.
These match `internal/worker/devctl/protocol.go`.

Disable (app button, `op: disable`, or a share change seen in `worker status --json`) closes the one adb
connection, which ends every running stream at once: running calls get `error disabled` (or
`needs_wifi`), new calls get `disabled`.

Cancel: the Worker sends nothing after its request, so the bridge reads its side of the socket during an
operation; end of input (the caller left, its timeout, the Worker's own disable) closes that adb stream at once,
also while the command prints nothing. Other streams and the connection stay up.

WAITING_WIFI / UNPAIRED: the Worker refuses calls in these states without asking the bridge, so a status request
in them starts a background reconnect (at most every 5 s: legacy 5555 first, then a known TLS endpoint); the next
call finds READY. Enabling and every Worker start also try to connect at once, so the TV dialog of a first legacy
connection appears right after Enable. ENDPOINT_UNVERIFIED stays until the endpoint changes (NSD) or the owner sets the connection port.

The app never enables on a request from the socket; there is no `enable` op.

## What the app does on its own

- Enable only on the device and only while the Worker reports `share.mode = none` (the Minion app passes the share
  state to the controller, `TX_BRIDGE_SHARE`). Enable acts at once; the statement of design 5 is shown inline on the
  screen, with no second dialog. While enabled the app's share switch is refused; if the report shows sharing on,
  device control disables (fail closed).
- Pairing: **Pair Wireless debugging** is offered before Enable and enables first. On a phone or tablet Settings
  opens beside the screen and a dialog asks for the six-digit code and the pairing port. On a TV with "Display over
  other apps" allowed for the controller, the overlay keypad (`TYPE_APPLICATION_OVERLAY`, `FLAG_SECURE`, 3 min) sits
  over Settings. The code lives in a `CharArray` only, is wiped after use, never sent to the Worker, never logged.
  `_adb-tls-pairing._tcp` NSD hint prefills the port.
- Errors: a transport error during the handshake keeps the pairing and retries with a fresh discovery; only
  Android's refusal of the key ends it. A paired TLS connection is preferred over a pending TV dialog, a failed port
  is set aside for a while, and a bridge that could not start is reported as `bridge_start_failed`.
- Connection: legacy adb on `127.0.0.1:5555` first (above); then `_adb-tls-connect._tcp` NSD records filtered to this device's own interface addresses, or the
  manual connection port (wins when set); several local candidates = `ambiguous`, never auto-dialled. Dials only
  `127.0.0.1`. No port scan, no `tcpip:`, no setting writes.
- Provenance (design 4.4) on every new connection: `content call --uri content://cc.nasz.minion.adbprobe
  --method prove --arg <128-bit nonce>`; `ProvenanceProvider` (in the controller) accepts only `Binder.getCallingUid() == 2000` with
  the pending nonce; READY only if seen within 5 s and the shell exited 0.
- Key: AndroidKeyStore RSA-2048 of the controller, purpose SIGN, digests SHA-256 + NONE, signature paddings PSS +
  PKCS1, encryption padding NONE (K0 Q2); fallback `state/adb/adbkey` (0600) in the controller's private storage
  with the warning text in `key_warning`. Terminals of the device (the Minion app's UID) cannot read either.
- Audit: controller-side events (`enable`, `disable`, `pair`, `authorize` (legacy TV dialog: `pending`, `ok`,
  `denied:not_allowed`), `provenance`, `revoked`) with their `transport` are appended as JSON lines to
  `state/adb/audit.log` (0600) in the controller's private storage with `actor=local`, `session=app`; no codes,
  keys, commands or output. The Worker keeps its own operation audit in its `state/adb/audit.log` (G3).

## Needs the device (gate, design 9)

Legacy adb on 127.0.0.1:5555 with the real adbd (token signature accepted by `RSA_verify`, the "Allow debugging?"
dialog on the TV, silent reconnect after "Always allow", after a cold boot without Wi-Fi), pairing with real adbd
(SPAKE2 + exporter interop), the Keystore key signing the TLS 1.3 handshake, the overlay
over the TvSettings pairing screen without `onPause()`, NSD behaviour of the test TV, `content call` provenance as
uid 2000, Wi-Fi loss handling, and all G-tests.

## Make this device hands-off (setup mode)

The Minion app's **Make this device hands-off** screen (DESIGN-15) uses the controller's device control for two
fixed commands of its own, also on a shared Worker: a preflight (`dumpsys account`, `pm list users`,
`dumpsys device_policy`) and `dpm set-device-owner cc.nasz.minion.controller/.AdminReceiver`. While the screen runs
the controller keeps a persistent **setup mode** (`TX_HANDSOFF_SETUP`): discovery, pairing and the loopback
connection work without `enabled`, so nothing is turned on for the Worker bridge, which still needs `enabled` and an
unshared Worker. A share report turns off `enabled` only. Setup mode ends when the Hub's signed enrollment
confirmation commits the controller (`TX_HANDSOFF_CONFIRM`); the connection then closes unless device control is
enabled. The commands are built by the controller (`HandsOff.kt`); a caller only names the step (`check`, `owner`).

| Transaction | In | Out |
| --- | --- | --- |
| `TX_HANDSOFF_SETUP` (11) | `"1"` or `"0"` | `{ok}` |
| `TX_HANDSOFF_SHELL` (12) | `check` or `owner` | preflight `{ok, already_owner, other_owner, profile_owner, users, accounts[]}` or `{ok, output, hint}` |
| `TX_HANDSOFF_ENROLL` (13) | hub, Hub root (base64), one-time code | `{statement}` (signed enrollment) or `{code, reason}` |
| `TX_HANDSOFF_CONFIRM` (14) | the Hub's signed confirmation (op `enrolled`) | `{ok, reason}` |

The Hub root given with `TX_HANDSOFF_ENROLL` stays pending (it authorizes nothing) until the Hub's confirmation,
signed by its operational key with a certificate that chains to that root and naming this controller's key,
commits it. A new adoption replaces a pending one; a committed one accepts only the same root again.
