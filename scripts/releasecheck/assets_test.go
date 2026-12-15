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

func TestReleaseAssetsVerifyBeforeStaging(t *testing.T) {
	needTools(t, "bash", "jq", "sha256sum")
	const (
		archive = "minion_0.35.0_linux_amd64.tar.gz"
		tray    = "minion-tray-0.35.0-windows-arm64.zip"
		apk     = "minion-android-0.35.0.apk"
	)
	for _, tc := range []struct{ name, failure string }{
		{"valid", ""},
		{"another asset's valid hash", "does not match the signed checksum"},
		{"missing listed payload", "missing previous asset"},
		{"unsigned payload", "absent from the signed checksums"},
		{"bad signature", "does not verify for v0.35.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
			writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
			writeReleaseFixture(t, bin, "cosign", fakeBaseSignature)
			files := []string{archive, archive + ".sbom.json", "minion_0.35.0_armhf.deb", "minion-0.35.0-1.armv7hl.rpm", tray, apk}
			var checksums strings.Builder
			for _, f := range files {
				body := "contents of " + f
				writeReleaseFixture(t, source, f, body)
				checksums.WriteString(sha256Hex([]byte(body)) + "  " + f + "\n")
			}
			writeReleaseFixture(t, source, "checksums.txt", checksums.String())
			writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "valid")
			writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
			writeReleaseFixture(t, source, "release-manifest.json", `{"schema":1,"version":"v0.35.0","components":{"hub":"v0.35.0","worker":"v0.34.1","android":"v0.35.0","tray":"v0.35.0"}}`)
			switch tc.name {
			case "another asset's valid hash":
				writeReleaseFixture(t, source, archive, "contents of "+tray)
			case "missing listed payload":
				if err := os.Remove(filepath.Join(source, archive)); err != nil {
					t.Fatal(err)
				}
			case "unsigned payload":
				writeReleaseFixture(t, source, "minion_0.35.0_unlisted.tar.gz", "unsigned")
			case "bad signature":
				writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "invalid")
			}
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FIXTURE_DIR=" + source,
				"TAG=v0.35.1", "PREVIOUS=v0.35.0", "BUILD_HUB=true", "BUILD_ANDROID=true", "BUILD_TRAY=false", "MINION_BUILD_WORKER=false"}
			res := run(t, work, env, "bash", scriptPath(t, "scripts/release-assets.sh"), filepath.Join(work, "base"))
			if tc.failure != "" {
				if res.code == 0 || !strings.Contains(res.stderr, tc.failure) || res.stdout != "" {
					t.Fatalf("exit %d, want %q: %s", res.code, tc.failure, res.combined())
				}
				return
			}
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.combined())
			}
			mustContain(t, "component origins", res.stdout,
				`components={"hub":"v0.35.1","worker":"v0.34.1","android":"v0.35.1","tray":"v0.35.0"}`)
			for _, f := range files {
				dir := "worker-dist"
				if f == tray {
					dir = "tray-dist"
				}
				if f == apk {
					continue
				}
				got, err := os.ReadFile(filepath.Join(work, dir, strings.Replace(f, "0.35.0", "0.35.1", 1)))
				if err != nil || string(got) != "contents of "+f {
					t.Errorf("the renamed copy of %s changed: %q, %v", f, got, err)
				}
			}
			if _, err := os.Stat(filepath.Join(work, "android-dist")); !os.IsNotExist(err) {
				t.Errorf("rebuilt APK must not be copied: %v", err)
			}
		})
	}
}

func TestReleaseImageRetagRequiresPreviousSignature(t *testing.T) {
	needTools(t, "bash")
	for _, bad := range []bool{false, true} {
		dir := t.TempDir()
		calls := filepath.Join(dir, "calls")
		writeReleaseFixture(t, dir, "cosign", fakeBaseSignature)
		writeReleaseFixture(t, dir, "docker", "#!/bin/sh\n"+`printf '%s\n' "$*" >> "$CALLS"`+"\n")
		env := []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"), "CALLS=" + calls}
		if bad {
			env = append(env, "BAD_IMAGE_SIGNATURE=yes")
		}
		digest := "sha256:" + shaA
		res := run(t, dir, env, "bash", scriptPath(t, "scripts/retag-release-image.sh"), "v0.35.1", "v0.35.0", digest)
		got, err := os.ReadFile(calls)
		if bad {
			if res.code == 0 || !os.IsNotExist(err) {
				t.Fatalf("an unverified image must not be retagged: %s, %v", res.combined(), err)
			}
			continue
		}
		ref := "ghcr.io/patrick-1984/minion@" + digest
		want := "verify " + ref + "\nbuildx imagetools create --tag ghcr.io/patrick-1984/minion:v0.35.1 " + ref + "\n"
		if res.code != 0 || err != nil || string(got) != want {
			t.Fatalf("exit %d: %s; calls %q (%v), want %q", res.code, res.combined(), got, err, want)
		}
	}
}

func TestReleaseAssetsReadTheLegacyHubDigest(t *testing.T) {
	needTools(t, "bash", "jq")
	source, bin, work := t.TempDir(), t.TempDir(), t.TempDir()
	writeReleaseFixture(t, bin, "gh", fakeReleaseDownload)
	writeReleaseFixture(t, bin, "cosign", fakeBaseSignature)
	writeReleaseFixture(t, source, "checksums.txt", shaA+"  minion_0.35.0_linux_amd64.tar.gz\n")
	writeReleaseFixture(t, source, "checksums.txt.sigstore.json", "valid")
	writeReleaseFixture(t, source, "release-manifest.json.sigstore.json", "valid")
	writeReleaseFixture(t, source, "release-manifest.json", `{"schema":1,"version":"v0.35.0","image":{"repository":"ghcr.io/patrick-1984/minion","digest":"sha256:`+shaA+`"}}`)
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "FIXTURE_DIR=" + source,
		"TAG=v0.35.1", "PREVIOUS=v0.35.0", "BUILD_HUB=false", "BUILD_ANDROID=true", "BUILD_TRAY=true", "MINION_BUILD_WORKER=true"}
	res := run(t, work, env, "bash", scriptPath(t, "scripts/release-assets.sh"), filepath.Join(work, "base"))
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.combined())
	}
	mustContain(t, "carried Hub", res.stdout,
		`components={"hub":"v0.35.0","worker":"v0.35.1","android":"v0.35.1","tray":"v0.35.1"}`,
		"base_digest=sha256:"+shaA)
}
