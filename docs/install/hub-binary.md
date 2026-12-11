# Run the Hub as a binary

Back to the [README](../../README.md).

The Hub is the `minion` binary with the command `minion hub serve`. Use this guide for a machine without Docker, or when you want to run the Hub under your own service manager. For Docker see [the Docker guide](hub-docker.md).

## Get the binary

One line on Linux or macOS installs the latest `minion` into `/usr/local/bin`, where the service below expects it, after it checked the archive against `checksums.txt` of the release:

```sh
curl -fsSL https://github.com/patrick-1984/ai-minion/releases/latest/download/install.sh | sudo sh
```

Without `sudo` it installs into `~/.local/bin` of the invoking user, which the `minion-hub` user cannot use. The manual install below also verifies the signature of `checksums.txt`.

Releases are published on `https://github.com/patrick-1984/ai-minion/releases`. Each release has, per platform, an archive `minion_<version>_<os>_<arch>.tar.gz` (a `.zip` for Windows, which is a preview and is not documented for the Hub), the packages for Linux, `checksums.txt`, its signature bundle `checksums.txt.sigstore.json` and an SBOM per archive. Pick the archive for your machine: `linux` and `darwin` with `amd64` or `arm64`, and `linux` with `armv7` for a 32-bit Raspberry Pi.

Verify what you downloaded before you run it. The checksum list is signed by the release workflow of this project (keyless signature, recorded in the Sigstore transparency log):

```sh
VERSION=0.34.1
ARCHIVE=minion_${VERSION}_linux_amd64.tar.gz
BASE=https://github.com/patrick-1984/ai-minion/releases/download/v${VERSION}
curl -fsSLO "$BASE/$ARCHIVE"
curl -fsSLO "$BASE/checksums.txt"
curl -fsSLO "$BASE/checksums.txt.sigstore.json"

# 1. the archive is the one the checksum list names
sha256sum --ignore-missing -c checksums.txt

# 2. the checksum list was signed by this project's release workflow (needs cosign)
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/patrick-1984/ai-minion/.github/workflows/release.yml@refs/tags/v${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
```

`minion update` and `bootstrap.sh` check exactly this identity for you, so once you have one verified binary, later updates are verified by `minion update` (see below). Step 2 is optional for a first install if you trust the download channel, but then nothing proves the archive came from the release workflow.

Install it:

```sh
tar -xzf "$ARCHIVE" minion
sudo install -m 0755 minion /usr/local/bin/minion
minion version
```

The Linux `.deb` and `.rpm` packages hold the same binary (and the Worker service unit, see [the Linux Worker guide](worker-linux.md)). Installing a package on the Hub machine is fine; it does not start a Hub.

## Run it

The Hub has no command-line flags. It reads its settings from the environment (every setting is also listed, with its help text, in **Administration > Hub settings**):

