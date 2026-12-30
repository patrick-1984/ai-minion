//go:build linux && !android

package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func TestUsageMaintenanceStandaloneCodexPreservesRunningProfile(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile := filepath.Join(home, "isolated-codex")
	binDir := filepath.Join(home, "standalone-launchers")
	const running, available = "0.178.1", "0.179.1"
	root, launcher, triple := writeStandaloneFixture(t, profile, binDir, running, maintenanceFixtureVersion(binary, running))
	oldRelease := filepath.Join(root, "releases", running+"-"+triple)
	newRelease := filepath.Join(root, "releases", available+"-"+triple)
	transfers := fakeCodexStandaloneRelease(t, available, triple, maintenanceFixtureVersion(binary, available))
	maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
	maintenanceTestWrite(t, filepath.Join(profile, "fixture-profile"), nil, 0o600)
	safeConfig := `model = "gpt-6.2-sol"
model_reasoning_effort = "high"
approval_policy = "on-request"
sandbox_mode = "workspace-write"
[sandbox_workspace_write]
network_access = false
[features]
hooks = true
`
	configPath, hooksPath := filepath.Join(profile, "config.toml"), filepath.Join(profile, "hooks.json")
	maintenanceTestWrite(t, configPath, []byte(safeConfig), 0o600)
	hooks := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"false"}]}]}}`
	maintenanceTestWrite(t, hooksPath, []byte(hooks), 0o600)
	selector := filepath.Join(root, "current")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	selected := srv.NewSession("standalone-maintenance", "env", "-i", "HOME="+home, "CODEX_HOME="+profile, "CODEX_INSTALL_DIR="+binDir,
		"PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/sh", "-c", `cd "$1" && exec "$2"`, "standalone-fixture", home, launcher)
	srv.WaitFor(selected, "Codex fixture "+running, 5*time.Second)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "standalone-maintenance")
	// A standalone installation without the vendor's auto-update marker is
	// pinned: no updater runs.
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte(available), 0o600)
	marker := filepath.Join(root, codexUpdateMarker)
	pinned, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if got := maintenanceTestCall(t, ex, owner, a); got.Status != "unsupported" || got.Detail != "managed" || *transfers != 0 {
		t.Fatalf("standalone pin was not respected: %+v", got)
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(home, "update.fixture")); err == nil {
		t.Fatal("the vendor updater ran on a pinned installation")
	}
	maintenanceTestWrite(t, marker, pinned, 0o600)
	// The vendor updater installs whatever the state of the vendor's own
	// lock: it takes it itself. A withdrawal before it runs installs nothing.
	maintenanceTestWrite(t, configPath, []byte("model_provider = \"custom\"\n"+safeConfig), 0o600)
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "unsupported" || got.Detail != "launch_config" || *transfers != 0 {
		t.Fatalf("custom routing was not refused: %+v", got)
	}
	maintenanceTestWrite(t, configPath, []byte(safeConfig), 0o600)
	verifier := verifyCodexStandaloneAsset
	verifyCodexStandaloneAsset = func(ctx context.Context, version, name string, hash [sha256.Size]byte, file *os.File) bool {
		ex.policy.SetHubPreviewOnly(true)
		return verifier(ctx, version, name, hash, file)
	}
	withdrawn := maintenanceAfterInstall(t, ex, owner, a)
	verifyCodexStandaloneAsset = verifier
	ex.policy.SetHubPreviewOnly(false)
	if withdrawn.Status != "not_shared" {
		t.Fatalf("withdrawal before the updater was not respected: %+v", withdrawn)
	}
	if link, err := os.Readlink(selector); err != nil || link != oldRelease {
		t.Fatal("a withdrawn attempt changed the visible executable")
	}
	if _, err := os.Lstat(filepath.Join(home, "update.fixture")); !os.IsNotExist(err) {
		t.Fatal("a withdrawn attempt ran the vendor updater")
	}
	// The version probe before the updater takes time, and the request has
	// its answer by then: whatever would refuse the request now also keeps
	// the updater from starting.
	updater := ex.harnessUpdaterFor()
	probe, update := updater.version, updater.update
	var paused atomic.Bool
	var updates atomic.Int32
	connection, disconnect := context.WithCancel(t.Context())
	updater.update = func(context.Context, harnessInstallation) harnessUpdaterRun {
		updates.Add(1)
		return harnessUpdaterRun{Started: true}
	}
	for _, tc := range []struct {
		name          string
		refuse, allow func()
	}{
		{"preview-only", func() { ex.policy.SetHubPreviewOnly(true) }, func() { ex.policy.SetHubPreviewOnly(false) }},
		{"paused", func() { paused.Store(true) }, func() { paused.Store(false) }},
		{"not shared", func() { _ = state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}) },
			func() { _ = state.SaveShare(store.ShareSelection{Mode: store.ShareAll}) }},
		{"disconnected", disconnect, func() {}},
	} {
		probing, release := make(chan string, 1), make(chan struct{})
		updater.version = func(_ context.Context, inst harnessInstallation) string {
			probing <- inst.Key
			<-release
			return running
		}
		a.AttemptID, a.Monitor.ExpiresAt = ops.NewUUIDv7(), time.Now().Add(45*time.Second).UnixMilli()
		ctx := context.WithValue(t.Context(), usageMaintenanceLinkKey{}, usageMaintenanceLink{ctx: connection, paused: paused.Load})
		raw, err := ex.Execute(ctx, maintenanceTestRequest(t, owner, a))
		var asked ops.UsageMaintenanceResult
		if err != nil || json.Unmarshal(raw, &asked) != nil || asked.Status != "busy" {
			t.Fatalf("%s: request = %+v, %v", tc.name, asked, err)
		}
		key := <-probing
		tc.refuse()
		close(release)
		eventually(t, func() bool { return updater.idle(key) })
		tc.allow()
		if updates.Load() != 0 {
			t.Fatalf("%s: the updater started after the request was no longer allowed", tc.name)
		}
	}
	updater.version, updater.update = probe, update
	locked, ok := lockStandaloneCodex(root)
	if !ok {
		t.Fatal("fixture vendor lock was not acquired")
	}
	a.AttemptID = ops.NewUUIDv7()
	want := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: available}
	got := maintenanceAfterInstall(t, ex, owner, a)
	locked()
	if got != want || *transfers != 0 {
		t.Fatalf("standalone maintenance = %+v after %d Worker downloads, want %+v by the vendor updater", got, *transfers, want)
	}
	if link, err := os.Readlink(selector); err != nil || link != newRelease {
		t.Fatal("the vendor updater did not select the new release")
	}
	if env, err := os.ReadFile(filepath.Join(home, "update-env.fixture")); err != nil ||
		string(env) != "CODEX_HOME,CODEX_INSTALL_DIR,HOME,LANG,NO_COLOR,PATH,TERM\n" {
		t.Fatalf("the vendor updater got the environment %q, %v", env, err)
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "standalone-maintenance")
	if before.process != after.process || !before.pane.Same(after.pane) {
		t.Fatal("updating the standalone package changed the running pane or profile")
	}
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || receipt.Phase != "" {
		t.Fatalf("the vendor install wrote a staging receipt %q: %v", receipt.Phase, err)
	}
	readOld := filepath.Join(oldRelease, "codex-resources", "bwrap")
	if raw, err := os.ReadFile(readOld); err != nil || string(raw) != "old sandbox" {
		t.Fatal("the update changed the prior release resources")
	}
	// A later check finds the installed version and runs no second update.
	a.AttemptID = ops.NewUUIDv7()
	if got := maintenanceAfterInstall(t, ex, owner, a); got != want {
		t.Fatalf("repeated check = %+v, want %+v", got, want)
	}
	if raw, err := os.ReadFile(filepath.Join(home, "update.fixture")); err != nil || string(raw) != available+"\n" {
		t.Fatalf("the vendor updater ran %q", raw)
	}
	assertMaintenanceFixtureFile(t, configPath, true, safeConfig)
	assertMaintenanceFixtureFile(t, hooksPath, true, hooks)
	assertMaintenanceFixtureFile(t, filepath.Join(home, "unexpected-hook.fixture"), false, "")
	if evidence, err := os.ReadFile(filepath.Join(home, "configured-probe.fixture")); err != nil || !strings.Contains(string(evidence), running) {
		t.Fatal("the metadata probe did not disable extensions for the verified ordinary profile")
	}
}

func TestUsageMaintenanceSharedStandaloneCodexPreservesBothPanes(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	common := maintenanceFixtureHome(t, "")
	const running, available = "0.178.1", "0.179.1"
	root, launcher, triple := writeStandaloneFixture(t, filepath.Join(common, ".codex"), filepath.Join(common, ".local", "bin"), running, maintenanceFixtureVersion(binary, running))
	oldRelease := filepath.Join(root, "releases", running+"-"+triple)
	newRelease := filepath.Join(root, "releases", available+"-"+triple)
	transfers := fakeCodexStandaloneRelease(t, available, triple, maintenanceFixtureVersion(binary, available))
	type paneFixture struct{ name, home, profile, launcher, config, auth string }
	var panes []paneFixture
	for i, effort := range []string{"low", "high"} {
		name := fmt.Sprintf("shared-codex-%d", i+1)
		home := filepath.Join(common, ".local", "share", "homes", name)
		profile, binDir := filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin")
		link := filepath.Join(binDir, "codex")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(launcher, link); err != nil {
			t.Fatal(err)
		}
		config := "model_provider = \"openai\"\nmodel_reasoning_effort = \"" + effort + "\"\n" + `
