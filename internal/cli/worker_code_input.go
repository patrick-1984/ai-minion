package cli

// The invitation code of "minion worker up" (epic E1, items C3 and A13).
//
// The Hub's "Add worker" page shows a code MN-XXXX-XXXX (MN-XXXX-XXXX-XXXX
// for a code for several machines) and the one line to paste,
// `minion worker up --server <url> --code <code>`. The code reaches this
// command in one of four ways:
//
//   - --code <code>: the code itself, as the Hub page puts it into the line.
//     It is then in the shell history and the argument list of this machine;
//   - typed at the prompt on the controlling terminal (/dev/tty, CONIN$ on
//     Windows; the terminal --replace asks on), so the prompt also appears
//     when standard input is a pipe, as in `curl ... | sh`;
//   - --code -: the first line of standard input, for a program that hands
//     the code over (the Android app, for example);
//   - MINION_CODE_FILE: the path of a private file that the operator
//     provides. It must be a private file of the user that runs the command
//     (identity.OpenPrivate), it is read once and it is left where it is:
//     whoever put it there removes it.
//
// The code is never taken from an environment variable (MINION_CODE is
// refused) and never read from the config file. It stays in the memory of
// this process: it is handed to the enrollment (agent.CodeEnroller), which
// sends only its public pairing id, and it is never printed, logged, saved
// or put into an error. When root sets up the Worker of another user, the
// enrollment runs as that user in the helper "worker pre-start-owner", which
// receives the code on its standard input.
//
// A code is needed when the command has a Hub address, the Worker is not
// enrolled (or is being replaced: --replace, --keep and --interactive-replace
// work with a code; or gets a new key with --new-key, worker_up_newkey.go),
// and no invitation key is given. Then the code is read before the first-run
// wizard, before any hook, save or service change: without a terminal, and
// without --code or MINION_CODE_FILE, the command stops, names them and
// changes nothing; nothing is concluded from missing input. On the terminal,
// an empty answer registers the Worker by a sign-in instead, and --register
// asks for that without a terminal (worker_register.go); without a terminal,
// a code or --register the command stops and names all of them.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

const (
	// codeFlag is the flag of the code: the code itself, or "-" for the
	// first line of standard input.
	codeFlag = "code"
	// codeFileEnv names the private file that holds an invitation code.
	codeFileEnv = config.EnvPrefix + "CODE_FILE"
	// codeEnv is refused: an invitation code is never the value of a variable.
	codeEnv = config.EnvPrefix + "CODE"
	// maxCodeInput bounds what is read for a code from standard input or a
	// file: a code has at most 17 characters (MN-XXXX-XXXX-XXXX).
	maxCodeInput = 256
	// registerPrompt is the question on the controlling terminal.
	registerPrompt = "Invitation code (press Enter to sign in instead): "
)

// errNoCodeInput stops a Worker that needs a code when there is no terminal to
// type it on and no other source was given.
var errNoCodeInput = fmt.Errorf("this Worker is not enrolled with the Hub yet and there is no terminal to type the invitation code on, "+
	"so nothing was started. Give the code with --%s <code>, with --%s - (the first line of standard input) or with %s "+
	"(the path of a private file that holds it)", codeFlag, codeFlag, codeFileEnv)

// errNoCodeOrRegister is errNoCodeInput with the self-registration.
var errNoCodeOrRegister = fmt.Errorf("%w, or register it by a sign-in with --%s", errNoCodeInput, registerFlag)

// workerCodeDeps are the seams of the invitation code of "worker up" and of
// its self-registration (worker_register.go).
type workerCodeDeps struct {
	// tty opens the controlling terminal; nil opens the real one.
	tty func() (io.ReadWriteCloser, error)
	// readFile reads the file MINION_CODE_FILE names; nil reads it with the
	// private-file check (readPrivateCodeFile).
	readFile func(path string) ([]byte, error)
	// dialer is the transport of the enrollment; nil means the production
	// dialer (agent.NewCodeDialer).
	dialer agent.CodeDialer
	// registration, browser, choose, poll, firstAnswer and signInWait are
	// the seams of the self-registration (worker_register.go).
	registration newRegistration
	browser      func(address string) bool
	choose       func(ctx context.Context, providerID string) error
	poll         time.Duration
	firstAnswer  time.Duration
	// hubDialer is the connect transport that retires the old key of
	// --new-key at its Hub, and retireWait bounds the first attempt
	// (worker_up_newkey.go); nil and zero mean agent.NewHubDialer() and
	// defaultRetireWait.
	hubDialer  agent.Dialer
	retireWait time.Duration
	// probe checks the Hub before --new-key retires the old key; nil means
	// agent.ProbeAdmission.
	probe      func(ctx context.Context, hubURL string, root ed25519.PublicKey, incumbent transport.Ratchet, code *identity.PairingCode) error
	signInWait time.Duration
	// confirmed is the identity the person agreed to replace at the question
	// of --new-key in this process; the renewal replaces only that one. Nil
	// checks nothing (the owner helper, another process).
	confirmed *agent.ConfirmedIdentity
}

