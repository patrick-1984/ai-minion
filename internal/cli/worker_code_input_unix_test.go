//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// The address that the enrollment recorded is read only from a regular file,
// without blocking: a FIFO in its place stops the command with an error.
func TestWorkerCodeInputEnrolledHubAddressIsARegularFile(t *testing.T) {
	f, _, tty := codeFixture(t)
	tty.noTTY, tty.typed = false, testInvitationCode+"\n"
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFile(filepath.Join(f.stateDir(), workerConfigName))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Delete(config.KeyServer)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	hubFile := filepath.Join(f.stateDir(), agent.EnrollmentHubFile)
	if err := os.Remove(hubFile); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(hubFile, 0o600); err != nil {
		t.Skip(err)
	}
	_, err = f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a FIFO as the enrolled Hub address: %v", err)
	}
}
