package releasecheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const fakeReleaseList = `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
api)
  [ "$#" -eq 5 ]
  [ "$1 $2 $3 $4" = "api repos/patrick-1984/ai-minion/releases --paginate --jq" ]
  jq -r "$5" "$RELEASE_LIST" ;;
release)
  [ "$3" = v1.10.0 ]
  case "$2" in
  view) printf '%s\n' '{"tagName":"v1.10.0","isDraft":false,"isPrerelease":false}' ;;
  download)
    [ "$6" = --dir ]
    [ "${*:8}" = '--pattern release-manifest.json --pattern release-manifest.json.sigstore.json' ]
    cp "$FIXTURE_DIR"/release-manifest.json "$FIXTURE_DIR"/release-manifest.json.sigstore.json "$7" ;;
  *) exit 42 ;;
  esac ;;
*) exit 42 ;;
esac
`

const fakePlanSignature = `#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == verify-blob && "$2" == --bundle ]]
[[ "$*" == *'--certificate-identity https://github.com/patrick-1984/ai-minion/.github/workflows/release.yml@refs/tags/v1.10.0 '* ]]
[[ "$*" == *'--certificate-oidc-issuer https://token.actions.githubusercontent.com '* ]]
[ "$(cat "$3")" = valid ]
`

const fakeReleaseConfig = `#!/usr/bin/env bash
set -euo pipefail
[ "$1" = -C ]
shift 2
case "$*" in
  "show HEAD:release/ARTIFACTS") cat "$RELEASE_CONFIG" ;;
  "tag --list") cat "$FIXTURE_DIR/tags" ;;
  *) exit 42 ;;
esac
`

type planFixture struct {
	t             *testing.T
	dir           string
	config, pages string
	env           []string
}

func newPlanFixture(t *testing.T) planFixture {
	t.Helper()
	needTools(t, "bash", "jq")
	dir := t.TempDir()
	writeReleaseFixture(t, dir, "gh", fakeReleaseList)
	writeReleaseFixture(t, dir, "git", fakeReleaseConfig)
	writeReleaseFixture(t, dir, "cosign", fakePlanSignature)
	p := planFixture{t: t, dir: dir, config: filepath.Join(dir, "ARTIFACTS"), pages: filepath.Join(dir, "releases.json")}
	p.env = []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"RELEASE_CONFIG=" + p.config, "RELEASE_LIST=" + p.pages, "FIXTURE_DIR=" + dir,
	}
	p.write("release-manifest.json", `{"schema":1,"version":"v1.10.0","artifacts":[{"name":"minion-android-controller-1.10.0.apk","sha256":"`+strings.Repeat("a", 64)+`"}]}`)
	p.write("release-manifest.json.sigstore.json", "valid\n")
	p.write("tags", "v1.9.9\nv1.10.3\nv1.10.2-rc.12\n")
	p.write("releases.json", `[
		{"tag_name":"v1.10.3","draft":false,"prerelease":false},
		{"tag_name":"v1.10.4","draft":true,"prerelease":false},
		{"tag_name":"v1.10.5","draft":false,"prerelease":true},
		{"tag_name":"v1.10.2-rc.12","draft":false,"prerelease":false},
		{"tag_name":"android-v1.10.2","draft":false,"prerelease":false},
		{"tag_name":"v1.9.9","draft":false,"prerelease":false}
	]
	[
		{"tag_name":"v1.09.9","draft":false,"prerelease":false},
		{"tag_name":"v1.10.0","draft":false,"prerelease":false},
		{"tag_name":"v1.8.9","draft":false,"prerelease":false}
	]`)
	return p
}

func (p planFixture) write(name, contents string) {
	p.t.Helper()
	writeReleaseFixture(p.t, p.dir, name, contents)
}

func (p planFixture) plan(args ...string) result {
	p.t.Helper()
	return run(p.t, p.dir, p.env, "bash", append([]string{scriptPath(p.t, "scripts/release/select.sh")}, args...)...)
}

