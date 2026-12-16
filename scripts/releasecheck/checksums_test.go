package releasecheck

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestReleaseChecksumsRequireEveryPayload(t *testing.T) {
	needTools(t, "bash", "sha256sum")
	const tag = "v0.35.1-rc.2"
	workerArchiveSuffixes := []string{
		"linux_amd64.tar.gz", "linux_arm64.tar.gz", "linux_armv7.tar.gz",
		"darwin_amd64.tar.gz", "darwin_arm64.tar.gz",
		"windows_amd64_preview.zip", "windows_arm64_preview.zip",
	}
	names := []string{
		"minion_0.35.1~rc.2_amd64.deb", "minion_0.35.1~rc.2_arm64.deb", "minion_0.35.1~rc.2_armhf.deb",
		"minion-0.35.1~rc.2-1.x86_64.rpm", "minion-0.35.1~rc.2-1.aarch64.rpm", "minion-0.35.1~rc.2-1.armv7hl.rpm",
		"minion-android-0.35.1-rc.2.apk", "minion-android-controller-0.35.1-rc.2.apk", "minion-tray-0.35.1-rc.2-darwin-universal.tar.gz",
		"minion-tray-0.35.1-rc.2-windows-amd64.zip", "minion-tray-0.35.1-rc.2-windows-arm64.zip",
		"minion-tray-0.35.1-rc.2-linux-amd64.tar.gz", "minion-tray-0.35.1-rc.2-linux-arm64.tar.gz",
		// The installer scripts are listed too (each also has its own bundle).
		"bootstrap.sh", "install.sh", "install.ps1", "android.sh", "esp32.sh",
	}
	for _, suffix := range workerArchiveSuffixes {
		name := "minion_0.35.1-rc.2_" + suffix
		names = append(names, name, name+".sbom.json")
	}
	sort.Strings(names)
	dir := t.TempDir()
	var want strings.Builder
	for _, name := range names {
		writeReleaseFixture(t, dir, name, name+" bytes")
		want.WriteString(sha256Hex([]byte(name+" bytes")) + "  " + name + "\n")
	}
	verify := func() result {
		t.Helper()
		return run(t, "", nil, "bash", scriptPath(t, "scripts/release/checksums.sh"), tag, dir)
	}
	for range 2 {
		res := verify()
		path := filepath.Join(dir, "checksums.txt")
		got, err := os.ReadFile(path)
		if res.code != 0 || err != nil || string(got) != want.String() {
			t.Fatalf("checksums (exit %d): %s (%v)\ngot:\n%s\nwant:\n%s", res.code, res.combined(), err, got, want.String())
		}
	}
	for _, unexpected := range []string{"bootstrap.sh.sigstore.json", "release-manifest.json", ".unexpected"} {
		writeReleaseFixture(t, dir, unexpected, "not a payload")
		if res := verify(); res.code == 0 || !strings.Contains(res.stderr, unexpected) {
			t.Errorf("unexpected payload %s was accepted (exit %d): %s", unexpected, res.code, res.combined())
		}
		if err := os.Remove(filepath.Join(dir, unexpected)); err != nil {
			t.Fatal(err)
		}
	}
	omitted := "minion_0.35.1-rc.2_linux_armv7.tar.gz.sbom.json"
	if err := os.Remove(filepath.Join(dir, omitted)); err != nil {
		t.Fatal(err)
	}
	if res := verify(); res.code == 0 || !strings.Contains(res.stderr, omitted) {
		t.Errorf("missing payload %s was accepted (exit %d): %s", omitted, res.code, res.combined())
	}
	writeReleaseFixture(t, dir, omitted, omitted+" bytes")
	if err := os.Remove(filepath.Join(dir, "esp32.sh")); err != nil {
		t.Fatal(err)
	}
	if res := verify(); res.code == 0 || !strings.Contains(res.stderr, "esp32.sh") {
		t.Errorf("missing installer esp32.sh was accepted (exit %d): %s", res.code, res.combined())
	}
}
