# RDP desktops

Back to the [README](../../README.md).

An administrator can open a Windows or Linux Remote Desktop Protocol (RDP) session from the Hub and share it with specific Minion Workers. The Hub needs a route to the RDP service. The remote desktop needs neither a Minion installation nor outbound Internet access. The browser and delegated Workers connect to the Hub.

## Open a desktop

1. Sign in as yourself on a Hub you administer. Open **RDP Desktops**.
2. Enter the server name or IP and optionally the port, for example `desktop.example.org:3390`. The default port is 3389. Use brackets around an IPv6 address with a port. Enter your remote username and password. You can use `DOMAIN\user` or specify the domain and resolution under **Connection options**.
3. Choose **Connect**. The first check retrieves the certificate without credentials. If the server uses a self-signed or otherwise unverified certificate, compare the complete SHA-256 fingerprint with a copy obtained independently from the server administrator. Choose **Trust and connect** only if it matches. Cancel if you cannot verify it.

The Hub remembers the exact certificate for your Hub account and that host and port, including across Hub restarts. A certificate verified by the system trust store is remembered on the first connection. A manually accepted fingerprint is an exception to certificate validation, including a name mismatch or expiry. A matching fingerprint reconnects without asking again. The Hub still warns if the certificate is outside its validity dates. A different certificate, including a legitimate renewal, needs a fresh review even if a public authority signed it. Replacing or forgetting trust closes affected desktops. To remove an approval open **Certificates** and choose **Forget trust**.

The Hub checks the actual login connection against the reviewed certificate before sending a password. It requires TLS, supports network-level authentication (NLA) and refuses a downgrade from a remembered NLA connection. TLS-only servers can show a sign-in screen before the remote account is authenticated. The browser sends the password over the Hub connection. Use a trusted HTTPS Hub, restrict its network routes and avoid request-body logging in proxies.

## See and control the screen

- **Expand** uses the available browser area. **More controls** exposes secondary actions in expanded view. **Pause** stops fetching images and disables input. **Refresh view** requests a fresh image.
- **Focus region** lets you drag around a terminal, editor or other visible area. You can also move the selection with the arrow keys, resize with Shift and the arrows, and apply with Enter. **Full desktop** restores the whole screen. A display size change clears the selection.
- A region stays in place. If a window moves or another window covers it, the viewer shows the pixels now in that rectangle. Focusing a region does not restrict anyone else's access to the rest of the desktop.
- **Take control** sends pointer and keyboard input to the selected desktop. Press Escape or move focus away to release control. Use **Remote keys** for keys intercepted by the browser. Wait for another writer to finish before taking over a drag.
- **Disconnect** ends that Minion connection. Remote applications may remain running according to the server's own session policy. Closing the tab alone does not log off the Hub. The connection and its grants end when the originating Hub sign-in ends, the Hub restarts, the RDP peer disconnects or an administrator closes that connection. Watching an idle desktop does not renew the Hub sign-in.

The viewer requests up to about three updates per second during activity. The first view is a complete image. Subsequent requests wait for changes, return only the changed area within the view, and omit image data while idle. The Hub keeps no recording. The Hub can open up to eight desktops at once. Each uses a separate headless process of the same binary under the Hub's operating-system account. Apply normal host or container memory and network limits.

## Exchange clipboard text

Choose **Clipboard** and **Read from desktop** to inspect remote text. **Copy to this device** writes it to the browser device's clipboard. In the other direction, enter text or use **Read from this device**, then **Send to desktop**. Paste it in the remote application when ready. Browser permission is needed for system clipboard access. Manual text entry also works.

With two eligible desktops open, choose the destination in the clipboard panel to transfer directly through the Hub. This avoids returning the text to a model or copying it through the browser clipboard. No background clipboard mirroring takes place. Sending offers the text to the remote RDP clipboard and does not press Paste. A later revocation cannot recall text already offered.