func (d workerCodeDeps) openTTY() (io.ReadWriteCloser, error) {
	if d.tty != nil {
		return d.tty()
	}
	return openReplaceTerminal()
}

func (d workerCodeDeps) readCodeFile(path string) ([]byte, error) {
	if d.readFile != nil {
		return d.readFile(path)
	}
	return readPrivateCodeFile(path)
}

// addCodeFlag adds --code, --register and --no-browser to "worker up".
func addCodeFlag(cmd *cobra.Command) {
	cmd.Flags().String(codeFlag, "", fmt.Sprintf("The invitation code from the Hub's Add worker page (MN-XXXX-XXXX, or MN-XXXX-XXXX-XXXX "+
		"for several machines), or - to read it from the first line of standard input. Without a terminal, give it so or with %s "+
		"(the path of a private file that holds it); on a terminal worker up asks for it", codeFileEnv))
	cmd.Flags().Bool(registerFlag, false, "Register this Worker by a sign-in instead of an invitation code, also without a terminal; "+
		"minion worker status then shows the sign-in address and code, and later the account and the confirmation code")
	cmd.Flags().Bool(noBrowserFlag, false, "Do not open the sign-in address in a browser (it is printed in every case)")
}

// upCode is the invitation code of one run of "worker up": where it comes
// from and, once read, the code itself. One run reads it at most once.
type upCode struct {
	deps workerCodeDeps
	// stdin is --code -; arg is the code given as the value of --code; file
	// is the path MINION_CODE_FILE names.
	stdin bool
	arg   *identity.PairingCode
	file  string
	// code is the code once it was read (have).
	code identity.PairingCode
	have bool
	// registerFlag is --register; registering is the decision that this run
	// registers the Worker by a sign-in (--register, or Enter at the prompt);
	// asked says it was the prompt.
	registerFlag bool
	registering  bool
	asked        bool
	// noBrowser is --no-browser: the sign-in address is only printed.
	noBrowser bool
	// newKey is --new-key: the Worker gets a new key before the code or the
	// registration enrolls it (worker_up_newkey.go). renewDir and
	// renewEnrolled are the Worker it was checked for: its state directory,
	// and whether it was enrolled (and so asked); see newKeyBound.
	newKey        bool
	renewDir      string
	renewEnrolled bool
	// renewConfirmed is the identity the question was about (newKeyBound).
	renewConfirmed *agent.ConfirmedIdentity
	// after follows a registration that the running Worker took over; the
	// command runs it last (followUp).
	after func() error
}

