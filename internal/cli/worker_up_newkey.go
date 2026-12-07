package cli

// The key renewal of "minion worker up --new-key" (epic E6, items C15 and
// A21; flow 4.6 of the plan).
//
// --new-key gives the Worker a new key and enrolls it again, at the Hub it is
// enrolled with, with an invitation code or a registration. For an enrolled
// Worker the command asks first, on the controlling terminal, once the Hub
// address and the pause were checked and before the code is read; without a
// terminal it stops and changes nothing. A Worker that is not enrolled is not
// asked: nothing is lost, and its key may be one the Hub removed, which only
// a new key can leave.
//
// The renewal runs once every input is known, right before the enrollment:
// agent.RenewWorkerIdentity keeps the old key and the old pin as a pending
// revocation, ends the enrollment (a running Worker service drops its
// connection) and saves the new key. Then the old key is retired at the Hub
// that the enrollment recorded (agent.Retirer), the first attempt bounded
// here; a Hub that cannot be reached is retried by the Worker service
// whenever it runs, until the Hub answered. The invitation code or the
// registration then enrolls the new key. When root sets up the Worker of
// another user, the renewal runs as that user in "worker pre-start-owner",
// where the enrollment runs.
//
// --new-key does not go with an invitation key or the replacement flags: they
// set up a Worker, they do not renew its key.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

const (
	// newKeyFlag is the flag of the key renewal.
	newKeyFlag = "new-key"
	// defaultRetireWait bounds the first attempt to retire the old key.
	defaultRetireWait = 10 * time.Second
)

// newKeyHelp is the part of the help of "worker up" about --new-key.
const newKeyHelp = `

--new-key gives this Worker a new key. For an enrolled Worker it asks first
on the terminal; it then ends the enrollment (a running Worker service drops
its connection) and retires the old key at the Hub the Worker is enrolled
with. A Hub that cannot be reached is asked again by the Worker service
whenever it runs, until it answers. The Worker then enrolls again at that Hub
with an invitation code or a registration, as above. To move a Worker to
another Hub, use --replace.`

// errNewKeyNoTerminal stops --new-key on an enrolled Worker when there is no
// terminal to ask on.
var errNewKeyNoTerminal = fmt.Errorf("--%s replaces the key of this enrolled Worker and asks first, but there is no terminal "+
	"to ask on; nothing was changed. Run the command in a terminal", newKeyFlag)

// errNewKeyDeclined is the answer No (or no answer) to the question of
// --new-key.
var errNewKeyDeclined = errors.New("aborted: nothing was changed")

// addNewKeyFlag adds --new-key to "worker up".
func addNewKeyFlag(cmd *cobra.Command) {
	cmd.Flags().Bool(newKeyFlag, false, "Give this Worker a new key: retire the old key at its Hub and enroll again with an "+
		"invitation code or a registration (asks first when the Worker is enrolled)")
}

// refuseNewKeyWith refuses --new-key together with the replacement flags or an
// invitation key given by flag or environment, before anything else happens.
func refuseNewKeyWith(cmd *cobra.Command, reg *config.Registry, lookupEnv func(string) (string, bool)) error {
	for _, n := range []string{"replace", "keep", "interactive-replace"} {
		if f := cmd.Flags().Lookup(n); f != nil && f.Changed {
			return fmt.Errorf("--%s and --%s were both given; --%s renews the key of this Worker at the Hub it is enrolled with, "+
				"--%s sets up a Worker for a Hub", newKeyFlag, n, newKeyFlag, n)
		}
	}
	res := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	if given, _, err := config.InviteKeyGiven(res); err != nil {
		return err
	} else if given {
		return fmt.Errorf("an invitation key (--invite-key or MINION_INVITE_KEY_FILE) and --%s were both given; "+
			"--%s enrolls the new key with an invitation code or a registration", newKeyFlag, newKeyFlag)
	}
	return nil
}

// renews reports whether this run gives the Worker a new key before it
// enrolls it with the code or the registration that was decided.
func (c *upCode) renews() bool { return c != nil && c.newKey && (c.have || c.registering) }