[features]
hooks = true
plugins = true

[mcp_servers.fixture]
command = "fixture # command"
args = ["--read-only"]

[marketplaces.fixture]
source_type = "git"
source = "https://example.invalid/synthetic-catalog"

[plugins."tools@fixture"]
enabled = true
`
		auth := `{"fixture":"` + name + `"}`
		maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
		maintenanceTestWrite(t, filepath.Join(profile, "config.toml"), []byte(config), 0o600)
		maintenanceTestWrite(t, filepath.Join(profile, "auth.json"), []byte(auth), 0o600)
		argv0 := link
		if i == 1 {
			argv0 = launcher
		}
		pane := srv.NewSession(name, "env", "-i", "HOME="+home, "CODEX_HOME="+profile, "PATH="+binDir+":/usr/bin:/bin",
			"TERM=xterm-256color", "AI_WORKBENCH_SESSION=fixture", "/bin/sh", "-c",
			`cd "$1" || exit; /bin/sh -c '"$1" -c "$2" -c "$3"; exit "$?"' wrapper "$2" "$3" "$4"; exit "$?"`, "workspace", home, argv0,
			`sandbox_mode="danger-full-access"`, `model="gpt-6.2-sol"`)
		srv.WaitFor(pane, "Codex fixture "+running, 5*time.Second)
		panes = append(panes, paneFixture{name, home, profile, link, config, auth})
	}
	first, beforeFirst := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", panes[0].name)
	second, beforeSecond := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", panes[1].name)
	for i, before := range []monitorSession{beforeFirst, beforeSecond} {
		if before.process.profile != panes[i].profile || len(maintenanceForegroundLineage(t.Context(), before)) < 3 {
			t.Fatalf("pane %s did not represent the private profile and two launcher ancestors", panes[i].name)
		}
	}
	// The vendor updater of the common installation runs with the common
	// home and profile. A peer pane whose own policy is not supported for
	// maintenance does not hold the install back: it keeps its old image.
	maintenanceTestWrite(t, filepath.Join(common, ".usage-maintenance-fixture"), nil, 0o600)
	maintenanceTestWrite(t, filepath.Join(common, "codex-update.fixture"), []byte(available), 0o600)
	peerConfig := filepath.Join(panes[1].profile, "config.toml")
	maintenanceTestWrite(t, peerConfig, []byte("model_provider = \"custom\"\n"+panes[1].config), 0o600)
	want := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: available}
	if got := maintenanceAfterInstall(t, ex, owner, first); got != want || *transfers != 0 {
		t.Fatalf("first shared update = %+v after %d Worker downloads, want %+v by the vendor updater", got, *transfers, want)
	}
	if got := maintenanceAfterInstall(t, ex, owner, second); got.Status != "unsupported" || got.Detail != "launch_config" {
		t.Fatalf("the peer with unsupported policy = %+v", got)
	}
	maintenanceTestWrite(t, peerConfig, []byte(panes[1].config), 0o600)
	second.AttemptID = ops.NewUUIDv7()
	if got := maintenanceAfterInstall(t, ex, owner, second); got != want {
		t.Fatalf("second pane readback = %+v, want %+v without another update", got, want)
	}
	if raw, err := os.ReadFile(filepath.Join(common, "update.fixture")); err != nil || string(raw) != available+"\n" {
		t.Fatalf("the vendor updater ran %q (error %v), want once", raw, err)
	}
	if env, err := os.ReadFile(filepath.Join(common, "update-env.fixture")); err != nil || string(env) != "HOME,LANG,NO_COLOR,PATH,TERM\n" {
		t.Fatalf("the common updater got the environment %q, %v", env, err)
	}
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, second.Monitor.SessionID)
	if err != nil || receipt.Phase != "" {
		t.Fatalf("readback for sibling wrote a maintenance receipt: %+v, %v", receipt, err)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != newRelease {
		t.Fatalf("common selection = %q, want %q (error %v)", link, newRelease, err)
	}
	assertMaintenanceFixtureFile(t, filepath.Join(oldRelease, "codex-resources", "bwrap"), true, "old sandbox")
	assertMaintenanceFixtureFile(t, filepath.Join(newRelease, "codex-resources", "bwrap"), true, "sandbox helper")
	for i, before := range []monitorSession{beforeFirst, beforeSecond} {
		fixture := panes[i]
		_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", fixture.name)
		if before.process != after.process || !before.pane.Same(after.pane) {
			t.Fatalf("shared update disrupted %s", fixture.name)
		}
		if image, err := os.Readlink(filepath.Join(procRoot, fmt.Sprint(after.process.pid), "exe")); err != nil || image != filepath.Join(oldRelease, "bin", "codex") {
			t.Fatalf("%s runs %q, want the retained old image (error %v)", fixture.name, image, err)
		}
		if link, err := os.Readlink(fixture.launcher); err != nil || link != launcher {
			t.Fatalf("shared update changed the launcher for %s", fixture.name)
		}
		assertMaintenanceFixtureFile(t, filepath.Join(fixture.profile, "config.toml"), true, fixture.config)
		assertMaintenanceFixtureFile(t, filepath.Join(fixture.profile, "auth.json"), true, fixture.auth)
		assertMaintenanceFixtureFile(t, filepath.Join(fixture.home, "unexpected-extension.fixture"), false, "")
		if raw, err := os.ReadFile(filepath.Join(fixture.home, "configured-probe.fixture")); err != nil || !strings.Contains(string(raw), running) {
			t.Fatalf("%s did not use a guarded metadata probe in its private home", fixture.name)
		}
	}
}

func writeStandaloneFixture(t *testing.T, profile, binDir, release string, executable []byte) (string, string, string) {
	t.Helper()
	root := filepath.Join(profile, "packages", "standalone")
	triple := "x86_64-unknown-linux-musl"
	if runtime.GOARCH == "arm64" {
		triple = "aarch64-unknown-linux-musl"
	}
	dir := filepath.Join(root, "releases", release+"-"+triple)
	writeStandaloneFixtureRelease(t, dir, release, triple, executable)
	maintenanceTestWrite(t, filepath.Join(root, "auto-update-version"), []byte(filepath.Base(dir)+"\n"), 0o600)
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	selector, launcher := filepath.Join(root, "current"), filepath.Join(binDir, "codex")
	if err := os.Symlink(dir, selector); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(selector, "bin", "codex"), launcher); err != nil {
		t.Fatal(err)
	}
	return root, launcher, triple
}

func writeStandaloneFixtureRelease(t *testing.T, dir, release, triple string, executable []byte) {
	t.Helper()
	maintenanceTestWrite(t, filepath.Join(dir, "bin", "codex"), executable, 0o700)
	maintenanceTestWrite(t, filepath.Join(dir, "codex-package.json"), []byte(standaloneFixtureManifest(release, triple)), 0o600)
	maintenanceTestWrite(t, filepath.Join(dir, "bin", "codex-code-mode-host"), []byte("old helper"), 0o700)
	maintenanceTestWrite(t, filepath.Join(dir, "codex-path", "rg"), []byte("old search"), 0o700)
	maintenanceTestWrite(t, filepath.Join(dir, "codex-resources", "bwrap"), []byte("old sandbox"), 0o700)
}

func standaloneFixtureManifest(release, triple string) string {
	return fmt.Sprintf(`{"layoutVersion":1,"version":%q,"target":%q,"variant":"codex","entrypoint":"bin/codex","resourcesDir":"codex-resources","pathDir":"codex-path"}`, release, triple)
}

func fakeCodexStandaloneRelease(t *testing.T, release, triple string, binary []byte) *int {
	t.Helper()
	archive := codexFixtureArchive(t, []codexFixtureEntry{
		{path: "bin/", kind: tar.TypeDir},
		{path: "bin/codex", data: binary},
		{path: "bin/codex-code-mode-host", data: []byte("code helper")},
		{path: "codex-package.json", data: []byte(standaloneFixtureManifest(release, triple))},
		{path: "codex-path/", kind: tar.TypeDir},
		{path: "codex-path/rg", data: []byte("search helper")},
		{path: "codex-resources/", kind: tar.TypeDir},
		{path: "codex-resources/bwrap", data: []byte("sandbox helper")},
	})
	asset := "codex-package-" + triple + ".tar.gz"
	digest := sha256.Sum256(archive)
	metadata := fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"digest":"sha256:%x"}]}`, "rust-v"+release, asset, digest)
	var transfers int
	maintenanceTestClient(t, func(req *http.Request) (string, bool) {
		switch req.URL.String() {
		case codexStandaloneOrigin + "/channels/latest", codexStandaloneOrigin + "/releases/" + release + "/release.json":
			return metadata, true
		case codexStandaloneOrigin + "/releases/" + release + "/" + asset:
			transfers++
			return string(archive), true
		default:
			t.Error("unexpected standalone release request")
			return "", false
		}
	})
	downloadClient, verifier := codexStandaloneDownloadClient, verifyCodexStandaloneAsset
	codexStandaloneDownloadClient = maintenanceReleaseClient
	verifyCodexStandaloneAsset = func(_ context.Context, v, name string, hash [sha256.Size]byte, file *os.File) bool {
		if name == "codex-"+triple {
			return hash == [sha256.Size]byte{} && file != nil
		}
		return name == asset && v == release && hash == digest && file != nil
	}
	t.Cleanup(func() {
		codexStandaloneDownloadClient = downloadClient
		verifyCodexStandaloneAsset = verifier
	})
	return &transfers
}

