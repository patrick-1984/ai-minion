package tray

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary doubles as a fake `minion`: with FAKE_MINION_LOG set it
// records its argv and stdin as one JSON line, prints the canned reply for the
// command (FAKE_MINION_DIR/<args joined by _>.out) and fails when a
// <...>.fail file exists.
func TestMain(m *testing.M) {
	if log := os.Getenv("FAKE_MINION_LOG"); log != "" {
		os.Exit(fakeMinion(log, os.Getenv("FAKE_MINION_DIR")))
	}
	os.Exit(m.Run())
}

func fakeMinion(log, dir string) int {
	stdin := ""
	if st, _ := os.Stdin.Stat(); st != nil && st.Mode()&os.ModeCharDevice == 0 {
		stdin, _ = bufio.NewReader(os.Stdin).ReadString(0)
	}
	rec, _ := json.Marshal(call{Args: os.Args[1:], Stdin: stdin})
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	_, _ = f.Write(append(rec, '\n'))
	_ = f.Close()
	key := filepath.Join(dir, strings.Join(os.Args[1:], "_"))
	if _, err := os.Stat(key + ".sleep"); err == nil {
		time.Sleep(20 * time.Second)
	}
	if msg, err := os.ReadFile(key + ".fail"); err == nil {
		_, _ = os.Stderr.Write(msg)
		return 1
	}
	if out, err := os.ReadFile(key + ".out"); err == nil {
		_, _ = os.Stdout.Write(out)
	}
	return 0
}

type call struct {
	Args  []string
	Stdin string
}

type fakeDialogs struct {
	server       string
	code         string
	connectOK    bool
	hubKey       string
	hubKeyCancel bool
	connects     int
	confirm      bool
	confirms     int
	pickWant     []string
	pickOK       bool
	pickAll      []string
	pickCheck    []string
	mode         string
	modeOK       bool
	modes        int
	canSelect    bool
	errs         []string
	infos        []string
	signIns      int
	window       *fakeWindow
	provider     int
	providerOK   bool
	providers    [][]string
}

// fakeWindow is the sign-in window: it records its texts, and each text
// calls next (which moves the status of the fake minion on).
type fakeWindow struct {
	texts    []string
	complete bool
	next     func(text string)
	done     chan struct{}
}

func (w *fakeWindow) Text(s string) {
	w.texts = append(w.texts, s)
	if w.next != nil {
		w.next(s)
	}
}
func (w *fakeWindow) Complete()             { w.complete = true }
func (w *fakeWindow) Done() <-chan struct{} { return w.done }

func (d *fakeDialogs) Connect() (string, string, bool) {
	d.connects++
	return d.server, d.code, d.connectOK
}
func (d *fakeDialogs) HubKey() (string, bool) { return d.hubKey, !d.hubKeyCancel }
func (d *fakeDialogs) Confirm(string) bool    { d.confirms++; return d.confirm }
func (d *fakeDialogs) Pick(_ string, all, checked []string) ([]string, bool) {
	d.pickAll, d.pickCheck = all, checked
	return d.pickWant, d.pickOK
}
func (d *fakeDialogs) Mode(_, _ string, canSelect bool) (string, bool) {
	d.modes++
	d.canSelect = canSelect
	return d.mode, d.modeOK
}
func (d *fakeDialogs) Info(s string)  { d.infos = append(d.infos, s) }
func (d *fakeDialogs) Error(s string) { d.errs = append(d.errs, s) }
func (d *fakeDialogs) ChooseProvider(names []string) (int, bool) {
	d.providers = append(d.providers, names)
	return d.provider, d.providerOK
}
func (d *fakeDialogs) SignIn() (Window, bool) {
	d.signIns++
	if d.window == nil {
		return nil, false
	}
	return d.window, true
}

type fakeView struct {
	s    Status
	err  error
	seen int
}

func (v *fakeView) Show(s Status, err error) { v.s, v.err, v.seen = s, err, v.seen+1 }

type rig struct {
	c   *Controller
	d   *fakeDialogs
	v   *fakeView
	dir string
	log string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.jsonl")
	t.Setenv("FAKE_MINION_LOG", log)
	t.Setenv("FAKE_MINION_DIR", dir)
	r := &rig{d: &fakeDialogs{}, v: &fakeView{}, dir: dir, log: log}
	r.c = &Controller{R: ExecRunner{Path: self}, D: r.d, V: r.v}
	return r
}

