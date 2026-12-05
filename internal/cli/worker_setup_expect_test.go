package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Without hub_fingerprint the wizard asks for it after the address was typed
// and before the address is checked, saves it with the address and pairs with
// the expectation.
func TestWorkerSetupAsksForTheHubFingerprintBeforeTheCheck(t *testing.T) {
	fp := fakeHubFingerprint(t)
	for name, answer := range map[string]string{"words": fp.Words(), "skip": "skip"} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, true, "build")
			delete(r.env, "MINION_HUB_FINGERPRINT")
			k := newKeys(t)
			k.typeLines("1", "https://hub.example:8443", "", "nonsense", answer)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := r.run(ctx, k.r); err != nil {
				t.Fatalf("worker setup: %v\n%s", err, r.stdout)
			}
			out := r.stdout.String()
			ask, check := strings.Index(out, "NEW HUB - ENTER ITS FINGERPRINT"), strings.Index(out, "Checking https://hub.example:8443")
			if ask < 0 || check < 0 || ask > check {
				t.Fatalf("the fingerprint must be asked before the check:\n%s", out)
			}
			if !strings.Contains(out, "That is not a fingerprint") {
				t.Errorf("an invalid answer was not explained:\n%s", out)
			}
			e, ok := r.enrollment()
			if !ok {
				t.Fatal("not paired")
			}
			saved := r.file()[config.KeyHubFingerprint]
			if name == "skip" {
				if saved != "" || e.Check() != store.HubCheckNone {
					t.Fatalf("skip: saved %q, check %q", saved, e.Check())
				}
				return
			}
			if saved != fp.Words() || e.Check() != store.HubCheckFingerprint {
				t.Fatalf("saved %q, check %q", saved, e.Check())
			}
			if !r.pair.calls[0].ExpectHub.MatchesFingerprint(fp) {
				t.Fatal("the pairing did not get the expectation")
			}
		})
	}
}

// Round 2: the owner's command `worker up --foreground --share-existing all
// --server <url>` skips the wizard. On a terminal Enter at the invitation
// code registers the Worker by a sign-in, which checks the Hub by verified
// TLS or the fingerprint given: nothing asks for the Hub fingerprint, and the
// Worker starts with the fingerprint given, if any. Without a terminal
// nothing is asked and nothing starts: the invitation code has no terminal
// to be typed on.
func TestWorkerUpWithShareAndServerRegistersWithoutTheFingerprintQuestion(t *testing.T) {
	fp := fakeHubFingerprint(t)
	for name, tc := range map[string]struct {
		tty    bool
		args   []string
		envFP  string
		expect string
		starts bool
	}{
		"terminal":        {tty: true, starts: true},
		"empty flag":      {tty: true, args: []string{"--hub-fingerprint="}, starts: true},
		"blank env":       {tty: true, envFP: " \t ", starts: true},
		"no terminal":     {},
		"fingerprint set": {tty: true, args: []string{"--hub-fingerprint", fp.Words()}, envFP: "ignored", expect: fp.Words(), starts: true},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"MINION_STATE_DIR": t.TempDir(), "MINION_HUB_FINGERPRINT": tc.envFP}
			deps, p, rig := foregroundGate(t, tc.tty, env)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			out := &syncBuf{}
			done := make(chan error, 1)
			args := append([]string{"--foreground", "--share-existing", "all", "--server", "https://hub.example:8443"}, tc.args...)
			go func() { done <- runUpOut(deps, ctx, strings.NewReader(""), out, args...) }()
			select {
			case <-p.ready:
				if !tc.starts {
					t.Fatal("the Worker started without a terminal for the invitation code")
				}
				cancel()
				if err := <-done; err != nil {
					t.Errorf("worker up: %v", err)
				}
				hub, err := config.ResolveWorkerHub(p.seen().Resolver)
				if err != nil || hub.Fingerprint != tc.expect {
					t.Errorf("startup fingerprint = %q, %v; want %q", hub.Fingerprint, err, tc.expect)
				}
			case err := <-done:
				if tc.starts {
					t.Fatalf("worker up ended before the Worker started: %v\n%s", err, out)
				}
				if err == nil {
					t.Fatal("worker up without a terminal for the invitation code must be an error")
				}
			case <-time.After(30 * time.Second):
				t.Fatal("worker up did not start")
			}
			got := out.String()
			if strings.Contains(got, "NEW HUB - ENTER ITS FINGERPRINT") {
				t.Fatalf("the Hub fingerprint was asked:\n%s", got)
			}
			if saved := rig.file()[config.KeyHubFingerprint]; saved != "" {
				t.Fatalf("saved hub_fingerprint %q", saved)
			}
		})
	}
}

