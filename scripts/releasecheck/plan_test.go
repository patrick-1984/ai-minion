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
[ "$#" -eq 5 ]
[ "$1 $2 $3 $4" = "api --paginate repos/patrick-1984/ai-minion/releases --jq" ]
jq -r "$5" "$RELEASE_LIST"
`

const fakeReleaseConfig = `#!/usr/bin/env bash
set -euo pipefail
[ "$#" -eq 4 ]
[ "$1" = -C ]
[ "$3 $4" = "show HEAD:release/ARTIFACTS" ]
cat "$RELEASE_CONFIG"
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
	p := planFixture{t: t, dir: dir, config: filepath.Join(dir, "ARTIFACTS"), pages: filepath.Join(dir, "releases.json")}
	p.env = []string{
		"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"RELEASE_CONFIG=" + p.config, "RELEASE_LIST=" + p.pages,
	}
	p.write("releases.json", `[
		{"tag_name":"v1.10.3","draft":false,"prerelease":false},
		{"tag_name":"v1.10.2","draft":true,"prerelease":false},
		{"tag_name":"v1.10.1","draft":false,"prerelease":true},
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
	if len(got) != 8 {
		t.Errorf("unexpected outputs: %v", got)
	}
	for key, want := range map[string]string{
		"previous": previous, "build_linux": linuxFlag, "build_tray_macos": macosFlag,
		"build_android": androidFlag, "build_hub": hubFlag,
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
		[]string{"worker-linux", "worker-macos", "worker-packages", "android-apk", "tray-linux", "tray-windows"},
		[]string{"worker-windows"}, "true", "true", "false", "true")
}

func TestReleaseSelectUsesOnlyConfigForTheRequestedTag(t *testing.T) {
	p := newPlanFixture(t)
	p.write("ARTIFACTS", "version=v1.10.3\nartifacts=android-apk\n")
	assertPlan(t, p.plan("v1.10.3"), "v1.10.0", []string{"android-apk"},
		[]string{"hub-image", "worker-linux", "worker-macos", "worker-windows", "worker-packages", "tray-linux", "tray-windows", "tray-macos"},
		[]string{}, "false", "false", "true", "false")
}

func TestReleaseSelectAllAllowsFirstRelease(t *testing.T) {
	p := newPlanFixture(t)
	p.write("releases.json", `[]`)
	p.write("ARTIFACTS", "version=v1.10.3\nartifacts=all\n")
	assertPlan(t, p.plan("v1.10.3"), "", artifactGroups, []string{},
		[]string{"worker-linux", "worker-macos", "worker-windows", "worker-packages", "tray-linux", "tray-windows"},
		"true", "true", "true", "true")
	if res := p.plan("v1.10.3", "hub-image"); res.code == 0 || res.stdout != "" {
		t.Errorf("partial release without a prior stable release passed: %+v", res)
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
