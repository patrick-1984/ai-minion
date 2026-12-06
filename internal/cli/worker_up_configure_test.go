package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/service"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func shareOf(t *testing.T, dir string) store.ShareState {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s, err := st.LoadShareStateContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// inviteSeen is what the enrollment hook of an invitation key saw.
type inviteSeen struct {
	hub    config.WorkerHub
	invite config.InviteKeyInput
}

// inviteHook records the Hub and the invitation key the enrollment hook gets.
func inviteHook(t *testing.T, f *upFixture, seen *inviteSeen) {
	t.Helper()
	f.hook("enroll", func(s agent.Settings) error {
		var err error
		if seen.hub, err = config.ResolveWorkerHub(s.Resolver); err != nil {
			return err
		}
		seen.invite, err = config.ResolveWorkerInviteKey(s.Resolver, nil)
		return err
	})
}

// inviteKeyFile writes a one-time invitation key for testHubFingerprint() to a
// private file and returns its path and the key.
func inviteKeyFile(t *testing.T) (path, key string) {
	t.Helper()
	key = "mnk_" + testHubFingerprint() + ".c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3I"
	path = filepath.Join(t.TempDir(), "invite.key")
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, key
}

// Docker enrolls once in a disposable container. Its normal, independently
// supervised process must be able to start solely from the saved state.
func TestWorkerUpConfigureOnlySavesSettingsWithoutStarting(t *testing.T) {
	f, _ := serviceGate(t, false, false, "build")
	f.deps.detectEnv.Exists = func(string) bool { return false }
	var seen inviteSeen
	inviteHook(t, f, &seen)
	path, key := inviteKeyFile(t)
	_, err := f.runIn(strings.NewReader(""), "--configure-only", "--share-existing", "later", "--server", "https://hub.example:8443",
		"--hub-fingerprint", testHubFingerprint(), "--invite-key", path)
	if err != nil {
		t.Fatal(err)
	}
	config := readConfig(t, f.stateDir())
	if strings.TrimSpace(seen.invite.Value) != key || config["server"] != "https://hub.example:8443" || config["hub_fingerprint"] != testHubFingerprint() {
		t.Fatal("the invitation hook did not run or the Hub settings were not saved")
	}
	if _, saved := config["invite_key"]; saved {
		t.Fatal("the invitation key was saved")
	}
	if calls := f.runCalls(); len(calls) != 0 {
		t.Fatalf("service calls: %v", calls)
	}
	if _, err := f.run("--configure-only", "--foreground"); err == nil {
		t.Fatal("--configure-only and --foreground both accepted")
	}
}

func TestConfigureOnlyLeavesWindowsLegacyServiceIntact(t *testing.T) {
	f, w := newWinUp(t)
	w.elev = service.Elevation{Admin: true, Elevated: true}
	w.legacy = service.WindowsServiceState{Installed: true, Account: "LocalSystem"}
	if _, err := f.run("--configure-only", "--share-existing", "none"); err == nil || len(w.events) != 0 {
		t.Fatalf("configure-only with a legacy Windows service: err = %v, events = %v", err, w.events)
	}
}

// The sharing fallback of an unattended setup applies to the first setup only:
// a later run cannot widen the saved choice, and it never pins a
// share_existing override at restart.
func TestUnattendedSetupPreservesSharingChoice(t *testing.T) {
	f, _ := serviceGate(t, false, false)
	if _, err := f.runIn(strings.NewReader(""), "--non-interactive-share", "later"); err != nil {
		t.Fatal(err)
	}
	if got := shareOf(t, f.stateDir()); !got.Configured || got.Mode != store.ShareLater {
		t.Fatalf("initial share = %+v", got)
	}
	if _, err := f.runIn(strings.NewReader(""), "--non-interactive-share", "all"); err != nil {
		t.Fatal(err)
	}
	if got := shareOf(t, f.stateDir()); got.Mode != store.ShareLater {
		t.Fatalf("overrode share = %+v", got)
	}
	if _, ok := readConfig(t, f.stateDir())["share_existing"]; ok {
		t.Fatal("fallback pinned in config")
	}
}
