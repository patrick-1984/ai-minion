package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/tray"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// testInvitationCode is the code of these tests as the Hub shows it, and
// testCodeCanonical its canonical form (the CPace password);
// testLongInvitationCode is a code for several machines in the long form.
const (
	testInvitationCode     = "MN-7K3Q-9FXT"
	testCodeCanonical      = "7K3Q9FXT"
	testLongInvitationCode = "MN-4D8R-2HWC-6PJM"
	testLongCodeCanonical  = "4D8R2HWC6PJM"
	testCodeHub            = "https://hub.example:8443"
)

// fakeCodeDialer stands for the Hub of the enroll_code mode: it records the
// code and the Hub address of every attempt and welcomes the Worker.
type fakeCodeDialer struct {
	mu       sync.Mutex
	codes    []string
	hubs     []string
	approved bool
	err      error
}

func (d *fakeCodeDialer) Enroll(_ context.Context, p agent.CodeParams) (*agent.CodeOutcome, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.codes = append(d.codes, p.Code.Canonical())
	d.hubs = append(d.hubs, p.HubURL)
	if d.err != nil {
		return nil, d.err
	}
	return &agent.CodeOutcome{
		Pin: identity.Pin{Pub: ed25519.PublicKey(bytes.Repeat([]byte{9}, 32))},
		Welcome: agent.HubWelcome{Type: proto.TypeWelcome, WorkerID: "w-code-1", Name: "build-box", Owner: "ann", OwnerID: "u-ann",
			Kind: "worker", Pending: !d.approved},
	}, nil
}

func (d *fakeCodeDialer) seen() (codes, hubs []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.codes...), append([]string(nil), d.hubs...)
}

// codeTTY is the controlling terminal of a test: what the person types, and
// what the command wrote to it. opened counts the opens; noTTY makes the open
// fail, as it does without a controlling terminal.
type codeTTY struct {
	typed  string
	noTTY  bool
	out    bytes.Buffer
	opened int
}

func (c *codeTTY) open() (io.ReadWriteCloser, error) {
	c.opened++
	if c.noTTY {
		return nil, errors.New("no controlling terminal")
	}
	return fakeTTY{strings.NewReader(c.typed), &c.out}, nil
}

// codeFixture is a "worker up" for ann with the invitation codes switched on,
// a fake Hub and a fake controlling terminal.
func codeFixture(t *testing.T) (*upFixture, *fakeCodeDialer, *codeTTY) {
	t.Helper()
	f := newUpFixture(t, false)
	d := &fakeCodeDialer{}
	tty := &codeTTY{noTTY: true}
	f.deps.codes = workerCodeDeps{tty: tty.open, dialer: d}
	return f, d, tty
}

// codeEnrollment reads the enrollment in dir.
func codeEnrollment(t *testing.T, dir string) (agent.Enrollment, bool) {
	t.Helper()
	st, err := store.OpenContext(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	e, ok, err := agent.NewEnrollments(st, dir).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e, ok
}

// noCodeIn fails the test when one of the texts holds one of the codes of
// these tests in any form.
func noCodeIn(t *testing.T, texts map[string]string) {
	t.Helper()
	forms := []string{testInvitationCode, testCodeCanonical, "7K3Q-9FXT", testLongInvitationCode, testLongCodeCanonical, "4D8R-2HWC-6PJM"}
	for name, s := range texts {
		up := strings.ToUpper(s)
		for _, form := range forms {
			if strings.Contains(up, form) {
				t.Errorf("%s holds the invitation code:\n%s", name, s)
				break
			}
		}
	}
}

// stateTexts returns the files of the Worker state directory dir by path.
func stateTexts(dir string) map[string]string {
	texts := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, de os.DirEntry, err error) error {
		if err == nil && !de.IsDir() {
			if b, rerr := os.ReadFile(p); rerr == nil {
				texts[p] = string(b)
			}
		}
		return nil
	})
	return texts
}

// The installer pipes the script into a shell: standard input is a pipe, and
// the code is asked on the controlling terminal. The Worker enrolls with it
// before the service is installed and waits for approval; the code is in no
// output, no argument, no config file and no Worker state.
func TestWorkerCodeInputPromptsOnTheTerminalWithStdinAPipe(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY, tty.typed = false, testInvitationCode+"\n"
	out, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err != nil {
		t.Fatalf("worker up: %v\nstderr: %s", err, f.stderr)
	}
	if !strings.Contains(tty.out.String(), "Invitation code") {
		t.Errorf("the terminal showed %q", tty.out.String())
	}
	codes, hubs := d.seen()
	if len(codes) != 1 || codes[0] != testCodeCanonical || hubs[0] != testCodeHub {
		t.Fatalf("the Hub saw codes %v at %v", codes, hubs)
	}
	if !strings.Contains(out, "Hub checked by invitation code. Registered as build-box. Waiting for approval on the Hub.") {
		t.Errorf("output:\n%s", out)
	}
	enr, ok := codeEnrollment(t, f.stateDir())
	if !ok || enr.Check() != store.HubCheckCode || enr.WorkerID != "w-code-1" {
		t.Fatalf("enrollment %+v (%v)", enr, ok)
	}
	calls := f.runCalls()
	if len(calls) == 0 {
		t.Fatal("no service was installed after the enrollment")
	}
	if got := readWorkerUpConfig(t, filepath.Join(f.stateDir(), "config.json"))[config.KeyServer]; got != testCodeHub {
		t.Errorf("server = %q", got)
	}
	texts := stateTexts(f.stateDir())
	texts["stdout"], texts["stderr"], texts["calls"] = out, f.stderr.String(), strings.Join(f.events, "\n")
	noCodeIn(t, texts)
}

