package updates

// The Hub's copy of a verified standalone APK (AND-39, Add worker): the
// bytes of a candidate's APK, downloaded once into the Hub's data directory,
// kept only when they have the SHA-256 that the release's signed checksums
// list, bounded in size, one file at a time. Every open checks the digest
// again, so a changed file on disk is never served.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/version"
)

// MaxCachedAPK bounds the size of a cached APK.
const MaxCachedAPK = 256 << 20

// APKCache keeps the verified APK of one candidate.
type APKCache struct {
	// Dir is the cache directory (created with mode 0700).
	Dir string
	// Open streams a release asset (version.GitHubSource.Open).
	Open func(ctx context.Context, a version.Asset) (io.ReadCloser, error)
	// Max bounds the size; zero means MaxCachedAPK.
	Max int64

	mu sync.Mutex
}

// ReleaseAssetURL is the download URL of an asset of a release.
func ReleaseAssetURL(tag, asset string) string {
	return "https://github.com/" + version.RepoOwner + "/" + version.RepoName + "/releases/download/" + tag + "/" + asset
}

// Get returns an open copy of the candidate's APK whose bytes have its
// signed SHA-256, downloading it when the cache does not hold it.
func (a *APKCache) Get(ctx context.Context, c AndroidCandidate) (*os.File, error) {
	if len(c.SHA256) != 64 || strings.Trim(c.SHA256, "0123456789abcdef") != "" || c.Asset == "" || strings.ContainsAny(c.Asset, `/\`) {
		return nil, errors.New("the candidate has no verified APK digest")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(a.Dir, c.SHA256+".apk")
	if f, err := a.verified(path, c.SHA256); err == nil {
		return f, nil
	}
	_ = os.Remove(path)
	if err := a.download(ctx, c, path); err != nil {
		return nil, err
	}
	a.removeOthers(path)
	return a.verified(path, c.SHA256)
}

func (a *APKCache) max() int64 {
	if a.Max > 0 {
		return a.Max
	}
	return MaxCachedAPK
}

// verified opens path and checks its digest; the file is returned at its
// start.
func (a *APKCache) verified(path, want string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, a.max()+1))
	if err == nil && (n > a.max() || hex.EncodeToString(h.Sum(nil)) != want) {
		err = fmt.Errorf("%w: the cached APK does not have the signed digest", version.ErrChecksum)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// download fetches the APK into path, keeping it only when its digest and
// size are right.
func (a *APKCache) download(ctx context.Context, c AndroidCandidate, path string) error {
	rc, err := a.Open(ctx, version.Asset{Name: c.Asset, URL: ReleaseAssetURL(c.Tag, c.Asset)})
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	tmp, err := os.CreateTemp(a.Dir, ".apk-*.part")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(rc, a.max()+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return err
	case n > a.max():
		return fmt.Errorf("%s is larger than %d bytes", c.Asset, a.max())
	case hex.EncodeToString(h.Sum(nil)) != c.SHA256:
		return fmt.Errorf("%w: %s does not have the digest of the signed checksums", version.ErrChecksum, c.Asset)
	}
	if err := os.Chmod(tmp.Name(), 0o400); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// removeOthers keeps only the current APK.
func (a *APKCache) removeOthers(keep string) {
	ents, err := os.ReadDir(a.Dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		p := filepath.Join(a.Dir, e.Name())
		if p != keep && (strings.HasSuffix(e.Name(), ".apk") || strings.HasSuffix(e.Name(), ".part")) {
			_ = os.Remove(p)
		}
	}
}