// newUpCode checks the sources of the code that this run gives, before
// anything else happens: --code takes the code itself or "-", and a value
// that is not a code is refused without repeating it; MINION_CODE is
// refused, a MINION_CODE_FILE that holds the code itself is refused without
// repeating it, and two sources, or a code together with an invitation key,
// are an error that names both. Nothing is read here.
func newUpCode(cmd *cobra.Command, deps workerCodeDeps, reg *config.Registry, lookupEnv func(string) (string, bool)) (*upCode, error) {
	c := &upCode{deps: deps}
	if f := cmd.Flags().Lookup(codeFlag); f != nil && f.Changed {
		if v := strings.TrimSpace(f.Value.String()); v == "-" {
			c.stdin = true
		} else {
			code, err := identity.ParsePairingCode(v)
			if err != nil {
				// The value is never repeated: it may be a mistyped code.
				return nil, fmt.Errorf("--%s: that is not an invitation code (MN-XXXX-XXXX or MN-XXXX-XXXX-XXXX); copy it from the Hub's "+
					"Add worker page, or give - to read it from the first line of standard input", codeFlag)
			}
			c.arg = &code
		}
	}
	if v, ok := lookupEnv(codeEnv); ok && strings.TrimSpace(v) != "" {
		return nil, fmt.Errorf("%s is not accepted: an invitation code is never taken from an environment variable. "+
			"Put it in a private file and set %s to the path of that file, or use --%s -", codeEnv, codeFileEnv, codeFlag)
	}
	if v, ok := lookupEnv(codeFileEnv); ok && strings.TrimSpace(v) != "" {
		if _, err := os.Lstat(v); err != nil && looksLikeCode(v) {
			// The read error would name the "path", which is the code.
			return nil, fmt.Errorf("%s holds an invitation code, but it takes the path of a private file that holds one; "+
				"put the code in such a file and set %s to its path", codeFileEnv, codeFileEnv)
		}
		c.file = v
	}
	if (c.stdin || c.arg != nil) && c.file != "" {
		return nil, fmt.Errorf("--%s and %s both give an invitation code; give only one", codeFlag, codeFileEnv)
	}
	if f := cmd.Flags().Lookup(registerFlag); f != nil && f.Changed {
		c.registerFlag = f.Value.String() == "true"
	}
	if f := cmd.Flags().Lookup(noBrowserFlag); f != nil && f.Changed {
		c.noBrowser = f.Value.String() == "true"
	}
	if c.registerFlag && c.explicit() {
		return nil, fmt.Errorf("--%s and an invitation code (--%s or %s) were both given; give only one", registerFlag, codeFlag, codeFileEnv)
	}
	if f := cmd.Flags().Lookup(newKeyFlag); f != nil && f.Changed {
		c.newKey = f.Value.String() == "true"
	}
	if c.newKey {
		if err := refuseNewKeyWith(cmd, reg, lookupEnv); err != nil {
			return nil, err
		}
	}
	what := fmt.Sprintf("an invitation code (--%s or %s)", codeFlag, codeFileEnv)
	switch {
	case c.registerFlag:
		what = "--" + registerFlag
	case !c.explicit():
		return c, nil
	}
	res := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	if given, _, err := config.InviteKeyGiven(res); err != nil {
		return nil, err
	} else if given {
		return nil, fmt.Errorf("an invitation key (--invite-key or MINION_INVITE_KEY_FILE) and %s were both given; give only one", what)
	}
	return c, nil
}

// looksLikeCode reports whether s has the form of an invitation code, so that
// it is never repeated in a message.
func looksLikeCode(s string) bool {
	_, err := identity.ParsePairingCode(strings.TrimSpace(s))
	return err == nil
}

// explicit reports whether this run gives the code by --code or
// MINION_CODE_FILE.
func (c *upCode) explicit() bool { return c != nil && (c.stdin || c.arg != nil || c.file != "") }

// ready reports whether the code was read and is to be used.
func (c *upCode) ready() bool { return c != nil && c.have }

// registers reports whether this run registers the Worker by a sign-in.
func (c *upCode) registers() bool { return c != nil && c.registering }

// followUp runs what the command does last for a registration that the
// running Worker took over (worker_register.go): nothing without one.
func (c *upCode) followUp() error {
	if c == nil || c.after == nil {
		return nil
	}
	return c.after()
}

// value returns the code that was read, nil when there is none.
func (c *upCode) value() *identity.PairingCode {
	if !c.ready() {
		return nil
	}
	code := c.code
	return &code
}

// replaces reports whether the replacement flags of this run (--replace, --keep,
// --interactive-replace) go with an invitation code: the command names a Hub
// address by flag or environment, and gives no invitation key.
func (c *upCode) replaces(cmd *cobra.Command, reg *config.Registry, lookupEnv func(string) (string, bool)) (bool, error) {
	if c == nil {
		return false, nil
	}
	asked := false
	for _, n := range []string{"replace", "keep", "interactive-replace"} {
		if f := cmd.Flags().Lookup(n); f != nil && f.Changed {
			asked = true
		}
	}
	if !asked {
		return false, nil
	}
	res := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	hub, err := config.ResolveWorkerHub(res)
	if err != nil {
		return false, err
	}
	if hub.Server == "" {
		return false, nil
	}
	given, _, err := config.InviteKeyGiven(res)
	if err != nil || given {
		return false, err
	}
	return true, nil
}