// The one line of the Hub page: --code takes the code itself (Q3), in the
// short form and in the long form of a code for several machines. The Worker
// enrolls with it before the service is installed; the terminal is not
// asked, standard input is not read, and the code is in no output, no config
// file and no Worker state.
func TestWorkerCodeInputFromTheCommand(t *testing.T) {
	for _, tc := range []struct{ given, canonical string }{
		{testInvitationCode, testCodeCanonical},
		{strings.ToLower(testLongInvitationCode), testLongCodeCanonical},
	} {
		f, d, tty := codeFixture(t)
		tty.noTTY = false
		out, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later", "--code", tc.given)
		if err != nil {
			t.Fatalf("worker up --code: %v\nstderr: %s", err, f.stderr)
		}
		codes, hubs := d.seen()
		if len(codes) != 1 || codes[0] != tc.canonical || hubs[0] != testCodeHub {
			t.Fatalf("the Hub saw codes %v at %v", codes, hubs)
		}
		if tty.opened != 0 {
			t.Error("the terminal was asked although --code gave the code")
		}
		if !strings.Contains(out, "Hub checked by invitation code. Registered as build-box. Waiting for approval on the Hub.") {
			t.Errorf("output:\n%s", out)
		}
		if enr, ok := codeEnrollment(t, f.stateDir()); !ok || enr.Check() != store.HubCheckCode {
			t.Fatalf("enrollment %+v (%v)", enr, ok)
		}
		if len(f.runCalls()) == 0 {
			t.Fatal("no service was installed after the enrollment")
		}
		texts := stateTexts(f.stateDir())
		texts["stdout"], texts["stderr"], texts["calls"] = out, f.stderr.String(), strings.Join(f.events, "\n")
		noCodeIn(t, texts)
	}
}

// The form of the Android app and of Docker: --configure-only with the code
// on standard input enrolls and saves the settings, and installs nothing.
func TestWorkerCodeInputConfigureOnly(t *testing.T) {
	f, d, _ := codeFixture(t)
	out, err := f.runIn(strings.NewReader(testInvitationCode+"\n"), "--configure-only", "--server", testCodeHub, "--share-existing", "later",
		"--code", "-")
	if err != nil {
		t.Fatalf("worker up --configure-only: %v\n%s", err, out)
	}
	if codes, _ := d.seen(); len(codes) != 1 {
		t.Errorf("the Hub saw %v", codes)
	}
	if enr, ok := codeEnrollment(t, f.stateDir()); !ok || enr.Check() != store.HubCheckCode {
		t.Errorf("enrollment %+v (%v)", enr, ok)
	}
	if len(f.runCalls()) != 0 || !strings.Contains(out, "Settings saved to") {
		t.Errorf("calls %v, output:\n%s", f.runCalls(), out)
	}
}