type codexFixtureEntry struct {
	path string
	kind byte
	data []byte
}

func codexFixtureArchive(t *testing.T, entries []codexFixtureEntry) []byte {
	t.Helper()
	var content bytes.Buffer
	compressed := gzip.NewWriter(&content)
	archive := tar.NewWriter(compressed)
	for _, entry := range entries {
		hdr := tar.Header{Name: entry.path, Typeflag: entry.kind, Size: int64(len(entry.data)), Mode: 0o700}
		if entry.kind == tar.TypeSymlink || entry.kind == tar.TypeLink {
			hdr.Linkname = "/outside"
		}
		if err := archive.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if len(entry.data) > 0 {
			if _, err := archive.Write(entry.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return content.Bytes()
}

func TestCodexStandaloneArchiveRefusesUnownedEntries(t *testing.T) {
	for _, tc := range []codexFixtureEntry{
		{path: "../outside", data: []byte("outside")},
		{path: "/absolute", data: []byte("outside")},
		{path: "link", kind: tar.TypeSymlink},
		{path: "hardlink", kind: tar.TypeLink},
		{path: "device", kind: tar.TypeChar},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if err := unpackCodexStandalone(t.Context(), t.TempDir(), bytes.NewReader(codexFixtureArchive(t, []codexFixtureEntry{tc}))); err == nil {
				t.Fatal("installer accepted an unsupported archive entry")
			}
		})
	}
}

func TestCodexStandaloneSelectionMustBelongToExactProfile(t *testing.T) {
	home := t.TempDir()
	profile, other := filepath.Join(home, "profile-one"), filepath.Join(home, "profile-two")
	binDir := filepath.Join(home, "private-bin")
	root, launcher, triple := writeStandaloneFixture(t, profile, binDir, "0.178.0", []byte("fixture"))
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	env := func(profile string) []byte {
		return []byte("HOME=" + home + "\x00CODEX_HOME=" + profile + "\x00CODEX_INSTALL_DIR=" + binDir + "\x00PATH=" + binDir + ":/usr/bin")
	}
	c, ok := standaloneCodexInstall(monitorProcess{processHome: home, profile: profile}, env(profile))
	if !ok || c.packageDir != root || !c.standaloneLaunchMatches(launcher, env(profile)) || !c.standaloneLaunchMatches("codex", env(profile)) {
		t.Fatal("the independently owned launcher was not recognized")
	}
	direct := filepath.Join(root, "releases", "0.178.0-"+triple, "bin", "codex")
	if c.standaloneLaunchMatches(direct, env(profile)) {
		t.Fatal("an explicit pinned release path was treated as the writable launcher")
	}
	if _, ok := standaloneCodexInstall(monitorProcess{processHome: home, profile: other}, env(other)); ok {
		t.Fatal("a launcher from a different profile was accepted")
	}
}

func TestCodexSharedStandaloneSelectionRequiresExactLaunchers(t *testing.T) {
	common := t.TempDir()
	commonProfile := filepath.Join(common, ".codex")
	root, launcher, triple := writeStandaloneFixture(t, commonProfile, filepath.Join(common, ".local", "bin"), "0.178.1", []byte("fixture"))
	home := filepath.Join(common, "workspace")
	profile, binDir := filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin")
	for _, dir := range []string{profile, binDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(binDir, "codex")
	if err := os.Symlink(launcher, link); err != nil {
		t.Fatal(err)
	}
	process := monitorProcess{processHome: home, profile: profile}
	env := []byte("HOME=" + home + "\x00CODEX_HOME=" + profile + "\x00PATH=" + binDir + ":/usr/bin")
	installed, ok := ordinaryStandaloneCodexInstall(process, env)
	if !ok || installed.packageDir != root || installed.commonLauncher != launcher || installed.standaloneLauncher != link ||
		installed.home != home || installed.standaloneProfile != profile || !installed.standaloneLaunchMatches(link, env) ||
		!installed.standaloneLaunchMatches(launcher, env) {
		t.Fatal("ordinary installation did not separate the private profile from the common standalone package")
	}
	if _, ok := standaloneCodexInstall(process, env); ok {
		t.Fatal("dedicated reader accepted a shared ordinary installation")
	}
	if installed.standaloneLaunchMatches(filepath.Join(root, "releases", "0.178.1-"+triple, "bin", "codex"), env) {
		t.Fatal("pinned image qualified as an updatable launcher")
	}
	for _, extra := range []string{"CODEX_RELEASE=0.178.1", "CODEX_APP_SERVER_URL=fixture", "OPENAI_API_KEY=fixture", "CODEX_REFRESH_TOKEN_URL_OVERRIDE=fixture", "OPENAI_IDENTITY_TOKEN_FILE=fixture"} {
		if _, ok := ordinaryStandaloneCodexInstall(process, append(append([]byte{}, env...), "\x00"+extra...)); ok {
			t.Errorf("unsupported environment override %q was accepted", strings.SplitN(extra, "=", 2)[0])
		}
	}
	for _, controlled := range []string{profile, commonProfile} {
		marker := filepath.Join(controlled, "app-server-daemon", "daemon-updater.pid")
		maintenanceTestWrite(t, marker, []byte("1\n"), 0o600)
		if _, ok := ordinaryStandaloneCodexInstall(process, env); ok {
			t.Error("an installation with a daemon updater was accepted")
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nexit 12\n"
	maintenanceTestWrite(t, launcher, []byte(wrapper), 0o700)
	if _, ok := ordinaryStandaloneCodexInstall(process, env); ok {
		t.Fatal("an independently managed common wrapper was accepted")
	}
	assertMaintenanceFixtureFile(t, launcher, true, wrapper)
}

func TestCodexStandalonePreferencesRefuseExecutableConfig(t *testing.T) {
	for _, cfg := range []string{
		`model_provider = "custom"`,
		`model_providers.custom.base_url = "https://provider.example"`,
		`notify = ["test-command"]`,
		"[mcp_servers.\"external.with.dot\"]\ncommand = \"test-command\"",
		`chatgpt_base_url = "https://provider.example"`,
		`cli_auth_credentials_store = "ephemeral"`,
		`[hooks.session_start]`,
		`check_for_update_on_startup = false`,
		"model = \"\"\"\nx\n\"\"\"",
	} {
		if _, ok := standaloneCodexPreferences([]byte(cfg)); ok {
			t.Fatalf("the standalone probe accepted unsupported configuration %q", cfg)
		}
	}
}

// Codex itself writes these tables and keys into an ordinary profile. They
// choose no provider, endpoint or command, so they must not block an update.
func TestCodexStandalonePreferencesAcceptOrdinaryProfileState(t *testing.T) {
	cfg := strings.Join([]string{
		`model_context_window = 828000`,
		`model_auto_compact_token_limit = 700_000`,
		`model = "example-model"`,
		`service_tier = "fast"`,
		`[mcp_servers.browser]`,
		`command = "test-command"`,
		`[mcp_servers.browser.tools.open_tab]`,
		`approval_mode = "approve"`,
		`[mcp_servers.browser.tools."click"]`,
		`approval_mode = "prompt"`,
		`[mcp_servers.browser.tools."admin.tools.list"]`,
		`approval_mode = "approve"`,
		`[tui]`,
		`screen_reader_detection_done = true`,
		`[tui.model_availability_nux]`,
		`"example-model" = 4`,
		`[hooks.state]`,
		`[hooks.state."/home/tester/.codex/hooks.json:stop:0:0"]`,
		`trusted_hash = "sha256:0000"`,
	}, "\n")
	servers, ok := standaloneCodexPreferences([]byte(cfg))
	if !ok || servers != "browser" {
		t.Fatalf("ordinary profile state was refused: servers %q, accepted %t", servers, ok)
	}
	for _, bad := range []string{
		"model_context_window = -1",
		"model_context_window = \"large\"",
		"[mcp_servers.browser.tools.open_tab]\ncommand = \"test-command\"",
		"[mcp_servers.browser.tools.a.b]\napproval_mode = \"approve\"",
		"[mcp_servers.\"a.b\".tools.open_tab]\napproval_mode = \"approve\"",
		"[mcp_servers.browser.other.open_tab]\napproval_mode = \"approve\"",
		"[tui.model_availability_nux]\n\"example-model\" = \"test-command\"",
		"[tui.other]\nvalue = 1",
		"[hooks.state.\"x\"]\ncommand = \"test-command\"",
		"[hooks.stop]\ncommand = \"test-command\"",
		"[hooks.other.\"x\"]\ntrusted_hash = \"sha256:0000\"",
	} {
		if _, ok := standaloneCodexPreferences([]byte(bad)); ok {
			t.Fatalf("the standalone probe accepted %q", bad)
		}
	}
}

func TestCodexStandaloneLaunchOptionsRestrictOverrides(t *testing.T) {
	if !standaloneOrdinaryLaunchOptions([]string{"codex", "-c", `sandbox_mode="danger-full-access"`}) {
		t.Fatal("an ordinary wrapper sandbox setting blocked metadata-only maintenance")
	}
	for _, args := range [][]string{
		{"-c", `model_provider="custom"`},
		{"-c", `model="gpt-6.2-sol`},
		{"-c", `model="example.com/model"`},
		{"-c", `model_reasoning_effort="unsupported"`},
		{"-c", `model_verbosity="loud"`},
		{"-c", `approval_policy={"never"}`},
		{"--config=chatgpt_base_url=https://provider.example"},
		{"-c", `cli_auth_credentials_store="keyring"`},
		{"-c", "check_for_update_on_startup=false"},
		{"--profile", "other"},
		{"--bypass-hook-trust"},
		{"--enable", "hooks"},
	} {
		if standaloneOrdinaryLaunchOptions(append([]string{"codex"}, args...)) {
			t.Errorf("unsupported override accepted: %v", args)
		}
	}
}

func TestCodexStandaloneLockRecoversOnlyDeadWorker(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	rootInfo, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir(codexLegacyLock, 0o700); err != nil {
		t.Fatal(err)
	}
	fallback, err := root.OpenRoot(codexLegacyLock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fallback.Close() }()
	original, err := fallback.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), "/bin/sleep", "0.5")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	pid := c.Process.Pid
	namespace, err := os.Readlink("/proc/self/ns/pid")
	birth := agentdetect.ProcessBirth(pid)
	owner := codexStandaloneLockOwner{Root: standaloneReleaseIdentity(rootInfo), PID: pid, Birth: birth, Namespace: namespace}
	if err != nil || birth == "" || !recordCodexFallbackLock(fallback, original, owner) {
		_ = c.Wait()
		t.Fatal("could not write the synthetic original lock")
	}
	if unlock, ok := lockStandaloneCodex(dir); ok {
		unlock()
		_ = c.Wait()
		t.Fatal("a second Worker took a live owner's lock")
	}
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	unlock, ok := lockStandaloneCodex(dir)
	if !ok {
		t.Fatal("the positively marked orphan was not recovered")
	}
	rebound, err := root.Lstat(codexLegacyLock)
	if err != nil || !os.SameFile(original, rebound) {
		unlock()
		t.Fatal("orphan recovery replaced another directory")
	}
	unlock()
	if err := root.Mkdir(codexLegacyLock, 0o700); err != nil {
		t.Fatal(err)
	}
	vendor, err := root.Lstat(codexLegacyLock)
	if err != nil {
		t.Fatal(err)
	}
	if unlock, ok := lockStandaloneCodex(dir); ok {
		unlock()
		t.Fatal("an unmarked vendor lock was taken")
	}
	existing, err := root.Lstat(codexLegacyLock)
	if err != nil || !os.SameFile(vendor, existing) {
		t.Fatal("vendor lock was removed or replaced")
	}
}

func TestUsageMaintenanceStandaloneCodexObservesVendorUpdate(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile := filepath.Join(home, "isolated-codex")
	binDir := filepath.Join(home, "private-bin")
	const running, installed, remote = "0.178.1", "0.179.1", "0.180.0"
	root, launcher, triple := writeStandaloneFixture(t, profile, binDir, running, maintenanceFixtureVersion(binary, running))
	furtherDownloads := fakeCodexStandaloneRelease(t, remote, triple, maintenanceFixtureVersion(binary, remote))
	maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	selected := srv.NewSession("standalone-vendor-update", "env", "-i", "HOME="+home, "CODEX_HOME="+profile, "CODEX_INSTALL_DIR="+binDir,
		"PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/sh", "-c", `cd "$1" && exec "$2"`, "standalone-fixture", home, launcher)
	srv.WaitFor(selected, "Codex fixture "+running, 5*time.Second)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "standalone-vendor-update")
	current, next := filepath.Join(root, "current"), filepath.Join(root, ".vendor-selected")
	release := filepath.Join(root, "releases", installed+"-"+triple)
	writeStandaloneFixtureRelease(t, release, installed, triple, maintenanceFixtureVersion(binary, installed))
	if err := os.Symlink(release, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, current); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, codexUpdateMarker)
	maintenanceTestWrite(t, marker, []byte(filepath.Base(release)+"\n"), 0o600)
	selector, err := os.Lstat(current)
	if err != nil {
		t.Fatal(err)
	}
	want := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: installed}
	if got := maintenanceAfterInstall(t, ex, owner, a); got != want || *furtherDownloads != 0 {
		t.Fatalf("vendor update observation = %+v after %d downloads, want %+v", got, *furtherDownloads, want)
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "standalone-vendor-update")
	if before.process != after.process || !before.pane.Same(after.pane) {
		t.Fatal("vendor update observation changed the live process or pane")
	}
	selectedAfter, err := os.Lstat(current)
	if err != nil || !os.SameFile(selector, selectedAfter) {
		t.Fatal("vendor update observation replaced the already installed selector")
	}
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || receipt.Phase != "" {
		t.Fatalf("vendor update observation recorded a maintenance effect: %v", err)
	}
}

