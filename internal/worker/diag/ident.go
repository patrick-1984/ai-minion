package diag

import (
	"os"
	"strings"
	"time"
)

// bootIDFile holds the kernel's random id of the current boot (Linux and
// Android; readable by an unprivileged app).
const bootIDFile = "/proc/sys/kernel/random/boot_id"

// BootID returns the id of the current boot of the device, or "" where the
// platform does not tell it.
func BootID() string {
	b, err := os.ReadFile(bootIDFile)
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if len(id) > 64 {
		return ""
	}
	return id
}

// processStart is when this process started (the package was initialised),
// in UTC.
var processStart = time.Now().UTC()

// ProcStart returns the start of this process as the records name it.
func ProcStart() string { return Stamp(processStart) }

// Stamp is the time format of the journal: RFC 3339, UTC, milliseconds.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// parseStamp reads a record time; a time in another RFC 3339 form is
// accepted too (the app writes its own).
func parseStamp(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