// An approved-at-once welcome is reported as such.
func TestWorkerCodeInputApprovedAtOnce(t *testing.T) {
	f, d, tty := codeFixture(t)
	d.approved = true
	tty.noTTY, tty.typed = false, strings.ToLower(testInvitationCode)+"\n"
	out, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err != nil || !strings.Contains(out, "Registered as build-box, approved at once by the invitation.") {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
}

// --code - reads the first line of standard input and nothing after it; the
// terminal is not asked.
func TestWorkerCodeInputFromStdin(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY = false
	rest := "this line is never read\n"
	in := strings.NewReader("  " + strings.ToLower(testInvitationCode) + "  \n" + rest)
	out, err := f.runIn(in, "--server", testCodeHub, "--share-existing", "later", "--code", "-")
	if err != nil {
		t.Fatalf("worker up: %v\nstderr: %s", err, f.stderr)
	}
	if codes, _ := d.seen(); len(codes) != 1 || codes[0] != testCodeCanonical {
		t.Fatalf("the Hub saw %v", codes)
	}
	if left, _ := io.ReadAll(in); string(left) != rest {
		t.Errorf("more than the first line was read: %q left", left)
	}
	if tty.opened != 0 {
		t.Error("the terminal was asked although --code - gave the code")
	}
	noCodeIn(t, map[string]string{"stdout": out, "stderr": f.stderr.String()})
}

// MINION_CODE_FILE names a private file of the operator: it is read once and
// left where it is. A file that others can read is refused before anything
// is sent.
func TestWorkerCodeInputFromAPrivateFileThatStays(t *testing.T) {
	f, d, _ := codeFixture(t)
	path := filepath.Join(t.TempDir(), "code")
	if err := os.WriteFile(path, []byte(testInvitationCode+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// A temporary file inherits the access list of its directory there;
		// identity tests the private check of Windows.
		f.deps.codes.readFile = os.ReadFile
	}
	f.env[codeFileEnv] = path
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatalf("worker up: %v\nstderr: %s", err, f.stderr)
	}
	if codes, _ := d.seen(); len(codes) != 1 || codes[0] != testCodeCanonical {
		t.Fatalf("the Hub saw %v", codes)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != testInvitationCode+"\n" {
		t.Fatalf("the operator's file was changed or deleted: %q %v", b, err)
	}

	if runtime.GOOS == "windows" {
		return // the mode bits do not make a file readable for others there
	}
	g, d2, _ := codeFixture(t)
	open := filepath.Join(t.TempDir(), "code")
	if err := os.WriteFile(open, []byte(testInvitationCode+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o644); err != nil {
		t.Fatal(err)
	}
	g.env[codeFileEnv] = open
	_, err := g.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), codeFileEnv) || !strings.Contains(err.Error(), "private") {
		t.Fatalf("a file others can read was accepted: %v", err)
	}
	noCodeIn(t, map[string]string{"error": err.Error()})
	if codes, _ := d2.seen(); len(codes) != 0 || len(g.runCalls()) != 0 {
		t.Errorf("something was sent or installed: %v %v", codes, g.runCalls())
	}
	if _, err := os.Stat(open); err != nil {
		t.Errorf("the refused file was removed: %v", err)
	}
}

// Without a terminal, without --code - and without MINION_CODE_FILE the
// command concludes nothing: it stops, names both ways, sends nothing,
// installs nothing and creates no Worker state (G9).
func TestWorkerCodeInputWithoutTerminalStopsAndNamesTheWays(t *testing.T) {
	f, d, tty := codeFixture(t)
	_, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), "--code -") || !strings.Contains(err.Error(), codeFileEnv) {
		t.Fatalf("err = %v", err)
	}
	if tty.opened != 1 {
		t.Errorf("the terminal was opened %d times", tty.opened)
	}
	if codes, _ := d.seen(); len(codes) != 0 || len(f.runCalls()) != 0 {
		t.Errorf("something was sent or installed: %v %v", codes, f.runCalls())
	}
	if _, err := os.Stat(filepath.Join(f.stateDir(), store.DBFile)); err == nil {
		t.Error("the refusal created the Worker state")
	}
}

// The end of the input before an answer is no answer: the command stops.
func TestWorkerCodeInputEndOfInputIsNoAnswer(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY = false
	_, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), "no invitation code was typed") {
		t.Fatalf("err = %v", err)
	}
	if codes, _ := d.seen(); len(codes) != 0 || len(f.runCalls()) != 0 {
		t.Errorf("something was sent or installed: %v %v", codes, f.runCalls())
	}
}

// A mistyped answer repeats the question; an empty answer keeps the pairing
// code of today: nothing is sent with a code and the service is installed as
// before.
func TestWorkerCodeInputPromptAnswers(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY, tty.typed = false, "MN-7K3Q\n"+testInvitationCode+"\n"
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatalf("worker up: %v", err)
	}
	if got := tty.out.String(); strings.Count(got, "Invitation code") != 2 || !strings.Contains(got, "That is not an invitation code") {
		t.Errorf("the terminal showed %q", got)
	}
	if codes, _ := d.seen(); len(codes) != 1 || codes[0] != testCodeCanonical {
		t.Fatalf("the Hub saw %v", codes)
	}

	g, d2, tty2 := codeFixture(t)
	tty2.noTTY, tty2.typed = false, "\n"
	if _, err := g.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatalf("worker up after Enter: %v", err)
	}
	if codes, _ := d2.seen(); len(codes) != 0 {
		t.Errorf("a code was sent after Enter: %v", codes)
	}
	if len(g.runCalls()) == 0 {
		t.Error("Enter did not continue as before: no service was installed")
	}
	if _, ok := codeEnrollment(t, g.stateDir()); ok {
		t.Error("an enrollment was stored without a code")
	}
}

