package smoke

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var shellScripts = []string{
	"common.sh", "systemd_container.sh", "fetch.sh", "channels.sh",
	"deb.sh", "rpm.sh", "bootstrap.sh", "image.sh", "macos.sh", "pin.sh", "promote.sh",
}

func TestScriptsParse(t *testing.T) {
	needTools(t, "bash")
	for _, s := range shellScripts {
		r := run(t, repoRoot(t), nil, "", "bash", "-n", filepath.Join("test", "smoke", s))
		if r.code != 0 {
			t.Errorf("bash -n %s: %s", s, r.all())
		}
	}
}

func TestShellcheck(t *testing.T) {
	needTools(t, "shellcheck")
	args := []string{"-x", "-S", "warning", "-e", "SC1091"}
	for _, s := range shellScripts {
		args = append(args, filepath.Join("test", "smoke", s))
	}
	if r := run(t, repoRoot(t), nil, "", "shellcheck", args...); r.code != 0 {
		t.Errorf("shellcheck: %s", r.all())
	}
}

func sh(t *testing.T, env []string, snippet string) result {
	t.Helper()
	needTools(t, "bash")
	src := filepath.Join(repoRoot(t), "test", "smoke", "common.sh")
	return run(t, repoRoot(t), env, "", "bash", "-c", "set -euo pipefail; . "+src+"; "+snippet)
}