// prepare decides whether this run enrolls with an invitation code and, when
// it does, reads the code. res resolves the settings of the Worker in st (its
// config file included). It runs before the first-run wizard and before
// anything is saved, dialed or installed, so that a missing code changes
// nothing. A code given by --code or MINION_CODE_FILE to a Worker that is
// already enrolled is not used; notes receives one line about it. With
// --new-key an enrolled Worker is asked first, and then enrolls again with a
// code or a registration (worker_up_newkey.go). Another Hub
// address, with a code or without one, does not move an enrolled Worker
// either: that stops before anything is saved or restarted.
func (c *upCode) prepare(ctx context.Context, cmd *cobra.Command, res *config.Resolver, st *upState, notes io.Writer) error {
	if c == nil {
		return nil
	}
	// The code was read, or the registration chosen, for another Worker (the
	// wizard chose to run it as root): --new-key checks this one again, and
	// asks when it is enrolled. Nothing is read again.
	recheck := c.newKey && (c.have || c.registering) && c.renewDir != st.dir
	if (c.have || c.registering) && !recheck {
		return nil
	}
	hub, err := config.ResolveWorkerHub(res)
	if err != nil {
		return err
	}
	if hub.Server == "" {
		if c.registerFlag {
			return fmt.Errorf("--%s was given, but no Hub address; add --server <url> with the address of the Hub", registerFlag)
		}
		if c.newKey {
			return fmt.Errorf("--%s was given, but no Hub address; add --server <url> with the address of the Hub", newKeyFlag)
		}
		if c.explicit() {
			return errors.New("an invitation code was given, but no Hub address; add --server <url> with the address of the Hub's Add worker page")
		}
		return nil
	}
	if given, _, err := config.InviteKeyGiven(res); err != nil {
		return err
	} else if given {
		if c.registerFlag {
			return fmt.Errorf("the config file holds an invitation key (invite_key) and --%s was given; give only one", registerFlag)
		}
		if c.newKey {
			return fmt.Errorf("the config file holds an invitation key (invite_key) and --%s was given; give only one", newKeyFlag)
		}
		if c.explicit() {
			return fmt.Errorf("the config file holds an invitation key (invite_key) and an invitation code (--%s or %s) was given; give only one", codeFlag, codeFileEnv)
		}
		// An enrolled Worker ignores the key: another Hub address stops
		// here as well.
		if enrolled, err := st.enrolled(ctx); err != nil || !enrolled {
			return err
		}
		return enrolledElsewhere(res, hub.Server, st.enrolledHubURL)
	}
	enrolled, err := st.enrolled(ctx)
	if err != nil {
		return err
	}
	if enrolled {
		// Another Hub address stops here, with a code or without one (the
		// code would be asked for only after the address was saved).
		if err := enrolledElsewhere(res, hub.Server, st.enrolledHubURL); err != nil {
			return err
		}
		// --new-key enrolls the Worker again: on to the question below.
		if !c.newKey {
			if !c.explicit() && !c.registerFlag {
				return nil
			}
			if notes != nil && c.registerFlag {
				_, _ = fmt.Fprintln(notes, "This Worker is already enrolled with a Hub, so it does not register. "+
					"To register it with another Hub, run the command again with --replace.")
			} else if notes != nil {
				_, _ = fmt.Fprintln(notes, "This Worker is already enrolled with a Hub, so the invitation code was not used. "+
					"To enroll it with another Hub, run the command again with --replace.")
			}
			return nil
		}
	}
	if paused, _ := agent.ReadPause(st.dir); paused {
		if c.registerFlag {
			return errors.New("this Worker is paused, so it makes no Hub request and cannot register; nothing was changed. " +
				"Run minion worker resume, then run this command again")
		}
		return errors.New("this Worker is paused, so it makes no Hub request and cannot use an invitation code; nothing was changed. " +
			"Run minion worker resume, then run this command again")
	}
	confirmed := &agent.ConfirmedIdentity{}
	if enrolled {
		// --new-key on an enrolled Worker: asked before the code is read.
		var err error
		if confirmed, err = c.confirmNewKey(ctx, st, hub.Server); err != nil {
			return err
		}
	}
	if c.newKey {
		c.renewDir, c.renewEnrolled, c.renewConfirmed = st.dir, enrolled, confirmed
	}
	if recheck {
		return nil
	}
	if err := c.read(ctx, cmd); err != nil || !c.registering {
		return err
	}
	// An empty answer signs in (epic E2). Another run may have enrolled this
	// Worker with another Hub while the prompt waited: that stops here.
	if enrolled, err := st.enrolled(ctx); err != nil || !enrolled {
		return err
	}
	return enrolledElsewhere(res, hub.Server, st.enrolledHubURL)
}

