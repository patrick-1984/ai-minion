package agent

// The launch-scoped lines the Android app writes to the Worker's stdin when
// it starts it (never the environment, which every process of the user can
// read in /proc): the device control bridge token and the app's local key,
// one "NAME=value" line each, then the app closes stdin. One reader takes
// them all, so the modules that need a line never race for the same bytes.

import (
	"bufio"
	"crypto/subtle"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

// AppLocalKeyPrefix starts the stdin line with the app's local key: a fresh
// random value per Worker launch that the app sends with its local install
// and files ops (AND-02), so only the app that started this Worker uses them.
const AppLocalKeyPrefix = "MINION_APP_LOCAL_KEY="

var appKeyRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// appStdinSource is where the app writes the lines: stdin of the Worker the
// Android app started; nothing elsewhere, where stdin may be a terminal
// (tests replace it).
var appStdinSource = func() io.Reader {
	if runtime.GOOS != "android" {
		return nil
	}
	return os.Stdin
}

var appStdin struct {
	once  sync.Once
	lines map[string]string
}

// appStdinLine returns the value of the stdin line with prefix ("" when the
// app sent none). The first call reads stdin to its end (at most 16 lines of
// 512 bytes); later calls answer from memory.
func appStdinLine(prefix string) string {
	appStdin.once.Do(func() {
		appStdin.lines = map[string]string{}
		in := appStdinSource()
		if in == nil {
			return
		}
		sc := bufio.NewScanner(io.LimitReader(in, 16*512))
		sc.Buffer(make([]byte, 512), 512)
		for n := 0; n < 16 && sc.Scan(); n++ {
			name, value, ok := strings.Cut(strings.TrimRight(sc.Text(), "\r"), "=")
			if ok && name != "" {
				appStdin.lines[name+"="] = value
			}
		}
	})
	return appStdin.lines[prefix]
}

// appLocalKeyOK reports whether key is the local key the app sent at this
// Worker's launch (constant-time); without one no local app op is admitted.
func appLocalKeyOK(key string) bool {
	want := appStdinLine(AppLocalKeyPrefix)
	if !appKeyRE.MatchString(want) || len(key) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(key), []byte(want)) == 1
}