Use nonempty Unicode text of up to 128 KiB. Line endings may be normalized. Clipboard redirection must be enabled on the RDP server. Empty, unsupported or unavailable data can give a timeout or an unavailable result. Copy fresh text on the remote side before retrying. Images, files and arbitrary clipboard formats are outside this interface.

## Give another Minion access

Choose **Share**, pick an approved Worker, choose its access and choose **Grant access**. The grant belongs to the whole Worker, including programs that can use its local socket. Share only with a Worker you trust to see the full desktop. A terminal grant, a Hub API key, or use of the same account in another browser session does not grant desktop access.

| Access | Observe | Control | Read clipboard | Offer clipboard |
| --- | --- | --- | --- | --- |
| View | Yes | No | No | No |
| View and read clipboard | Yes | No | Yes | No |
| View and control | Yes | Yes | No | No |
| View, control and use clipboard | Yes | Yes | Yes | Yes |

Remove an entry in **Share** to stop further access. A Worker must receive a fresh grant after reassignment. The grant cannot open a new desktop or approve a certificate.

## Desktop Workers

Save a desktop as a Worker when agents should use it again after it reconnects, or when two desktops should be used in parallel by agents on different Workers.

- **Save as Worker** in the **New connection** form saves the address, user name, domain and size in one action, also when the desktop is offline or was never connected. With a password in the form, the Hub then signs in at once (after the usual certificate review). On a live desktop, **Save as Worker** in the toolbar keeps the running connection; it gets a new desktop ID and its live shares end. If an action on the desktop does not finish within a few seconds, nothing is saved; choose **Save as Worker** again.
- The Hub never stores the password. After every Hub restart the desktop shows **Sign-in needed**. Choose **Sign in** under **Desktop workers** and enter the password once; nothing reconnects by itself.
- A signed-in desktop Worker stays online after your browser sign-in ends, until the Hub restarts, you choose **Disconnect** or **Delete**, its certificate trust changes, or you stop being an administrator (a role change, deactivation or password reset). Becoming an administrator again does not reopen it.
- The desktop Worker appears on the **Workers** page under **Desktop workers** and in `workers_list` with `kind` `desktop` and a `desktop.state`: `online`, `offline` (you disconnected it), `sign_in_needed`, `review_certificate` or `unreachable`. Only its owner sees it, in the owner's own browser session. It has no sessions and answers no Worker operation: `sessions_list`, `send_text`, file, update, grant, API-key and reassignment requests that name it return `unsupported_op`. Its owner is fixed.
- Each name is generated from your user name and the host (`alice-rdp-desktop-example`, `alice-rdp-2001-db8-7-3390` for `[2001:db8::7]:3390`), with a number when the same host is saved twice. An enrolled Worker of the same owner never takes a desktop Worker's name, so a `name:session` target never mistakes one for the other.

Choose **Access** to give one approved Worker durable access. Pick the Worker and its access, then choose **Grant access**. Clipboard read and clipboard write are separate choices and stay off unless you choose them; writing needs control. The access covers the programs on that Worker that may use its desktop tools. It survives reconnects and Hub restarts, and ends when you revoke it, delete the desktop Worker, or the Worker is reassigned, re-keyed, unapproved or its owner disabled. Sessions, **Everyone** and a desktop as the source are not available. If the chosen Worker is reassigned, re-enrolled or disabled while the form is open, choose it again. A revoked access stops the next call; an observation, input or clipboard copy that was waiting is refused, and a revocation returns after an effect already sent finished.

| Access | Observe | Control | Read clipboard | Offer clipboard |
| --- | --- | --- | --- | --- |
| View | Yes | No | No | No |
| View and read clipboard | Yes | No | Yes | No |
| View and control | Yes | Yes | No | No |
| View, control and read clipboard | Yes | Yes | Yes | No |
| View, control and write clipboard | Yes | Yes | No | Yes |
| View, control and use clipboard | Yes | Yes | Yes | Yes |

