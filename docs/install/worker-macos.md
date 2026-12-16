# Run a Worker on macOS

Back to the [README](../../README.md).

A Worker serves the tmux sessions of the macOS user who runs it. It needs `tmux`. The Worker never renames, closes or changes a session on its own. There is no macOS package: you install the `minion` binary from the release archive.

## 1. Install tmux and the binary

One line installs the latest `minion` into `/usr/local/bin` (when writable) or `~/.local/bin`, after it checked the archive against `checksums.txt` of the release:

```sh
curl -fsSL https://github.com/patrick-1984/ai-minion/releases/latest/download/install.sh | sh
```

The installer uses Homebrew to install tmux if it is missing. For a manual install, first install tmux 3.0 or newer.

```sh
brew install tmux
```

Download the archive for your Mac from `https://github.com/patrick-1984/ai-minion/releases`: `minion_<version>_darwin_arm64.tar.gz` for Apple silicon, `minion_<version>_darwin_amd64.tar.gz` for Intel. Verify it as described in [the Hub guide](hub-binary.md#get-the-binary) (use `shasum -a 256 -c` where `sha256sum` is not installed), then:

```sh
tar -xzf minion_<version>_darwin_arm64.tar.gz minion
sudo install -m 0755 minion /usr/local/bin/minion
minion version
```

If macOS refuses to open a binary that a browser downloaded, remove the quarantine mark of that file (`xattr -d com.apple.quarantine minion`) after you have verified it. A file fetched with `curl` carries no mark.

## 2. Set the Worker up and keep it running

Run this as yourself, in a terminal:

```sh
minion worker setup
```

The wizard asks which sessions the Hub may see, the Hub address and the Hub fingerprint (read it on the Hub host with `minion hub identity --words`); `minion worker up` then pairs the Worker with an invitation code or a sign-in (see [pairing and sharing](../guides/pairing.md)). To skip the questions, give them as flags:

```sh
minion worker up --share-existing none --server https://hub.example.com
```
Nothing is shared at first (`--share-existing none`): choose the sessions to share on the Worker's page in the Hub (**Sharing**: tick **Shared**, or **All** / **None**). The flag is saved and applied at every start, so once you share from the Hub remove it with `minion worker config unset share_existing`, or that choice is reset.

On macOS `minion worker up` installs a launchd agent for the current user and loads it, so the Worker starts when you log in and runs `minion worker run`. The Worker's state (database, config file, logs) is in `~/Library/Application Support/minion`. A launchd user agent runs while you are logged in; it does not run at the login window.

**`--share-existing` is applied at every start.** `minion worker up` saves the flag in the config file, and the Worker applies a `share_existing` value to its saved choice each time it starts. A choice you make later in the Hub is therefore replaced at the next restart. To let the Hub's choice stand, give the flag for the first run and then run `minion worker config unset share_existing`: the saved choice is then used. `minion worker config share ...` keeps the config file in step, so it never gets undone. See [pairing and sharing](../guides/pairing.md#who-decides-at-start).

Run it in the foreground instead (to try it):

```sh
minion worker up --foreground
```

To enroll and start the launchd agent, open **Workers**, **Add worker**, **Invite with a code** in the Hub and paste the one line it shows into your terminal: `minion worker up --server https://hub.example.com --code MN-7K3Q-9FXT`. Without `--code` the command asks for the code; without a terminal give it with `--code -` or `MINION_CODE_FILE`. Without a code, press Enter at the question (or give `--register`) to [register the Worker by a sign-in](../guides/pairing.md#register-a-worker-by-a-sign-in); a code from the Hub's page `/register` is given like an invitation code ([register a machine from the browser first](../guides/pairing.md#register-a-machine-from-the-browser-first)). The Worker waits for approval: compare the fingerprint it prints when approving it on the Workers page. [Invite a Worker with a code](../guides/pairing.md#invite-a-worker-with-a-code).

After approval, the launchd or foreground Worker reports available usage metadata from shared and unshared sessions to a Hub with a supported monitoring policy. Review the enrollment with `minion worker config usage`. [Usage monitoring](../guides/usage.md#register-a-worker).

## Check and change

```sh
minion worker status
minion worker config share all                # all, none or later
minion worker config share select work build  # only these sessions
```

The share choice takes effect at once; the Hub follows within the poll interval (one second by default). Any other saved setting is used at the next start of the Worker, so restart it after you change one (log out and in again, or stop and start its launchd agent).

To diagnose a problem, run the Worker with `--debug` (or `MINION_DEBUG=1`). To let its owner or an administrator switch debug logging on and read its recent log from the Hub's Worker page, start it with `--allow-debug-remote` (or `minion worker config set allow_debug_remote true` and restart it); it is off by default. See [troubleshooting](../guides/troubleshooting.md#worker-debug---debug-and-minion_debug).

## Start, pause, block new sessions, choose sessions

`minion worker start` starts the installed Worker (it never installs anything); `minion worker pause` and `resume` take the Worker off the Hub and back without stopping your sessions; `minion worker config set allow_new_sessions off` blocks new sessions from every origin. All of them are described in [Control a Worker from the command line](../guides/worker-control.md).

Other programs on this machine can check that the Worker runs and which version it is: [read the Worker status from another program](../guides/integrate-local.md).

## Update

```sh
sudo minion update
```

`minion update` verifies the signature and checksum of the release before it replaces the binary. Restart the Worker afterwards so that it runs the new binary (log out and in again, or stop and start its launchd agent).

## Stop and remove

`minion worker reset` forgets the Hub, the key and the share choice on this Mac and does not touch your tmux sessions. It refuses while the Worker runs, so stop it first with `minion worker down` (it stops the launchd agent). It asks the Hub to remove the Worker; when the Hub cannot be reached, the Worker service repeats the request whenever it runs.

## Docker Desktop is not a way to run this Worker

A Worker in a Docker container on macOS runs inside a Linux virtual machine and cannot reach the tmux server of your Mac. Run the Worker natively as above.
