package releasecheck

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type planFixture struct {
	t      *testing.T
	dir    string
	script string
	head   string
}

func newPlanFixture(t *testing.T) *planFixture {
	t.Helper()
	needTools(t, "bash", "git", "awk")
	f := &planFixture{t: t, dir: t.TempDir(), script: filepath.Join(repoRoot(t), "scripts", "release-plan.sh")}
	f.git("init", "-q", "-b", "main")
	return f
}

func (f *planFixture) git(args ...string) string {
	f.t.Helper()
	res := run(f.t, f.dir, nil, "git", args...)
	if res.code != 0 {
		f.t.Fatalf("git %v exited %d\n%s", args, res.code, res.combined())
	}
	return strings.TrimSpace(res.stdout)
}

func (f *planFixture) write(name, contents string) {
	f.t.Helper()
	path := filepath.Join(f.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *planFixture) commit(message string) {
	f.t.Helper()
	f.git("add", "--all")
	object := "tree " + f.git("write-tree") + "\n"
	if f.head != "" {
		object += "parent " + f.head + "\n"
	}
	// Give fixtures a stable identity without reading or changing the user's Git configuration.
	const identity = "John Doe <john.doe@example.com> 1760000000 +0000\n"
	object += "author " + identity + "committer " + identity + "\n" + message + "\n"
	f.write(".git/fixture-commit", object)
	f.head = f.git("hash-object", "-w", "-t", "commit", ".git/fixture-commit")
	f.git("update-ref", "HEAD", f.head)
}

func (f *planFixture) plan(args ...string) result {
	f.t.Helper()
	return run(f.t, f.dir, nil, "bash", append([]string{f.script}, args...)...)
}

func assertPlan(t *testing.T, res result, baseline string, hub, worker, android, tray bool) {
	t.Helper()
	want := fmt.Sprintf("previous=%s\nhub=%t\nworker=%t\nandroid=%t\ntray=%t\n", baseline, hub, worker, android, tray)
	if res.code != 0 || res.stdout != want {
		t.Fatalf("plan exited %d\n%s\nwant:\n%s", res.code, res.combined(), want)
	}
}

func TestReleasePlanFindsHighestLowerReachableStableTag(t *testing.T) {
	f := newPlanFixture(t)
	f.write("docs/release.md", "release instructions\n")
	f.commit("Initial release")
	f.git("tag", "v1.10.0")
	assertPlan(t, f.plan("v1.10.0"), "", true, true, true, true)
	f.git("checkout", "-q", "-b", "other-release")
	f.commit("Unrelated stable release")
	f.git("tag", "v1.10.2")
	f.git("checkout", "-q", "main")
	f.head = f.git("rev-parse", "HEAD")
	f.write("internal/hub/web/templates/example.html", "Hub UI\n")
	f.commit("Update Hub UI")
	for _, tag := range []string{"v1.9.9", "v1.10.2-rc.1", "v2.0.0", "android-v1.10.2", "thin-v1.10.2"} {
		f.git("tag", tag)
	}
	f.git("tag", "v1.10.3")
	assertPlan(t, f.plan("v1.10.3"), "v1.10.0", true, false, false, false)
	assertPlan(t, f.plan("v1.10.2-rc.1"), "", true, true, true, true)

	f.write("internal/tray/extra.go", "package tray\n")
	assertPlan(t, f.plan("v1.10.3", "HEAD"), "v1.10.0", true, false, false, false)
	for _, invalid := range []string{"v01.0.0", "android-v1.10.3", "v1.10.3-beta.1", "v1.10.4"} {
		if res := f.plan(invalid); res.code == 0 || res.stdout != "" {
			t.Errorf("unexpected result for %q: %+v", invalid, res)
		}
	}
	if res := f.plan("v1.10.3-rc.0", "HEAD"); res.code == 0 || !strings.Contains(res.stderr, "invalid release tag") {
		t.Errorf("unexpected result for rc.0: %+v", res)
	}
}

func TestReleasePlanComponentPaths(t *testing.T) {
	cases := []struct {
		name, path                 string
		hub, worker, android, tray bool
	}{
		{name: "hub", path: "internal/hub/web/static/layout.css", hub: true},
		{name: "hub image", path: ".ko.yaml", hub: true},
		{name: "worker packages", path: "deploy/nfpm/postinstall.sh", worker: true},
		{name: "worker and the native APK", path: "internal/worker/agent/agent.go", worker: true, android: true},
		{name: "local API used by tray", path: "internal/worker/localapi/server.go", worker: true, android: true, tray: true},
		{name: "android", path: "android/app/src/main/AndroidManifest.xml", android: true},
		{name: "android build", path: ".github/workflows/android-apk.yml", android: true},
		{name: "tray", path: "cmd/minion-tray/gui.go", tray: true},
		{name: "tray build", path: "scripts/tray-package.sh", tray: true},
		{name: "shared protocol", path: "internal/proto/types.go", hub: true, worker: true, android: true, tray: true},
		{name: "shared dependencies", path: "go.sum", hub: true, worker: true, android: true, tray: true},
		{name: "shared CLI", path: "internal/cli/root.go", hub: true, worker: true, android: true},
		{name: "unknown input", path: "new-build-input", hub: true, worker: true, android: true, tray: true},
		{name: "docs", path: "docs/guides/pairing.md"},
		{name: "readme", path: "README.md"},
		{name: "component docs", path: "internal/worker/service/README.md"},
		{name: "embedded guide", path: "internal/llmguide/guide.md", hub: true, worker: true, android: true},
		{name: "test", path: "internal/worker/agent/agent_test.go"},
		{name: "test data", path: "internal/hub/web/testdata/fixture.html"},
		{name: "release workflow", path: ".github/workflows/release.yml"},
		{name: "release assembly", path: "scripts/release-assets.sh"},
		{name: "release planner", path: "scripts/release-plan.sh"},
		{name: "manifest", path: "scripts/release-manifest.sh"},
		{name: "image promotion", path: "scripts/retag-release-image.sh"},
		{name: "installer", path: "deploy/install.sh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPlanFixture(t)
			f.commit("Baseline")
			f.git("tag", "v0.35.0")
			f.write(tc.path, "updated\n")
			f.commit("Change one path")
			assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", tc.hub, tc.worker, tc.android, tc.tray)
		})
	}
}

