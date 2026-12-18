package tray

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// contractBinEnv names a `minion` built from the same commit
// (`go build -o <path> ./cmd/minion`); the tray workflow builds one on Linux
// and on Windows and runs TestStatusContract with it.
const contractBinEnv = "MINION_TRAY_CONTRACT_BIN"

// statusFields are the JSON types of every field of `minion worker status
// --json` that [Status] reads. A required field is always in the output; an
// optional one (omitempty in the producer) is checked when it is there.
var statusFields = map[string]struct {
	types    []string // "string", "bool", "number", "null", "object", "array"
	required bool
}{
	"name":                  {[]string{"string"}, true},
	"mode":                  {[]string{"string"}, true},
	"hub_url":               {[]string{"string"}, true},
	"paired":                {[]string{"bool"}, true},
	"paused":                {[]string{"bool"}, true},
	"new_sessions":          {[]string{"string"}, true},
	"sessions":              {[]string{"number", "null"}, true},
	"session_host":          {[]string{"string"}, false},
	"hub_fingerprint_words": {[]string{"string"}, false},
	"hub_check":             {[]string{"string"}, false},
	"hub_check_text":        {[]string{"string"}, false},
	"alarm":                 {[]string{"string"}, false},
	"approval":              {[]string{"string"}, true},
	"registration":          {[]string{"object", "null"}, false},
	"share":                 {[]string{"object"}, true},
	"share.mode":            {[]string{"string"}, true},
	"share.sessions":        {[]string{"array", "null"}, true},
	"connection":            {[]string{"object"}, true},
	"connection.state":      {[]string{"string"}, true},
	"connection.live":       {[]string{"bool"}, true},
}

// The tray reads nothing but `minion worker status --json` (see the package
// comment): its parser must take the real output of the same commit, on
// Linux and on Windows, for a Worker that was never set up and does not run
// (an empty state directory; no Hub). Every field the tray reads is there
// with the JSON type the tray expects, and the menu shows that Worker as
// stopped and not set up.
func TestStatusContract(t *testing.T) {
	bin := os.Getenv(contractBinEnv)
	if bin == "" {
		t.Skip("set " + contractBinEnv + " to a minion built from this commit (go build -o <path> ./cmd/minion); " +
			".github/workflows/tray.yml does on Linux and Windows")
	}
	// Only this test's settings reach the command: a private state directory,
	// and no tmux server or local socket of the person running the test.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "MINION_") && k != contractBinEnv {
			t.Setenv(k, "")
			_ = os.Unsetenv(k)
		}
	}
	t.Setenv("MINION_STATE_DIR", filepath.Join(t.TempDir(), "state"))
	if runtime.GOOS != "windows" {
		run := t.TempDir()
		t.Setenv("MINION_TMUX_SOCKET", filepath.Join(run, "tmux.sock"))
		t.Setenv("XDG_RUNTIME_DIR", run)
		t.Setenv("TMPDIR", run)
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_PANE", "")
	}

	// The tray's own path: the command, the decoding and the menu lines.
	v := &contractView{}
	c := &Controller{R: ExecRunner{Path: bin}, V: v}
	c.Refresh()
	if v.err != nil {
		t.Fatalf("the tray cannot read the status: %v", v.err)
	}
	s := v.s
	if s.Running() || s.Paired || s.Mismatch() {
		t.Errorf("a Worker that never ran: running %v, paired %v, mismatch %v", s.Running(), s.Paired, s.Mismatch())
	}
	if got := s.StatusLine(); got != "Worker stopped" {
		t.Errorf("status line %q", got)
	}
	if got := s.HubLine(); got != "Hub: not set up" {
		t.Errorf("Hub line %q", got)
	}
	if s.NewSessions != "on" && s.NewSessions != "off" {
		t.Errorf("new_sessions %q, want on or off", s.NewSessions)
	}
	if s.Share.Mode == "" || s.Connection.State == "" || s.Mode == "" {
		t.Errorf("empty share mode %q, connection state %q or mode %q", s.Share.Mode, s.Connection.State, s.Mode)
	}

	// The same output, field by field.
	out, err := ExecRunner{Path: bin}.Run(t.Context(), "", "worker", "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, out)
	}
	for path, want := range statusFields {
		val, ok := lookupJSON(raw, path)
		if !ok {
			if want.required {
				t.Errorf("%s: missing from the status output", path)
			}
			continue
		}
		if got := jsonType(val); !contains(want.types, got) {
			t.Errorf("%s: JSON type %s, the tray reads %v", path, got, want.types)
		}
	}

	// Every field the tray reads is in the table above.
	for _, path := range jsonPaths(reflect.TypeFor[Status](), "") {
		if _, ok := statusFields[path]; !ok {
			t.Errorf("Status reads %q, which this contract does not check: add it to statusFields", path)
		}
	}
}

type contractView struct {
	mu  sync.Mutex
	s   Status
	err error
}

func (v *contractView) Show(s Status, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.s, v.err = s, err
}

func lookupJSON(m map[string]any, path string) (any, bool) {
	head, rest, nested := strings.Cut(path, ".")
	val, ok := m[head]
	if !ok || !nested {
		return val, ok
	}
	sub, isObj := val.(map[string]any)
	if !isObj {
		return nil, false
	}
	return lookupJSON(sub, rest)
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float64:
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return reflect.TypeOf(v).String()
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// jsonPaths lists the JSON names of t's fields; the fields of a nested
// anonymous struct are listed under their parent ("share.mode"). A named
// struct (Registration) is one field: its own decoding is covered by the
// sign-in tests.
func jsonPaths(t reflect.Type, prefix string) []string {
	var paths []string
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		paths = append(paths, prefix+name)
		if f.Type.Kind() == reflect.Struct && f.Type.Name() == "" {
			paths = append(paths, jsonPaths(f.Type, prefix+name+".")...)
		}
	}
	return paths
}