// Under sudo, Enter at the invitation code registers the Worker by a sign-in
// as well: nothing asks for the Hub fingerprint, and the empty flag leaves
// the Worker without one.
func TestWorkerUpUnderSudoRegistersWithoutTheFingerprintQuestion(t *testing.T) {
	f := newUpFixture(t, true)
	f.deps.setup = newSetupRig(t, true).deps
	f.deps.codes.tty = (&codeTTY{typed: "\n"}).open // Enter: register by a sign-in
	f.deps.codes.registration, f.deps.codes.browser = approvedRegistration(t).make, func(string) bool { return false }
	f.env["MINION_HUB_FINGERPRINT"] = " \t "
	effective := "not captured"
	f.hook("capture", func(s agent.Settings) error {
		hub, err := config.ResolveWorkerHub(s.Resolver)
		effective = hub.Fingerprint
		return err
	})
	out, err := runUp(f.deps, context.Background(), strings.NewReader(""),
		"--as-user", "ann", "--share-existing", "all", "--server", "https://hub.example:8443", "--hub-fingerprint=")
	if err != nil || strings.Contains(out, "NEW HUB - ENTER ITS FINGERPRINT") || !strings.Contains(out, "Registered as") {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	if effective != "" {
		t.Errorf("pre-start fingerprint = %q", effective)
	}
	if got := readWorkerUpConfig(t, filepath.Join(f.stateDir(), workerConfigName))[config.KeyHubFingerprint]; got != "" {
		t.Errorf("service fingerprint = %q", got)
	}
}

func TestWorkerUpUnderSudoUsesTheExistingEnrollment(t *testing.T) {
	f := newUpFixture(t, true)
	f.deps.setup = newSetupRig(t, true).deps
	ctx := context.Background()
	st, err := store.OpenContext(ctx, f.stateDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	hub, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEnrollment(ctx, store.Enrollment{HubPub: hub.Public()}); err != nil {
		t.Fatal(err)
	}
	// Leave the database open so the latest enrollment can be in its WAL.
	out, err := runUp(f.deps, ctx, readFailer{t}, "--as-user", "ann", "--share-existing", "all", "--server", "https://hub.example:8443")
	if err != nil || len(f.runCalls()) == 0 || strings.Contains(out, "NEW HUB - ENTER ITS FINGERPRINT") {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
}

// Round 2: the wizard opens the Worker state for writing (which migrates it)
// only when it saves; cancelled at the fingerprint question it never did.
func TestWorkerSetupCancelAtTheFingerprintOpensNoWritableStore(t *testing.T) {
	r := newSetupRig(t, true, "build")
	delete(r.env, "MINION_HUB_FINGERPRINT")
	st, err := store.OpenContext(context.Background(), r.state)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	opened := false
	r.deps.openStore = func(ctx context.Context, dir string) (setupStore, error) {
		opened = true
		return store.OpenContext(ctx, dir)
	}
	err = r.run(context.Background(), strings.NewReader("1\nhttps://hub.example:8443\n"))
	if err == nil {
		t.Fatalf("a cancelled wizard succeeded:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout.String(), "NEW HUB - ENTER ITS FINGERPRINT") {
		t.Fatalf("the fingerprint was not asked:\n%s", r.stdout)
	}
	if opened {
		t.Fatal("the wizard opened the state for writing before it saved anything")
	}
}