// withoutCodeArg returns args without --code and its value (--code <v> or
// --code=<v>) and without --new-key (--new-key or --new-key=<v>), up to a
// "--" that ends the flags: a restart must neither hold the code nor renew
// the key again. fs is the flag set that parsed args: a token that is the
// value of another flag (--name --code) is kept with that flag.
func withoutCodeArg(fs *pflag.FlagSet, args []string) []string {
	// takesValue reports whether f needs a value in the next argument.
	takesValue := func(f *pflag.Flag) bool { return f != nil && f.NoOptDefVal == "" }
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case a == "--"+codeFlag:
			i++ // its value
			continue
		case strings.HasPrefix(a, "--"+codeFlag+"="):
			continue
		case a == "--"+newKeyFlag || strings.HasPrefix(a, "--"+newKeyFlag+"="):
			continue
		case strings.HasPrefix(a, "--") && !strings.Contains(a, "="):
			if takesValue(fs.Lookup(a[2:])) && i+1 < len(args) {
				out = append(out, a, args[i+1])
				i++
				continue
			}
		case strings.HasPrefix(a, "-") && len(a) > 1 && a[1] != '-':
			// Shorthands: the last one may take the next argument.
			for j := 1; j < len(a); j++ {
				f := fs.ShorthandLookup(a[j : j+1])
				if !takesValue(f) {
					continue
				}
				if j == len(a)-1 && i+1 < len(args) {
					out = append(out, a, args[i+1])
					i++
					a = ""
				}
				break
			}
			if a == "" {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// enrolledElsewhere refuses a Hub address that is not the one saved in the
// config file of an enrolled Worker: saving it would point the Worker, with
// its pin of the old Hub, at another Hub, which it could not reach.
func enrolledElsewhere(res *config.Resolver, server string, enrolledHub func() (string, error)) error {
	saved := ""
	if res.File != nil {
		v, ok, err := res.File.Lookup(config.KeyServer)
		if err != nil {
			return fmt.Errorf("setting %q (%s): %w", config.KeyServer, config.SourceFile, err)
		}
		if ok {
			saved = strings.TrimSpace(v)
		}
	}
	// Without a saved address, the address the enrollment recorded.
	if saved == "" && enrolledHub != nil {
		v, err := enrolledHub()
		if err != nil {
			return err
		}
		saved = v
	}
	if saved == "" || sameHubURL(saved, server) {
		return nil
	}
	return fmt.Errorf("this Worker is already enrolled with the Hub at %s, and this command names the Hub at %s; nothing was changed. "+
		"To enroll it with that Hub, run the command again with --replace; if the same Hub moved to that address, run "+
		"minion worker config set server <url>", safeURL(saved), safeURL(server))
}

// read reads the code from its source: the value of --code, the first line
// of standard input (--code -), the private file MINION_CODE_FILE (read once,
// never deleted), or the prompt on the controlling terminal. A read that
// already happened is not repeated.
func (c *upCode) read(ctx context.Context, cmd *cobra.Command) error {
	if c == nil || c.have || c.registering {
		return nil
	}
	var line, from string
	switch {
	case c.registerFlag:
		c.registering = true
		return nil
	case c.arg != nil:
		c.code, c.have = *c.arg, true
		return nil
	case c.stdin:
		from = "--" + codeFlag + " -"
		l, err := readCodeLine(cmd.InOrStdin())
		if err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		line = l
	case c.file != "":
		from = codeFileEnv
		data, err := c.deps.readCodeFile(c.file)
		if err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		l, err := readCodeLine(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", from, err)
		}
		line = l
	default:
		return c.ask(ctx)
	}
	code, err := identity.ParsePairingCode(line)
	if err != nil {
		return fmt.Errorf("%s: that is not an invitation code (MN-XXXX-XXXX or MN-XXXX-XXXX-XXXX); copy it from the Hub's Add worker page", from)
	}
	c.code, c.have = code, true
	return nil
}

// ask shows the prompt on the controlling terminal and reads the answer. An
// invalid answer repeats the question; an empty one registers the Worker by
// a sign-in; the end of the input stops the command. Ctrl-C ends the read
// (exit status 130). Without a terminal it returns errNoCodeOrRegister.
func (c *upCode) ask(ctx context.Context) error {
	tty, err := c.deps.openTTY()
	if err != nil {
		return errNoCodeOrRegister
	}
	defer func() { _ = tty.Close() }()
	for {
		if _, err := io.WriteString(tty, registerPrompt); err != nil {
			return fmt.Errorf("ask for the invitation code: %w", err)
		}
		line, err := readTTYAnswer(ctx, tty, errNoCodeTyped)
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			c.registering, c.asked = true, true
			return nil
		}
		code, perr := identity.ParsePairingCode(line)
		if perr != nil {
			_, _ = fmt.Fprintln(tty, "That is not an invitation code: it has the form MN-XXXX-XXXX or MN-XXXX-XXXX-XXXX, as the Hub's Add worker page shows it.")
			continue
		}
		c.code, c.have = code, true
		return nil
	}
}

// errNoCodeTyped is the end of the input at the code prompt.
var errNoCodeTyped = errors.New("no invitation code was typed, so nothing was started")

// readTTYAnswer reads one line from tty. ctx (Ctrl-C) ends the read: the
// terminal is closed and the command stops with status 130. The end of the
// input before an answer stops the command with noAnswer.
func readTTYAnswer(ctx context.Context, tty io.ReadWriteCloser, noAnswer error) (string, error) {
	type answer struct {
		line string
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		l, err := readTTYLine(tty)
		ch <- answer{l, err}
	}()
	select {
	case <-ctx.Done():
		_ = tty.Close() // ends the read
		return "", &exitCodeError{130}
	case a := <-ch:
		if ctx.Err() != nil {
			return "", &exitCodeError{130}
		}
		if a.err != nil {
			_, _ = io.WriteString(tty, "\n")
			return "", noAnswer
		}
		return a.line, nil
	}
}

// readCodeLine reads the first line of r, one byte at a time so that nothing
// after it is taken (the wizard may read the next answer from the same
// input), and at most maxCodeInput bytes. The error never holds the input.
func readCodeLine(r io.Reader) (string, error) {
	var buf []byte
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			if len(buf) >= maxCodeInput {
				return "", fmt.Errorf("the input is longer than %d bytes; it is not an invitation code", maxCodeInput)
			}
			buf = append(buf, one[0])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("cannot read the invitation code: %w", err)
		}
	}
	line := strings.TrimSpace(string(buf))
	if line == "" {
		return "", errors.New("the input holds no invitation code; copy it from the Hub's Add worker page")
	}
	return line, nil
}