// The code is taken as the value of --code only: a value that is not a
// code, an argument, MINION_CODE, a MINION_CODE_FILE that holds the code
// itself, two sources and a code with an invitation key are refused, and none
// of the refusals repeats what was given.
func TestWorkerCodeInputRefusesTheOtherForms(t *testing.T) {
	cases := map[string]func(f *upFixture) []string{
		"--code with something that is not a code": func(*upFixture) []string { return []string{"--code", testInvitationCode + "-9"} },
		"argument": func(*upFixture) []string { return []string{testInvitationCode} },
		"MINION_CODE": func(f *upFixture) []string {
			f.env[codeEnv] = testInvitationCode
			return nil
		},
		"MINION_CODE_FILE with the code": func(f *upFixture) []string {
			f.env[codeFileEnv] = testInvitationCode
			return nil
		},
		"two sources": func(f *upFixture) []string {
			path := filepath.Join(f.t.TempDir(), "code")
			if err := os.WriteFile(path, []byte(testInvitationCode), 0o600); err != nil {
				f.t.Fatal(err)
			}
			f.env[codeFileEnv] = path
			return []string{"--code", "-"}
		},
		"the code and MINION_CODE_FILE": func(f *upFixture) []string {
			path := filepath.Join(f.t.TempDir(), "code")
			if err := os.WriteFile(path, []byte(testInvitationCode), 0o600); err != nil {
				f.t.Fatal(err)
			}
			f.env[codeFileEnv] = path
			return []string{"--code", testInvitationCode}
		},
		"with an invitation key": func(*upFixture) []string { return []string{"--code", "-", "--invite-key", "/nonexistent/key"} },
	}
	for name, setup := range cases {
		f, d, _ := codeFixture(t)
		args := append([]string{"--server", testCodeHub, "--share-existing", "later"}, setup(f)...)
		_, err := f.runIn(readFailer{t}, args...)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		noCodeIn(t, map[string]string{name + ": error": err.Error(), name + ": stderr": f.stderr.String()})
		if codes, _ := d.seen(); len(codes) != 0 || len(f.runCalls()) != 0 {
			t.Errorf("%s: something was sent or installed: %v %v", name, codes, f.runCalls())
		}
	}
}

// A code needs a Hub address; a join token and a code are never mixed.
func TestWorkerCodeInputNeedsTheHubAndOnlyOneCredential(t *testing.T) {
	f, d, _ := codeFixture(t)
	_, err := f.runIn(strings.NewReader(testInvitationCode+"\n"), "--share-existing", "later", "--code", "-")
	if err == nil || !strings.Contains(err.Error(), "--server") {
		t.Fatalf("a code without a Hub: %v", err)
	}
	text, _ := testJoinToken(t, testCodeHub)
	f.env["MINION_JOIN"] = text
	_, err = f.runIn(strings.NewReader(testInvitationCode+"\n"), "--share-existing", "later", "--code", "-")
	if err == nil || !strings.Contains(err.Error(), "join token") || strings.Contains(err.Error(), text) {
		t.Fatalf("a code with a join token: %v", err)
	}
	if codes, _ := d.seen(); len(codes) != 0 {
		t.Errorf("sent: %v", codes)
	}
}

// An enrolled Worker is not asked for a code; a code given to it is not read
// and not used, and the command says so.
func TestWorkerCodeInputNotUsedByAnEnrolledWorker(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY, tty.typed = false, testInvitationCode+"\n"
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatal(err)
	}
	tty.noTTY = true
	opened := tty.opened
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub); err != nil {
		t.Fatalf("worker up of an enrolled Worker: %v", err)
	}
	if tty.opened != opened {
		t.Error("an enrolled Worker was asked for a code")
	}
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--code", "-"); err != nil {
		t.Fatalf("worker up --code - of an enrolled Worker: %v", err)
	}
	if !strings.Contains(f.stderr.String(), "already enrolled") || !strings.Contains(f.stderr.String(), "--replace") {
		t.Errorf("stderr: %s", f.stderr)
	}
	if codes, _ := d.seen(); len(codes) != 1 {
		t.Errorf("the Hub saw %v", codes)
	}
	// A code for another Hub stops before anything is saved or restarted.
	calls := len(f.runCalls())
	_, err := f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--code", testInvitationCode)
	if err == nil || !strings.Contains(err.Error(), "already enrolled with the Hub") || strings.Contains(err.Error(), testInvitationCode) {
		t.Errorf("a code for another Hub: %v", err)
	}
	if len(f.runCalls()) != calls {
		t.Errorf("a code for another Hub changed the service: %v", f.runCalls())
	}
	// Without a code (the installer's command that leaves the code out of
	// the shell history) another address stops the same way: the code would
	// be asked for only after the address was saved. The message names
	// minion worker config set server for the same Hub at a new address.
	tty.noTTY = false
	opened = tty.opened
	_, err = f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
	if err == nil || !strings.Contains(err.Error(), "already enrolled with the Hub") || !strings.Contains(err.Error(), "worker config set server") {
		t.Errorf("another address without a code: %v", err)
	}
	if len(f.runCalls()) != calls || tty.opened != opened {
		t.Errorf("another address without a code changed the service or asked: %v", f.runCalls())
	}
	cfg, err := config.LoadFile(filepath.Join(f.stateDir(), workerConfigName))
	if err != nil {
		t.Fatal(err)
	}
	if saved, _, _ := cfg.Lookup(config.KeyServer); saved != testCodeHub {
		t.Errorf("saved server = %q, want %q", saved, testCodeHub)
	}
}