// confirmNewKey asks on the controlling terminal before --new-key replaces the
// key of the enrolled Worker in st. An enrollment that did not record its Hub
// is refused first: its old key could not be retired there
// (agent.ErrUnknownEnrollmentHub); so is a Hub address (server) that is not
// the one the enrollment recorded, where the old key is retired.
func (c *upCode) confirmNewKey(ctx context.Context, st *upState, server string) (*agent.ConfirmedIdentity, error) {
	hubURL, err := st.enrolledHubURL()
	if err != nil {
		return nil, err
	}
	if hubURL == "" {
		return nil, agent.ErrUnknownEnrollmentHub
	}
	if !sameHubURL(hubURL, server) {
		return nil, fmt.Errorf("this Worker is enrolled with the Hub at %s, and its settings name the Hub at %s; --%s renews the key "+
			"at the Hub the Worker is enrolled with, so nothing was changed", safeURL(hubURL), safeURL(server), newKeyFlag)
	}
	// What the question is about: the renewal replaces only this identity.
	// When root works for another user (st.root), the target's database and
	// key are not read here as root: the renewal runs as that user, in the
	// owner helper, which does not compare.
	var confirmed *agent.ConfirmedIdentity
	if st.root == nil {
		if confirmed, err = confirmedIdentity(ctx, st.dir); err != nil {
			return nil, err
		}
	}
	tty, err := c.deps.openTTY()
	if err != nil {
		return nil, errNewKeyNoTerminal
	}
	defer func() { _ = tty.Close() }()
	if _, err := fmt.Fprintf(tty, "This Worker is enrolled with the Hub at %s. A new key ends this enrollment: the old key is "+
		"retired at the Hub, and the Worker enrolls again with an invitation code or a registration. Continue? [y/N] ", safeURL(hubURL)); err != nil {
		return nil, fmt.Errorf("ask before the new key: %w", err)
	}
	line, err := readTTYAnswer(ctx, tty, errNewKeyDeclined)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return confirmed, nil
	}
	return nil, errNewKeyDeclined
}

// confirmedIdentity reads the identity of the enrolled Worker in dir that the
// question of --new-key is about.
func confirmedIdentity(ctx context.Context, dir string) (*agent.ConfirmedIdentity, error) {
	st, err := store.OpenReadOnlyContext(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("open the Worker state in %s: %w", dir, err)
	}
	defer func() { _ = st.Close() }()
	c, err := agent.ConfirmIdentity(ctx, agent.NewEnrollments(st, dir))
	if err != nil {
		return nil, fmt.Errorf("read the enrollment: %w", err)
	}
	return &c, nil
}

// confirmedDeps returns d with the identity confirmed at the question of
// --new-key in this process (renewWorkerKey replaces only that one).
func (c *upCode) confirmedDeps(d workerCodeDeps) workerCodeDeps {
	if c != nil {
		d.confirmed = c.renewConfirmed
	}
	return d
}

// newKeyBound checks, right before the renewal, that the Worker in st is the
// one --new-key was checked for (prepare): the same state directory, and not
// enrolled meanwhile when it was not enrolled (and so not asked) then.
func (c *upCode) newKeyBound(ctx context.Context, st *upState) error {
	if st.dir != c.renewDir {
		return fmt.Errorf("--%s was checked for the Worker in %s, not for the one in %s; nothing was changed. Run the command again",
			newKeyFlag, c.renewDir, st.dir)
	}
	enrolled, err := st.enrolled(ctx)
	if err != nil {
		return err
	}
	if enrolled && !c.renewEnrolled {
		return fmt.Errorf("this Worker was enrolled with a Hub while the command ran, so --%s did not replace its key; nothing "+
			"was changed. Run the command again to be asked", newKeyFlag)
	}
	return nil
}

