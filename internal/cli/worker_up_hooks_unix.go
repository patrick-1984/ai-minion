//go:build !windows

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
)

// registerWaitsMarker is what "worker pre-start-owner" writes on its standard
// output when the Worker it set up waits in a registration.
const registerWaitsMarker = 'R'

// The owner runs the enrollment hook, so SQLite, its auxiliary files and
// the private key are opened with the same credentials as the future Worker.
// Stdout carries one request byte only if the hook actually needs a key, or
// the enrollment with an invitation code (code, when not nil) needs the code,
// and at the end one byte (registerWaitsMarker) when the Worker waits in a
// registration; human output goes to stderr. No token, key or code is in the
// child's argv or environment.
func runOwnerHooks(ctx context.Context, owner *ownerSetup, s agent.Settings, hi ownerHookInput, in io.Reader, out io.Writer) (waits bool, err error) {
	code := hi.code
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return false, err
	}
	given, _, err := config.InviteKeyGiven(s.Resolver)
	if err != nil {
		return false, err
	}
	keyArg := ""
	if given && code == nil {
		keyArg = "-"
	}
	args := []string{"worker", "pre-start-owner", "--state-dir", s.StateDir, "--name", s.Name,
		"--server", hub.Server, "--hub-fingerprint", hub.Fingerprint, "--invite-key", keyArg}
	if code != nil {
		args = append(args, "--"+codeFlag, "-")
	}
	args = append(args, hi.helperArgs()...)
	cmd := commandAsUser(ctx, owner.Target, owner.Binary, args)
	request, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	defer func() { _ = request.Close() }()
	input, err := cmd.StdinPipe()
	if err != nil {
		return false, err
	}
	defer func() { _ = input.Close() }()
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return false, err
	}
	var signal [1]byte
	_, readErr := io.ReadFull(request, signal[:])
	switch {
	case readErr == nil && signal[0] == '?' && code != nil:
		_, err = fmt.Fprintln(input, code.Canonical())
	case readErr == nil && signal[0] == '?' && given:
		var key config.InviteKeyInput
		key, err = config.ResolveWorkerInviteKeyContext(ctx, s.Resolver, in)
		if err == nil {
			_, err = fmt.Fprintln(input, key.Value)
		}
	case readErr == nil && signal[0] == registerWaitsMarker:
		waits = true
	case readErr != nil && !errors.Is(readErr, io.EOF):
		err = readErr
	case readErr == nil:
		err = errors.New("unexpected request from the enrollment helper")
	}
	_ = input.Close()
	if err == nil && readErr == nil && signal[0] == '?' {
		// After the code, the helper says whether a registration waits.
		rest, _ := io.ReadAll(request)
		waits = bytes.IndexByte(rest, registerWaitsMarker) >= 0
	}
	waitErr := cmd.Wait()
	if err != nil {
		return false, err
	}
	if waitErr != nil {
		return false, fmt.Errorf("pre-start hooks as %s failed: %w; no service was installed or changed", owner.Target.User, waitErr)
	}
	return waits, nil
}

// requestInvite notifies the parent on the first stdin read. The hook checks
// saved enrollment, pause and forgotten pins before it ever makes that read.
type requestInvite struct{ requested bool }

func (r *requestInvite) Read(p []byte) (int, error) {
	if !r.requested {
		if _, err := os.Stdout.Write([]byte{'?'}); err != nil {
			return 0, err
		}
		r.requested = true
	}
	return os.Stdin.Read(p)
}