// A paused Worker makes no Hub request: the code is not asked and nothing
// changes.
func TestWorkerCodeInputRefusedWhilePaused(t *testing.T) {
	f, d, tty := codeFixture(t)
	tty.noTTY = false
	if err := os.MkdirAll(f.stateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := agent.WritePause(f.stateDir(), true); err != nil {
		t.Fatal(err)
	}
	_, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("err = %v", err)
	}
	if tty.opened != 0 {
		t.Error("a paused Worker was asked for a code")
	}
	if codes, _ := d.seen(); len(codes) != 0 || len(f.runCalls()) != 0 {
		t.Errorf("something was sent or installed: %v %v", codes, f.runCalls())
	}
}

// A refusal of the Hub stops the command before anything is installed, and
// the code is not tried again.
func TestWorkerCodeInputHubRefusal(t *testing.T) {
	f, d, _ := codeFixture(t)
	d.err = proto.NewError(proto.CodePairingCodeInvalid, "pairing code invalid")
	_, err := f.runIn(strings.NewReader(testInvitationCode+"\n"), "--server", testCodeHub, "--share-existing", "later", "--code", "-")
	if !errors.Is(err, agent.ErrInvitationCodeInvalid) || !strings.Contains(err.Error(), "no service was installed") {
		t.Fatalf("err = %v", err)
	}
	if codes, _ := d.seen(); len(codes) != 1 {
		t.Errorf("the Hub saw %v", codes)
	}
	if len(f.runCalls()) != 0 {
		t.Errorf("a service was installed: %v", f.runCalls())
	}
	noCodeIn(t, map[string]string{"error": err.Error()})
}

