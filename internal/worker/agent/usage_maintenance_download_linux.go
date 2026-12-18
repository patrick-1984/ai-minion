//go:build linux && !android

package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Releases can be larger than one maintenance lease can transfer. Callers
// hold the installation lock. Keep one inert, digest-bound prefix, never
// an executable or a selected release. Do not write to an existing inode.
const maintenancePartial = ".minion-download.part"
const maintenanceMagic = "minion-harness-partial-v1\n"
const maintenanceHeaderSize = int64(len(maintenanceMagic) + sha256.Size)

func maintenancePrefix(path string, limit int64, digest [sha256.Size]byte) (*os.File, int64) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, 0
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() > maintenanceHeaderSize && info.Size() < limit+maintenanceHeaderSize {
		var tag [len(maintenanceMagic)]byte
		var key [sha256.Size]byte
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Geteuid() && st.Nlink == 1 {
			if _, err := io.ReadFull(f, tag[:]); err == nil && string(tag[:]) == maintenanceMagic {
				if _, err := io.ReadFull(f, key[:]); err == nil {
					if key != digest {
						return f, 0
					}
					return f, info.Size() - maintenanceHeaderSize
				}
			}
		}
	}
	_ = f.Close()
	return nil, 0
}

func saveMaintenancePrefix(ctx context.Context, path string, src *os.File, n int64, digest [sha256.Size]byte) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".minion-fetch-")
	if err != nil {
		return
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(maintenanceMagic); err != nil {
		return
	}
	if _, err := tmp.Write(digest[:]); err != nil {
		return
	}
	if _, err := io.CopyN(tmp, io.NewSectionReader(src, 0, n), n); err != nil || tmp.Sync() != nil || tmp.Close() != nil || ctx.Err() != nil {
		return
	}
	_ = os.Rename(tmp.Name(), path)
}

// The URL is formed by the caller from the fixed vendor origin and a
// validated release. A resumed response must cover exactly the remaining
// range. A server ignoring Range may return a complete replacement.
func fetchMaintenanceAsset(ctx context.Context, client *http.Client, url, dir string, out *os.File, limit int64, digest [sha256.Size]byte) bool {
	if ctx.Err() != nil || digest == [sha256.Size]byte{} || !ownedMaintenanceDir(dir) {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept-Encoding", "identity")
	name := filepath.Join(dir, maintenancePartial)
	prefix, offset := maintenancePrefix(name, limit, digest)
	if prefix != nil {
		defer func() { _ = prefix.Close() }()
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
	} else if _, err := os.Lstat(name); !os.IsNotExist(err) {
		// An unknown occupant of the reserved path is not a cache entry.
		return false
	}
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()
	if ctx.Err() != nil || response.ContentLength > limit {
		return false
	}
	h := sha256.New()
	dest := io.MultiWriter(out, h)
	switch response.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		size := response.ContentLength
		total := offset + size
		if prefix == nil || offset == 0 || size <= 0 || total > limit || response.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, total-1, total) {
			return false
		}
		if _, err := io.CopyN(dest, prefix, offset); err != nil {
			return false
		}
	case http.StatusRequestedRangeNotSatisfiable:
		if prefix != nil {
			_ = os.Remove(name)
		}
		return false
	default:
		return false
	}
	n, err := io.Copy(dest, io.LimitReader(response.Body, limit-offset+1))
	if ctx.Err() != nil || n+offset > limit {
		return false
	}
	if err != nil || response.ContentLength > 0 && n != response.ContentLength {
		if n > 0 && response.ContentLength > n && response.ContentLength+offset <= limit {
			saveMaintenancePrefix(ctx, name, out, offset+n, digest)
		}
		return false
	}
	if prefix != nil {
		_ = os.Remove(name)
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return n > 0 && sum == digest && out.Sync() == nil && ctx.Err() == nil
}