// A Codex process that ended and whose parent never asked for its exit
// status (a child of a Worker that replaced itself during an update, for
// example) keeps its name but has no executable. It uses no installation: a
// dedicated reader is not held back by it for as long as that parent runs.
func TestCodexStandaloneExclusiveIgnoresEndedProcess(t *testing.T) {
	packageDir := privateMonitorFixtureDir(t)
	body, err := os.ReadFile("/bin/sleep")
	if err != nil {
		t.Skip("no sleep program")
	}
	program := filepath.Join(privateMonitorFixtureDir(t), "codex")
	maintenanceTestWrite(t, program, body, 0o700)
	ended := exec.Command(program, "0")
	if err := ended.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ended.Wait() })
	for deadline := time.Now().Add(5 * time.Second); !processEnded(ended.Process.Pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the fixture process did not end")
		}
	}
	if comm, _ := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(ended.Process.Pid), "comm")); strings.TrimSpace(string(comm)) != "codex" {
		t.Fatalf("the ended process is named %q", comm)
	}
	// The holder runs a program file of its own: other copies of this test
	// program can run at the same time.
	reader := filepath.Join(privateMonitorFixtureDir(t), "reader")
	maintenanceTestWrite(t, reader, body, 0o700)
	holder := exec.Command(reader, "60")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	c := codexMaintenanceInstall{packageDir: packageDir, standaloneLauncher: filepath.Join(packageDir, "codex")}
	if !c.exclusiveStandalone(t.Context(), holder.Process.Pid) {
		t.Fatal("an ended process held the installation")
	}
	if processEnded(os.Getpid()) {
		t.Fatal("a running process was taken for an ended one")
	}
}