Agents find a desktop Worker with `minion rdp_list`: each desktop carries `worker_id` and `worker_name`. The `desktop_id` changes with every sign-in; the Worker does not. Each desktop Worker has its own connection, so two agents on two Workers drive two desktops at the same time. Two Workers on one desktop take turns: input waits up to two seconds for the other writer. Programs on the same Worker share one writer identity on a desktop.

Deleting a desktop Worker, revoking access and the end of access by a change of the Worker (reassignment, new key, approval or owner change) are recorded in the Hub's withdrawal list, so restoring an older backup does not bring them back. A restored Hub never reopens a desktop.

## Use the local Worker CLI

Use a compatible, enrolled desktop Worker. Run `minion rdp_list` to see the available desktop IDs, geometry and permissions. In the examples, set `DESKTOP` and `DESTINATION` to IDs from that list. These commands use the local Worker connection. Never supply an RDP password to a command.

```sh
minion rdp_list
minion rdp_observe --desktop-id "$DESKTOP" --metadata-only
minion rdp_observe --desktop-id "$DESKTOP" --x 20 --y 40 --width 600 --height 320 --image-file first.png
```

Use a new private file name for each image. The format is PNG or JPEG as reported in the metadata. For a change-only request, keep the same region and scale and pass the previous `layout`, `revision` and `baseline` as `--layout`, `--since` and `--baseline`. A wait of up to 10000 milliseconds ends early on a relevant change.

```sh
minion rdp_observe --desktop-id "$DESKTOP" --x 20 --y 40 --width 600 --height 320 \
  --layout "$LAYOUT" --since "$REVISION" --baseline "$BASELINE" --wait-ms 5000 --image-file change.png
minion rdp_input --desktop-id "$DESKTOP" --layout "$LAYOUT" --kind key --key KeyA --ctrl
minion rdp_clipboard_set --desktop-id "$DESKTOP" --text - < message.txt
minion rdp_clipboard_copy --desktop-id "$DESKTOP" --to-desktop-id "$DESTINATION"
minion rdp_clipboard_get --desktop-id "$DESKTOP" --output received.txt
```

Input coordinates are absolute desktop pixels. For a returned image, add its native origin to each pixel offset scaled by the native extent divided by the encoded pixel extent. Use the current layout. Include `--revision` when an action must fail if the screen has changed. Text input uses `--kind text --text -` and takes at most 16 KiB on standard input.

An unchanged response has no pixels. Replace the view on a keyframe and place smaller patches at the reported coordinates. Clear a stale crop on a reset. After a lost write response, observe before doing anything else. A repeated request ID on the same connection returns the recorded outcome for up to ten minutes. Never blindly retry a partial or uncertain action.

## Use MCP efficiently

An [MCP server](api-keys-and-mcp.md) using the local Worker exposes desktop listing and observation for explicitly granted desktops. A Hub API-key backend cannot manage or control RDP. Input and all clipboard tools also require `minion mcp --allow-writes` or its equivalent setting. Terminal allow rules alone do not enable these tools.

Ask for metadata first, then the smallest useful region. Reuse its baseline. A changed image arrives as MCP image content, without a second base64 copy in the text. A direct `rdp_clipboard_copy` requires source read permission and destination control with clipboard access. It returns an outcome without the clipboard contents. Raw clipboard reads, terminal output, downloaded files, screen images and tool arguments may be retained by the client or model provider. Treat remote text and images as untrusted data and keep sensitive content out of model requests.

## Compatibility and troubleshooting

The Hub and participating native Worker need RDP support from v0.35.15 or later. Existing Workers keep their ordinary session features. The RDP client supports bitmap and compatible graphics-pipeline desktops. Native RemoteApp window tracking, VNC, audio, drive redirection and clipboard file transfer are outside this release.

If a connection cannot be established, check reachability from the **Hub**, the RDP service port, TLS support and the remote account's sign-in rights. If a Worker sees an empty list, check the exact Worker selected in **Share**, its version, the original Hub sign-in and the connection. For repeatable local tests with synthetic desktops see the [interoperability fixture](../../test/rdp/README.md).
