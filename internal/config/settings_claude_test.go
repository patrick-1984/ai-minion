package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestManagedHostClaudeFromTheEnvironment(t *testing.T) {
	m, err := ResolveManagedHost(workerResolver(nil, map[string]string{"MINION_MANAGED_HOST": "claude"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Claude || m.Android || m.TmuxBinary != "" {
		t.Errorf("m = %+v", m)
	}
	// Like the other supervisor values, a saved value never switches it on.
	m, err = ResolveManagedHost(workerResolver(nil, nil, map[string]string{KeyManagedHost: ManagedHostClaude}))
	if err != nil || m.Claude {
		t.Errorf("from the config file: %+v, %v", m, err)
	}
}

// The Worker of a Claude app installation needs the state directory its
// extension names: never the default one (the normal Worker's key and
// pairing), never a relative inherited value.
func TestWorkerCoreClaudeStateDirMustBeExplicit(t *testing.T) {
	def := t.TempDir()
	t.Setenv("XDG_STATE_HOME", def)
	t.Setenv("HOME", def)
	t.Setenv("LOCALAPPDATA", def)
	own := filepath.Join(t.TempDir(), ".minion-claude-app")
	env := map[string]string{"MINION_MANAGED_HOST": "claude"}

	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err == nil || !strings.Contains(err.Error(), "state_dir") {
		t.Fatalf("default state directory: err = %v", err)
	}
	env["MINION_STATE_DIR"] = filepath.Join("relative", "state")
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative state directory: err = %v", err)
	}
	normal, err := SystemPathEnv().StateDir()
	if err != nil {
		t.Fatal(err)
	}
	env["MINION_STATE_DIR"] = normal
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err == nil || !strings.Contains(err.Error(), "normal Worker") {
		t.Fatalf("the normal Worker's state directory %s: err = %v", normal, err)
	}

	// A custom state directory of a normal Worker that the app inherits
	// with its mode is refused as well (drift v3 item 1).
	env["MINION_STATE_DIR"] = filepath.Join(t.TempDir(), "minion-worker")
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err == nil || !strings.Contains(err.Error(), ClaudeStateDirName) {
		t.Fatalf("an inherited custom state directory: err = %v", err)
	}

	env["MINION_STATE_DIR"] = own
	wc, err := ResolveWorkerCore(workerResolver(nil, env, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !wc.Managed.Claude || wc.StateDir != own || wc.TmuxSocket != "" {
		t.Errorf("core = %+v", wc)
	}
	if !strings.HasSuffix(wc.Name, ClaudeNameSuffix) {
		t.Errorf("default name %q has no %s suffix", wc.Name, ClaudeNameSuffix)
	}

	// The folder of a further installation of the same user (item 4).
	further := own + "-0123456789ab"
	env["MINION_STATE_DIR"] = further
	if wc, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err != nil || wc.StateDir != further {
		t.Fatalf("a further installation: %+v, %v", wc, err)
	}
}

// A name that is set is kept as it is, and a Worker call key is never used.
func TestWorkerCoreClaudeKeepsANameAndDropsTheCallKey(t *testing.T) {
	own := filepath.Join(t.TempDir(), ClaudeStateDirName)
	key := filepath.Join(own, "call.key")
	env := map[string]string{"MINION_MANAGED_HOST": "claude", "MINION_STATE_DIR": own, "MINION_NAME": "laptop-app", "MINION_CALL_API_KEY_PATH": key}
	wc, err := ResolveWorkerCore(workerResolver(nil, env, nil))
	if err != nil {
		t.Fatal(err)
	}
	if wc.Name != "laptop-app" || wc.CallAPIKeyFile != "" {
		t.Errorf("core = %+v", wc)
	}
	// Without the mode nothing changes.
	delete(env, "MINION_MANAGED_HOST")
	if runtime.GOOS == "windows" {
		return // the call key path is a slash path in this test
	}
	wc, err = ResolveWorkerCore(workerResolver(nil, env, nil))
	if err != nil {
		t.Fatal(err)
	}
	if wc.CallAPIKeyFile != key || strings.HasSuffix(wc.Name, ClaudeNameSuffix) {
		t.Errorf("ordinary core = %+v", wc)
	}
}

func TestClaudeWorkerName(t *testing.T) {
	for host, want := range map[string]string{
		"laptop":                 "laptop-claude",
		"laptop.example.com":     "laptop-claude",
		"":                       "minion-claude",
		strings.Repeat("x", 100): strings.Repeat("x", MaxNameLength-len(ClaudeNameSuffix)) + "-claude",
	} {
		got := ClaudeWorkerName(host)
		if got != want {
			t.Errorf("ClaudeWorkerName(%q) = %q, want %q", host, got, want)
		}
		if _, err := validateWorkerName(got); err != nil || utf8.RuneCountInString(got) > MaxNameLength {
			t.Errorf("%q is not a valid Worker name: %v", got, err)
		}
	}
}

// A state directory that is the normal Worker's under another name (a
// symbolic link to it) is refused as well (gate v3 finding 8).
func TestWorkerCoreClaudeStateDirAliasOfTheNormalWorker(t *testing.T) {
	def := t.TempDir()
	t.Setenv("XDG_STATE_HOME", def)
	t.Setenv("HOME", def)
	t.Setenv("LOCALAPPDATA", def)
	normal, err := SystemPathEnv().StateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(normal, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), ".minion-claude-app")
	if err := os.Symlink(normal, alias); err != nil {
		t.Skipf("no symbolic link here: %v", err)
	}
	env := map[string]string{"MINION_MANAGED_HOST": "claude", "MINION_STATE_DIR": alias}
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err == nil || !strings.Contains(err.Error(), "normal Worker") {
		t.Fatalf("an alias of the normal Worker's state directory: err = %v", err)
	}
	// Its own folder, existing or not, is accepted.
	own := filepath.Join(t.TempDir(), ".minion-claude-app")
	env["MINION_STATE_DIR"] = own
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveWorkerCore(workerResolver(nil, env, nil)); err != nil {
		t.Fatal(err)
	}
}