func (r *rig) reply(t *testing.T, args, out string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, strings.ReplaceAll(args, " ", "_")+".out"), []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) fail(t *testing.T, args, msg string) {
	t.Helper()
	// An argument with a slash (a Hub address) makes the key a nested path.
	key := filepath.Join(r.dir, strings.ReplaceAll(args, " ", "_")+".fail")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte(msg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) calls(t *testing.T) []call {
	t.Helper()
	b, _ := os.ReadFile(r.log)
	var out []call
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var c call
		if err := json.Unmarshal([]byte(l), &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func (r *rig) argv(t *testing.T) []string {
	var out []string
	for _, c := range r.calls(t) {
		out = append(out, strings.Join(c.Args, " "))
	}
	return out
}

const statusJSON = `{"hub_url":"https://hub.example","paired":true,"paused":false,"new_sessions":"on","sessions":2,
"hub_fingerprint_words":"a b c d e f","hub_check":"fingerprint","connection":{"state":"connected","live":true}}`

func TestRefreshShowsStatus(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", statusJSON)
	r.c.Refresh()
	s := r.v.s
	if s.StatusLine() != "Worker running, connected" || s.HubLine() != "Hub: https://hub.example" || s.KeysLine() != "Hub key: a b c d e f" || s.Mismatch() {
		t.Fatalf("%q %q %q", s.StatusLine(), s.HubLine(), s.KeysLine())
	}
	if got := r.argv(t); !reflect.DeepEqual(got, []string{"worker status --json"}) {
		t.Fatal(got)
	}
}

func TestMismatchIsProminent(t *testing.T) {
	for _, js := range []string{
		`{"paired":true,"hub_check":"mismatch","hub_fingerprint_words":"a b c d e f","connection":{"live":false}}`,
		`{"paired":true,"alarm":"hub_identity_changed","hub_fingerprint_words":"a b c d e f","connection":{"live":true}}`,
	} {
		r := newRig(t)
		r.reply(t, "worker status --json", js)
		r.c.Refresh()
		if !r.v.s.Mismatch() || !strings.Contains(r.v.s.KeysLine(), "MISMATCH") {
			t.Fatalf("%s: %q", js, r.v.s.KeysLine())
		}
	}
}

func TestRefreshFailureReachesView(t *testing.T) {
	r := newRig(t)
	r.fail(t, "worker status --json", "boom")
	r.c.Refresh()
	if r.v.err == nil || !strings.Contains(r.v.err.Error(), "boom") {
		t.Fatal(r.v.err)
	}
}

func TestStartRunsCommandAndRefreshes(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", statusJSON)
	r.c.Start()
	if got := r.argv(t); !reflect.DeepEqual(got, []string{"worker start", "worker status --json"}) {
		t.Fatal(got)
	}
}

func TestStartFailureShowsDialogAndStillRefreshes(t *testing.T) {
	r := newRig(t)
	r.fail(t, "worker start", "nothing installed: run minion worker up")
	r.c.Start()
	if len(r.d.errs) != 1 || !strings.Contains(r.d.errs[0], "nothing installed") {
		t.Fatal(r.d.errs)
	}
	if got := r.argv(t); len(got) != 2 || got[1] != "worker status --json" {
		t.Fatal(got)
	}
}

func TestStopConfirmsWhenSessionsCouldEnd(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", statusJSON) // 2 sessions
	r.c.Stop()                                     // not confirmed
	if r.d.confirms != 1 {
		t.Fatal("no confirmation")
	}
	for _, a := range r.argv(t) {
		if a == "worker down" {
			t.Fatal("stopped without confirmation")
		}
	}
	r.d.confirm = true
	r.c.Stop()
	found := false
	for _, a := range r.argv(t) {
		found = found || a == "worker down"
	}
	if !found {
		t.Fatal(r.argv(t))
	}
}

func TestStopWithoutSessionsDoesNotAsk(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", `{"sessions":0,"session_host":"tmux","connection":{"live":true}}`)
	r.c.Stop()
	if r.d.confirms != 0 {
		t.Fatal("asked")
	}
	if got := r.argv(t); got[1] != "worker down" {
		t.Fatal(got)
	}
}

func TestConPTYAlwaysConfirms(t *testing.T) {
	s := Status{SessionHost: "conpty"}
	s.Connection.Live = true
	zero := 0
	s.Sessions = &zero
	if !s.SessionsCouldEnd("windows") {
		t.Fatal("conpty sessions live in the Worker")
	}
}

func TestPauseAndResumeAreExplicit(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", statusJSON) // not paused
	r.c.SetPaused(true)
	r.reply(t, "worker status --json", strings.Replace(statusJSON, `"paused":false`, `"paused":true`, 1))
	r.c.SetPaused(false)
	var got []string
	for _, a := range r.argv(t) {
		if a != "worker status --json" {
			got = append(got, a)
		}
	}
	if !reflect.DeepEqual(got, []string{"worker pause", "worker resume"}) {
		t.Fatal(got)
	}
}

func TestStalePauseClickNeverResumes(t *testing.T) {
	r := newRig(t)
	// The menu said Pause, but another client paused meanwhile.
	r.reply(t, "worker status --json", strings.Replace(statusJSON, `"paused":false`, `"paused":true`, 1))
	r.c.SetPaused(true)
	for _, a := range r.argv(t) {
		if a != "worker status --json" {
			t.Fatal("ran", a)
		}
	}
}

func TestSetupOnWindowsConfirmsWhenStatusSeesNoWorker(t *testing.T) {
	r := newRig(t)
	r.c.GOOS = "windows"
	r.d.server, r.d.code, r.d.connectOK = "https://hub.example", "MN-7K3Q-9FXT", true
	// A Worker of another state directory is invisible to this status query.
	r.reply(t, "worker status --json", `{"paired":false,"connection":{"live":false}}`)
	r.c.Setup()
	if r.d.confirms != 1 {
		t.Fatal("no confirmation")
	}
	for _, c := range r.calls(t) {
		if len(c.Args) > 1 && c.Args[1] == "up" {
			t.Fatal("ran up without confirmation")
		}
	}
}

// The menu item connects with the Hub address and an invitation code; there
// is no join token dialog.
func TestConnectWithCodeIsTheSetup(t *testing.T) {
	if title, tip := SetupItem(); title != "Connect to a Hub..." || strings.Contains(tip, "--join") || !strings.Contains(tip, "--code -") {
		t.Fatal(title, tip)
	}
	r := newRig(t)
	r.d.connectOK = false
	r.c.Setup()
	if r.d.connects != 1 {
		t.Fatalf("connect dialogs %d", r.d.connects)
	}
}

func TestConnectWithCodeSendsTheCodeOnStdinOnly(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = " https://hub.example \n", "  MN-7K3Q-9FXT \n", true, true
	r.reply(t, "worker status --json", statusJSON)
	r.c.Setup()
	cs := r.calls(t)
	if len(cs) < 2 || !reflect.DeepEqual(cs[1].Args, []string{"worker", "up", "--server=https://hub.example", "--code", "-", "--non-interactive-share", "all", "--accept-usage"}) ||
		cs[1].Stdin != "MN-7K3Q-9FXT\n" {
		t.Fatalf("%+v", cs)
	}
	for _, c := range cs {
		if strings.Contains(strings.Join(c.Args, " "), "7K3Q") || strings.Contains(strings.Join(c.Args, " "), "--join") {
			t.Fatal("code or join token in argv:", c.Args)
		}
	}
	if len(r.d.infos) != 1 || len(r.d.errs) != 0 || strings.Contains(r.d.infos[0], "7K3Q") {
		t.Fatal(r.d.infos, r.d.errs)
	}
}

// A cancelled dialog or an empty Hub address runs nothing. (An empty code
// signs in: TestWorkerRegisterCLITraySignIn.)
func TestConnectWithCodeCancelledOrEmptyRunsNothing(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK = "https://hub.example", "MN-7K3Q-9FXT", false
	r.c.Setup()
	r.d.server, r.d.code, r.d.connectOK = "  ", "MN-7K3Q-9FXT", true
	r.c.Setup()
	if len(r.calls(t)) != 0 || r.d.confirms != 0 {
		t.Fatal(r.argv(t))
	}
}

func TestConnectWithCodeConfirmsWhenItCouldReplaceRunningWorker(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK = "https://hub.example", "MN-7K3Q-9FXT", true
	r.reply(t, "worker status --json", statusJSON) // 2 sessions
	r.c.Setup()                                    // confirm declined
	if r.d.confirms != 1 {
		t.Fatal("no confirmation")
	}
	for _, c := range r.calls(t) {
		if len(c.Args) > 1 && c.Args[1] == "up" {
			t.Fatal("ran up without confirmation")
		}
	}
}

func TestConnectWithCodeFailureShowsMessage(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", "MN-7K3Q-9FXT", true, true
	r.reply(t, "worker status --json", statusJSON)
	r.fail(t, "worker up --server=https://hub.example --code - --non-interactive-share all --accept-usage", "enrollment with the invitation code: the invitation code is not valid")
	r.c.Setup()
	if len(r.d.errs) != 1 || !strings.Contains(r.d.errs[0], "not valid") || len(r.d.infos) != 0 {
		t.Fatal(r.d.errs, r.d.infos)
	}
	if got := r.argv(t); got[len(got)-1] != "worker status --json" {
		t.Fatal("no refresh after the failure:", got)
	}
}

func shareStatus(mode string, names ...string) string {
	n, _ := json.Marshal(names)
	return `{"paired":true,"connection":{"live":true},"sessions":0,"share":{"mode":"` + mode + `","sessions":` + string(n) + `}}`
}

func (r *rig) shareArgv(t *testing.T) []string {
	var out []string
	for _, a := range r.argv(t) {
		if strings.HasPrefix(a, "worker config share") {
			out = append(out, a)
		}
	}
	return out
}

func TestShareSelectNarrowsWithNamesAfterDashDash(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", shareStatus("select", "a", "-rm", "b c"))
	r.d.modeOK, r.d.mode = true, "select"
	r.d.pickOK, r.d.pickWant = true, []string{"a", "-rm"}
	r.c.ShareSessions()
	if !r.d.canSelect || !reflect.DeepEqual(r.d.pickAll, []string{"a", "-rm", "b c"}) || !reflect.DeepEqual(r.d.pickCheck, r.d.pickAll) {
		t.Fatal(r.d.canSelect, r.d.pickAll, r.d.pickCheck)
	}
	if got := r.shareArgv(t); !reflect.DeepEqual(got, []string{"worker config share select -- a -rm"}) {
		t.Fatal(got)
	}
}

func TestShareNothingLeftIsNone(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", shareStatus("select", "a"))
	r.d.modeOK, r.d.mode, r.d.pickOK = true, "select", true
	r.c.ShareSessions()
	if got := r.shareArgv(t); !reflect.DeepEqual(got, []string{"worker config share none"}) {
		t.Fatal(got)
	}
}

func TestShareAllAndNone(t *testing.T) {
	for _, m := range []string{"all", "none"} {
		r := newRig(t)
		r.reply(t, "worker status --json", shareStatus("later"))
		r.d.modeOK, r.d.mode = true, m
		r.c.ShareSessions()
		if got := r.shareArgv(t); !reflect.DeepEqual(got, []string{"worker config share " + m}) {
			t.Fatal(got)
		}
	}
}

func TestShareKeepOrCancelChangesNothing(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", shareStatus("select", "a"))
	r.d.modeOK, r.d.mode = true, "keep"
	r.c.ShareSessions()
	r.d.modeOK = false
	r.c.ShareSessions()
	r.d.modeOK, r.d.mode = true, "select" // pick cancelled
	r.c.ShareSessions()
	if got := r.shareArgv(t); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestShareNeverOffersNamesOfARuleThatIsNotSelect(t *testing.T) {
	// Mode none keeps the saved names; offering them would re-share them.
	r := newRig(t)
	r.reply(t, "worker status --json", shareStatus("none", "blocked"))
	r.d.modeOK, r.d.mode = true, "keep"
	r.c.ShareSessions()
	if r.d.canSelect {
		t.Fatal("offered the names of mode none")
	}
	r.d.mode = "select" // even if a dialog misbehaves
	r.c.ShareSessions()
	if r.d.pickAll != nil || len(r.shareArgv(t)) != 0 {
		t.Fatal(r.argv(t))
	}
}

func TestShareOnWindowsOffersRulesOnly(t *testing.T) {
	r := newRig(t)
	r.c.GOOS = "windows"
	r.reply(t, "worker status --json", shareStatus("select", "x"))
	r.d.modeOK, r.d.mode = true, "none"
	r.c.ShareSessions()
	if r.d.canSelect || r.d.pickAll != nil {
		t.Fatal("checklist on windows")
	}
}

func TestShareFailureShown(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", shareStatus("later"))
	r.fail(t, "worker config share none", "state is locked")
	r.d.modeOK, r.d.mode = true, "none"
	r.c.ShareSessions()
	if len(r.d.errs) != 1 || !strings.Contains(r.d.errs[0], "state is locked") {
		t.Fatal(r.d.errs)
	}
}

func TestPickLabelsNeverStartWithDash(t *testing.T) {
	names := []string{"-rm", "--help", "a b", "1. x"}
	labels, name := PickLabels(names)
	for i, l := range labels {
		if strings.HasPrefix(l, "-") {
			t.Fatal(l)
		}
		if n, ok := name(l); !ok || n != names[i] {
			t.Fatal(l, n)
		}
	}
	if _, ok := name("nothing"); ok {
		t.Fatal("unknown label")
	}
}

func TestStopUncertainWindowsStatusConfirms(t *testing.T) {
	r := newRig(t)
	r.c.GOOS = "windows"
	// The status pipe did not answer: live false, but a Worker is set up.
	r.reply(t, "worker status --json", `{"paired":true,"connection":{"live":false}}`)
	r.c.Stop()
	if r.d.confirms != 1 {
		t.Fatal("no confirmation")
	}
	for _, a := range r.argv(t) {
		if a == "worker down" {
			t.Fatal("stopped without confirmation")
		}
	}
	// The same status on Linux needs none.
	r2 := newRig(t)
	r2.c.GOOS = "linux"
	r2.reply(t, "worker status --json", `{"paired":true,"connection":{"live":false}}`)
	r2.c.Stop()
	if r2.d.confirms != 0 {
		t.Fatal("asked on linux")
	}
}

func TestSetupConfirmsWhenItCouldReplaceRunningWorker(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK = "https://hub.example", "MN-7K3Q-9FXT", true
	r.reply(t, "worker status --json", statusJSON) // 2 sessions
	r.c.Setup()                                    // confirm declined
	for _, c := range r.calls(t) {
		if len(c.Args) > 1 && c.Args[1] == "up" {
			t.Fatal("ran up without confirmation")
		}
	}
	if r.d.confirms != 1 {
		t.Fatal("no confirmation")
	}
	r.d.confirm = true
	r.c.Setup()
	last := r.calls(t)
	found := false
	for _, c := range last {
		found = found || (len(c.Args) > 1 && c.Args[1] == "up" && c.Stdin == "MN-7K3Q-9FXT\n")
	}
	if !found {
		t.Fatal(r.argv(t))
	}
}

func TestNewSessionsExplicitTargetWithConfirmation(t *testing.T) {
	r := newRig(t)
	r.reply(t, "worker status --json", statusJSON) // on
	r.c.SetNewSessions("off")                      // declined
	for _, a := range r.argv(t) {
		if strings.Contains(a, "config set") {
			t.Fatal("wrote without confirmation")
		}
	}
	r.d.confirm = true
	r.c.SetNewSessions("off")
	r.reply(t, "worker status --json", strings.Replace(statusJSON, `"new_sessions":"on"`, `"new_sessions":"off"`, 1))
	r.c.SetNewSessions("on")
	var got []string
	for _, a := range r.argv(t) {
		if strings.Contains(a, "config set") {
			got = append(got, a)
		}
	}
	if !reflect.DeepEqual(got, []string{"worker config set allow_new_sessions off", "worker config set allow_new_sessions on"}) {
		t.Fatal(got)
	}
}

func TestNewSessionsStaleClickNeverTurnsCreationBackOn(t *testing.T) {
	r := newRig(t)
	// The box showed "on" and the click asked for "off", but another client
	// already blocked creation: nothing is written, and nothing asked.
	r.reply(t, "worker status --json", strings.Replace(statusJSON, `"new_sessions":"on"`, `"new_sessions":"off"`, 1))
	r.d.confirm = true
	r.c.SetNewSessions("off")
	for _, a := range r.argv(t) {
		if strings.Contains(a, "config set") {
			t.Fatal("wrote", a)
		}
	}
	if r.d.confirms != 0 {
		t.Fatal("asked")
	}
}

func TestNewSessionsFailureShown(t *testing.T) {
	r := newRig(t)
	r.d.confirm = true
	r.reply(t, "worker status --json", statusJSON)
	r.fail(t, "worker config set allow_new_sessions off", "cannot write the config")
	r.c.SetNewSessions("off")
	if len(r.d.errs) != 1 {
		t.Fatal(r.d.errs)
	}
}

func TestRunnerTimeout(t *testing.T) {
	self, _ := os.Executable()
	dir := t.TempDir()
	t.Setenv("FAKE_MINION_LOG", filepath.Join(dir, "l"))
	t.Setenv("FAKE_MINION_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "slow.sleep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := ExecRunner{Path: self, Timeout: 300 * time.Millisecond}.Run(context.Background(), "", "slow")
	var ce *CmdError
	if !errors.As(err, &ce) || !strings.Contains(ce.Message, "did not finish") || time.Since(start) > 10*time.Second {
		t.Fatal(err, time.Since(start))
	}
	if _, err := (ExecRunner{Path: filepath.Join(dir, "nope")}).Run(context.Background(), "", "x"); !errors.As(err, &ce) {
		t.Fatal(err)
	}
}

// A55: a MISMATCH line shows the words the Worker pinned, labelled as such.
func TestMismatchLineKeepsTheWords(t *testing.T) {
	s := Status{HubWords: "one-two-three-four-five-six", HubCheck: "mismatch"}
	if got := s.KeysLine(); !strings.Contains(got, "pinned") || !strings.Contains(got, "one-two-three-four-five-six") {
		t.Fatalf("KeysLine = %q", got)
	}
}

// An empty code signs in: worker up --register runs
// with nothing on stdin, then the sign-in window shows the address and the
// sign-in code, then the account, the confirmation code and the state, until
// the Worker is registered and connected.
func TestWorkerRegisterCLITraySignIn(t *testing.T) {
	if title, tip := SetupItem(); title != "Connect to a Hub..." || !strings.Contains(tip, "--register") {
		t.Fatal(title, tip)
	}
	// One passive line says what a Worker set up here shares and reports
	// (no extra question): the usage consent is recorded with --accept-usage.
	if !strings.Contains(CodeEntryText(), "Sign in to register") || !strings.HasPrefix(CodeEntryText(), SetupNotice+"\n") ||
		!strings.Contains(SetupNotice, "reports usage") || SignInLabel() != "Sign in" {
		t.Fatal(CodeEntryText(), SignInLabel())
	}
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", " ", true, true
	statuses := []string{
		`{"name":"build-box","hub_url":"https://hub.example","connection":{"live":true,"state":"idle"},"registration":{"state":"awaiting_login",` +
			`"method":"device","address":"https://idp.example/device","signin_code":"WDJB-MJHT"}}`,
		`{"name":"build-box","hub_url":"https://hub.example","connection":{"live":true,"state":"idle"},"registration":{"state":"awaiting_approval",` +
			`"account":"alice@example.com","confirmation_code":"482-107","approve_url":"https://hub.example/register/8f3k2m"}}`,
		`{"name":"build-box","hub_url":"https://hub.example","paired":true,"connection":{"live":true,"state":"connected"}}`,
	}
	r.reply(t, "worker status --json", `{"paired":false,"connection":{"live":false}}`)
	step := 0
	r.d.window = &fakeWindow{done: make(chan struct{}), next: func(string) {
		if step < len(statuses) {
			r.reply(t, "worker status --json", statuses[step])
			step++
		}
	}}
	r.c.SignInEvery = time.Millisecond
	r.c.Setup()
	cs := r.calls(t)
	var up *call
	for i := range cs {
		if len(cs[i].Args) > 1 && cs[i].Args[1] == "up" {
			up = &cs[i]
		}
	}
	if up == nil || !reflect.DeepEqual(up.Args, []string{"worker", "up", "--server=https://hub.example", "--register", "--non-interactive-share", "all", "--accept-usage"}) || up.Stdin != "" {
		t.Fatalf("%+v", cs)
	}
	w := r.d.window
	all := strings.Join(w.texts, "\n---\n")
	for _, want := range []string{"https://idp.example/device", "Code: WDJB-MJHT", "Confirmation code: 482-107, signed in as alice@example.com",
		"Waiting for approval", "https://hub.example/register/8f3k2m", "Registered as build-box. Connected."} {
		if !strings.Contains(all, want) {
			t.Errorf("the window did not show %q:\n%s", want, all)
		}
	}
	if !w.complete || len(r.d.errs) != 0 {
		t.Errorf("complete %v, errors %v", w.complete, r.d.errs)
	}
}

// A failing worker up is shown and opens no window; a closed window ends the
// following (the Worker keeps waiting); without a Hub address nothing runs.
func TestWorkerRegisterCLITraySignInEnds(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", "", true, true
	r.reply(t, "worker status --json", `{"paired":false,"connection":{"live":false}}`)
	r.fail(t, "worker up --server=https://hub.example --register --non-interactive-share all --accept-usage", "registration: this Hub must be updated for self-registration")
	r.d.window = &fakeWindow{done: make(chan struct{})}
	r.c.Setup()
	if len(r.d.errs) != 1 || !strings.Contains(r.d.errs[0], "must be updated") || r.d.signIns != 0 {
		t.Fatalf("errors %v, windows %d", r.d.errs, r.d.signIns)
	}

	g := newRig(t)
	g.d.server, g.d.code, g.d.connectOK, g.d.confirm = "https://hub.example", "", true, true
	g.reply(t, "worker status --json", `{"connection":{"live":true},"registration":{"state":"awaiting_login","method":"page",`+
		`"address":"https://hub.example/register/8f3k2m"}}`)
	g.d.window = &fakeWindow{done: make(chan struct{})}
	close(g.d.window.done)
	g.c.SignInEvery = time.Millisecond
	g.c.Setup()
	if len(g.d.window.texts) != 1 || !strings.Contains(g.d.window.texts[0], "https://hub.example/register/8f3k2m") || g.d.window.complete {
		t.Fatalf("texts %q, complete %v", g.d.window.texts, g.d.window.complete)
	}

	h := newRig(t)
	h.d.server, h.d.code, h.d.connectOK = " ", "", true
	h.c.Setup()
	if len(h.calls(t)) != 0 || h.d.signIns != 0 {
		t.Fatal(h.argv(t))
	}
}

// The optional Hub key of the Connect dialog goes to worker up as one
// --hub-fingerprint=<key> argument, for a sign-in and for a code; a
// cancelled key dialog runs nothing.
func TestWorkerRegisterCLITrayHubKey(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", "", true, true
	r.d.hubKey = "  apple banana cherry delta echo fox \n"
	r.reply(t, "worker status --json", `{"paired":false,"connection":{"live":false}}`)
	r.d.window = &fakeWindow{done: make(chan struct{})}
	close(r.d.window.done)
	r.c.SignInEvery = time.Millisecond
	r.c.Setup()
	var up []string
	for _, c := range r.calls(t) {
		if len(c.Args) > 1 && c.Args[1] == "up" {
			up = c.Args
		}
	}
	if !reflect.DeepEqual(up, []string{"worker", "up", "--server=https://hub.example", "--register", "--non-interactive-share", "all", "--accept-usage",
		"--hub-fingerprint=apple banana cherry delta echo fox"}) {
		t.Fatalf("worker up %q", up)
	}

	g := newRig(t)
	g.d.server, g.d.code, g.d.connectOK, g.d.confirm = "https://hub.example", "MN-7K3Q-9FXT", true, true
	g.d.hubKey = "apple banana cherry delta echo fox"
	g.reply(t, "worker status --json", `{"paired":false,"connection":{"live":false}}`)
	g.c.Setup()
	var codeUp *call
	cs := g.calls(t)
	for i := range cs {
		if len(cs[i].Args) > 1 && cs[i].Args[1] == "up" {
			codeUp = &cs[i]
		}
	}
	if codeUp == nil || !reflect.DeepEqual(codeUp.Args, []string{"worker", "up", "--server=https://hub.example", "--code", "-", "--non-interactive-share", "all", "--accept-usage",
		"--hub-fingerprint=apple banana cherry delta echo fox"}) || codeUp.Stdin != "MN-7K3Q-9FXT\n" {
		t.Fatalf("worker up %+v", codeUp)
	}

	h := newRig(t)
	h.d.server, h.d.code, h.d.connectOK, h.d.confirm = "https://hub.example", "", true, true
	h.d.hubKeyCancel = true
	h.c.Setup()
	if len(h.calls(t)) != 0 {
		t.Fatal(h.argv(t))
	}
}

// The texts of the window for each state of the registration.
func TestWorkerRegisterCLITraySignInTexts(t *testing.T) {
	reg := func(js string) Status {
		var s Status
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, tc := range []struct {
		status string
		want   []string
		final  bool
	}{
		{`{"connection":{"live":true}}`, []string{"Waiting for the Worker"}, false},
		{`{"hub_url":"https://hub.example","registration":{"state":"awaiting_login","providers":[{"id":"a","name":"Company SSO"},{"id":"b","name":"Partner"}]}}`,
			[]string{"several identity providers: Company SSO, Partner", "minion worker up --server https://hub.example"}, false},
		{`{"registration":{"state":"awaiting_login","method":"device","address":"https://idp.example/device","signin_code":"K-1","refused":"domain_not_allowed"}}`,
			[]string{"The sign-in was refused (domain not allowed)", "https://idp.example/device", "Code: K-1"}, false},
		{`{"registration":{"state":"awaiting_login","method":"page","address":"https://hub.example/register/x"}}`,
			[]string{"Open this address in a browser on any device:", "https://hub.example/register/x"}, false},
		{`{"registration":{"state":"rejected","error":"the request was rejected"}}`, []string{"The registration ended: the request was rejected"}, true},
		{`{"name":"box","paired":true,"connection":{"state":"backoff"}}`, []string{"Registered as box. Connecting"}, false},
	} {
		text, final := SignInText(reg(tc.status))
		for _, w := range tc.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: %q lacks %q", tc.status, text, w)
			}
		}
		if final != tc.final {
			t.Errorf("%s: final %v", tc.status, final)
		}
	}
	// The code, the account and the reason of a refusal are on the first
	// line, the one a native progress window shows.
	for js, first := range map[string]string{
		`{"registration":{"state":"awaiting_login","method":"device","address":"https://idp.example/device","signin_code":"K-1"}}`: "Code: K-1 at https://idp.example/device",
		`{"registration":{"state":"awaiting_login","method":"page","address":"https://h/r"}}`:                                      "Sign in at https://h/r",
		`{"registration":{"state":"awaiting_approval","account":"alice@example.com","confirmation_code":"482-107"}}`:               "Confirmation code: 482-107, signed in as alice@example.com",
		`{"registration":{"state":"awaiting_approval","confirmation_code":"482-107"}}`:                                             "Confirmation code: 482-107",
		`{"registration":{"state":"awaiting_login","method":"device","signin_code":"K-1","refused":"domain_not_allowed"}}`:         "Code: K-1 - the sign-in was refused (domain not allowed); sign in again",
		`{"registration":{"state":"awaiting_login","method":"page","address":"https://h/r","refused":"domain_not_allowed"}}`:       "The sign-in was refused (domain not allowed). Sign in again at https://h/r",
	} {
		text, _ := SignInText(reg(js))
		if strings.Split(text, "\n")[0] != first {
			t.Errorf("%s: first line of %q, want %q", js, text, first)
		}
		// The address keeps a line of its own for "Open in browser".
		if strings.Contains(js, `"address"`) && !strings.HasPrefix(SignInAddress(text), "https://") {
			t.Errorf("%s: no address to open in %q", js, text)
		}
	}
}

// Several identity providers: the sign-in window asks for one, once for each
// offer, and gives the choice to the running Worker (follow-up A12).
func TestWorkerRegisterCLITrayProviderChoice(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", "", true, true
	r.d.provider, r.d.providerOK = 1, true
	offer := `{"hub_url":"https://hub.example","connection":{"live":true},"registration":{"state":"awaiting_login",` +
		`"providers":[{"id":"sso","name":"Company SSO"},{"id":"partner","name":"Partner"}]}}`
	device := `{"hub_url":"https://hub.example","connection":{"live":true},"registration":{"state":"awaiting_login","method":"device",` +
		`"address":"https://idp.example/device","signin_code":"K-1"}}`
	r.reply(t, "worker status --json", offer)
	var sent []string
	r.c.SendChoice = func(_ context.Context, id string) error {
		sent = append(sent, id)
		r.reply(t, "worker status --json", device)
		return nil
	}
	r.d.window = &fakeWindow{done: make(chan struct{}), next: func(text string) {
		if strings.Contains(text, "Code: K-1") {
			close(r.d.window.done)
		}
	}}
	r.c.SignInEvery = time.Millisecond
	r.c.Setup()
	if !reflect.DeepEqual(r.d.providers, [][]string{{"Company SSO", "Partner"}}) || !reflect.DeepEqual(sent, []string{"partner"}) {
		t.Fatalf("asked %v, sent %v", r.d.providers, sent)
	}
	if len(r.d.errs) != 0 {
		t.Errorf("errors %v", r.d.errs)
	}
}

// The address to open of a sign-in text (follow-up A5).
func TestSignInAddress(t *testing.T) {
	for text, want := range map[string]string{
		"Code: K-1\nSign in.\n\nhttps://idp.example/device\n\nWaiting for sign-in...": "https://idp.example/device",
		"Sign in.\n\nhttps://hub.example/register/x\n":                                "https://hub.example/register/x",
		"Confirmation code: 482-107\n\nWaiting for approval.":                         "",
		"file:///etc/passwd\njavascript:alert(1)\nhttps://user:pw@h.example/":         "",
	} {
		if got := SignInAddress(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if err := OpenAddress("file:///etc/passwd"); err == nil {
		t.Error("a file address was opened")
	}
}

// A provider choice that was not delivered (an empty selection, or a send
// that failed during a reconnect) asks again for the same offer; the second
// choice goes through (follow-up A12).
func TestWorkerRegisterCLITrayProviderChoiceRetries(t *testing.T) {
	r := newRig(t)
	r.d.server, r.d.code, r.d.connectOK, r.d.confirm = "https://hub.example", "", true, true
	offer := `{"hub_url":"https://hub.example","connection":{"live":true},"registration":{"state":"awaiting_login",` +
		`"providers":[{"id":"sso","name":"Company SSO"},{"id":"partner","name":"Partner"}]}}`
	device := `{"hub_url":"https://hub.example","connection":{"live":true},"registration":{"state":"awaiting_login","method":"device",` +
		`"address":"https://idp.example/device","signin_code":"K-1"}}`
	r.reply(t, "worker status --json", offer)
	// First an empty selection, then Partner twice: the first send fails.
	answers := []int{-1, 1, 1}
	d := &retryDialogs{fakeDialogs: r.d, answers: answers}
	r.c.D = d
	var sent []string
	r.c.SendChoice = func(_ context.Context, id string) error {
		sent = append(sent, id)
		if len(sent) == 1 {
			return errors.New("no choice is pending")
		}
		r.reply(t, "worker status --json", device)
		return nil
	}
	var once sync.Once
	end := func() { once.Do(func() { close(r.d.window.done) }) }
	r.d.window = &fakeWindow{done: make(chan struct{}), next: func(text string) {
		if strings.Contains(text, "Code: K-1") {
			end()
		}
	}}
	// Without a second question the window would wait for ever: close it.
	stop := time.AfterFunc(30*time.Second, end)
	defer stop.Stop()
	r.c.SignInEvery = time.Millisecond
	r.c.Setup()
	if d.asked != 3 || !reflect.DeepEqual(sent, []string{"partner", "partner"}) {
		t.Fatalf("asked %d times, sent %v", d.asked, sent)
	}
	if len(r.d.errs) != 1 || !strings.Contains(r.d.errs[0], "no choice is pending") {
		t.Errorf("errors %v", r.d.errs)
	}
}

// retryDialogs answers the provider picker from a list.
type retryDialogs struct {
	*fakeDialogs
	answers []int
	asked   int
}

func (d *retryDialogs) ChooseProvider(names []string) (int, bool) {
	d.asked++
	if len(d.answers) == 0 {
		return 0, false
	}
	i := d.answers[0]
	d.answers = d.answers[1:]
	return i, true
}

// Every state of the sign-in window reaches the Windows message box: a
// one-line state (registered, or ended) retires the old box and opens none,
// a state with a code or an address opens a new one (follow-up A5).
func TestSignInDetails(t *testing.T) {
	reg := func(js string) string {
		var s Status
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		text, _ := SignInText(s)
		return text
	}
	for js, want := range map[string]bool{
		`{"name":"box","paired":true,"connection":{"state":"connected"}}`:                                                          false,
		`{"registration":{"state":"rejected","error":"the request was rejected"}}`:                                                 false,
		`{"registration":{"state":"awaiting_login","method":"device","address":"https://idp.example/device","signin_code":"K-1"}}`: true,
		`{"registration":{"state":"awaiting_approval","confirmation_code":"482-107"}}`:                                             true,
	} {
		if got := SignInDetails(reg(js)); got != want {
			t.Errorf("%s: details %v, want %v", js, got, want)
		}
	}
}
