package version

import (
	"context"
	"errors"
	"fmt"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func androidMeta(t *testing.T, h *apkHost, tag string) (AndroidMeta, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u := h.updater(t)
	rels, err := u.Source.Releases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return u.VerifiedAndroid(ctx, rels, tag)
}

func sha(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

// The Hub learns the Android build, digest and code of a release from the
// signed metadata: a carried APK keeps its original build, an APK-only
// release takes its range from its base, a release without components counts
// as its own build, and a full release's android.sh is offered by digest.
func TestVerifiedAndroid(t *testing.T) {
	h := newAPKHost(t,
		apkRelease{tag: "v0.35.0", apk: "apk-0.35.0"},
		apkRelease{tag: "v0.35.1", apk: "apk-0.35.1", android: "v0.35.1", script: "#!/bin/sh\n"},
		apkRelease{tag: "v0.35.2", apk: "apk-0.35.1", android: "v0.35.1"},
		apkRelease{tag: "android-v0.35.3", apk: "apk-0.35.3"},
	)
	m, err := androidMeta(t, h, "v0.35.0")
	if err != nil || m.Build.String() != "v0.35.0" || m.Carried || m.SHA256 != sha("apk-0.35.0") || m.InstallerSHA256 != "" {
		t.Fatalf("legacy: %+v %v", m, err)
	}
	m, err = androidMeta(t, h, "v0.35.1")
	if err != nil || m.Carried || m.VersionCode != 3_501_999 || m.InstallerSHA256 != sha("#!/bin/sh\n") || m.Range.String() != "1.0..1.1" {
		t.Fatalf("full: %+v %v", m, err)
	}
	m, err = androidMeta(t, h, "v0.35.2")
	if err != nil || !m.Carried || m.Build.String() != "v0.35.1" || m.VersionCode != 3_501_999 || m.Asset != "minion-android-0.35.2.apk" || m.SHA256 != sha("apk-0.35.1") {
		t.Fatalf("carried: %+v %v", m, err)
	}
	m, err = androidMeta(t, h, "android-v0.35.3")
	if err != nil || !m.APKOnly || m.Base != "v0.35.2" || m.Build.String() != "v0.35.3" || m.SHA256 != sha("apk-0.35.3") {
		t.Fatalf("apk-only: %+v %v", m, err)
	}
	if m.ChecksumsSHA256 == "" || m.InstallerSHA256 != "" {
		t.Fatalf("apk-only digests: %+v", m)
	}
}

// The release host's HTTP 503 and 429 are retryable, 404 is not.
func TestRetryableHTTP(t *testing.T) {
	for status, want := range map[int]bool{503: true, 500: true, 429: true, 404: false, 403: false} {
		if got := Retryable(fmt.Errorf("x: %w", &HTTPError{What: "downloading checksums.txt", Status: status})); got != want {
			t.Errorf("%d: %v", status, got)
		}
	}
	if !Retryable(fmt.Errorf("%w: reset", ErrNetwork)) || Retryable(errors.New("signature verification failed")) {
		t.Error("network / other")
	}
}

func TestVerifiedAndroidRefusals(t *testing.T) {
	h := newAPKHost(t,
		apkRelease{tag: "v0.35.0", apk: "a"},
		apkRelease{tag: "v0.35.1", apk: "b", signAs: "v0.35.0"},
		apkRelease{tag: "v0.35.2"},
		apkRelease{tag: "v0.35.3", apk: "c", draft: true},
		apkRelease{tag: "android-v0.36.1", apk: "d"},
	)
	for tag, want := range map[string]string{
		"v0.35.1":         "verification",
		"v0.35.2":         "no asset",
		"v0.35.3":         "not published",
		"android-v0.36.1": "no full release",
		"latest":          "not a version",
	} {
		if _, err := androidMeta(t, h, tag); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", tag, err, want)
		}
	}
}

// A malformed component tag, or one newer than its release, is refused with
// the manifest.
func TestParseManifestComponents(t *testing.T) {
	base := string(manifestJSON("v0.35.2", "1.0", "1.1", ""))
	with := func(c string) []byte {
		return []byte(strings.Replace(base, `"artifacts":`, `"components":`+c+`,"artifacts":`, 1))
	}
	m, err := ParseManifest(with(`{"android":"v0.35.1","hub":"v0.35.2"}`), "v0.35.2")
	if err != nil {
		t.Fatal(err)
	}
	if tag, err := m.ComponentTag(ComponentAndroid); err != nil || tag != "v0.35.1" {
		t.Fatalf("android = %q, %v", tag, err)
	}
	// A partial component map does not fall back to the release version.
	if tag, err := m.ComponentTag("tray"); err == nil {
		t.Fatalf("missing tray component = %q", tag)
	}
	legacy, _ := ParseManifest([]byte(base), "v0.35.2")
	if tag, err := legacy.ComponentTag(ComponentAndroid); err != nil || tag != "v0.35.2" {
		t.Fatalf("legacy = %q, %v", tag, err)
	}
	for _, bad := range []string{`{"android":"0.35.1"}`, `{"android":"v0.35.3"}`, `{"android":"android-v0.35.1"}`} {
		if _, err := ParseManifest(with(bad), "v0.35.2"); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

// With conditional requests the second listing is a 304 and returns the
// same releases.
func TestGitHubSourceConditionalRequests(t *testing.T) {
	h := newAPKHost(t, apkRelease{tag: "v0.35.0", apk: "a"})
	src, err := NewGitHubSource(h.srv.URL, "minion-test")
	if err != nil {
		t.Fatal(err)
	}
	src.UseConditionalRequests()
	ctx := context.Background()
	a, err := src.Releases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := src.Releases(ctx)
	if err != nil || len(b) != len(a) || b[0].Tag != "v0.35.0" || h.notModified != 1 || h.lists != 2 {
		t.Fatalf("second = %+v %v (lists %d, 304 %d)", b, err, h.lists, h.notModified)
	}
}