// renewWorkerKey gives the Worker of s a new key (agent.RenewWorkerIdentity)
// and makes the first attempt to retire the old key at the Hub of its
// enrollment. It runs right before the enrollment with the code or the
// registration; an error stops the command with nothing installed or
// changed. code is the invitation code that enrolls the new key; nil means a
// registration.
//
// For an enrolled Worker it first checks the Hub (agent.ProbeAdmission): the
// Hub at the enrolled address still has the enrolled root and accepts the
// code or the registration, so that the old key is never retired for an
// enrollment that cannot follow. The returned settings bind the enrollment
// of the new key to that root and its certificate memory. stop ends the
// retries of the retirement that this command keeps running meanwhile (the
// Worker service takes over); the caller calls it when the enrollment is
// done. after wraps an error of the enrollment that follows: it says that the
// key was replaced, when it was.
func renewWorkerKey(ctx context.Context, s agent.Settings, d workerCodeDeps, code *identity.PairingCode, out io.Writer) (
	_ agent.Settings, stop func(), after func(error) error, _ error) {
	nothing, same := func() {}, func(err error) error { return err }
	// The Hub fingerprint that the enrollment checks: a malformed one stops
	// here, before the old key is retired.
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return s, nothing, same, err
	}
	expect, err := agent.ParseHubExpectation(hub.Fingerprint)
	if err != nil {
		return s, nothing, same, err
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		return s, nothing, same, fmt.Errorf("create the state directory %s: %w", s.StateDir, err)
	}
	st, err := store.OpenContext(ctx, s.StateDir)
	if err != nil {
		return s, nothing, same, fmt.Errorf("open the Worker state in %s: %w", s.StateDir, err)
	}
	defer func() { _ = st.Close() }()
	enr := agent.NewEnrollments(st, s.StateDir)
	cur, enrolled, err := enr.Load(ctx)
	if err != nil {
		return s, nothing, same, fmt.Errorf("read the enrollment: %w", err)
	}
	if enrolled && !sameHubURL(cur.HubURL, hub.Server) {
		// The settings changed since the question: the old key is retired at
		// the Hub of the enrollment, the new one would enroll elsewhere.
		return s, nothing, same, fmt.Errorf("this Worker is enrolled with the Hub at %s, and its settings name the Hub at %s; --%s renews the key "+
			"at the Hub the Worker is enrolled with, so nothing was changed", safeURL(cur.HubURL), safeURL(hub.Server), newKeyFlag)
	}
	if !enrolled {
		// An enrollment of the current key that is under way at the same
		// Hub, with the same invitation code or by a registration as now
		// (the Hub admitted the key and its reply was lost, or the request
		// waits), keeps that key: running the same command again finishes
		// it. Another code, the other path or another Hub does not.
		er, enrolling, err := enr.LoadEnrollResume(ctx)
		if err != nil {
			return s, nothing, same, err
		}
		rec, registered, err := enr.LoadRegisterResume(ctx)
		if err != nil {
			return s, nothing, same, err
		}
		enrolling = enrolling && code != nil && er.PairingID == code.PairingID() && sameHubEndpoint(er.HubURL, hub.Server)
		registering := registered && code == nil && sameHubEndpoint(rec.HubURL, hub.Server)
		if registering || enrolling {
			_, _ = fmt.Fprintln(out, "Kept the Worker key: its enrollment with the Hub is under way with that key.")
			// An old key whose retirement is still pending (an earlier run
			// could not reach its Hub) is retried while this command runs.
			stop := startRetirement(ctx, s, d, enr, out)
			return s, stop, same, nil
		}
		if registered {
			// A registration request of this key may still be approved at
			// its Hub, which would then admit the key: it is not replaced
			// while the registration runs.
			return s, nothing, same, fmt.Errorf("a registration of the current Worker key is under way with the Hub at %s, so --%s did not "+
				"replace that key. Finish the registration or let it end, then run the command again. Nothing was changed",
				safeURL(rec.HubURL), newKeyFlag)
		}
	}
	if enrolled {
		if _, keyErr := enr.LoadKey(); errors.Is(keyErr, agent.ErrNoWorkerKey) {
			// Without the old key, the Hub cannot be asked to retire it.
			return s, nothing, same, errors.New("the key of this enrolled Worker is missing on this machine, so it cannot be retired at the Hub; " +
				"nothing was changed. Remove this Worker on the Hub's Workers page, then run minion worker reset and enroll it again")
		}
		root, err := identity.FingerprintOf(cur.Pin.Pub)
		if err != nil {
			return s, nothing, same, err
		}
		if !expect.IsZero() && !expect.Matches(cur.Pin.Pub) {
			return s, nothing, same, fmt.Errorf("the Hub fingerprint in the settings (hub_fingerprint) is not the Hub key this Worker is enrolled "+
				"with (%s); --%s renews the key at that Hub, so nothing was changed. Set hub_fingerprint to that key or remove it", root, newKeyFlag)
		}
		probe := d.probe
		if probe == nil {
			probe = agent.ProbeAdmission
		}
		incumbent := transport.Ratchet{Root: cur.Pin.Pub, MaxSerial: cur.Ratchet.MaxSerial, CertSHA256: cur.Ratchet.CertSHA256}
		if err := probe(ctx, hub.Server, cur.Pin.Pub, incumbent, code); err != nil {
			return s, nothing, same, fmt.Errorf("checked the Hub before the new key: %w; nothing was changed", err)
		}
		// The new key enrolls only with the Hub key the old one was retired at.
		pinned := *s.Resolver
		pinned.Flags = overlayFlags{base: s.Resolver.Flags, over: map[string]string{config.KeyHubFingerprint: string(root)}}
		s.Resolver = &pinned
		// ... and only with a certificate that the retirement of the old
		// key would accept.
		s.RenewedRatchet = incumbent
		after = afterNewKey(string(root))
	}
	if _, err := agent.RenewConfirmedIdentity(ctx, enr, d.confirmed); err != nil {
		return s, nothing, same, fmt.Errorf("new Worker key: %w; no service was installed or changed", err)
	}
	if enrolled {
		_, _ = fmt.Fprintln(out, "Created a new Worker key and ended the old enrollment.")
	} else {
		_, _ = fmt.Fprintln(out, "Created a new Worker key.")
		after = afterNewKey("")
	}
	return s, startRetirement(ctx, s, d, enr, out), after, nil
}