// With a code the first-run wizard of "worker up" offers no pairing code and
// does not ask for the Hub fingerprint: the code authenticates the Hub.
func TestWorkerCodeInputSkipsThePairingStepAndTheFingerprintQuestion(t *testing.T) {
	f, rig := serviceGate(t, false, true, "build")
	delete(f.env, "MINION_HUB_FINGERPRINT")
	d := &fakeCodeDialer{}
	tty := &codeTTY{typed: testInvitationCode + "\n"}
	f.deps.codes = workerCodeDeps{tty: tty.open, dialer: d}
	// Answers of the wizard on standard input: share all sessions.
	out, err := f.runIn(strings.NewReader("1\n"), "--server", testCodeHub)
	if err != nil {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	if !strings.Contains(out, "An invitation code was given") {
		t.Errorf("the wizard did not skip the pairing step:\n%s", out)
	}
	if strings.Contains(out, "Type skip") {
		t.Errorf("the Hub fingerprint was asked:\n%s", out)
	}
	if got := rig.pair.n(); got != 0 {
		t.Errorf("the wizard paired %d times", got)
	}
	if codes, _ := d.seen(); len(codes) != 1 {
		t.Errorf("the Hub saw %v", codes)
	}
}

// --replace works with a code (A13): the decision first, then the code, both
// before the old Worker is stopped; the new profile enrolls with the code.
func TestWorkerCodeInputReplace(t *testing.T) {
	r := newReplaceRig(t)
	d := &fakeCodeDialer{}
	r.deps.codes = workerCodeDeps{tty: func() (io.ReadWriteCloser, error) { return nil, errors.New("no tty") }, dialer: d}
	out, err := r.runIn(strings.NewReader(testInvitationCode+"\n"), "--server", "https://new.example:9443", "--non-interactive-share", "all",
		"--replace", "--code", "-")
	if err != nil {
		t.Fatalf("replace: %v\n%s", err, out)
	}
	if _, hubs := d.seen(); len(hubs) != 1 || hubs[0] != "https://new.example:9443" {
		t.Fatalf("the Hub saw %v", hubs)
	}
	cfg := readWorkerUpConfig(t, filepath.Join(r.stateDir(), "config.json"))
	if cfg[config.KeyServer] != "https://new.example:9443" || cfg[config.KeyHubFingerprint] != "" {
		t.Errorf("config = %v", cfg)
	}
	if enr, ok := codeEnrollment(t, r.stateDir()); !ok || enr.Check() != store.HubCheckCode {
		t.Errorf("enrollment %+v (%v)", enr, ok)
	}
	if _, err := os.Stat(r.stateDir() + replaceBackupSuffix); err == nil {
		t.Error("backup left after a commit")
	}
	if ev := strings.Join(r.events, ","); !strings.Contains(ev, "old: stop") || strings.Contains(ev, "old: start") {
		t.Errorf("events %v", r.events)
	}
}

// The replacement question comes first and names the code as the check of
// the new Hub; the code is asked after a yes. Without a code nothing is
// stopped and the old profile stays.
func TestWorkerCodeInputReplaceAsksFirst(t *testing.T) {
	r := newReplaceRig(t)
	r.ttyText = "y\n"
	d := &fakeCodeDialer{}
	tty := &codeTTY{typed: testInvitationCode + "\n"}
	r.deps.codes = workerCodeDeps{tty: tty.open, dialer: d}
	if _, err := r.runIn(readFailer{t}, "--server", "https://new.example:9443", "--non-interactive-share", "all", "--interactive-replace"); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if q := r.asked.String(); !strings.Contains(q, "Replace it with https://new.example:9443") || !strings.Contains(q, "invitation code") {
		t.Errorf("question = %q", q)
	}
	if codes, _ := d.seen(); len(codes) != 1 {
		t.Errorf("the Hub saw %v", codes)
	}

	r2 := newReplaceRig(t)
	r2.ttyText = "y\n"
	d2 := &fakeCodeDialer{}
	r2.deps.codes = workerCodeDeps{tty: (&codeTTY{noTTY: true}).open, dialer: d2}
	_, err := r2.runIn(readFailer{t}, "--server", "https://new.example:9443", "--non-interactive-share", "all", "--replace")
	if err == nil || !strings.Contains(err.Error(), "--code -") {
		t.Fatalf("err = %v", err)
	}
	r2.oldIntact(t)
	if len(r2.events) != 0 {
		t.Errorf("the old Worker was touched: %v", r2.events)
	}
	if codes, _ := d2.seen(); len(codes) != 0 {
		t.Errorf("sent: %v", codes)
	}
}

// The replacement flags still need a join token or a Hub address with a code,
// and the installer's consent flags stay with join tokens.
func TestWorkerCodeInputReplaceNeedsAHub(t *testing.T) {
	r := newReplaceRig(t)
	r.deps.codes = workerCodeDeps{tty: (&codeTTY{noTTY: true}).open, dialer: &fakeCodeDialer{}}
	if _, err := r.runIn(strings.NewReader(""), "--replace"); err == nil || !strings.Contains(err.Error(), "--join") ||
		!strings.Contains(err.Error(), "invitation code") {
		t.Fatalf("err = %v", err)
	}
	if _, err := r.runIn(strings.NewReader(""), "--server", "https://new.example:9443", "--prepare-join"); err == nil {
		t.Fatal("--prepare-join was accepted without a join token")
	}
	r.oldIntact(t)
}

// The foreground Worker enrolls with the code before it starts, and without
// a terminal or a code it starts nothing.
func TestWorkerCodeInputForeground(t *testing.T) {
	env := map[string]string{}
	deps, p, events := foregroundFixture(t, env)
	d := &fakeCodeDialer{}
	tty := &codeTTY{typed: testInvitationCode + "\n"}
	deps.codes = workerCodeDeps{tty: tty.open, dialer: d}
	cancel, wait, out := startUp(t, deps, p, "--foreground", "--server", testCodeHub, "--share-existing", "later")
	if codes, _ := d.seen(); len(codes) != 1 || codes[0] != testCodeCanonical {
		t.Errorf("the Hub saw %v", codes)
	}
	if enr, ok := codeEnrollment(t, env["MINION_STATE_DIR"]); !ok || enr.Check() != store.HubCheckCode {
		t.Errorf("enrollment %+v (%v)", enr, ok)
	}
	cancel()
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Hub checked by invitation code") || len(*events) != 1 {
		t.Errorf("output %q, hooks %v", out.String(), *events)
	}

	env2 := map[string]string{}
	deps2, p2, events2 := foregroundFixture(t, env2)
	d2 := &fakeCodeDialer{}
	deps2.codes = workerCodeDeps{tty: (&codeTTY{noTTY: true}).open, dialer: d2}
	_, err := runUp(deps2, context.Background(), readFailer{t}, "--foreground", "--server", testCodeHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), codeFileEnv) {
		t.Fatalf("err = %v", err)
	}
	if codes, _ := d2.seen(); len(codes) != 0 || len(*events2) != 0 || len(p2.log()) != 0 {
		t.Errorf("something ran: %v %v %v", codes, *events2, p2.log())
	}
}

// worker up has the --code flag in every build.
func TestWorkerCodeInputHasTheFlag(t *testing.T) {
	cmd := newWorkerUpCmd(defaultWorkerUpDeps(io.Discard))
	if cmd.Flags().Lookup(codeFlag) == nil {
		t.Error("worker up has no --code")
	}
}