func TestSmokeComponentVersionFallback(t *testing.T) {
	needTools(t, "python3")
	for _, c := range []struct {
		name       string
		components string
		want       string
	}{
		{"new key takes priority", `,"components":{"worker-linux":"v0.0.8","worker":"v0.0.9"}`, "v0.0.8"},
		{"missing key falls back", `,"components":{"worker":"v0.0.9"}`, "v0.0.9"},
		{"missing components falls back to release", "", componentTestTag},
		{"null key fails", `,"components":{"worker-linux":null,"worker":"v0.0.9"}`, ""},
		{"invalid key fails", `,"components":{"worker-linux":"next","worker":"v0.0.9"}`, ""},
		{"present empty components fails", `,"components":{}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			manifest := filepath.Join(t.TempDir(), "release-manifest.json")
			writeFile(t, manifest, `{"schema":1,"version":"`+componentTestTag+`"`+c.components+`}`, 0o644)
			res := sh(t, nil, "smoke_component_version "+shQuote(manifest)+" "+componentTestTag+" worker-linux")
			if c.want == "" {
				if res.code == 0 || !strings.Contains(res.stderr, "invalid worker-linux version") {
					t.Fatalf("invalid version accepted: exit %d %s", res.code, res.all())
				}
			} else if res.code != 0 || strings.TrimSpace(res.stdout) != c.want {
				t.Fatalf("version = %q, want %q (exit %d %s)", res.stdout, c.want, res.code, res.all())
			}
		})
	}
}

func TestSmokeReleasePlan(t *testing.T) {
	needTools(t, "python3")
	all := "hub-image worker-linux worker-macos worker-windows worker-packages android-apk tray-linux tray-windows tray-macos"
	legacyComponents := regexp.MustCompile(`"components":\{[^}]*\},`)
	for _, tc := range []struct {
		name     string
		manifest string
		rebuilt  string
		wantErr  string
	}{
		{"artifact release", artifactTestManifest, "worker-windows android-apk tray-linux", ""},
		{"legacy components", componentTestManifest, all, ""},
		{"legacy without components", legacyComponents.ReplaceAllString(componentTestManifest, ""), all, ""},
		{"incomplete artifact release", strings.Replace(artifactTestManifest, `"worker-macos":"v0.1.0",`, "", 1), "", "must name all artifact build tags"},
		{"malformed components", legacyComponents.ReplaceAllString(componentTestManifest, `"components":null,`), "", "components must be an object"},
		{"future origin", strings.Replace(artifactTestManifest, `"hub-image":"v0.0.9"`, `"hub-image":"v0.2.0"`, 1), "", "invalid hub-image build tag"},
		{"invalid origin", strings.Replace(artifactTestManifest, `"hub-image":"v0.0.9"`, `"hub-image":null`, 1), "", "invalid hub-image build tag"},
		{"wrong release", strings.Replace(artifactTestManifest, `"version":"v0.1.1"`, `"version":"v0.1.0"`, 1), "", "does not describe schema 1 release"},
		{"wrong image repository", strings.Replace(artifactTestManifest, "ghcr.io/patrick-1984/minion", "ghcr.io/example/minion", 1), "", "does not name image repository"},
		{"invalid digest", strings.Replace(artifactTestManifest, stubDigest, stubDigest+`\nx=1`, 1), "", "invalid image digest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := filepath.Join(t.TempDir(), "release-manifest.json")
			writeFile(t, manifest, tc.manifest, 0o644)
			r := sh(t, nil, "smoke_release_plan "+shQuote(manifest)+" "+componentTestTag)
			if tc.wantErr != "" {
				if r.code == 0 || !strings.Contains(r.stderr, tc.wantErr) || r.stdout != "" {
					t.Fatalf("invalid manifest: exit %d %s", r.code, r.all())
				}
				return
			}
			var want []string
			for _, artifact := range strings.Fields(all) {
				flag := "false"
				if strings.Contains(" "+tc.rebuilt+" ", " "+artifact+" ") {
					flag = "true"
				}
				want = append(want, artifact+"="+flag)
			}
			want = append(want, "image_digest="+stubDigest, "")
			if r.code != 0 || r.stdout != strings.Join(want, "\n") {
				t.Fatalf("selection: exit %d %s; want %v", r.code, r.all(), want)
			}
		})
	}
}

func TestTagValidation(t *testing.T) {
	good := []string{"v0.1.0", "v1.4.2", "v10.20.30", "v0.1.0-rc.1", "v2.0.0-rc.12"}
	bad := []string{"", "0.1.0", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.3-rc.0", "v1.2.3-rc", "v1.2.3-beta.1", "v1.2.3-rc.1-x", "latest", "v1.2.3; rm -rf /"}
	for _, tag := range good {
		if r := sh(t, nil, "smoke_valid_tag "+shQuote(tag)); r.code != 0 {
			t.Errorf("%q must be valid", tag)
		}
	}
	for _, tag := range bad {
		if r := sh(t, nil, `smoke_valid_tag `+shQuote(tag)); r.code == 0 {
			t.Errorf("%q must be invalid", tag)
		}
	}
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func TestArchiveNames(t *testing.T) {
	cases := []struct{ tag, os, arch, want string }{
		{"v0.1.0", "linux", "amd64", "minion_0.1.0_linux_amd64.tar.gz"},
		{"v0.1.0", "darwin", "arm64", "minion_0.1.0_darwin_arm64.tar.gz"},
		{"v0.1.0-rc.1", "windows", "amd64", "minion_0.1.0-rc.1_windows_amd64_preview.zip"},
	}
	for _, c := range cases {
		r := sh(t, nil, "smoke_archive_name "+c.tag+" "+c.os+" "+c.arch)
		if strings.TrimSpace(r.stdout) != c.want {
			t.Errorf("archive(%s,%s,%s) = %q, want %q (%s)", c.tag, c.os, c.arch, r.stdout, c.want, r.stderr)
		}
	}
}

// --- channels.sh: the publish plan ------------------------------------------

func plan(t *testing.T, tag string, published ...string) map[string]string {
	t.Helper()
	r := script(t, nil, strings.Join(published, "\n")+"\n", "channels.sh", tag)
	if r.code != 0 {
		t.Fatalf("channels.sh %s: exit %d: %s", tag, r.code, r.all())
	}
	out := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			t.Fatalf("bad output line %q", l)
		}
		out[k] = v
	}
	return out
}

// AC: an -rc.N is published as a prerelease and moves no channel tag and no
// image tag other than its own (A-13).
func TestPlanReleaseCandidateMovesNothing(t *testing.T) {
	for _, tag := range []string{"v0.1.0-rc.1", "v1.4.2-rc.3"} {
		for _, published := range [][]string{nil, {"v0.0.9", "v1.4.1", "v1.3.0"}} {
			p := plan(t, tag, published...)
			if p["kind"] != "rc" || p["prerelease"] != "true" || p["github_latest"] != "false" || p["image_tags"] != "" {
				t.Errorf("plan(%s, %v) = %v; a candidate is a prerelease that moves no tag", tag, published, p)
			}
		}
	}
}

// AC: a final release moves image tags X.Y, X and latest.
func TestPlanFinalMovesChannels(t *testing.T) {
	p := plan(t, "v0.1.0")
	if p["kind"] != "final" || p["prerelease"] != "false" || p["github_latest"] != "true" || p["image_tags"] != "0.1 0 latest" {
		t.Errorf("first final release: %v", p)
	}
	p = plan(t, "v1.4.3", "v1.4.2", "v1.4.2-rc.1", "v1.3.0", "v0.9.0")
	if p["image_tags"] != "1.4 1 latest" || p["github_latest"] != "true" {
		t.Errorf("newest final release: %v", p)
	}
}

// A channel never moves backwards.
func TestPlanChannelsNeverMoveBackwards(t *testing.T) {
	cases := []struct {
		tag       string
		published []string
		tags      string
		latest    string
	}{
		{"v1.4.3", []string{"v1.5.0"}, "1.4", "false"},
		{"v1.4.3", []string{"v2.0.0"}, "1.4 1", "false"},
		{"v1.4.3", []string{"v1.4.4"}, "", "false"},
		{"v1.0.0", []string{"v10.0.0", "v1.4.2"}, "1.0", "false"}, // prefixes are not regexes: v10 is not v1.x
		{"v1.10.0", []string{"v1.9.0"}, "1.10 1 latest", "true"},
		{"v1.4.2", []string{"v1.4.2"}, "1.4 1 latest", "true"}, // a rerun
	}
	for _, c := range cases {
		p := plan(t, c.tag, c.published...)
		if p["image_tags"] != c.tags || p["github_latest"] != c.latest {
			t.Errorf("plan(%s, %v) = %v, want tags %q latest %s", c.tag, c.published, p, c.tags, c.latest)
		}
	}
}

func TestPlanRejectsBadTag(t *testing.T) {
	for _, tag := range []string{"latest", "v1.2", "1.2.3", "v1.2.3-rc"} {
		if r := script(t, nil, "", "channels.sh", tag); r.code == 0 || !strings.Contains(r.stderr, "not a release tag") {
			t.Errorf("channels.sh %q: exit %d, %q", tag, r.code, r.stderr)
		}
	}
}

// --- checksum and cosign verification ---------------------------------------

func releaseFiles() map[string]string {
	return map[string]string{
		"minion_0.1.0_linux_amd64.tar.gz": "archive-bytes",
		"minion_0.1.0_amd64.deb":          "deb-bytes",
		"bootstrap.sh":                    "#!/bin/sh\necho bootstrap\n",
		"install.sh":                      "#!/bin/sh\necho install\n",
		"install.ps1":                     "Write-Host install\n",
	}
}

// AC: the smoke jobs verify checksums and the cosign bundle against the exact
// identity of the release workflow at refs/tags/<tag>.
func TestVerifyReleaseAssets(t *testing.T) {
	env, logPath := stubBin(t, map[string]string{"cosign": cosignStub})
	dir := fixtureAssets(t, releaseFiles())
	r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 minion_0.1.0_linux_amd64.tar.gz minion_0.1.0_amd64.deb")
	if r.code != 0 {
		t.Fatalf("verification failed: %s", r.all())
	}
	calls := readLog(t, logPath)
	for _, want := range []string{
		"verify-blob",
		"--bundle " + dir + "/checksums.txt.sigstore.json",
		"--certificate-identity https://github.com/patrick-1984/ai-minion/.github/workflows/release.yml@refs/tags/v0.1.0",
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		"--certificate-github-workflow-repository patrick-1984/ai-minion",
		"--certificate-github-workflow-ref refs/tags/v0.1.0",
		"--bundle " + dir + "/bootstrap.sh.sigstore.json", // signed on its own
		"--bundle " + dir + "/install.sh.sigstore.json",
		"--bundle " + dir + "/install.ps1.sigstore.json",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("cosign was not called with %q; calls:\n%s", want, calls)
		}
	}
}

func TestVerifyRejectsATamperedAsset(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub})
	dir := fixtureAssets(t, releaseFiles())
	writeFile(t, filepath.Join(dir, "minion_0.1.0_amd64.deb"), "tampered", 0o644)
	r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 minion_0.1.0_amd64.deb")
	if r.code == 0 || !strings.Contains(r.stderr, "does not match the signed checksums.txt") {
		t.Fatalf("a tampered asset passed: exit %d %s", r.code, r.stderr)
	}
}

func TestVerifyRejectsABadSignature(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub})
	env = append(env, "COSIGN_RC=1")
	dir := fixtureAssets(t, releaseFiles())
	r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 minion_0.1.0_amd64.deb")
	if r.code == 0 || !strings.Contains(r.stderr, "cosign bundle of checksums.txt does not verify") {
		t.Fatalf("a failing cosign passed: exit %d %s", r.code, r.stderr)
	}
}

func TestVerifyRejectsAMissingBundleOrAsset(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub})
	dir := fixtureAssets(t, releaseFiles())
	rmFile(t, filepath.Join(dir, "checksums.txt.sigstore.json"))
	if r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 minion_0.1.0_amd64.deb"); r.code == 0 || !strings.Contains(r.stderr, "missing the cosign bundle") {
		t.Errorf("missing bundle: exit %d %s", r.code, r.stderr)
	}
	dir = fixtureAssets(t, releaseFiles())
	if r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 nope.deb"); r.code == 0 || !strings.Contains(r.stderr, "missing asset nope.deb") {
		t.Errorf("missing asset: exit %d %s", r.code, r.stderr)
	}
	if r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" main minion_0.1.0_amd64.deb"); r.code == 0 {
		t.Errorf("a branch name was accepted as a tag")
	}
}

// GitHub may rename an asset ("~" becomes "."): the hash is compared, not the name.
func TestVerifyComparesHashesNotNames(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub})
	dir := fixtureAssets(t, map[string]string{"minion_0.1.0~rc.1_amd64.deb": "deb-bytes"})
	if err := renameFile(filepath.Join(dir, "minion_0.1.0~rc.1_amd64.deb"), filepath.Join(dir, "minion_0.1.0.rc.1_amd64.deb")); err != nil {
		t.Fatal(err)
	}
	r := sh(t, env, "smoke_verify_release_assets "+shQuote(dir)+" v0.1.0 minion_0.1.0.rc.1_amd64.deb")
	if r.code != 0 {
		t.Fatalf("renamed asset: %s", r.all())
	}
}

func TestExpectVersion(t *testing.T) {
	if r := sh(t, nil, `smoke_expect_version "$(printf 'version: v0.1.0\ncommit: abc\n')" v0.1.0`); r.code != 0 {
		t.Errorf("good version rejected: %s", r.stderr)
	}
	for _, out := range []string{"version: v0.1.1", "version: dev", "xversion: v0.1.0", ""} {
		if r := sh(t, nil, "smoke_expect_version "+shQuote(out)+" v0.1.0"); r.code == 0 {
			t.Errorf("version output %q accepted", out)
		}
	}
}

// --- fetch.sh ----------------------------------------------------------------

// ghStub copies the fixture assets named by --pattern into --dir, like
// "gh release download".
const ghStub = `printf 'gh %s\n' "$*" >>"$STUB_LOG"
[ "$1" = release ] && [ "$2" = download ] || exit 2
tag=$3; shift 3
dir=""; pats=()
while [ $# -gt 0 ]; do
  case "$1" in
    --dir) dir=$2; shift 2 ;;
    --pattern) pats+=("$2"); shift 2 ;;
    *) shift ;;
  esac
