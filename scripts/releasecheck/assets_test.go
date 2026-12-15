package releasecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeReleaseDownload = `#!/usr/bin/env bash
set -euo pipefail
[ "$3" = v0.35.0 ]
case "$2" in
view) printf '%s\n' '{"tagName":"v0.35.0","isDraft":false,"isPrerelease":false}' ;;
download)
  shift 3
  while [ "$#" -gt 0 ]; do
    case "$1" in
    --dir) dest=$2 ;;
    --pattern)
      for file in "$FIXTURE_DIR"/$2; do
        [ -f "$file" ] || continue
        cp "$file" "$dest"
      done ;;
    esac
    shift 2
  done ;;
*) exit 42 ;;
esac
`

const fakeBaseSignature = `#!/usr/bin/env bash
set -euo pipefail
[[ "$*" == *'/.github/workflows/release.yml@refs/tags/v0.35.0 '* ]]
[[ " $* " == *'--certificate-oidc-issuer https://token.actions.githubusercontent.com '* ]]
if [ "$1" = verify-blob ]; then
  [[ "$*" == *'--certificate-github-workflow-ref refs/tags/v0.35.0 '* ]]
  [ "$(cat "$3")" = valid ]
else
  [ "$1" = verify ]
  [ "${BAD_IMAGE_SIGNATURE:-}" != yes ]
  printf 'verify %s\n' "$2" >> "$CALLS"
fi
`

func writeReleaseFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseImageRetagRequiresPreviousSignature(t *testing.T) {
	needTools(t, "bash", "jq")
	const digest = "sha256:" + shaA
	const ref = "ghcr.io/patrick-1984/minion@" + digest
	for _, bad := range []bool{false, true} {
		source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
		calls := filepath.Join(bin, "calls")
		writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
		writeReleaseFixture(t, bin, "cosign", strings.Replace(fakeBaseSignature, "set -euo pipefail", `set -euo pipefail
if [ "$1" = sign ]; then printf '%s\n' "$*" >>"$CALLS"; exit 0; fi`, 1))
		writeReleaseFixture(t, bin, "docker", `#!/usr/bin/env bash
printf '%s\n' "$*" >>"$CALLS"
if [ "$3" = inspect ]; then printf '{"digest":"%s"}\n' "$REGISTRY_DIGEST"; fi
`)
		writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
		writeReleaseFixture(t, source, "release-manifest.json", `{"schema":1,"version":"v0.35.0","image":{"repository":"ghcr.io/patrick-1984/minion","digest":"`+digest+`"}}`)
		env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "CALLS=" + calls,
			"FIXTURE_DIR=" + source, "REGISTRY_DIGEST=" + digest}
		if bad {
			env = append(env, "BAD_IMAGE_SIGNATURE=yes")
		}
		res := run(t, work, env, "bash", scriptPath(t, "scripts/release/carry-hub-image.sh"), "v0.35.1-rc.2", "v0.35.0", work)
		got, err := os.ReadFile(calls)
		if bad {
			if res.code == 0 || !os.IsNotExist(err) {
				t.Fatalf("an unverified image must not be retagged: %s, %v", res.combined(), err)
			}
			continue
		}
		want := "verify " + ref + "\n" +
			"buildx imagetools create --tag ghcr.io/patrick-1984/minion:v0.35.1-rc.2 " + ref + "\n" +
			"buildx imagetools inspect ghcr.io/patrick-1984/minion:v0.35.1-rc.2 --format {{json .Manifest}}\n" +
			"sign --yes " + ref + "\n"
		if res.code != 0 || err != nil || string(got) != want {
			t.Fatalf("exit %d: %s; calls %q (%v), want %q", res.code, res.combined(), got, err, want)
		}
		got, err = os.ReadFile(filepath.Join(work, "hub-image.ref"))
		if err != nil || string(got) != ref+"\n" {
			t.Errorf("staged image reference = %q, want %s (%v)", got, ref, err)
		}
	}
}

const priorManifest = `{"schema":1,"version":"v0.35.0","components":{"hub":"v0.35.0","worker":"v0.34.1","android":"v0.34.1","tray":"v0.35.0"}}`

var linuxPayloads = []string{
	"minion_0.35.0_linux_amd64.tar.gz", "minion_0.35.0_linux_amd64.tar.gz.sbom.json",
	"minion_0.35.0_linux_arm64.tar.gz", "minion_0.35.0_linux_arm64.tar.gz.sbom.json",
	"minion_0.35.0_linux_armv7.tar.gz", "minion_0.35.0_linux_armv7.tar.gz.sbom.json",
}