// startRetirement makes the first attempt to retire the pending revocations
// of enr and, while one stays pending, keeps retrying it until the returned
// stop is called (the Worker service takes over).
func startRetirement(ctx context.Context, s agent.Settings, d workerCodeDeps, enr *agent.Enrollments, out io.Writer) func() {
	nothing := func() {}
	if pending, err := enr.RetiredStore().List(); err == nil && len(pending) == 0 {
		return nothing
	}
	dialer := d.hubDialer
	if dialer == nil {
		dialer = agent.NewHubDialer()
	}
	ret := retireOldIdentity(ctx, agent.RetirerConfig{Store: enr.RetiredStore(), Dialer: dialer, Name: s.Name, Logger: s.Logger},
		d.retireWait, out)
	if ret == nil {
		return nothing
	}
	// Retried while this command runs (a registration can wait long).
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ret.Run(rctx)
	}()
	return func() { cancel(); <-done }
}

// afterNewKey returns what wraps an error of the enrollment that follows a key
// renewal: it says that the renewal already happened and how to enroll the
// new key. root is the fingerprint of the Hub key the old enrollment had (""
// for a Worker that was not enrolled): the retry names it, so that the new
// key enrolls only with that Hub.
func afterNewKey(root string) func(error) error {
	return func(err error) error {
		if err == nil {
			return nil
		}
		if root == "" {
			return fmt.Errorf("%w. The Worker already has its new key (see above): run the command again with an invitation code "+
				"or --register to enroll the new key", err)
		}
		return fmt.Errorf("%w. The Worker already has its new key and its old enrollment ended (see above): run the command again "+
			"with an invitation code or --register, and with --hub-fingerprint %s, to enroll the new key with the same Hub", err, root)
	}
}

// retireOldIdentity makes the first attempt to retire the replaced identities
// of cfg.Store at their Hubs and waits for it at most wait (zero means
// defaultRetireWait). It says the outcome on out. The pending record stays on
// disk until the Hub answered, and the Worker service finishes the job
// whenever it runs; the returned retirer, not nil while a revocation is
// pending, can retry meanwhile.
func retireOldIdentity(ctx context.Context, cfg agent.RetirerConfig, wait time.Duration, out io.Writer) *agent.Retirer {
	cfg.Done = func(_ agent.RetiredIdentity, result string) {
		if result == "not_enrolled" {
			_, _ = fmt.Fprintln(out, "The Hub does not know the old key, so there was nothing to revoke there.")
			return
		}
		_, _ = fmt.Fprintln(out, "The old key was revoked at the Hub.")
	}
	ret, err := agent.NewRetirer(cfg)
	if err != nil {
		_, _ = fmt.Fprintf(out, "Could not start revoking the old identity: %v\n", err)
		return nil
	}
	if wait <= 0 {
		wait = defaultRetireWait
	}
	first, cancelFirst := context.WithTimeout(ctx, wait)
	remaining, _ := ret.RunOnce(first)
	cancelFirst()
	if remaining == 0 {
		return nil
	}
	_, _ = fmt.Fprintln(out, "The Hub could not revoke the old key yet. It is kept until the Hub confirms: this command keeps trying while "+
		"it runs, and the Worker service retries whenever it runs (`minion worker run`).")
	return ret
}

// sameHubEndpoint reports whether two Hub addresses name the same endpoint,
// as the enrollment compares them (https and wss are one endpoint).
func sameHubEndpoint(a, b string) bool {
	ua, errA := transport.ConnectURL(a)
	ub, errB := transport.ConnectURL(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return ua == ub
}
