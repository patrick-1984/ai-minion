package tray

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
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
	// The registration of a running Worker (see TestStatusContractRegistration).
	"registration.state":             {[]string{"string"}, false},
	"registration.providers":         {[]string{"array"}, false},
	"registration.providers[].id":    {[]string{"string"}, false},
	"registration.providers[].name":  {[]string{"string"}, false},
	"registration.method":            {[]string{"string"}, false},
	"registration.address":           {[]string{"string"}, false},
	"registration.signin_code":       {[]string{"string"}, false},
	"registration.account":           {[]string{"string"}, false},
	"registration.confirmation_code": {[]string{"string"}, false},
	"registration.approve_url":       {[]string{"string"}, false},
	"registration.refused":           {[]string{"string"}, false},
	"registration.error":             {[]string{"string"}, false},
	"share":                          {[]string{"object"}, true},
	"share.mode":                     {[]string{"string"}, true},
	"share.sessions":                 {[]string{"array", "null"}, true},
	"connection":                     {[]string{"object"}, true},
	"connection.state":               {[]string{"string"}, true},
	"connection.live":                {[]string{"bool"}, true},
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
	checkStatusFields(t, raw, func(string) bool { return false })

	// Every field the tray reads is in the table above.
	for _, path := range jsonPaths(reflect.TypeFor[Status](), "") {
		if _, ok := statusFields[path]; !ok {
			t.Errorf("Status reads %q, which this contract does not check: add it to statusFields", path)
		}
	}
}

// checkStatusFields checks the JSON types of the fields the tray reads in
// raw; a required field, or one that need says is needed, must be there.
func checkStatusFields(t *testing.T, raw map[string]any, need func(path string) bool) {
	t.Helper()
	for path, want := range statusFields {
		val, ok := lookupJSON(raw, path)
		if !ok {
			if want.required || need(path) {
				t.Errorf("%s: missing from the status output", path)
			}
			continue
		}
		if got := jsonType(val); !contains(want.types, got) {
			t.Errorf("%s: JSON type %s, the tray reads %v", path, got, want.types)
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
	name, elem := strings.CutSuffix(head, "[]")
	val, ok := m[name]
	if !ok || !nested {
		return val, ok
	}
	if elem { // the first element of an array
		list, isList := val.([]any)
		if !isList || len(list) == 0 {
			return nil, false
		}
		val = list[0]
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
// struct, a pointer to one or a list of them are listed under their parent
// ("share.mode", "registration.address", "registration.providers[].id").
func jsonPaths(t reflect.Type, prefix string) []string {
	var paths []string
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		paths = append(paths, prefix+name)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch {
		case ft.Kind() == reflect.Struct:
			paths = append(paths, jsonPaths(ft, prefix+name+".")...)
		case ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct:
			paths = append(paths, jsonPaths(ft.Elem(), prefix+name+"[].")...)
		}
	}
	return paths
}

// liveSource answers BuildStatus as a running Worker would.
type liveSource struct{ live agent.LiveStatus }

func (l liveSource) LiveStatus(context.Context) (agent.LiveStatus, error) { return l.live, nil }

// A registration appears in the status only while a running Worker waits in
// one, which needs a Hub; the real CLI cannot show one in a test without it.
// So this test takes the producer's own types: the registration view of the
// Worker goes through the local status reply (JSON both ways, as between the
// Worker and `minion worker status`), the status report and its JSON, and the
// tray decodes that. Every registration field the tray reads must be there
// with its JSON type, and the sign-in window must show the address.
func TestStatusContractRegistration(t *testing.T) {
	view := agent.RegistrationView{
		State:            proto.RegisterAwaitingLogin,
		Providers:        []proto.RegisterProvider{{ID: "p1", Name: "Example ID"}},
		Method:           proto.SignInDevice,
		Address:          "https://minion.example/device",
		SignInCode:       "ABCD-EFGH",
		Account:          "someone@minion.example",
		ConfirmationCode: "123456",
		ApproveURL:       "https://minion.example/registrations/1",
		Refused:          "wrong_account",
		Error:            "example error",
	}
	wire, err := json.Marshal(agent.NewLiveStatusReply("/state", agent.LiveStatus{Registration: &view}))
	if err != nil {
		t.Fatal(err)
	}
	var reply agent.LiveStatusReply
	if err := json.Unmarshal(wire, &reply); err != nil {
		t.Fatal(err)
	}
	live, err := reply.LiveStatus()
	if err != nil {
		t.Fatal(err)
	}
	report := agent.BuildStatus(t.Context(), agent.StatusInputs{
		Version: "dev", Name: "desk", HubURL: "https://minion.example", Platform: runtime.GOOS,
		Live: liveSource{live}, NewSessions: "on",
	})
	var out bytes.Buffer
	if err := report.WriteJSON(&out); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	checkStatusFields(t, raw, func(path string) bool { return strings.HasPrefix(path, "registration") })

	var s Status // the tray's decoding
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Registration == nil {
		t.Fatal("the tray reads no registration")
	}
	text, _ := SignInText(Status{HubURL: s.HubURL, Registration: &Registration{
		State: s.Registration.State, Method: s.Registration.Method, Address: s.Registration.Address,
		SignInCode: s.Registration.SignInCode,
	}})
	if got := SignInAddress(text); got != "https://minion.example/device" || !strings.Contains(text, "ABCD-EFGH") {
		t.Errorf("sign-in text %q: address %q", text, got)
	}
	if len(s.Registration.Providers) != 1 || s.Registration.Providers[0].ID != "p1" ||
		s.Registration.ConfirmationCode != "123456" || s.Registration.ApproveURL == "" || s.Registration.Account == "" {
		t.Errorf("the tray read %+v", *s.Registration)
	}
}