func TestReleaseCarryVerifiesExactPriorPayloads(t *testing.T) {
	needTools(t, "bash", "jq", "python3", "sha256sum")
	for _, tc := range []struct {
		name      string
		mutate    func(*testing.T, string)
		rejection bool
	}{
		{name: "verified stable to RC"},
		{"wrong payload hash", func(t *testing.T, dir string) {
			writeReleaseFixture(t, dir, linuxPayloads[0], "contents of "+linuxPayloads[1])
		}, true},
		{"missing payload", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, linuxPayloads[0])); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"missing checksum", func(t *testing.T, dir string) {
			file := filepath.Join(dir, "checksums.txt")
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			_, withoutFirst, _ := strings.Cut(string(raw), "\n")
			writeReleaseFixture(t, dir, "checksums.txt", withoutFirst)
		}, true},
		{"wrong checksum signature", func(t *testing.T, dir string) {
			writeReleaseFixture(t, dir, "checksums.txt.sigstore.json", "invalid")
		}, true},
		{"wrong manifest signature", func(t *testing.T, dir string) {
			writeReleaseFixture(t, dir, "release-manifest.json.sigstore.json", "invalid")
		}, true},
		{"manifest names wrong tag", func(t *testing.T, dir string) {
			writeReleaseFixture(t, dir, "release-manifest.json", strings.Replace(priorManifest, "v0.35.0", "v0.35.1", 1))
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
			writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
			writeReleaseFixture(t, bin, "cosign", fakeBaseSignature)
			var manifest strings.Builder
			for _, name := range linuxPayloads {
				body := "contents of " + name
				writeReleaseFixture(t, source, name, body)
				manifest.WriteString(sha256Hex([]byte(body)) + "  " + name + "\n")
			}
			writeReleaseFixture(t, source, "checksums.txt", manifest.String())
			writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "valid")
			writeReleaseFixture(t, source, "release-manifest.json", priorManifest)
			writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
			if tc.mutate != nil {
				tc.mutate(t, source)
			}
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FIXTURE_DIR=" + source}
			res := run(t, work, env, "bash", scriptPath(t, "scripts/release/carry.sh"),
				"v0.35.0", "v0.35.1-rc.2", work, "worker-linux")
			if tc.rejection {
				if res.code == 0 || res.stdout != "" {
					t.Fatalf("unverified release was accepted (exit %d): %s", res.code, res.combined())
				}
				if got, err := os.ReadDir(work); err != nil || len(got) != 0 {
					t.Errorf("unverified payloads entered staging: %v, %v", got, err)
				}
				return
			}
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.combined())
			}
			mustContain(t, "artifact origins", res.stdout, `"worker-linux":"v0.34.1"`)
			got, err := os.ReadDir(work)
			if err != nil || len(got) != len(linuxPayloads) {
				t.Errorf("unexpected staged files: %v, %v", got, err)
			}
			for _, name := range linuxPayloads {
				renamed := strings.Replace(name, "0.35.0", "0.35.1-rc.2", 1)
				got, err := os.ReadFile(filepath.Join(work, renamed))
				if err != nil || string(got) != "contents of "+name {
					t.Errorf("copy of %s changed: %q, %v", name, got, err)
				}
			}
		})
	}
}

func TestReleaseCarryPrefersArtifactOriginAndFallsBackForLegacy(t *testing.T) {
	needTools(t, "bash", "jq", "python3", "sha256sum")
	const apk = "minion-android-0.35.0.apk"
	for _, tc := range []struct{ name, manifest, want string }{
		{"legacy release tag", `{"schema":1,"version":"v0.35.0"}`, "v0.35.0"},
		{"legacy group", priorManifest, "v0.34.1"},
		{"explicit group", strings.Replace(priorManifest, `"worker":`, `"android-apk":"v0.33.0","worker":`, 1), "v0.33.0"},
		{"explicit invalid group", strings.Replace(priorManifest, `"worker":`, `"android-apk":null,"worker":`, 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
			writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
			writeReleaseFixture(t, bin, "cosign", fakeBaseSignature)
			writeReleaseFixture(t, source, apk, "same APK bytes")
			writeReleaseFixture(t, source, "checksums.txt", sha256Hex([]byte("same APK bytes"))+"  "+apk+"\n")
			writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "valid")
			writeReleaseFixture(t, source, "release-manifest.json", tc.manifest)
			writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FIXTURE_DIR=" + source}
			res := run(t, work, env, "bash", scriptPath(t, "scripts/release/carry.sh"), "v0.35.0", "v0.35.1", work, "android-apk")
			if tc.want == "" {
				if res.code == 0 {
					t.Errorf("invalid artifact origin was accepted: %s", res.combined())
				}
				return
			}
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.combined())
			}
			mustContain(t, "APK origin", res.stdout, `"android-apk":"`+tc.want+`"`)
		})
	}
}

func TestReleaseCarryChecksBothSignedAPKDigests(t *testing.T) {
	needTools(t, "bash", "jq", "sha256sum")
	const apk = "minion-android-0.35.0.apk"
	const body = "previous APK"
	sum := sha256Hex([]byte(body))
	for _, digest := range []string{sum, sha256Hex([]byte("other APK"))} {
		t.Run(digest[:8], func(t *testing.T) {
			source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
			writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
			writeReleaseFixture(t, bin, "cosign", fakeBaseSignature)
			writeReleaseFixture(t, source, apk, body)
			writeReleaseFixture(t, source, "checksums.txt", sum+"  "+apk+"\n")
			writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "valid")
			writeReleaseFixture(t, source, "release-manifest.json",
				`{"schema":1,"version":"v0.35.0","artifacts":[{"name":"`+apk+`","sha256":"`+digest+`"}]}`)
			writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FIXTURE_DIR=" + source}
			res := run(t, work, env, "bash", scriptPath(t, "scripts/release/carry.sh"), "v0.35.0", "v0.35.1", work, "android-apk")
			out := filepath.Join(work, "minion-android-0.35.1.apk")
			if digest == sum {
				if got, err := os.ReadFile(out); res.code != 0 || err != nil || string(got) != body {
					t.Fatalf("matching signed digests: exit %d %s, output %q (%v)", res.code, res.combined(), got, err)
				}
			} else if _, err := os.Stat(out); res.code != 1 || !os.IsNotExist(err) || !strings.Contains(res.stderr, "does not match the signed release manifest") {
				t.Errorf("conflicting signed APK digests were not rejected: exit %d %s, output stat %v", res.code, res.combined(), err)
			}
		})
	}
}