func assertPlan(t *testing.T, res result, previous string, built, carried, linux []string, linuxFlag, macosFlag, androidFlag, hubFlag string) {
	t.Helper()
	if res.code != 0 {
		t.Fatalf("plan exited %d: %s", res.code, res.combined())
	}
	got := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(res.stdout), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("unexpected output line %q", line)
		}
		if _, exists := got[key]; exists {
			t.Fatalf("duplicate output %q", key)
		}
		got[key] = value
	}
	if len(got) != 9 {
		t.Errorf("unexpected outputs: %v", got)
	}
	controllerFlag := "false"
	for _, name := range built {
		if name == "android-controller" {
			controllerFlag = "true"
		}
	}
	for key, want := range map[string]string{
		"previous": previous, "build_linux": linuxFlag, "build_tray_macos": macosFlag,
		"build_android": androidFlag, "build_android_controller": controllerFlag, "build_hub": hubFlag,
	} {
		if value, ok := got[key]; !ok || value != want {
			t.Errorf("%s = %q, want %q", key, value, want)
		}
	}
	for key, want := range map[string][]string{"built": built, "carried": carried, "linux": linux} {
		var values []string
		if err := json.Unmarshal([]byte(got[key]), &values); err != nil || !reflect.DeepEqual(values, want) {
			t.Errorf("%s = %q, want %v", key, got[key], want)
		}
	}
}

func TestReleaseSelectUsesExplicitArtifactList(t *testing.T) {
	p := newPlanFixture(t)
	p.write("ARTIFACTS", "version=v0.1.0\nartifacts=all\n")
	assertPlan(t, p.plan("v1.10.3-rc.7", "tray-macos,worker-windows,hub-image"), "v1.10.0",
		[]string{"hub-image", "worker-windows", "tray-macos"},
		[]string{"worker-linux", "worker-macos", "worker-packages", "android-apk", "android-controller", "tray-linux", "tray-windows"},
		[]string{"worker-windows"}, "true", "true", "false", "true")
}

func TestReleaseSelectUsesOnlyConfigForTheRequestedTag(t *testing.T) {
	p := newPlanFixture(t)
	p.write("ARTIFACTS", "version=v1.10.3\nartifacts=android-apk\n")
	assertPlan(t, p.plan("v1.10.3"), "v1.10.0", []string{"android-apk"},
		[]string{"hub-image", "worker-linux", "worker-macos", "worker-windows", "worker-packages", "android-controller", "tray-linux", "tray-windows", "tray-macos"},
		[]string{}, "false", "false", "true", "false")
}

// The Minion controller is selected on its own: a controller-only release does
// not build the Worker APK, and a release before the controller cannot be the
// baseline of a carried controller (verified carry-forward only).
func TestReleaseSelectControllerIndependently(t *testing.T) {
	p := newPlanFixture(t)
	p.write("ARTIFACTS", "version=v1.10.3\nartifacts=android-controller\n")
	assertPlan(t, p.plan("v1.10.3"), "v1.10.0", []string{"android-controller"},
		[]string{"hub-image", "worker-linux", "worker-macos", "worker-windows", "worker-packages", "android-apk", "tray-linux", "tray-windows", "tray-macos"},
		[]string{}, "false", "false", "false", "false")

	old := newPlanFixture(t)
	old.write("release-manifest.json", `{"schema":1,"version":"v1.10.0"}`)
	res := old.plan("v1.10.3", "android-apk")
	if res.code == 0 || res.stdout != "" || !strings.Contains(res.stderr, "has no signed controller APK to carry") {
		t.Errorf("a carried controller without a baseline was planned: %+v", res)
	}
	if res := old.plan("v1.10.3", "android-apk,android-controller"); res.code != 0 {
		t.Errorf("building the controller from an older baseline failed: %s", res.combined())
	}
}

