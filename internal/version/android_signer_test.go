package version

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidSigningCertMatchesTheAndroidBuild(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "android", "signing-cert.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(strings.ToLower(string(b))); got != AndroidSigningCertSHA256 {
		t.Fatalf("android/signing-cert.sha256 = %s, AndroidSigningCertSHA256 = %s", got, AndroidSigningCertSHA256)
	}
}

// The dedicated-device QR code names exactly the two signed APKs of the
// release, with the digests of its signed checksums.
func TestAndroidSourcesOfARelease(t *testing.T) {
	v, _ := ParseVersion("v0.36.0")
	rel := Release{Tag: "v0.36.0", Assets: []Asset{
		{Name: "minion-android-0.36.0.apk", URL: "https://example.com/w.apk"},
		{Name: "minion-android-controller-0.36.0.apk", URL: "https://example.com/c.apk"},
	}}
	sums := Checksums{"minion-android-0.36.0.apk": strings.Repeat("A", 64), "minion-android-controller-0.36.0.apk": strings.Repeat("b", 64)}
	s, err := androidSources(rel, sums, v)
	if err != nil {
		t.Fatal(err)
	}
	if s.WorkerURL != "https://example.com/w.apk" || s.WorkerSHA256 != strings.Repeat("a", 64) ||
		s.ControllerURL != "https://example.com/c.apk" || s.ControllerSHA256 != strings.Repeat("b", 64) {
		t.Fatalf("sources = %+v", s)
	}
	delete(sums, "minion-android-controller-0.36.0.apk")
	if _, err := androidSources(rel, sums, v); err == nil {
		t.Fatal("a release without a signed controller APK gave sources")
	}
	sums["minion-android-controller-0.36.0.apk"] = strings.Repeat("b", 64)
	rel.Assets[1].URL = "http://example.com/c.apk"
	if _, err := androidSources(rel, sums, v); err == nil {
		t.Fatal("a plain http source was accepted")
	}
}