func TestReleasePlanHandlesMovesAndAdditiveOverrides(t *testing.T) {
	f := newPlanFixture(t)
	f.write("internal/hub/web/old view.html", "Shared contents\n")
	f.commit("Baseline")
	f.git("tag", "v0.35.0")
	f.write("android/old view.html", "Shared contents\n")
	if err := os.Remove(filepath.Join(f.dir, "internal", "hub", "web", "old view.html")); err != nil {
		t.Fatal(err)
	}
	f.commit("Move a file across components\n\nRelease-Rebuild: tray")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, false, true, true)
	f.commit("Rebuild extra components\n\nRelease-Rebuild: worker,\n hub\nRelease-Rebuild: android")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, true, true, true)
	f.git("tag", "v0.35.1")
	f.commit("Rebuild everything\n\nRelease-Rebuild: all")
	assertPlan(t, f.plan("v0.35.2", "HEAD"), "v0.35.1", true, true, true, true)

	base := f.head
	for _, invalid := range []string{"none", "worker,", "", "typo"} {
		f.head = base
		f.commit("Invalid override\n\nRelease-Rebuild: " + invalid)
		res := f.plan("v0.35.2", "HEAD")
		if res.code == 0 || res.stdout != "" || !strings.Contains(res.stderr, "Release-Rebuild") {
			t.Errorf("unexpected result for %q: %+v", invalid, res)
		}
	}
}