// verify-hub understands the hub_check values of E1 and E2: after an
// enrollment with a code it reports "code" and records the fingerprint check;
// a pin reached by rotation from the root the code authenticated matches the
// old fingerprint as an anchor (C10).
func TestWorkerCodeInputVerifyHubReportsCode(t *testing.T) {
	f, _, _ := codeFixture(t)
	if _, err := f.runIn(strings.NewReader(testInvitationCode+"\n"), "--server", testCodeHub, "--share-existing", "later", "--code", "-"); err != nil {
		t.Fatal(err)
	}
	out, err := runVerifyHub(t, f.stateDir(), testHubFingerprint())
	if err != nil || !strings.Contains(out, "matches") || !strings.Contains(out, "Checked before:  checked by the invitation code (code)") {
		t.Fatalf("verify-hub: %v\n%s", err, out)
	}
	if enr, _ := codeEnrollment(t, f.stateDir()); enr.Check() != store.HubCheckFingerprint {
		t.Errorf("hub_check = %q after a match", enr.Check())
	}

	for _, check := range []string{store.HubCheckCode, store.HubCheckTLS} {
		dir := t.TempDir()
		st, err := store.OpenContext(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		next := bytes.Repeat([]byte{11}, 32)
		if err := st.SaveEnrollment(context.Background(), store.Enrollment{
			HubPub: next, PinSeq: 2, WorkerID: "w-1", Name: "build-box", Owner: "ann", Kind: "worker",
			HubCheck: check, HubCheckAnchor: testHubFingerprint(),
		}); err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
		out, err := runVerifyHub(t, dir, testHubFingerprint())
		if err != nil || !strings.Contains(out, "rotated its master key") || !strings.Contains(out, "("+check+")") {
			t.Errorf("%s: verify-hub with the anchor: %v\n%s", check, err, out)
		}
	}
	if agent.HubCheckText(store.HubCheckCode) == agent.HubCheckText(store.HubCheckNone) ||
		agent.HubCheckText(store.HubCheckTLS) == agent.HubCheckText(store.HubCheckNone) {
		t.Error("code or tls is shown as not verified")
	}
}

func TestWorkerCodeInputReadCodeLine(t *testing.T) {
	r := strings.NewReader(" mn-7k3q-9fxt \nrest")
	got, err := readCodeLine(r)
	if err != nil || got != "mn-7k3q-9fxt" {
		t.Fatalf("%q %v", got, err)
	}
	if rest, _ := io.ReadAll(r); string(rest) != "rest" {
		t.Fatalf("over-read: %q", rest)
	}
	for name, in := range map[string]string{"empty": "\n", "too long": strings.Repeat("A", maxCodeInput+1)} {
		if _, err := readCodeLine(strings.NewReader(in)); err == nil || strings.Contains(err.Error(), "AAAA") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// The restart of a foreground Worker after a self-update gets its arguments
// without the code, in both spellings of --code; a "--code" that the parser
// took as the value of another option stays with that option.
func TestWorkerCodeInputNotInRestartArguments(t *testing.T) {
	fs := pflag.NewFlagSet("up", pflag.ContinueOnError)
	fs.Bool("foreground", false, "")
	fs.String("server", "", "")
	fs.StringP("name", "n", "", "")
	fs.String(codeFlag, "", "")
	for _, c := range []struct{ in, want []string }{
		{
			[]string{"minion", "worker", "up", "--foreground", "--server", testCodeHub, "--code", testInvitationCode, "--code=" + testInvitationCode, "--name", "a"},
			[]string{"minion", "worker", "up", "--foreground", "--server", testCodeHub, "--name", "a"},
		},
		{
			[]string{"minion", "worker", "up", "--foreground", "--name", "--code", "--server", testCodeHub},
			[]string{"minion", "worker", "up", "--foreground", "--name", "--code", "--server", testCodeHub},
		},
		{
			[]string{"minion", "worker", "up", "-n", "--code", "--code", testInvitationCode, "--name=--code"},
			[]string{"minion", "worker", "up", "-n", "--code", "--name=--code"},
		},
	} {
		if got := withoutCodeArg(fs, c.in); !slices.Equal(got, c.want) {
			t.Errorf("withoutCodeArg(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A stray argument is never repeated; only a command that takes --code
// suggests it.
func TestWorkerCodeInputStrayArgumentHint(t *testing.T) {
	with := &cobra.Command{Use: "up"}
	with.Flags().String(codeFlag, "", "")
	without := &cobra.Command{Use: "pair"}
	for _, c := range []struct {
		cmd  *cobra.Command
		hint bool
	}{{with, true}, {without, false}} {
		err := noArgsRedacted(c.cmd, []string{"ABCD"})
		if err == nil || strings.Contains(err.Error(), "ABCD") || strings.Contains(err.Error(), "--"+codeFlag) != c.hint {
			t.Errorf("%s: %v", c.cmd.Use, err)
		}
	}
}

// The tray's "Connect to a Hub..." runs worker up with tray.SetupArgs, the
// code on stdin and no terminal: on a Worker that was never set up it enrolls
// (the first run takes the unattended sharing choice) instead of stopping for
// a sharing choice.
func TestWorkerCodeInputTraySetupOnACleanProfile(t *testing.T) {
	f, d, tty := codeFixture(t)
	f.deps.setup.assumeSetUp = false // a clean profile: no sharing choice saved
	args := tray.SetupArgs(testCodeHub)
	if len(args) < 2 || args[0] != "worker" || args[1] != "up" {
		t.Fatalf("tray arguments = %v", args)
	}
	if _, err := f.runIn(strings.NewReader(testInvitationCode+"\n"), args[2:]...); err != nil {
		t.Fatalf("worker up %v: %v\nstderr: %s", args[2:], err, f.stderr)
	}
	if codes, _ := d.seen(); len(codes) != 1 || codes[0] != testCodeCanonical {
		t.Fatalf("the Hub saw %v", codes)
	}
	if tty.opened != 0 {
		t.Error("the terminal was asked")
	}
	if _, ok := codeEnrollment(t, f.stateDir()); !ok {
		t.Error("the Worker is not enrolled")
	}
}

// A Worker that another run enrolled with another Hub while this run waited at
// the code prompt is not moved: the enrollment it finds stops the run before
// the address is saved or the service is changed.
func TestWorkerCodeInputEnrolledMeanwhileWithAnotherHub(t *testing.T) {
	f, d, _ := codeFixture(t)
	f.deps.codes.tty = func() (io.ReadWriteCloser, error) {
		// The other run: it enrolls this Worker with the Hub at testCodeHub.
		st, err := store.OpenContext(context.Background(), f.stateDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		e, err := agent.NewCodeEnroller(agent.CodeEnrollerConfig{
			Enrollment: agent.NewEnrollments(st, f.stateDir()), Dialer: d, HubURL: testCodeHub, Name: "build-box",
		})
		if err != nil {
			t.Fatal(err)
		}
		code, _ := identity.ParsePairingCode(testInvitationCode)
		if _, err := e.Enroll(context.Background(), code); err != nil {
			t.Fatal(err)
		}
		return fakeTTY{strings.NewReader(testInvitationCode + "\n"), &bytes.Buffer{}}, nil
	}
	_, err := f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
	if err == nil || !strings.Contains(err.Error(), "while this command ran") {
		t.Fatalf("worker up for another Hub: %v", err)
	}
	if calls := f.runCalls(); len(calls) != 0 {
		t.Errorf("the service was changed: %v", calls)
	}
	if cfg, err := config.LoadFile(filepath.Join(f.stateDir(), workerConfigName)); err == nil {
		if saved, _, _ := cfg.Lookup(config.KeyServer); saved == "https://other-hub.example" {
			t.Errorf("the other Hub's address was saved")
		}
	}
}

// The guard against another Hub also holds when the config file has no Hub
// address (an enrollment in the foreground saves none): the address that the
// enrollment recorded counts. And an empty answer at the prompt, while another
// run enrolled the Worker with another Hub, stops before anything is saved.
func TestWorkerCodeInputAnotherHubByTheEnrollmentAddress(t *testing.T) {
	t.Run("no saved address", func(t *testing.T) {
		f, _, tty := codeFixture(t)
		tty.noTTY, tty.typed = false, testInvitationCode+"\n"
		if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(f.stateDir(), workerConfigName)
		cfg, err := config.LoadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Delete(config.KeyServer)
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		calls := len(f.runCalls())
		_, err = f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
		if err == nil || !strings.Contains(err.Error(), "already enrolled with the Hub") {
			t.Fatalf("another Hub without a saved address: %v", err)
		}
		if len(f.runCalls()) != calls {
			t.Errorf("the service was changed: %v", f.runCalls())
		}
	})
	t.Run("empty answer while another run enrolled", func(t *testing.T) {
		f, d, _ := codeFixture(t)
		f.deps.codes.tty = func() (io.ReadWriteCloser, error) {
			st, err := store.OpenContext(context.Background(), f.stateDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			e, err := agent.NewCodeEnroller(agent.CodeEnrollerConfig{
				Enrollment: agent.NewEnrollments(st, f.stateDir()), Dialer: d, HubURL: testCodeHub, Name: "build-box",
			})
			if err != nil {
				t.Fatal(err)
			}
			code, _ := identity.ParsePairingCode(testInvitationCode)
			if _, err := e.Enroll(context.Background(), code); err != nil {
				t.Fatal(err)
			}
			return fakeTTY{strings.NewReader("\n"), &bytes.Buffer{}}, nil
		}
		_, err := f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
		if err == nil || !strings.Contains(err.Error(), "already enrolled with the Hub") {
			t.Fatalf("empty answer, enrolled meanwhile: %v", err)
		}
		if calls := f.runCalls(); len(calls) != 0 {
			t.Errorf("the service was changed: %v", calls)
		}
	})
}

// An invitation key left in the config file of an enrolled Worker does not
// skip the guard against another Hub.
func TestWorkerCodeInputAnotherHubWithAKeyInTheConfig(t *testing.T) {
	f, _, tty := codeFixture(t)
	tty.noTTY, tty.typed = false, testInvitationCode+"\n"
	if _, err := f.runIn(readFailer{t}, "--server", testCodeHub, "--share-existing", "later"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.stateDir(), workerConfigName)
	cfg, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set(config.KeyInviteKey, "/nonexistent/invite.key")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	calls := len(f.runCalls())
	_, err = f.runIn(readFailer{t}, "--server", "https://other-hub.example", "--share-existing", "all")
	if err == nil || !strings.Contains(err.Error(), "already enrolled with the Hub") {
		t.Fatalf("another Hub with a key in the config: %v", err)
	}
	if len(f.runCalls()) != calls {
		t.Errorf("the service was changed: %v", f.runCalls())
	}
}