// readPrivateCodeFile reads the file of MINION_CODE_FILE: a regular file, not
// a link, of the user that runs the command, which group and others cannot
// access (identity.OpenPrivate), opened without blocking and read once. The
// file is left where it is.
func readPrivateCodeFile(path string) ([]byte, error) {
	f, err := identity.OpenPrivate(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the file %s does not exist", path)
	}
	if err != nil {
		return nil, fmt.Errorf("it must name a private file of the user that runs this command (not a link; no access for group "+
			"and others): %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxCodeInput+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", path)
	}
	if len(b) > maxCodeInput {
		return nil, fmt.Errorf("%s is larger than %d bytes; it is not an invitation code", path, maxCodeInput)
	}
	return b, nil
}

// codeFacts are the facts of the hello of a code exchange: only the platform,
// which the approval of a pre-registration shows (flow 4.3, H15).
func codeFacts() transport.WorkerFacts {
	return transport.WorkerFacts{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// enrollWithCode enrolls the Worker of s with code (agent.CodeEnroller) and
// reports the outcome to out. It runs where the pre-start hooks run, before
// the settings are saved and any service is installed: an error stops the
// command with nothing installed or changed. A Worker that is enrolled
// already sends nothing. The code of a pre-registration (flow 4.3) leads to a
// registration request that waits for approval: it is returned, for the
// caller to show and to hand over (worker_register.go); the Worker is not
// enrolled yet.
func enrollWithCode(ctx context.Context, s agent.Settings, code identity.PairingCode, dialer agent.CodeDialer, out io.Writer) (*agent.RegistrationView, error) {
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return nil, err
	}
	expect, err := agent.ParseHubExpectation(hub.Fingerprint)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create the state directory %s: %w", s.StateDir, err)
	}
	st, err := store.OpenContext(ctx, s.StateDir)
	if err != nil {
		return nil, fmt.Errorf("open the Worker state in %s: %w", s.StateDir, err)
	}
	defer func() { _ = st.Close() }()
	enroller, err := agent.NewCodeEnroller(agent.CodeEnrollerConfig{
		Enrollment: agent.NewEnrollments(st, s.StateDir), Dialer: dialer, HubURL: hub.Server, Name: s.Name,
		ExpectHub: expect, Incumbent: s.RenewedRatchet, Facts: codeFacts, Logger: s.Logger,
	})
	if err != nil {
		return nil, err
	}
	res, err := enroller.Enroll(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("enrollment with the invitation code: %w; no service was installed or changed", err)
	}
	if res.Registration != nil {
		if out != nil {
			_, _ = fmt.Fprintln(out, "Hub checked by invitation code.")
		}
		return res.Registration, nil
	}
	if res.AlreadyEnrolled {
		// Another run enrolled this Worker meanwhile (while this one waited
		// at the prompt, for example): with another Hub nothing is saved.
		if enrolled := res.Enrollment.HubURL; enrolled != "" && !sameHubURL(enrolled, hub.Server) {
			return nil, fmt.Errorf("this Worker was enrolled with the Hub at %s while this command ran, and this command names the Hub at %s; "+
				"nothing was changed. To enroll it with that Hub, run the command again with --replace", safeURL(enrolled), safeURL(hub.Server))
		}
		if !agent.ExpectationNamesEnrolled(res.Enrollment, expect) {
			return nil, errors.New("this Worker was enrolled with a Hub whose key does not match the given Hub fingerprint while this " +
				"command ran; nothing was changed. To enroll it with that Hub, run the command again with --replace")
		}
		return nil, nil
	}
	if out == nil {
		return nil, nil
	}
	name := proto.SafeText(res.Enrollment.Name, 255)
	if res.Pending {
		_, _ = fmt.Fprintf(out, "Hub checked by invitation code. Registered as %s. Waiting for approval on the Hub.\n", name)
	} else {
		_, _ = fmt.Fprintf(out, "Hub checked by invitation code. Registered as %s, approved at once by the invitation.\n", name)
	}
	if fp, err := identity.FingerprintOf(res.Enrollment.Pin.Pub); err == nil {
		_, _ = fmt.Fprintf(out, "Hub fingerprint: %s\n", fp.Words())
	}
	return nil, nil
}

