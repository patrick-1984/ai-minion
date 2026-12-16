package updates

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/version"
)

// The cached APK is downloaded once, kept only with the signed digest and
// within the size bound, checked again at every open, and only the current
// one is kept.
func TestAPKCache(t *testing.T) {
	apk := []byte("the verified apk")
	sum := sha256.Sum256(apk)
	cand := AndroidCandidate{Tag: "android-v0.35.5", Asset: "minion-android-0.35.5.apk", SHA256: hex.EncodeToString(sum[:])}
	served := apk
	downloads := 0
	var url string
	c := &APKCache{Dir: filepath.Join(t.TempDir(), "apk"), Open: func(_ context.Context, a version.Asset) (io.ReadCloser, error) {
		downloads++
		url = a.URL
		return io.NopCloser(bytes.NewReader(served)), nil
	}}
	read := func() ([]byte, error) {
		f, err := c.Get(context.Background(), cand)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(f)
	}
	got, err := read()
	if err != nil || !bytes.Equal(got, apk) || url != "https://github.com/patrick-1984/ai-minion/releases/download/android-v0.35.5/minion-android-0.35.5.apk" {
		t.Fatalf("first = %q, %v (%s)", got, err, url)
	}
	if _, err := read(); err != nil || downloads != 1 {
		t.Fatalf("second: %v, downloads %d", err, downloads)
	}
	// A changed file on disk is never served: it is fetched again.
	p := filepath.Join(c.Dir, cand.SHA256+".apk")
	_ = os.Chmod(p, 0o600)
	if err := os.WriteFile(p, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(); err != nil || !bytes.Equal(got, apk) || downloads != 2 {
		t.Fatalf("after tampering: %q, %v, downloads %d", got, err, downloads)
	}
	// Wrong bytes from the release host are refused and not kept.
	other := cand
	other.Asset, other.SHA256 = "minion-android-0.35.6.apk", hex.EncodeToString(make([]byte, 32))
	if _, err := c.Get(context.Background(), other); !errors.Is(err, version.ErrChecksum) {
		t.Fatalf("wrong bytes: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.Dir, other.SHA256+".apk")); !os.IsNotExist(err) {
		t.Fatal("unverified bytes were kept")
	}
	// Over the size bound: refused.
	c.Max = 4
	_ = os.Chmod(p, 0o600)
	_ = os.Remove(p)
	if _, err := c.Get(context.Background(), cand); err == nil {
		t.Fatal("an APK over the bound was accepted")
	}
}
