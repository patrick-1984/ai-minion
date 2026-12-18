//go:build linux && !android

package agent

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type maintenanceTransferStub func(*http.Request) (*http.Response, error)

func (f maintenanceTransferStub) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMaintenanceResumesOnlyVerifiedBytes(t *testing.T) {
	const data = "first-second"
	for _, mode := range []string{"resume", "wrong range", "ignored range", "changed digest", "bad digest", "revoke", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			digest := sha256.Sum256([]byte(data))
			var calls int
			client := &http.Client{Transport: maintenanceTransferStub(func(r *http.Request) (*http.Response, error) {
				calls++
				body := "first-"
				status := 200
				h := make(http.Header)
				size := len(data)
				if calls == 1 {
					if r.Header.Get("Range") != "" {
						t.Fatal("unexpected initial offset")
					}
					if mode == "revoke" {
						cancel()
					}
				} else {
					if mode == "changed digest" {
						if r.Header.Get("Range") != "" {
							t.Fatal("mixed releases")
						}
						body = "new-release"
						size = len(body)
					} else {
						if r.Header.Get("Range") != "bytes=6-" {
							t.Fatalf("range = %q", r.Header.Get("Range"))
						}
						body = "second"
						size = len(body)
						status = 206
						h.Set("Content-Range", "bytes 6-11/12")
						switch mode {
						case "wrong range":
							h.Set("Content-Range", "bytes 5-10/12")
						case "ignored range":
							body = data
							size = len(body)
							status = 200
						case "bad digest":
							body = "secon!"
						}
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(size), Header: h}, nil
			})}
			attempt := func() bool {
				f, err := os.CreateTemp(dir, "scratch-")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
				return fetchMaintenanceAsset(ctx, client, "https://release.example.test/pkg", dir, f, 64, digest)
			}
			cache := filepath.Join(dir, maintenancePartial)
			if mode == "symlink" {
				target := filepath.Join(dir, "unrelated")
				if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, cache); err != nil {
					t.Fatal(err)
				}
				if attempt() {
					t.Fatal("partial accepted")
				}
				b, err := os.ReadFile(target)
				if err != nil || string(b) != "untouched" {
					t.Fatal("followed a foreign file")
				}
				return
			}
			if attempt() {
				t.Fatal("partial transfer accepted")
			}
			info, err := os.Lstat(cache)
			if mode == "revoke" {
				if !os.IsNotExist(err) {
					t.Fatal("saved bytes after cancellation")
				}
				return
			}
			if err != nil || info.Mode().Perm() != 0600 || !info.Mode().IsRegular() {
				t.Fatalf("bad partial: %v / %v", info, err)
			}
			if mode == "changed digest" {
				digest = sha256.Sum256([]byte("new-release"))
			}
			ok := attempt()
			if ok != (mode == "resume" || mode == "ignored range" || mode == "changed digest") {
				t.Fatalf("unexpected transfer status %t", ok)
			}
			if ok {
				if _, err := os.Stat(cache); !os.IsNotExist(err) {
					t.Fatal("stale partial retained")
				}
			}
		})
	}
}