| Variable | Meaning |
| --- | --- |
| `MINION_DATA_DIR` | Data directory: database, keys, certificate. Must be writable by the user that runs the Hub. The default is the user's data directory (`~/.local/share/minion` on Linux). |
| `MINION_LISTEN` | Port the Hub listens on, default `8443` (every interface). `host:port` (for example `127.0.0.1:8443`) limits it to one address; the older form `:8443` still works. |
| `MINION_TLS` | `auto` (default: HTTPS with a generated self-signed certificate) or `off` (plain HTTP behind a proxy; needs `MINION_PUBLIC_URL`). |
| `MINION_TLS_CERT_FILE`, `MINION_TLS_KEY_FILE` | A certificate and key to use instead of the generated one (both or neither). `SIGHUP` reloads them. The key must be a plain file (or a link to one in a directory only the Hub user or root can write) owned by the Hub user with mode 0600 or 0400; the Hub refuses a key that group or others can access and never changes it. |
| `MINION_PUBLIC_URL` | The external URL, for example `https://hub.example.com`. |
| `MINION_TRUSTED_PROXIES` | Comma-separated addresses or CIDRs of the reverse proxies whose `X-Forwarded-*` headers are trusted. |
| `MINION_LOG_HOSTNAME` | The host name of exported logs (the syslog HOSTNAME and the OTEL `host.name`). Default: the operating system's host name, which in a container is the container id; set it, for example to `minion-hub`, to query by host. |
| `MINION_MANAGEMENT_LISTEN` | Optional port (for example `8444`, which means `127.0.0.1:8444`) or loopback `host:port` that serves plain HTTP for the [Hub identity](../guides/hub-identity.md#the-https-rule) operations. Never point a reverse proxy at it. |
| `MINION_ACCESS_CONVERSION` | `auto` (default) or `defer`. The Hub converts master sessions into grants at its first start of v0.34.0 or later ([how](../guides/access.md#upgrading-to-v0340-master-sessions-become-grants)). Since v0.34.1 there are no old rules to keep: with `defer`, a Hub whose database is not converted does not start (v0.34.0 still runs it on the old rules); on a converted database it has no effect. A converted database never goes back. |
| `MINION_ADMIN_USERNAME`, `MINION_ADMIN_PASSWORD_FILE` | The first administrator (used only while the user table is empty). `MINION_ADMIN_PASSWORD` also works, but a file keeps the password out of the process environment. |
| `MINION_SESSION_TTL` | Idle lifetime of a browser session, default `2h` (5m to 720h). Every page load or click extends it; background polling does not. A local sign-in ends after 12 hours whatever the activity; an expired OIDC session signs in again silently with the identity provider on the next page load ([browser sessions](../security.md#browser-sessions)). Applies without a restart; also in **Administration > Hub settings** (`session_ttl`). |
| `MINION_HIDDEN_SESSIONS` | Whether new sessions may be **hidden** from the person who creates them (they could not see or join them from their own terminal: Windows ConPTY sessions inside the Worker, or a tmux server that is not their default one). `user-controlled` (default: each Worker's owner or an administrator allows or refuses them on the Worker's page, **Hidden sessions**; a Worker without its own choice follows each user's **Account > Sessions** setting, off until they turn it on), `allowed` (for everybody) or `disabled` (refused for everybody). Applies without a restart; also in **Administration > Hub settings**. |

A first start, from a shell:

```sh
sudo useradd --system --home /var/lib/minion-hub --create-home --shell /usr/sbin/nologin minion-hub
sudo install -d -m 0700 -o minion-hub -g minion-hub /var/lib/minion-hub/data
printf '%s' 'choose-a-strong-password' | sudo -u minion-hub tee /var/lib/minion-hub/admin_password >/dev/null
sudo chmod 0400 /var/lib/minion-hub/admin_password

sudo -u minion-hub env \
  MINION_DATA_DIR=/var/lib/minion-hub/data \
  MINION_ADMIN_PASSWORD_FILE=/var/lib/minion-hub/admin_password \
  minion hub serve
```

On the first start the Hub creates its data directory content, a self-signed certificate (the log shows its SHA-256 fingerprint) and the administrator. It does **not** create its identity yet: a new Hub starts in the state B0 and **serves no Workers until you set the Hub passphrase**. Set it in a second shell, as the same user and with the same `MINION_DATA_DIR` (the command talks to the running Hub over `admin.sock` in the data directory and asks for the passphrase on the terminal):

```sh
sudo -u minion-hub env MINION_DATA_DIR=/var/lib/minion-hub/data minion hub identity set-passphrase
```

Or sign in at the web UI and use the banner "Set the Hub passphrase" (Administration, Hub identity; HTTPS and a sign-in from the last five minutes are required). The Hub then creates the identity key, seals it with the passphrase into `root.key.age` and issues the first certificate (180 days). The passphrase has at least 14 characters and cannot be recovered: see [Hub identity](../guides/hub-identity.md). After that `minion hub identity` prints the identity fingerprint: 52 lowercase base32 characters. Workers pin that identity; it does not change on restart, certificate change or restore. `minion hub identity --words` (same user and `MINION_DATA_DIR`) prints it as six words too, with ready lines for a Worker: give it to Workers as `--hub-fingerprint` ([pairing](../guides/pairing.md#give-the-worker-the-hub-fingerprint)).

To run it as a service, write a systemd unit of your own, for example `/etc/systemd/system/minion-hub.service` (this file is an example, the packages do not ship a Hub unit):

```ini
[Unit]
Description=Minion Hub
After=network-online.target
Wants=network-online.target

[Service]
User=minion-hub
Environment=MINION_DATA_DIR=/var/lib/minion-hub/data
Environment=MINION_ADMIN_PASSWORD_FILE=/var/lib/minion-hub/admin_password
ExecStart=/usr/local/bin/minion hub serve
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now minion-hub
```

Set the passphrase as above before the first Worker connects (a Hub started as a service needs the same step once), then sign in at `https://<host>:8443` and add Workers: [pairing and sharing](../guides/pairing.md). To put TLS you control in front, see the [reverse proxy guide](../guides/reverse-proxy.md).

## Update

```sh
sudo minion update --channel 0.6      # the newest 0.6.x
sudo minion update --version v0.34.1   # exactly this version
sudo systemctl restart minion-hub
```

Release 0.7 (0.7.0 and later) uses wire protocol 3.0 only: a 0.7 Hub and a Worker of 0.6 or earlier (protocol 2.x) cannot connect, so there are no mixed 0.6 and 0.7 installations. Take an encrypted backup first (the database migration is forward-only), update the Hub, set the Hub passphrase (`minion hub identity set-passphrase` or the banner in the web UI; the Hub serves no Workers until then), then update every Worker. See [Hub identity](../guides/hub-identity.md).

`minion update` verifies the release signature and the archive checksum before it replaces the binary, and refuses an older version unless you pass `--allow-downgrade`. An update contacts the release host and the Sigstore TUF repository; `--offline` installs the newest verified release from the local cache instead. The Hub upgrades its database at start. There is no database downgrade, so take a [backup](../guides/backup-restore.md) first.
