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
// work with a code as they do with a join token), and neither a join token nor
// an invitation key is given. Then the code is read before the first-run
// wizard, before any hook, save or service change: without a terminal, and
// without --code or MINION_CODE_FILE, the command stops, names them and
// changes nothing; nothing is concluded from missing input. On the terminal,
// an empty answer keeps the way of today: the Worker pairs with a pairing
// code that it shows (until that way is retired).
//
// While the build switch of epic E1 (proto.EnrollCodeEnabled) is off, worker
// up has no --code flag, reads no MINION_CODE_FILE and asks for no code.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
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
	// codePrompt is the question on the controlling terminal.
	codePrompt = "Invitation code (press Enter to pair with a pairing code instead): "
)

// errNoCodeInput stops a Worker that needs a code when there is no terminal to
// type it on and no other source was given.
var errNoCodeInput = fmt.Errorf("this Worker is not enrolled with the Hub yet and there is no terminal to type the invitation code on, "+
	"so nothing was started. Give the code with --%s <code>, with --%s - (the first line of standard input) or with %s "+
	"(the path of a private file that holds it)", codeFlag, codeFlag, codeFileEnv)

// workerCodeDeps are the seams of the invitation code of "worker up".
type workerCodeDeps struct {
	// enabled is the build switch of epic E1 (proto.EnrollCodeEnabled); while
	// it is off there is no code input at all. Tests turn it on.
	enabled bool
	// tty opens the controlling terminal; nil opens the real one.
	tty func() (io.ReadWriteCloser, error)
	// readFile reads the file MINION_CODE_FILE names; nil reads it with the
	// private-file check (readPrivateCodeFile).
	readFile func(path string) ([]byte, error)
	// dialer is the transport of the enrollment; nil means the production
	// dialer (agent.NewCodeDialer).
	dialer agent.CodeDialer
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

// addCodeFlag adds --code to "worker up" while the build switch is on.
func addCodeFlag(cmd *cobra.Command, deps workerCodeDeps) {
	if !deps.enabled {
		return
	}
	cmd.Flags().String(codeFlag, "", fmt.Sprintf("The invitation code from the Hub's Add worker page (MN-XXXX-XXXX, or MN-XXXX-XXXX-XXXX "+
		"for several machines), or - to read it from the first line of standard input. Without a terminal, give it so or with %s "+
		"(the path of a private file that holds it); on a terminal worker up asks for it", codeFileEnv))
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
	// code is the code once it was read (have); declined is an empty answer
	// at the prompt (the Worker pairs as before).
	code     identity.PairingCode
	have     bool
	declined bool
}

// newUpCode checks the sources of the code that this run gives, before
// anything else happens: --code takes the code itself or "-", and a value
// that is not a code is refused without repeating it; MINION_CODE is
// refused, a MINION_CODE_FILE that holds the code itself is refused without
// repeating it, and two sources, or a code together with a join token or an
// invitation key, are an error that names both. Nothing is read here.
func newUpCode(cmd *cobra.Command, deps workerCodeDeps, reg *config.Registry, lookupEnv func(string) (string, bool), joined bool) (*upCode, error) {
	c := &upCode{deps: deps}
	if !deps.enabled {
		return c, nil
	}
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
	if !c.explicit() {
		return c, nil
	}
	if joined {
		return nil, fmt.Errorf("a join token and an invitation code (--%s or %s) were both given; give only one", codeFlag, codeFileEnv)
	}
	res := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	if given, _, err := config.InviteKeyGiven(res); err != nil {
		return nil, err
	} else if given {
		return nil, fmt.Errorf("an invitation key (--invite-key or MINION_INVITE_KEY_FILE) and an invitation code (--%s or %s) were both given; give only one",
			codeFlag, codeFileEnv)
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

// value returns the code that was read, nil when there is none.
func (c *upCode) value() *identity.PairingCode {
	if !c.ready() {
		return nil
	}
	code := c.code
	return &code
}

// replaces reports whether the replacement flags of this run (--replace, --keep,
// --interactive-replace) go with an invitation code: the build has codes, the
// command names a Hub address by flag or environment, and gives no invitation
// key. The installer's flags of a join token (--prepare-join, --join-consent)
// never do.
func (c *upCode) replaces(cmd *cobra.Command, reg *config.Registry, lookupEnv func(string) (string, bool)) (bool, error) {
	if c == nil || !c.deps.enabled {
		return false, nil
	}
	asked := false
	for _, n := range []string{"replace", "keep", "interactive-replace"} {
		if f := cmd.Flags().Lookup(n); f != nil && f.Changed {
			asked = true
		}
	}
	for _, n := range []string{"prepare-join", "join-consent"} {
		if f := cmd.Flags().Lookup(n); f != nil && f.Changed {
			return false, nil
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
// already enrolled is not used; notes receives one line about it.
func (c *upCode) prepare(ctx context.Context, cmd *cobra.Command, res *config.Resolver, st *upState, notes io.Writer) error {
	if c == nil || !c.deps.enabled || c.have || c.declined {
		return nil
	}
	hub, err := config.ResolveWorkerHub(res)
	if err != nil {
		return err
	}
	if hub.Server == "" {
		if c.explicit() {
			return errors.New("an invitation code was given, but no Hub address; add --server <url> with the address of the Hub's Add worker page")
		}
		return nil
	}
	if cmd.Annotations[joinAppliedAnnotation] != "" {
		return nil
	}
	if given, _, err := config.InviteKeyGiven(res); err != nil {
		return err
	} else if given {
		if c.explicit() {
			return fmt.Errorf("the config file holds an invitation key (invite_key) and an invitation code (--%s or %s) was given; give only one", codeFlag, codeFileEnv)
		}
		return nil
	}
	enrolled, err := st.enrolled(ctx)
	if err != nil {
		return err
	}
	if enrolled {
		if c.explicit() && notes != nil {
			_, _ = fmt.Fprintln(notes, "This Worker is already enrolled with a Hub, so the invitation code was not used. "+
				"To enroll it with another Hub, run the command again with --replace.")
		}
		return nil
	}
	if paused, _ := agent.ReadPause(st.dir); paused {
		return errors.New("this Worker is paused, so it makes no Hub request and cannot use an invitation code; nothing was changed. " +
			"Run minion worker resume, then run this command again")
	}
	return c.read(ctx, cmd)
}

// read reads the code from its source: the value of --code, the first line
// of standard input (--code -), the private file MINION_CODE_FILE (read once,
// never deleted), or the prompt on the controlling terminal. A read that
// already happened is not repeated.
func (c *upCode) read(ctx context.Context, cmd *cobra.Command) error {
	if c == nil || !c.deps.enabled || c.have || c.declined {
		return nil
	}
	var line, from string
	switch {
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
// invalid answer repeats the question; an empty one keeps the pairing code
// of today; the end of the input stops the command. Ctrl-C ends the read
// (exit status 130). Without a terminal it returns errNoCodeInput.
func (c *upCode) ask(ctx context.Context) error {
	tty, err := c.deps.openTTY()
	if err != nil {
		return errNoCodeInput
	}
	defer func() { _ = tty.Close() }()
	for {
		if _, err := io.WriteString(tty, codePrompt); err != nil {
			return fmt.Errorf("ask for the invitation code: %w", err)
		}
		line, err := readTTYAnswer(ctx, tty)
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			c.declined = true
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

// readTTYAnswer reads one line from tty. ctx (Ctrl-C) ends the read: the
// terminal is closed and the command stops with status 130. The end of the
// input before an answer stops the command, nothing was started.
func readTTYAnswer(ctx context.Context, tty io.ReadWriteCloser) (string, error) {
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
			return "", errors.New("no invitation code was typed, so nothing was started")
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

// enrollWithCode enrolls the Worker of s with code (agent.CodeEnroller) and
// reports the outcome to out. It runs where the pre-start hooks run, before
// the settings are saved and any service is installed: an error stops the
// command with nothing installed or changed. A Worker that is enrolled
// already sends nothing.
func enrollWithCode(ctx context.Context, s agent.Settings, code identity.PairingCode, dialer agent.CodeDialer, out io.Writer) error {
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return err
	}
	expect, err := agent.ParseHubExpectation(hub.Fingerprint)
	if err != nil {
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
	enroller, err := agent.NewCodeEnroller(agent.CodeEnrollerConfig{
		Enrollment: agent.NewEnrollments(st, s.StateDir), Dialer: dialer, HubURL: hub.Server, Name: s.Name,
		ExpectHub: expect, Logger: s.Logger,
	})
	if err != nil {
		return err
	}
	res, err := enroller.Enroll(ctx, code)
	if err != nil {
		return fmt.Errorf("enrollment with the invitation code: %w; no service was installed or changed", err)
	}
	if res.AlreadyEnrolled || out == nil {
		return nil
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
	return nil
}
