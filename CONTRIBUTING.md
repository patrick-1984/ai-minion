# Contributing to Minion

Minion is one Go binary (`minion`, also installed as `mn`) that runs as Minion
Hub, Minion Worker or Solo. The binding design is in
[`docs/architecture/ARCHITECTURE-SPINE.md`](docs/architecture/ARCHITECTURE-SPINE.md)
(decisions AD-1 to AD-25 and its Amendments section).

All code, comments, UI text, errors, logs and documentation are written in
English.

## Requirements

- Go 1.27.5 (see `go.mod`)
- Python 3.11+, Node.js 22.20+ and npm for the [OpenSpec checks](openspec/README.md). The native CLI is pinned at 2.4.1.
- `make`, `git`, `perl` (for `scripts/check-english.sh`)
- [golangci-lint](https://golangci-lint.run/) v2, built with the Go version of
  this module (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0`)
- `tmux` for the tests of the Worker (CI tests the distribution tmux, tmux 3.8 and tmux 3.0a)

## Make targets

| Target | What it does |
| --- | --- |
| `make build` | Builds `bin/minion` with `CGO_ENABLED=0`. Version, commit and build date are injected with `-ldflags` (`VERSION`, `COMMIT`, `DATE` can be overridden; the default version is `dev`). |
| `make cross` | Builds linux amd64/arm64/armv7 (`GOARM=7`), darwin amd64/arm64 and windows amd64/arm64 into `bin/cross/`, all with `CGO_ENABLED=0`. Runs up to two builds in parallel (`CROSS_JOBS`). Fails if any build fails. |
| `make tray` | Builds `bin/minion-tray`, the optional desktop tray (a separate binary; macOS needs `CGO_ENABLED=1`). See [Desktop tray](docs/guides/tray.md). |
| `make check-headless` | Fails if a package other than `cmd/minion-tray` imports a GUI library, if the armv7 tray build links one, or if a Worker release script, `make cross` or the tray workflow would build the tray for the headless targets or for armv7. |
| `make test` | `go test ./...` (`TAGS=tmux` adds the tmux-tagged tests). |
| `make test-race` | `go test -race ./...` (needs CGO; `TAGS=tmux` adds the tmux-tagged tests, which CI always runs). |
| `make lint` | `go vet`, golangci-lint with the import rules for every release `GOOS`/`GOARCH` with the `tmux` and `e2e` tags, and the tmux, English, private-name, documentation-link, skeleton and headless checks. CI runs the release contexts in parallel groups. |
| `make check-tmux` | Parses the test files and fails on `kill-server` or on tmux started directly in a test (nested and multi-line calls included); tests use `internal/testutil/tmuxtest`. |
| `make check-spec` | Validates current and proposed OpenSpec items, checks archived tasks and runs map consistency and coverage tests. Linux additionally compares the live registration inventory. |
| `make check-docs` | Fails on a relative Markdown link or `#anchor` in `README.md`, `CONTRIBUTING.md`, `docs/install`, `docs/guides` and `docs/security.md` that does not resolve, on a page without a link back to the README, and on a page the README does not link to. Needs no network. |
| `make check-compose` | Runs `docker compose config` on `deploy/compose/*.yaml` with dummy variables and dummy secret files in a scratch directory (it only reads the files: no daemon, no pull, no build, nothing started). Needs the docker CLI with the compose plugin; first runs a self test with a stand-in `docker`. |
| `make check-skeleton` | Fails if a Structural Seed package lacks a `doc.go` with purpose and owner story, if this table and the Makefile disagree, or if `ci.yml` drops a lint context, required check or ldflags assertion. |
| `make lint-negative` | Batches import fixtures by build context in a scratch copy. Checks that the configured depguard rules report each forbidden import in its own fixture, and that allowed fixtures load and pass lint. Uses the real dependencies from the module graph and local stubs for absent libraries. |
| `make check-private-names` | Fails if a tracked or untracked (not ignored) text file contains an owner-internal name: the private domain or a Hub host name, an internal network address, a device or Wi-Fi name or a personal host name. The Android application ID and Kotlin package are allowed (dotted, path and JNI spellings). Use RFC 2606 / RFC 5737 examples (`minion.example`, `192.0.2.10`). The patterns are in `scripts/check-private-names.sh`. |
| `make check-english` | Fails on non-English letters in every line of the `internal/` Go files (including multi-line raw strings) and in `docs/`; exemptions go into `scripts/check-english.allow`. |
| `make vuln` | `govulncheck` (golang.org/x/vuln v1.9.0). |
| `make e2e` | End-to-end tests (build tag `e2e`, `test/e2e`), run with `-race`. The container checks of Story 9.6 (the Hub image and a native Worker, direct and behind a reverse proxy) run through `test/e2e/docker/run.sh`, which needs docker and ko; CI runs both in `e2e.yml`. |
| `make snapshot` | Builds the native Worker release artifacts (`worker-linux`, `worker-macos`, `worker-windows`, `worker-packages`) into `dist/` as version `v0.0.0-rc.1` with the release scripts. Nothing is published. Needs syft and nFPM v2.48.0 on `PATH`. |
| `make clean` | Removes `bin/` and `dist/`. |
| `make openapi` | Writes `docs/api/openapi.json`, the OpenAPI 3.1 description that `ops.OpenAPI` generates from the operation catalog (the document the Hub serves at `GET /api/v1/ops`). Run it after `go test ./internal/ops -run OpenAPI -update` when an operation or one of its types changed. |

A story is done when `make lint test-race vuln cross` is green.

## Import boundaries

`.golangci.yml` enforces the rules of AD-1 with depguard. `make lint` fails when:

- a package imports a library outside its owner (SQLite driver: `hub/store`,
  `worker/store`; yamux and websocket: `transport`; go-oidc and oauth2:
  `hub/auth/oidc`; argon2: `hub/auth/local`; MCP SDK: `mcp`; cobra: `cli`;
  kardianos/service: `worker/service`; go-pty: `worker/term/conpty`;
  sigstore-go: `version`);
- `internal/hub/...` imports `internal/worker/...`, or the reverse;
- a kernel package (`proto`, `ops`, `identity`, `pake`, `config`, `logx`,
  `version`, `ratelimit`, `pipe`, `sqlmigrate`) imports a non-kernel internal
  package (this includes `internal/testutil`; any package that is not in the
  kernel list is non-kernel), or another kernel package (the only exception
  is `ops` importing `proto`).

Adding a top-level package under `internal/` needs a spine update.

## Behavior and evidence

Start with the [behavior index](openspec/README.md) and follow the affected transition to its consumers. Use the architecture spine for implementation constraints. Record a conflict before changing a rule. The [change workflow](openspec/context/workflow.md) covers research, fixes, proposed behavior, review and delivery. Keep test observations outside the checkout. Include the relevant requirements, test selectors and observed results in the pull request.

## Delivery rules

1. **One story, one pull request, one branch.** Name the branch
   `story/<id>-<slug>` (for example `story/4.6-invite-enroll-worker`) and build
   it in its own git worktree from `main` after every dependency is merged. The
   pull request description lists the story ID, the acceptance criteria with the
   tests that prove them, and the files touched.
2. **Ownership.** A story creates or edits only the files and packages listed
   under **Owns** in its story file. The `doc.go` stubs of Story 1.1 may be
   replaced by the owner of the package. If a story needs a change in a file it
   does not own, it stops and records the need in the pull request description.
3. **Shared append-only files.** `go.mod`, `go.sum` (use exactly the versions of
   the spine Stack table, then `go mod tidy`), `internal/proto/codes.go` (append
   new codes at the end of the block) and `CHANGELOG.md` (one line per story
   under "Unreleased"). Never rewrite existing lines; conflicts are resolved
   mechanically at rebase.
4. **Registration instead of edits.** Hot spots are avoided by registering from
   files the story owns:
   - CLI: each command lives in its own `internal/cli/<group>_<cmd>.go` and
     calls `cli.Register` from `init` (see below).
   - Settings: `internal/config/settings_<area>.go`.
   - Operations: `internal/ops/<group>.go`.
   - Hub modules: `internal/hub/server/mod_<name>.go`.
   - Worker modules: `internal/worker/agent/mod_<name>.go`; op handlers in
     `exec_<group>.go`.
   - Hub API handlers `internal/hub/api/h_<domain>.go`; web pages
     `internal/hub/web/page_<name>.go` plus `templates/<name>.html`.
5. **Definition of done.** All acceptance criteria pass with named tests;
   `make lint test-race` is green; `make vuln` is clean; new strings are
   English; no secret or terminal content reaches logs; tmux is used in tests
   only through `internal/testutil/tmuxtest`; the `CGO_ENABLED=0` cross-build
   passes; security-relevant actions write audit events; the spine conventions
   hold (snake_case codes, UUIDv7, RFC 3339 with milliseconds in JSON).

## The registration pattern for CLI commands

`internal/cli` is the only package that imports cobra. A command is added by a
new file, without touching any other file:

```go
package cli

import "github.com/spf13/cobra"

func init() {
	Register(func(root *cobra.Command) {
		root.AddCommand(&cobra.Command{
			Use:   "example",
			Short: "One line of help",
			RunE:  func(cmd *cobra.Command, args []string) error { return nil },
		})
	})
}
```

Files of a package are initialised in file-name order, so the command order is
deterministic.

## Tests

- Use `go test -race ./...`. Keep packages small, with ports at the edges, so
  that logic is unit-testable.
- tmux is started only by `internal/testutil/tmuxtest` on a private socket
  (`tmux -S <temp>/tmux.sock -f /dev/null`, with `TMUX` and `TMUX_PANE` unset).
  No test touches the default tmux server, and none runs `kill-server` without
  `-S`. `make lint` checks both rules. CI sets `MINION_REQUIRE_TMUX=1`, so a
  missing tmux fails instead of skipping.
- Never put secrets in command-line arguments or logs.

## Continuous integration

`.github/workflows/ci.yml` runs on pull requests and pushes to main and can
be called by a release. It runs `go vet`, golangci-lint, the import rule
fixtures, `govulncheck`, the cross-build, and the repository and Compose
checks. Five distribution-tmux shards cover the full `go test -race -tags
tmux ./...` suite. The jobs for tmux 3.8 and 3.0a build tmux from source
and cache the binaries. They run the race tests of packages selected by
`scripts/check-race-packages.sh tmux`.

For a local Android Worker iteration, run the app tests and the unsigned
Worker build from the repository root with Java 17 and Android SDK 35.
Use an empty output directory and keep the verified native cache between
iterations. For example, with the Gradle dependencies already cached,

```bash
set -e
version=v0.35.9
out=$(mktemp -d)
android/gradlew --no-daemon --offline -p android :app:testDebugUnitTest --rerun-tasks -PminionVersion="${version#v}"
MINION_ANDROID_NATIVE_CACHE=1 scripts/release/build-android-apk.sh "$version" "$out"
```

This checks both supported ABIs. The unsigned APK is for local verification.
The signing job only runs on a release tag after the tests and build pass.

An Android app fix can ship alone: the tag `android-vX.Y.Z` runs
`.github/workflows/android-release.yml`, which tests the commit while
`android-apk.yml` builds the APK, signs it (`android-sign.yml`) only after
both passed and publishes a release with only
`minion-android-X.Y.Z.apk`, `checksums.txt` and `checksums.txt.sigstore.json`
(never marked latest; `release.yml` and `publish.yml` do not run). Pick an
X.Y.Z between the newest full release and the next one, and never tag a full
`vX.Y.Z` with the same number later.

The APK-only workflow always vets the host and Android Worker. It reuses
the host race suite only when CI passed for the exact tagged tree. Without
matching evidence it runs five race shards in parallel before signing.
The APK builds also run their release unit tests. Failed CI stops the
release. This path builds only the Worker APK. Changes to the controller
require the separate `android-controller` artifact in a component release.

## Releases

A release builds only the artifacts it names. Every other payload is carried
byte for byte from the previous published stable release. Nothing builds
everything by default: a full build is asked for with `all`.

### Artifacts

Each artifact has one script, `scripts/release/build-<artifact>.sh VERSION
OUTDIR`, which builds exactly that artifact into `OUTDIR`.

| Artifact | Files | Build it when the release changes |
| --- | --- | --- |
| `hub-image` | Image `ghcr.io/patrick-1984/minion:vX.Y.Z` (linux amd64, arm64, arm/v7) | Hub code (`internal/hub/**`, Hub web UI), `.ko.yaml`, or shared Go code the Hub runs. A native Hub runs from the Worker archive or package: it gets a Hub fix only with `worker-linux` and `worker-packages`. |
| `worker-linux` | `minion_<v>_linux_{amd64,arm64,armv7}.tar.gz` and their SBOMs | Worker or CLI code that runs on Linux (`cmd/minion`, `internal/worker/**`, `internal/cli/**`, shared packages). `bootstrap.sh`, `install.sh` and native Hubs install these. |
| `worker-macos` | `minion_<v>_darwin_{amd64,arm64}.tar.gz` and their SBOMs | Worker or CLI code that runs on macOS |
| `worker-windows` | `minion_<v>_windows_{amd64,arm64}_preview.zip` and their SBOMs | Worker or CLI code that runs on Windows (including `*_windows.go`) |
| `worker-packages` | `.deb` and `.rpm` for amd64, arm64 and armv7 | Linux Worker code, `deploy/nfpm/**`, `deploy/systemd/**` |
| `android-apk` | `minion-android-<v>.apk`, signed in CI | `android/**`, `scripts/android/**`, or Go code that runs in the Android Worker |
| `tray-linux`, `tray-windows`, `tray-macos` | `minion-tray-<v>-*` | `cmd/minion-tray/**`, `internal/tray/**`, or the Worker local API the tray uses |

Shared code reaches every binary that links it: `go.mod`, `go.sum`, a Go
toolchain update and packages such as `internal/proto`, `internal/client` or
`internal/version` need every artifact that embeds them. Docs, tests,
research, installer scripts and the release scripts need no artifact: the
installer scripts, `checksums.txt` and `release-manifest.json` are made fresh
and signed in every release.

### Choosing the artifacts

Write `release/ARTIFACTS` in the release pull request:

```
version=v0.35.2
artifacts=hub-image,android-apk
```

`artifacts` is a comma-separated list of the names above, or `all`. Use `all`
only when the change really reaches every artifact (the first release, a
dependency or Go toolchain update, a shared protocol change). The release
workflow reads the file from the tagged commit and refuses a file whose
`version` is not the tag, an unknown name and an empty list, so a file left
over from the previous release cannot build or carry the wrong set.

To rebuild a draft with another selection, run the workflow on the tag:
`gh workflow run release.yml --ref vX.Y.Z -f artifacts=worker-linux,worker-packages`.
The input replaces the file. A dispatched run leaves a draft; publish it with
`gh workflow run publish.yml -f tag=vX.Y.Z`, which runs the smoke tests first.

### What a release runs

1. Plan (about a minute): `scripts/release/select.sh` resolves the artifacts
   and the previous release and verifies its signed manifest;
   `scripts/release/ci-evidence.sh` looks for a successful `ci.yml` and
   `e2e.yml` run of the same tree: the tagged commit itself, or the release
   pull request whose tested merge commit has the tag's tree. It waits for
   such a run that is still in progress (up to 45 minutes) and fails the
   release on a failed one. Without a matching run the release runs that
   workflow itself.
2. Build: one job per selected artifact, in parallel with any test workflow
   the release has to run itself.
3. Draft: carry, Hub image (built or carried), `checksums.txt`,
   `release-manifest.json`, signatures, draft upload.
4. Publish (`publish.yml`): the install smoke tests run for the rebuilt
   artifacts only (deb and rpm for `worker-packages`, the image for
   `hub-image`, macOS for `worker-macos`, Windows for `worker-windows`;
   `bootstrap.sh` always). Carried artifacts were smoke-tested in the release
   that built them.

So merge the release pull request after its CI is green, then push the tag:
the tag run then reuses those results instead of running them again.

Build an artifact locally the same way CI does, for example
`scripts/release/build-worker-linux.sh v0.0.0-rc.1 /tmp/out`
(`hub-image` pushes and signs, so it runs only in the release workflow).

### Carried artifacts

The previous release is the highest published stable `vX.Y.Z` release below
the new version; planning fails at once when something must be carried and
there is none. `scripts/release/carry.sh` downloads the carried payloads,
verifies them against that release's signed `checksums.txt` and
`release-manifest.json`, and copies them under the new version's file names so
installers and updaters still find them. Their contents, embedded version,
package version and SBOM bytes stay as they were built.
`scripts/release/carry-hub-image.sh` tags the previous Hub image digest for
the new version and signs it. `scripts/release/checksums.sh` refuses an
incomplete or unexpected payload set and writes `checksums.txt` over all
payloads, built and carried, and the installer scripts. The signed `components` object of
`release-manifest.json` records the release that built each artifact (keys
are the artifact names; v0.35.1 used `hub`, `worker`, `android` and `tray`).
