package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
)

// TestRetirementJoinTokenAndPairingCommandsAreGone (epic E6, item C15): the
// join token and the pairing code are gone from the Worker CLI. "worker up"
// and "worker run" have no --join (nor the installer's flags of a join
// token), --join is an unknown flag, MINION_JOIN and MINION_JOIN_FILE are no
// setting, and "worker pair", "worker join" and "hub worker repair-pairing"
// are no commands. --invite-key stays.
func TestRetirementJoinTokenAndPairingCommandsAreGone(t *testing.T) {
	root := NewRoot()
	for _, path := range [][]string{{"worker", "up"}, {"worker", "run"}} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("%v: %v", path, err)
		}
		for _, f := range []string{"join", "prepare-join", "join-consent", "legacy-join"} {
			if cmd.Flags().Lookup(f) != nil {
				t.Errorf("%v still has --%s", path, f)
			}
		}
		if cmd.Flags().Lookup("invite-key") == nil {
			t.Errorf("%v lost --invite-key", path)
		}
	}
	for _, path := range [][]string{{"worker", "pair"}, {"worker", "join"}, {"hub", "worker", "repair-pairing"}} {
		if cmd, _, err := root.Find(path); err == nil && cmd.Name() == path[len(path)-1] {
			t.Errorf("%v is still a command", path)
		}
	}
	if s, ok := config.Default.Lookup("join"); ok {
		t.Errorf("the setting join (%s) is still declared", s.EnvName())
	}

	const token = "mnj1-c2VjcmV0LXRva2VuLW9mLWFuLW9sZGVyLXJlbGVhc2U"
	// A token pasted as an argument is refused without repeating it.
	var out, errOut bytes.Buffer
	if code := Execute(context.Background(), []string{"worker", "up", token}, &out, &errOut); code == 0 ||
		strings.Contains(out.String()+errOut.String(), token[5:]) || !strings.Contains(errOut.String(), "join tokens are no longer taken") {
		t.Errorf("worker up <token>: exit %d, %q", code, errOut.String())
	}
	for _, args := range [][]string{{"worker", "up", "--join", token}, {"worker", "run", "--join", token}} {
		var out, errOut bytes.Buffer
		if code := Execute(context.Background(), args, &out, &errOut); code == 0 {
			t.Errorf("%v: exit 0", args[:2])
		}
		if !strings.Contains(errOut.String(), "unknown flag: --join") {
			t.Errorf("%v: want an unknown flag, got %q", args[:2], errOut.String())
		}
		if strings.Contains(out.String()+errOut.String(), token[5:]) {
			t.Errorf("%v echoed the token", args[:2])
		}
	}
}
