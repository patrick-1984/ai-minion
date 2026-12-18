//go:build !unix

package agent

import "os"

// There is no /proc and no UID check here: the process environment is not
// read, so session access stays unknown.
func readProcAccess(int, bool) ([]byte, usageProcessSettings, bool) {
	return nil, usageProcessSettings{}, false
}

// platformProcessAccess reports whether this platform can read the access
// evidence of a session's own process. Here it never can.
func platformProcessAccess() bool { return false }

func parentClaudeSrc() usageProcessSettings {
	cwd, _ := os.Getwd()
	return usageProcessSettings{Cwd: cwd}
}

func openNonBlocking(path string) (*os.File, error) { return os.Open(path) }