done
[ -n "$dir" ] || exit 2
mkdir -p "$dir"
shopt -s nullglob
for f in "$FIXTURE"/*; do
  b=$(basename "$f")
  if [ ${#pats[@]} -eq 0 ]; then cp "$f" "$dir/$b"; continue; fi
  for p in "${pats[@]}"; do
    case "$b" in $p) cp "$f" "$dir/$b"; break ;; esac
  done
done
`

func TestFetchDownloadsAndVerifies(t *testing.T) {
	env, logPath := stubBin(t, map[string]string{"cosign": cosignStub, "gh": ghStub})
	fixture := fixtureAssets(t, releaseFiles())
	out := t.TempDir()
	env = append(env, "FIXTURE="+fixture)
	r := script(t, env, "", "fetch.sh", testTag, out, "*_linux_amd64.tar.gz")
	if r.code != 0 {
		t.Fatalf("fetch.sh: exit %d %s", r.code, r.all())
	}
	calls := readLog(t, logPath)
	if !strings.Contains(calls, "gh release download v0.1.0 --repo patrick-1984/ai-minion") || !strings.Contains(calls, "--pattern *_linux_amd64.tar.gz") {
		t.Errorf("unexpected gh call:\n%s", calls)
	}
	if !strings.Contains(calls, "cosign verify-blob") {
		t.Errorf("fetch.sh did not verify the cosign bundle:\n%s", calls)
	}
	if !fileExists(filepath.Join(out, "minion_0.1.0_linux_amd64.tar.gz")) || fileExists(filepath.Join(out, "minion_0.1.0_amd64.deb")) {
		t.Errorf("fetch.sh must download only the matching assets")
	}
}

func TestFetchRefusesBadInput(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub, "gh": ghStub})
	fixture := fixtureAssets(t, releaseFiles())
	env = append(env, "FIXTURE="+fixture)

	if r := script(t, env, "", "fetch.sh", "main", t.TempDir()); r.code == 0 || !strings.Contains(r.stderr, "not a release tag") {
		t.Errorf("a branch name: exit %d %s", r.code, r.stderr)
	}
	// A tampered archive.
	writeFile(t, filepath.Join(fixture, "minion_0.1.0_linux_amd64.tar.gz"), "tampered", 0o644)
	if r := script(t, env, "", "fetch.sh", testTag, t.TempDir()); r.code == 0 || !strings.Contains(r.stderr, "does not match the signed checksums.txt") {
		t.Errorf("tampered archive: exit %d %s", r.code, r.stderr)
	}
	// A failing signature.
	fixture = fixtureAssets(t, releaseFiles())
	bad := append([]string{}, env...)
	bad = append(bad, "FIXTURE="+fixture, "COSIGN_RC=1")
	if r := script(t, bad, "", "fetch.sh", testTag, t.TempDir()); r.code == 0 || !strings.Contains(r.stderr, "does not verify") {
		t.Errorf("bad signature: exit %d %s", r.code, r.stderr)
	}
}

// The draft is pinned: a checksums.txt other than the one publish.yml resolved
// is refused before anything is installed (the draft was rebuilt in between).
func TestFetchRefusesAChecksumsTxtThatIsNotPinned(t *testing.T) {
	env, _ := stubBin(t, map[string]string{"cosign": cosignStub, "gh": ghStub})
	fixture := fixtureAssets(t, releaseFiles())
	env = append(env, "FIXTURE="+fixture)
	pin, err := os.ReadFile(filepath.Join(fixture, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}

	good := append(append([]string{}, env...), "SMOKE_CHECKSUMS_SHA256="+sha(string(pin)))
	if r := script(t, good, "", "fetch.sh", testTag, t.TempDir(), "*_linux_amd64.tar.gz"); r.code != 0 {
		t.Fatalf("the pinned checksums.txt was refused: exit %d %s", r.code, r.all())
	}
	other := append(append([]string{}, env...), "SMOKE_CHECKSUMS_SHA256="+sha("another checksums.txt"))
	out := t.TempDir()
	if r := script(t, other, "", "fetch.sh", testTag, out, "*_linux_amd64.tar.gz"); r.code == 0 || !strings.Contains(r.stderr, "the draft changed after it was resolved") {
		t.Errorf("a checksums.txt with another hash passed: exit %d %s", r.code, r.stderr)
	}
	for _, bad := range []string{"nothex", strings.ToUpper(sha("x")), sha("x")[:63]} {
		malformed := append(append([]string{}, env...), "SMOKE_CHECKSUMS_SHA256="+bad)
		if r := script(t, malformed, "", "fetch.sh", testTag, t.TempDir()); r.code == 0 || !strings.Contains(r.stderr, "64 lowercase hex digits") {
			t.Errorf("pin %q: exit %d %s", bad, r.code, r.stderr)
		}
	}
}

func TestFetchPinsTheSignedReleaseManifest(t *testing.T) {
	env, logPath := stubBin(t, map[string]string{"cosign": cosignStub, "gh": ghStub})
	fixture := fixtureAssets(t, map[string]string{"release-manifest.json": componentTestManifest})
	pin, err := os.ReadFile(filepath.Join(fixture, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	env = append(env, "FIXTURE="+fixture, "SMOKE_CHECKSUMS_SHA256="+sha(string(pin)), "SMOKE_RELEASE_MANIFEST_SHA256="+sha(componentTestManifest))
	if r := script(t, env, "", "fetch.sh", componentTestTag, t.TempDir(), "checksums.txt"); r.code != 0 {
		t.Fatalf("the pinned manifest was refused: exit %d %s", r.code, r.all())
	}
	mustContain(t, "fetch cosign call", readLog(t, logPath), "--bundle ", "/release-manifest.json.sigstore.json")
	writeFile(t, filepath.Join(fixture, "release-manifest.json"), strings.Replace(componentTestManifest, `"worker":"v0.1.0"`, `"worker":"v0.1.1"`, 1), 0o644)
	if r := script(t, env, "", "fetch.sh", componentTestTag, t.TempDir(), "checksums.txt"); r.code == 0 || !strings.Contains(r.stderr, "release-manifest.json has sha256") {
		t.Fatalf("the replacement manifest with unchanged checksums passed: exit %d %s", r.code, r.all())
	}
}

func TestFetchManifestOnlyPinsAndVerifies(t *testing.T) {
	env, logPath := stubBin(t, map[string]string{"cosign": cosignStub, "gh": ghStub})
	fixture := fixtureAssets(t, fullReleaseFiles())
	env = append(env, "FIXTURE="+fixture)
	for _, tc := range []struct {
		name string
		pin  string
		rc   string
		err  string
	}{
		{"pinned", fullReleaseFiles()["release-manifest.json"], "0", ""},
		{"unpinned", "", "0", ""},
		{"different pin", "another manifest", "0", "the draft changed after it was resolved"},
		{"bad signature", "", "1", "does not verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pin := tc.pin
			if pin != "" {
				pin = sha(pin)
			}
			e := append(append([]string{}, env...), "SMOKE_RELEASE_MANIFEST_SHA256="+pin, "COSIGN_RC="+tc.rc)
			out := t.TempDir()
			r := script(t, e, "", "fetch.sh", testTag, out, "--manifest-only")
			if tc.err != "" {
				if r.code == 0 || !strings.Contains(r.stderr, tc.err) {
					t.Fatalf("exit %d %s, expected %q", r.code, r.all(), tc.err)
				}
				return
			}
			if r.code != 0 {
				t.Fatalf("manifest-only fetch: exit %d %s", r.code, r.all())
			}
			for _, name := range []string{"release-manifest.json", "release-manifest.json.sigstore.json"} {
				if !fileExists(filepath.Join(out, name)) {
					t.Errorf("manifest-only fetch did not download %s", name)
				}
			}
			entries, err := os.ReadDir(out)
			if err != nil || len(entries) != 2 {
				t.Errorf("manifest-only fetch downloaded %v: %v", entries, err)
			}
		})
	}
	calls := readLog(t, logPath)
	mustContain(t, "manifest verification", calls,
		"cosign verify-blob --bundle", "/release-manifest.json.sigstore.json",
		"--certificate-identity https://github.com/patrick-1984/ai-minion/.github/workflows/release.yml@refs/tags/"+testTag,
	)
	mustNotContain(t, "manifest fetch", calls, "--pattern checksums.txt")
	rmFile(t, filepath.Join(fixture, "release-manifest.json.sigstore.json"))
	if r := script(t, env, "", "fetch.sh", testTag, t.TempDir(), "--manifest-only"); r.code == 0 || !strings.Contains(r.stderr, "missing the cosign bundle") {
		t.Fatalf("missing manifest bundle: exit %d %s", r.code, r.all())
	}
}

// --- pin.sh: right before the publish -------------------------------------------

// dockerPin answers "docker buildx imagetools inspect" with STUB_DIGEST.
const dockerPin = `printf 'docker %s\n' "$*" >>"$STUB_LOG"
[ "$1 $2" = "buildx imagetools" ] && echo "$STUB_DIGEST"
exit 0
`

// fullReleaseFiles is releaseFiles plus the signed release-manifest.json, the
// complete asset set of a real release.
func fullReleaseFiles() map[string]string {
	files := releaseFiles()
	files["release-manifest.json"] = `{"version":"v0.1.0","image":{"repository":"ghcr.io/patrick-1984/minion","digest":"` + stubDigest + `"}}`
	files["minion_0.1.0_linux_amd64.tar.gz.sbom.json"] = "sbom-bytes"
	return files
}

// assetManifest is the recorded asset set of dir, made by the real function.
func assetManifest(t *testing.T, dir string) string {
	t.Helper()
	r := sh(t, nil, "smoke_asset_manifest "+shQuote(dir))
	if r.code != 0 || r.stdout == "" {
		t.Fatalf("smoke_asset_manifest: %d %s", r.code, r.all())
	}
	return r.stdout
}

func TestPinChecksTheCompleteAssetSetAndTheImage(t *testing.T) {
	env, logPath := stubBin(t, map[string]string{"gh": ghStub, "docker": dockerPin, "cosign": cosignStub})
	fixture := fixtureAssets(t, fullReleaseFiles())
	manifest := filepath.Join(t.TempDir(), "assets.manifest")
	writeFile(t, manifest, assetManifest(t, fixture), 0o644)
	tested := stubDigest
	env = append(env, "FIXTURE="+fixture, "STUB_DIGEST="+tested)

	r := script(t, env, "", "pin.sh", testTag, manifest, tested)
	if r.code != 0 {
		t.Fatalf("pin.sh: exit %d %s", r.code, r.all())
	}
	calls := readLog(t, logPath)
	// Every asset is downloaded (no pattern) and verified before the publish.
	mustContain(t, "pin.sh calls", calls, "gh release download v0.1.0", "docker buildx imagetools inspect ghcr.io/patrick-1984/minion:v0.1.0", "cosign verify-blob")
	mustNotContain(t, "pin.sh calls", calls, "--pattern")

	// Each of these keeps checksums.txt byte for byte (the old pin) and must
	// still be refused.
	mutations := map[string]func(dir string){
		"a missing archive":               func(d string) { rmFile(t, filepath.Join(d, "minion_0.1.0_linux_amd64.tar.gz")) },
		"a replaced archive":              func(d string) { writeFile(t, filepath.Join(d, "minion_0.1.0_amd64.deb"), "other-bytes", 0o644) },
		"a replaced bootstrap.sh":         func(d string) { writeFile(t, filepath.Join(d, "bootstrap.sh"), "#!/bin/sh\necho evil\n", 0o644) },
		"a replaced release-manifest":     func(d string) { writeFile(t, filepath.Join(d, "release-manifest.json"), `{"version":"v9"}`, 0o644) },
		"a replaced bundle":               func(d string) { writeFile(t, filepath.Join(d, "bootstrap.sh.sigstore.json"), `{"x":1}`, 0o644) },
		"a replaced install.ps1":          func(d string) { writeFile(t, filepath.Join(d, "install.ps1"), "Write-Host evil\n", 0o644) },
		"a missing install.sh":            func(d string) { rmFile(t, filepath.Join(d, "install.sh")) },
		"an added asset":                  func(d string) { writeFile(t, filepath.Join(d, "extra.txt"), "x", 0o644) },
		"a missing sbom":                  func(d string) { rmFile(t, filepath.Join(d, "minion_0.1.0_linux_amd64.tar.gz.sbom.json")) },
		"a missing release-manifest.json": func(d string) { rmFile(t, filepath.Join(d, "release-manifest.json")) },
	}
	for name, mutate := range mutations {
		changed := fixtureAssets(t, fullReleaseFiles())
		mutate(changed)
		sums, err := os.ReadFile(filepath.Join(changed, "checksums.txt"))
		if err != nil {
			t.Fatal(err)
		}
		orig, _ := os.ReadFile(filepath.Join(fixture, "checksums.txt"))
		if string(sums) != string(orig) {
			t.Fatalf("%s: the mutation must keep checksums.txt", name)
		}
		other := append(append([]string{}, env...), "FIXTURE="+changed)
		if r := script(t, other, "", "pin.sh", testTag, manifest, tested); r.code == 0 || !strings.Contains(r.stderr, "the draft changed after it was resolved") {
			t.Errorf("%s passed: exit %d %s", name, r.code, r.stderr)
		}
	}
	// The files are the recorded ones but a signature does not verify: the
	// release stays a draft.
	bad := append(append([]string{}, env...), "COSIGN_RC=1")
	if r := script(t, bad, "", "pin.sh", testTag, manifest, tested); r.code == 0 || !strings.Contains(r.stderr, "does not verify") {
		t.Errorf("a bad signature passed: exit %d %s", r.code, r.stderr)
	}
	// The signed manifest names another image digest (or none) than the tested one.
	for name, body := range map[string]string{
		"another digest": `{"image":{"repository":"ghcr.io/patrick-1984/minion","digest":"sha256:` + strings.Repeat("c", 64) + `"}}`,
		"another repo":   `{"image":{"repository":"ghcr.io/evil/minion","digest":"` + tested + `"}}`,
		"no image":       `{"version":"v0.1.0"}`,
	} {
		files := fullReleaseFiles()
		files["release-manifest.json"] = body
		dir := fixtureAssets(t, files)
		m := filepath.Join(t.TempDir(), "assets.manifest")
		writeFile(t, m, assetManifest(t, dir), 0o644)
		e := append(append([]string{}, env...), "FIXTURE="+dir)
		if r := script(t, e, "", "pin.sh", testTag, m, tested); r.code == 0 || !strings.Contains(r.stderr, "does not name exactly the image") {
			t.Errorf("manifest with %s passed: exit %d %s", name, r.code, r.stderr)
		}
	}
	// The image tag was pushed again: another digest.
	moved := append(append([]string{}, env...), "STUB_DIGEST=sha256:"+strings.Repeat("b", 64))
	if r := script(t, moved, "", "pin.sh", testTag, manifest, tested); r.code == 0 || !strings.Contains(r.stderr, "the image was pushed again") {
		t.Errorf("a moved image tag passed: exit %d %s", r.code, r.stderr)
	}
	// Bad arguments.
	empty := filepath.Join(t.TempDir(), "empty")
	writeFile(t, empty, "", 0o644)
	for _, args := range [][]string{
		{"main", manifest, tested},
		{testTag, filepath.Join(t.TempDir(), "absent"), tested},
		{testTag, empty, tested},
		{testTag, manifest, "latest"},
		{testTag, manifest, ""},
		{testTag, manifest},
	} {
		if r := script(t, env, "", "pin.sh", args...); r.code == 0 {
			t.Errorf("pin.sh %q was accepted", args)
		}
	}
}

func TestRequireSignedAssets(t *testing.T) {
	needTools(t, "python3")
	ok := fixtureAssets(t, fullReleaseFiles())
	if r := sh(t, nil, "smoke_require_signed_assets "+shQuote(ok)); r.code != 0 {
		t.Fatalf("a complete release was refused: %s", r.all())
	}
	for name, drop := range map[string]string{
		"checksums.txt":                   "checksums.txt",
		"the checksums bundle":            "checksums.txt.sigstore.json",
		"release-manifest.json":           "release-manifest.json",
		"the release-manifest bundle":     "release-manifest.json.sigstore.json",
		"the bootstrap bundle":            "bootstrap.sh.sigstore.json",
		"bootstrap.sh (its bundle stays)": "bootstrap.sh",
		"the install.sh bundle":           "install.sh.sigstore.json",
		"the install.ps1 bundle":          "install.ps1.sigstore.json",
		"install.ps1 (its bundle stays)":  "install.ps1",
	} {
		dir := fixtureAssets(t, fullReleaseFiles())
		rmFile(t, filepath.Join(dir, drop))
		if r := sh(t, nil, "smoke_require_signed_assets "+shQuote(dir)); r.code == 0 {
			t.Errorf("a release without %s was accepted", name)
		}
	}
}

func TestRequireSignedAssetsChecksManifestInstallerDigestsByName(t *testing.T) {
	needTools(t, "python3")
	const installer = "android.sh"
	const content = "#!/bin/sh\necho android\n"
	for _, c := range []struct {
		name, want string
		change     func(string)
	}{
		{name: "present and matching"},
		{"missing installer and bundle", "the release has no android.sh,", func(dir string) {
			rmFile(t, filepath.Join(dir, installer))
			rmFile(t, filepath.Join(dir, installer+".sigstore.json"))
			writeFile(t, filepath.Join(dir, "replacement.sh"), content, 0o644)
		}},
		{"different installer bytes", "android.sh does not match the sha256", func(dir string) {
			writeFile(t, filepath.Join(dir, installer), "different installer", 0o644)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := fullReleaseFiles()
			files[installer] = content
			files["release-manifest.json"] = `{"artifacts":[{"name":"` + installer + `","sha256":"` + sha(content) + `"}]}`
			dir := fixtureAssets(t, files)
			if c.change != nil {
				c.change(dir)
			}
			r := sh(t, nil, "smoke_require_signed_assets "+shQuote(dir))
			if (c.want == "" && r.code != 0) || (c.want != "" && (r.code == 0 || !strings.Contains(r.stderr, c.want))) {
				t.Errorf("exit %d, want %q: %s", r.code, c.want, r.all())
			}
		})
	}
}

func TestPinAndFetchVerifyDeviceInstallerAssets(t *testing.T) {
	const tag = "v0.17.0-rc.2"
	const apk = "minion-android-0.17.0-rc.2.apk"
	cosign := `if [ "$2" = --bundle ] && [ "$(cat "$3")" = invalid ]; then exit 1; fi` + "\n" + cosignStub
	env, logPath := stubBin(t, map[string]string{"gh": ghStub, "docker": dockerPin, "cosign": cosign})
	files := fullReleaseFiles()
	files["release-manifest.json"] = strings.ReplaceAll(files["release-manifest.json"], testTag, tag)
	files["android.sh"] = "#!/bin/sh\necho android\n"
	files["esp32.sh"] = "#!/bin/sh\necho esp32\n"
	files[apk] = "apk-bytes"
	fixture := fixtureAssets(t, files)
	env = append(env, "FIXTURE="+fixture, "STUB_DIGEST="+stubDigest)
	manifest := filepath.Join(t.TempDir(), "assets.manifest")
	pin := func() result {
		writeFile(t, manifest, assetManifest(t, fixture), 0o644)
		return script(t, env, "", "pin.sh", tag, manifest, stubDigest)
	}

	if r := pin(); r.code != 0 {
		t.Fatalf("pin.sh: exit %d %s", r.code, r.all())
	}
	out := t.TempDir()
	if r := script(t, env, "", "fetch.sh", tag, out, "*.apk"); r.code != 0 {
		t.Fatalf("fetch.sh: exit %d %s", r.code, r.all())
	}
	for _, name := range []string{"android.sh", "esp32.sh"} {
		bundle := name + ".sigstore.json"
		mustContain(t, "signature checks", readLog(t, logPath), "--bundle "+filepath.Join(out, bundle))
		path := filepath.Join(fixture, bundle)
		rmFile(t, path)
		if r := pin(); r.code == 0 || !strings.Contains(r.stderr, "has no cosign bundle "+bundle) {
			t.Errorf("pin.sh accepted a missing %s: exit %d %s", bundle, r.code, r.all())
		}
		writeFile(t, path, "invalid", 0o644)
		if r := pin(); r.code == 0 || !strings.Contains(r.stderr, "cosign bundle of "+name+" does not verify") {
			t.Errorf("pin.sh accepted an invalid %s: exit %d %s", bundle, r.code, r.all())
		}
		writeFile(t, path, "{}", 0o644)
	}

	writeFile(t, filepath.Join(fixture, apk), "other-apk-bytes", 0o644)
	// Refused either way: no downloaded file has the APK's signed digest, or
	// the file does not match it.
	if r := pin(); r.code == 0 || (!strings.Contains(r.stderr, apk+" does not match the signed checksums.txt") &&
		!strings.Contains(r.stderr, "no asset with the sha256 of "+apk)) {
		t.Errorf("pin.sh accepted a tampered APK: exit %d %s", r.code, r.all())
	}
}

// --- the publish gate, simulated -----------------------------------------------

// Run the actual workflow gate, including digest output, with simulated job
// results. A job may be skipped only when the verified plan says it was carried.
func TestSmokeGateOnlyAllowsThePlannedResults(t *testing.T) {
	needTools(t, "bash")
	doc := jobBlock(t, readRepoFile(t, ".github/workflows/smoke.yml"), "smoke-passed")
	_, steps, ok := strings.Cut(doc, "        run: |\n")
	if !ok {
		t.Fatal("smoke-passed has no run script")
	}
	body := regexp.MustCompile(`(?m)^          `).ReplaceAllString(steps, "")
	full := []string{
		"PLAN_RESULT=success", "BOOTSTRAP_RESULT=success", "PACKAGES_REBUILT=true",
		"DEB_RESULT=success", "RPM_RESULT=success", "IMAGE_REBUILT=true", "IMAGE_RESULT=success",
		"MACOS_REBUILT=true", "MACOS_RESULT=success", "WINDOWS_REBUILT=true", "WINDOWS_RESULT=success",
		"MANIFEST_DIGEST=" + stubDigest, "TESTED_DIGEST=" + stubDigest,
	}
	carried := []string{
		"PACKAGES_REBUILT=false", "DEB_RESULT=skipped", "RPM_RESULT=skipped",
		"IMAGE_REBUILT=false", "IMAGE_RESULT=skipped", "TESTED_DIGEST=",
		"MACOS_REBUILT=false", "MACOS_RESULT=skipped", "WINDOWS_REBUILT=false", "WINDOWS_RESULT=skipped",
	}
	for _, tc := range []struct {
		name      string
		overrides []string
		success   bool
	}{
		{"full rebuild", nil, true},
		{"Android-only release", carried, true},
		{"only packages rebuilt", append(append([]string{}, carried...), "PACKAGES_REBUILT=true", "DEB_RESULT=success", "RPM_RESULT=success"), true},
		{"mixed worker and image rebuild", []string{"WINDOWS_REBUILT=false", "WINDOWS_RESULT=skipped", "MACOS_REBUILT=false", "MACOS_RESULT=skipped"}, true},
		{"plan failed", []string{"PLAN_RESULT=failure"}, false},
		{"bootstrap skipped", []string{"BOOTSTRAP_RESULT=skipped"}, false},
		{"package failure", []string{"DEB_RESULT=failure"}, false},
		{"package cancelled", []string{"RPM_RESULT=cancelled"}, false},
		{"Windows skipped", []string{"WINDOWS_RESULT=skipped"}, false},
		{"macOS result missing", []string{"MACOS_RESULT="}, false},
		{"image skipped", []string{"IMAGE_RESULT=skipped"}, false},
		{"unplanned job", []string{"WINDOWS_REBUILT=false"}, false},
		{"empty selection", []string{"IMAGE_REBUILT=", "IMAGE_RESULT=skipped"}, false},
		{"missing image test digest", []string{"TESTED_DIGEST="}, false},
		{"different image test digest", []string{"TESTED_DIGEST=sha256:" + strings.Repeat("b", 64)}, false},
		{"invalid carried image digest", append(append([]string{}, carried...), "MANIFEST_DIGEST=latest"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			writeFile(t, output, "", 0o644)
			env := append(append([]string{}, full...), "GITHUB_OUTPUT="+output)
			env = append(env, tc.overrides...)
			r := run(t, repoRoot(t), env, "", "bash", "-c", body)
			if (r.code == 0) != tc.success {
				t.Fatalf("exit %d %s, expected success %v", r.code, r.all(), tc.success)
			}
			got, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc.success {
				want = "digest=" + stubDigest + "\n"
			}
			if string(got) != want {
				t.Errorf("gate output = %q, want %q", got, want)
			}
		})
	}
}

// A complete download must hold every payload that checksums.txt lists, by
// hash: a component release without its only rebuilt asset (the APK) is
// refused, while a package that GitHub renamed ("~" becomes ".") still counts.
func TestRequireSignedAssetsNeedsEveryChecksummedPayload(t *testing.T) {
	files := fullReleaseFiles()
	files["minion-android-0.1.0.apk"] = "apk-bytes"
	files["minion_0.1.0~rc.1_arm64.deb"] = "rc-deb-bytes"
	dir := fixtureAssets(t, files)
	if err := os.Rename(filepath.Join(dir, "minion_0.1.0~rc.1_arm64.deb"), filepath.Join(dir, "minion_0.1.0.rc.1_arm64.deb")); err != nil {
		t.Fatal(err)
	}
	if r := sh(t, nil, "smoke_require_signed_assets "+shQuote(dir)); r.code != 0 {
		t.Fatalf("a complete release with a renamed package was refused: %s", r.all())
	}
	rmFile(t, filepath.Join(dir, "minion-android-0.1.0.apk"))
	r := sh(t, nil, "smoke_require_signed_assets "+shQuote(dir))
	if r.code == 0 || !strings.Contains(r.all(), "minion-android-0.1.0.apk") {
		t.Fatalf("a release without its APK was accepted: %s", r.all())
	}
}

// A release from the Minion controller on names ten components; the plan
// reports the controller too, while older nine-component manifests stay valid
// (TestSmokeReleasePlan).
func TestSmokeReleasePlanWithController(t *testing.T) {
	needTools(t, "python3")
	manifest := filepath.Join(t.TempDir(), "release-manifest.json")
	doc := strings.Replace(artifactTestManifest, `"android-apk":"v0.1.1",`, `"android-apk":"v0.1.1","android-controller":"v0.1.0",`, 1)
	writeFile(t, manifest, doc, 0o644)
	r := sh(t, nil, "smoke_release_plan "+shQuote(manifest)+" "+componentTestTag)
	if r.code != 0 || !strings.Contains(r.stdout, "android-controller=false\n") || !strings.Contains(r.stdout, "android-apk=true\n") {
		t.Fatalf("plan: exit %d %s", r.code, r.all())
	}
	// Ten names minus one is incomplete.
	writeFile(t, manifest, strings.Replace(doc, `"worker-macos":"v0.1.0",`, "", 1), 0o644)
	if r := sh(t, nil, "smoke_release_plan "+shQuote(manifest)+" "+componentTestTag); r.code == 0 {
		t.Fatalf("an incomplete ten-component manifest passed: %s", r.all())
	}
}
