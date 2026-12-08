package localapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/config"
)

// The control socket of the Worker of one Claude desktop app installation
// (managed_host claude). That Worker runs beside the normal Worker of the same
// OS user, which owns the per-user socket ([SocketPath]); a second Worker on
// that socket would be refused ([ErrAlreadyRunning]). So each installation has
// its own socket, named after its state directory: on Unix the directory
// ep-<tag> in the runtime directory holds it, on Windows the pipe name of the
// user carries the tag. The trust checks are the ones of the per-user socket.

// appDirPrefix names the per-user runtime folder under a temporary directory
// (config.PathEnv.RuntimeDir): minion-<uid>.
const appDirPrefix = "minion-"

// endpointPrefix starts the tag of an installation.
const endpointPrefix = "ep-"

// EndpointTag returns the tag of the installation whose state directory is
// stateDir: "ep-" and the first 8 hex digits of the SHA-256 of the cleaned
// absolute path. The same directory always gives the same tag.
func EndpointTag(stateDir string) (string, error) {
	if stateDir == "" || !filepath.IsAbs(stateDir) {
		return "", fmt.Errorf("localapi: the state directory %q of the installation must be an absolute path", stateDir)
	}
	sum := sha256.Sum256([]byte(filepath.Clean(stateDir)))
	return endpointPrefix + hex.EncodeToString(sum[:4]), nil
}

// validEndpointTag reports whether tag is of the form of [EndpointTag].
func validEndpointTag(tag string) bool {
	h, ok := strings.CutPrefix(tag, endpointPrefix)
	if !ok || len(h) != 8 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// EndpointSocketPath returns the control socket of the installation whose
// state directory is stateDir: <runtime dir>/ep-<tag>/worker.sock on Unix,
// /tmp/minion-<uid>/ep-<tag>/worker.sock on macOS, \\.\pipe\minion-worker-<user
// SID>-ep-<tag> on Windows. It is never the per-user socket of the normal
// Worker. On macOS the runtime directory follows TMPDIR, which can differ
// between the processes that must meet at this socket and can be too long
// for a socket path: the socket lies in the fixed, short per-user folder
// under /tmp instead (owner-checked like every socket folder).
func EndpointSocketPath(env config.PathEnv, stateDir string) (string, error) {
	tag, err := EndpointTag(stateDir)
	if err != nil {
		return "", err
	}
	if env.GOOS == "windows" {
		p, err := windowsPipePath(env)
		if err != nil {
			return "", err
		}
		return p + "-" + tag, nil
	}
	if env.GOOS == "darwin" {
		return filepath.Join("/tmp", appDirPrefix+strconv.Itoa(env.UID), tag, SocketName), nil
	}
	dir, err := env.RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, tag, SocketName), nil
}