// safeURL is a Hub URL for a message: scheme, host and path, without a user
// name, password, query or fragment, which may carry a credential.
func safeURL(v string) string {
	u, err := url.Parse(strings.TrimSpace(v))
	if err != nil || u.Host == "" {
		return "(an address that is not a valid URL)"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// noArgsRedacted is cobra.NoArgs that never repeats an argument: it may be a
// secret pasted without its flag (an invitation key, a join token of an older
// release) or a part of an invitation code split from --code by a space.
func noArgsRedacted(cmd *cobra.Command, args []string) error {
	for _, a := range args {
		if identity.LooksLikeJoinToken(a) {
			return fmt.Errorf("%q takes no arguments; join tokens are no longer taken: enroll with an invitation code (--%s) or a registration", cmd.CommandPath(), codeFlag)
		}
		if strings.HasPrefix(strings.TrimSpace(a), config.InviteKeyPrefix) {
			return fmt.Errorf("%q takes no arguments; an invitation key is given as --invite-key <file>", cmd.CommandPath())
		}
		if looksLikeCode(a) {
			return fmt.Errorf("%q takes no arguments; an invitation code is never given as an argument (it is not repeated here)", cmd.CommandPath())
		}
	}
	if len(args) == 0 {
		return nil
	}
	if cmd.Flags().Lookup(codeFlag) == nil {
		return fmt.Errorf("%q takes no arguments (they are not repeated here)", cmd.CommandPath())
	}
	return fmt.Errorf("%q takes no arguments (they are not repeated here); give an invitation code as --%s <code>, and put a value with spaces in quotes",
		cmd.CommandPath(), codeFlag)
}

// sameHubURL compares two Hub URLs: scheme and host without regard to letter
// case, the path without a trailing slash.
func sameHubURL(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host) &&
		strings.TrimRight(ua.Path, "/") == strings.TrimRight(ub.Path, "/")
}