func TestReleaseSelectAllAllowsFirstRelease(t *testing.T) {
	p := newPlanFixture(t)
	p.write("releases.json", `[]`)
	p.write("tags", "")
	p.write("ARTIFACTS", "version=v1.10.3\nartifacts=all\n")
	assertPlan(t, p.plan("v1.10.3"), "", artifactGroups, []string{},
		[]string{"worker-linux", "worker-macos", "worker-windows", "worker-packages", "tray-linux", "tray-windows"},
		"true", "true", "true", "true")
	if res := p.plan("v1.10.3", "hub-image"); res.code == 0 || res.stdout != "" {
		t.Errorf("partial release without a prior stable release passed: %+v", res)
	}
}

func TestReleaseSelectChecksTheCarryBaselineBeforeEmittingAPlan(t *testing.T) {
	for _, tc := range []struct{ name, manifest, bundle, message string }{
		{"bad signature", `{"schema":1,"version":"v1.10.0"}`, "invalid", "cosign bundle"},
		{"wrong version", `{"schema":1,"version":"v1.9.9"}`, "valid", "invalid release manifest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlanFixture(t)
			p.write("release-manifest.json", tc.manifest)
			p.write("release-manifest.json.sigstore.json", tc.bundle)
			res := p.plan("v1.10.3", "hub-image")
			if res.code == 0 || res.stdout != "" || !strings.Contains(res.stderr, tc.message) {
				t.Errorf("unverified baseline did not fail before plan outputs: %+v", res)
			}
		})
	}
}

func TestReleaseSelectRejectsAnUnpublishedPredecessor(t *testing.T) {
	for _, tc := range []struct{ name, releases, gitTags string }{
		{"git tag only", `[{"tag_name":"v1.10.0","draft":false,"prerelease":false}]`, "v1.9.9\nv1.10.2\nv1.10.3\n"},
		{"draft only", `[{"tag_name":"v1.10.0","draft":false,"prerelease":false},{"tag_name":"v1.10.2","draft":true,"prerelease":false}]`, ""},
		{"prerelease with stable tag", `[{"tag_name":"v1.10.0","draft":false,"prerelease":false},{"tag_name":"v1.10.2","draft":false,"prerelease":true}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlanFixture(t)
			p.write("releases.json", tc.releases)
			p.write("tags", tc.gitTags)
			res := p.plan("v1.10.3", "android-apk")
			if res.code != 1 || res.stdout != "" || !strings.Contains(res.stderr, "v1.10.2 is not published yet: publish or delete it first") {
				t.Errorf("unpublished predecessor was not rejected: %+v", res)
			}
		})
	}
}

func TestReleaseSelectRejectsInvalidOrMissingInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		args         []string
	}{
		{"missing config", "", []string{"v1.10.3"}},
		{"empty selection", "version=v1.10.3\nartifacts=\n", []string{"v1.10.3"}},
		{"missing version", "artifacts=all\n", []string{"v1.10.3"}},
		{"stale version", "version=v1.10.2\nartifacts=all\n", []string{"v1.10.3"}},
		{"duplicate config field", "version=v1.10.3\nartifacts=all\nartifacts=worker-windows\n", []string{"v1.10.3"}},
		{"shell in config", "version=v1.10.3\nartifacts=$(touch should-not-exist)\n", []string{"v1.10.3"}},
		{"empty explicit override", "version=v1.10.3\nartifacts=all\n", []string{"v1.10.3", ""}},
		{"unknown artifact", "", []string{"v1.10.3", "worker"}},
		{"empty element", "", []string{"v1.10.3", "worker-linux,,tray-linux"}},
		{"trailing empty element", "", []string{"v1.10.3", "worker-linux,"}},
		{"all mixed with artifact", "", []string{"v1.10.3", "all,worker-linux"}},
		{"invalid tag", "", []string{"v1.10.3-rc.0", "all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlanFixture(t)
			if tc.config != "" {
				p.write("ARTIFACTS", tc.config)
			}
			if res := p.plan(tc.args...); res.code == 0 || res.stdout != "" {
				t.Errorf("invalid input accepted: %+v", res)
			}
			if _, err := os.Stat(filepath.Join(p.dir, "should-not-exist")); !os.IsNotExist(err) {
				t.Errorf("configuration ran as shell code: %v", err)
			}
		})
	}
}