func init() {
	Register(func(root *cobra.Command) {
		cmd := &cobra.Command{Use: "pre-start-owner", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			res := &config.Resolver{Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: config.Default}, LookupEnv: os.LookupEnv}
			file, err := loadConfigFile(res, loadWorkerConfig)
			if err != nil {
				return err
			}
			res.File = file
			core, err := config.ResolveWorkerCore(res)
			if err != nil {
				return err
			}
			logger, err := commandLogger(cmd, res, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			request := &requestInvite{}
			s := agent.Settings{WorkerCore: core, Resolver: res, InviteStdin: request, Logger: logger}
			ctx, out := cmdContext(cmd), cmd.ErrOrStderr()
			// The registration follows the rules worker up chose (how long
			// it runs here, the browser); the terminal is asked directly.
			untilName, _ := cmd.Flags().GetString("register-until")
			until, _ := parseRegisterUntil(untilName)
			hub, err := config.ResolveWorkerHub(res)
			if err != nil {
				return err
			}
			f := &regFront{out: out, tty: openReplaceTerminal, interactive: until != untilFirstAnswer, until: until,
				keepRunning: until == untilApproved, name: core.Name, hub: hub.Server, now: time.Now, browser: openBrowser}
			if noBrowser, _ := cmd.Flags().GetBool(noBrowserFlag); noBrowser {
				f.browser = nil
			}
			// The bound of a replacement without a terminal (A2).
			f.signInWait, _ = cmd.Flags().GetDuration("sign-in-wait")
			waits := false
			// --new-key: the new key comes right before the enrollment.
			newKey, _ := cmd.Flags().GetBool(newKeyFlag)
			stop, after := func() {}, func(err error) error { return err }
			defer func() { stop() }()
			renew := func(code *identity.PairingCode) error {
				if !newKey {
					return nil
				}
				var err error
				if s, stop, err = renewWorkerKey(ctx, s, workerCodeDeps{}, code, out); err == nil {
					after = errAfterNewKey
				}
				return err
			}
			if v, _ := cmd.Flags().GetString(codeFlag); v == "-" {
				// The parent hands the invitation code over on standard
				// input, after the request byte, as it hands a key over.
				line, err := readCodeLine(request)
				if err != nil {
					return err
				}
				code, err := identity.ParsePairingCode(line)
				if err != nil {
					return errors.New("the invitation code handed over by worker up is malformed")
				}
				if err := renew(&code); err != nil {
					return err
				}
				reg, err := enrollWithCode(ctx, s, code, nil, out)
				if err != nil {
					return after(err)
				}
				if reg != nil {
					f.preRegistered = true
					f.show(*reg)
					waits = true
					if until == untilApproved {
						approved, err := workerCodeDeps{}.registerHere(ctx, s, f)
						if err != nil {
							return after(err)
						}
						waits = !approved
					}
				}
			} else if register, _ := cmd.Flags().GetBool(registerFlag); register {
				if err := renew(nil); err != nil {
					return err
				}
				approved, err := workerCodeDeps{}.registerHere(ctx, s, f)
				if err != nil {
					return after(err)
				}
				waits = !approved
			}
			if err := runUpHooks(ctx, workerUpDeps{}, s, out); err != nil {
				return after(err)
			}
			if waits {
				// The parent shows the registration once the service took
				// it over.
				_, err := os.Stdout.Write([]byte{registerWaitsMarker})
				return err
			}
			return nil
		}}
		addNamedSettingFlags(cmd, config.Default, config.KeyStateDir, config.KeyName, config.KeyServer, config.KeyHubFingerprint, config.KeyInviteKey)
		cmd.Flags().String(codeFlag, "", "With -: read the invitation code from standard input and enroll with it first")
		cmd.Flags().Bool(registerFlag, false, "Register the Worker by a sign-in first")
		cmd.Flags().Bool(newKeyFlag, false, "With --code - or --register: give the Worker a new key first and retire the old one at its Hub")
		cmd.Flags().String("register-until", "", "How long a registration runs here: first, approval or approved")
		cmd.Flags().Duration("sign-in-wait", 0, "The longest time the registration runs here (a replacement without a terminal)")
		cmd.Flags().Bool(noBrowserFlag, false, "Do not open the sign-in address in a browser")
		workerCommand(root).AddCommand(cmd)
	})
}
