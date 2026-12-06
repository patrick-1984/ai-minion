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
func (c *upCode) confirmNewKey(ctx context.Context, st *upState, server string) error {
	hubURL, err := st.enrolledHubURL()
	if err != nil {
		return err
	}
	if hubURL == "" {
		return agent.ErrUnknownEnrollmentHub
	}
	if !sameHubURL(hubURL, server) {
		return fmt.Errorf("this Worker is enrolled with the Hub at %s, and its settings name the Hub at %s; --%s renews the key "+
			"at the Hub the Worker is enrolled with, so nothing was changed", safeURL(hubURL), safeURL(server), newKeyFlag)
	}
	tty, err := c.deps.openTTY()
	if err != nil {
		return errNewKeyNoTerminal
	}
	defer func() { _ = tty.Close() }()
	if _, err := fmt.Fprintf(tty, "This Worker is enrolled with the Hub at %s. A new key ends this enrollment: the old key is "+
		"retired at the Hub, and the Worker enrolls again with an invitation code or a registration. Continue? [y/N] ", safeURL(hubURL)); err != nil {
		return fmt.Errorf("ask before the new key: %w", err)
	}
	line, err := readTTYAnswer(ctx, tty, errNewKeyDeclined)
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errNewKeyDeclined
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
func renewWorkerKey(ctx context.Context, s agent.Settings, d workerCodeDeps, code *identity.PairingCode, out io.Writer) error {
	// The Hub fingerprint that the enrollment checks: a malformed one stops
	// here, before the old key is retired.
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return err
	}
	if _, err := agent.ParseHubExpectation(hub.Fingerprint); err != nil {
		return err
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		return fmt.Errorf("create the state directory %s: %w", s.StateDir, err)
	}
	st, err := store.OpenContext(ctx, s.StateDir)
	if err != nil {
		return fmt.Errorf("open the Worker state in %s: %w", s.StateDir, err)
	}
	defer func() { _ = st.Close() }()
	enr := agent.NewEnrollments(st, s.StateDir)
	cur, enrolled, err := enr.Load(ctx)
	if err != nil {
		return fmt.Errorf("read the enrollment: %w", err)
	}
	if enrolled && !sameHubURL(cur.HubURL, hub.Server) {
		// The settings changed since the question: the old key is retired at
		// the Hub of the enrollment, the new one would enroll elsewhere.
		return fmt.Errorf("this Worker is enrolled with the Hub at %s, and its settings name the Hub at %s; --%s renews the key "+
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
			return err
		}
		rec, registering, err := enr.LoadRegisterResume(ctx)
		if err != nil {
			return err
		}
		enrolling = enrolling && code != nil && er.PairingID == code.PairingID() && sameHubEndpoint(er.HubURL, hub.Server)
		registering = registering && sameHubEndpoint(rec.HubURL, hub.Server)
		byCode := registering && rec.Basis == store.RegisterBasisCode
		if code == nil && registering && !byCode || code != nil && (enrolling || byCode) {
			_, _ = fmt.Fprintln(out, "Kept the Worker key: its enrollment with the Hub is under way with that key.")
			return nil
		}
	}
	if _, keyErr := enr.LoadKey(); enrolled && errors.Is(keyErr, agent.ErrNoWorkerKey) {
		// Without the old key, the Hub cannot be asked to retire it.
		return errors.New("the key of this enrolled Worker is missing on this machine, so it cannot be retired at the Hub; " +
			"nothing was changed. Remove this Worker on the Hub's Workers page, then run minion worker reset and enroll it again")
	}
	if _, err := agent.RenewWorkerIdentity(ctx, enr); err != nil {
		return fmt.Errorf("new Worker key: %w; no service was installed or changed", err)
	}
	if !enrolled {
		_, _ = fmt.Fprintln(out, "Created a new Worker key.")
		return nil
	}
	_, _ = fmt.Fprintln(out, "Created a new Worker key and ended the old enrollment.")
	dialer := d.hubDialer
	if dialer == nil {
		dialer = agent.NewHubDialer()
	}
	retireOldIdentity(ctx, agent.RetirerConfig{Store: enr.RetiredStore(), Dialer: dialer, Name: s.Name, Logger: s.Logger},
		d.retireWait, out, ".")
	return nil
}

// retireOldIdentity makes the first attempt to retire the replaced identities
// of cfg.Store at their Hubs and waits for it at most wait (zero means
// defaultRetireWait). It says the outcome on out; after ends the line about a
// Hub that could not be reached yet. The pending record stays on disk until
// the Hub answered, and the Worker service finishes the job whenever it runs;
// the returned retirer, not nil while a revocation is pending, can retry
// meanwhile.
func retireOldIdentity(ctx context.Context, cfg agent.RetirerConfig, wait time.Duration, out io.Writer, after string) *agent.Retirer {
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
		_, _ = fmt.Fprintln(out, "The old identity was revoked at the Hub.")
		return nil
	}
	_, _ = fmt.Fprintln(out, "The Hub could not revoke the old identity yet. It is kept until the Hub confirms: the Worker service retries\n"+
		"whenever it runs (`minion worker run`)"+after)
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