func TestReleasePlanGoReleaserSections(t *testing.T) {
	const baseline = `version: 2
builds:
  - id: minion
    main: ./cmd/minion
archives:
  - id: minion
kos:
  - id: minion
checksum:
  name_template: checksums.txt
release:
  draft: true
`
	f := newPlanFixture(t)
	f.write(".goreleaser.yaml", baseline)
	f.commit("Baseline")
	f.git("tag", "v0.35.0")
	config := strings.Replace(baseline, "    main:", `    skip: '{{ eq (index .Env "MINION_BUILD_WORKER") "false" }}'`+"\n    main:", 1)
	config = strings.Replace(config, "  draft: true", "  draft: true\n  extra_files:\n    - glob: worker-dist/minion*", 1)
	config = strings.Replace(config, "  name_template: checksums.txt", "  name_template: checksums.txt\n  extra_files:\n    - glob: worker-dist/minion*", 1)
	f.write(".goreleaser.yaml", config)
	f.commit("Change release orchestration")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", false, false, false, false)

	config = strings.Replace(config, "kos:\n  - id: minion", "kos:\n  - id: minion\n    ldflags: [-s]", 1)
	f.write(".goreleaser.yaml", config)
	f.write("android/app/src/main/Scan.kt", "Android source\n")
	f.write("internal/hub/web/templates/addworker.html", "Hub UI\n")
	f.commit("Update Hub and Android")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, false, true, false)
	f.git("tag", "v0.35.1")

	config = strings.Replace(config, "archives:\n  - id: minion", "archives:\n  - id: new-archive", 1)
	f.write(".goreleaser.yaml", config)
	f.commit("Change Worker archives")
	assertPlan(t, f.plan("v0.35.2", "HEAD"), "v0.35.1", false, true, false, false)
	f.git("tag", "v0.35.2")

	f.write(".goreleaser.yaml", strings.Replace(config, "main: ./cmd/minion", "main: ./cmd/new-minion", 1))
	f.commit("Change shared build settings")
	assertPlan(t, f.plan("v0.35.3", "HEAD"), "v0.35.2", true, true, false, false)
}

func TestReleasePlanBuildToolPins(t *testing.T) {
	const workflow = ".github/workflows/release.yml"
	f := newPlanFixture(t)
	f.write(workflow, "env:\n  GORELEASER_VERSION: v2.20.0\n  SYFT_VERSION: v1.20.0\n")
	f.commit("Baseline")
	f.git("tag", "v0.35.0")
	f.write(workflow, "env:\n  GORELEASER_VERSION: v2.20.0\n  SYFT_VERSION: v1.21.0\n")
	f.commit("Upgrade Syft")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", false, true, false, false)
	f.write(workflow, "env:\n  GORELEASER_VERSION: v2.21.0\n  SYFT_VERSION: v1.21.0\n")
	f.commit("Upgrade GoReleaser")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, true, false, false)
}

// TestReleasePlanReleaseOnlyNarrows: a Release-Only trailer keeps only the
// named components of what the paths selected (shared Go code whose effect is
// limited to the Android build), Release-Rebuild can still add, and a bad
// list stops the plan.
func TestReleasePlanReleaseOnlyNarrows(t *testing.T) {
	f := newPlanFixture(t)
	f.commit("Baseline")
	f.git("tag", "v0.35.0")
	f.write("internal/filexfer/root_unix.go", "updated\n")
	f.write("android/app/src/main/kotlin/Scan.kt", "updated\n")
	f.commit("Android fixes")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, true, true, false)
	base := f.head
	f.commit("Release notes\n\nRelease-Only: android")
	res := f.plan("v0.35.1", "HEAD")
	assertPlan(t, res, "v0.35.0", false, false, true, false)
	if !strings.Contains(res.stderr, "narrowed by Release-Only") {
		t.Errorf("the narrowing is not reported: %q", res.stderr)
	}
	// Only the released commit narrows: a trailer of an earlier commit does
	// not hide a later change.
	f.write("internal/hub/web/page.go", "a later Hub fix\n")
	f.commit("Hub fix")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, true, true, false)
	f.commit("Merge the release\n\nRelease-Only: android, hub\nRelease-Only: tray\nRelease-Rebuild: tray")
	assertPlan(t, f.plan("v0.35.1", "HEAD"), "v0.35.0", true, false, true, true)
	for _, invalid := range []string{"worker,", "typo", "android, nothing"} {
		f.head = base
		f.commit("Invalid narrowing\n\nRelease-Only: " + invalid)
		res := f.plan("v0.35.1", "HEAD")
		if res.code == 0 || res.stdout != "" || !strings.Contains(res.stderr, "Release-Only") {
			t.Errorf("unexpected result for %q: %+v", invalid, res)
		}
	}
}
