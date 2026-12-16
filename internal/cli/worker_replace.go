package cli

// "minion worker up" with an invitation code on a machine that already has a
// Worker (v0.17 for the join token, which epic E6 retired; epic E1 for the
// code).
//
// With --replace, --keep or --interactive-replace, before anything is
// installed, stopped or saved, the command looks at the target read-only,
// shows what is there (account, state path, name, Hub and Hub key words) and
// asks on the terminal, not on standard input (which may carry the code),
// whether the new Hub replaces it. The default is No: nothing changes and the
// exit status is 0. --replace and --keep answer for a script; with neither
// and without a terminal the command refuses and names the flags.
//
// Replacing is a transaction. The old Worker is stopped, a private copy of its
// state directory (key pair, pin, enrollment, config file, pause marker) is
// kept, the profile is cleared of ALL trust settings (the pairing, the share
// choice, the Hub settings of the config file including hub_fingerprint, and
// the pause marker), and the join runs on it. It commits, deleting the copy,
// only when the new Worker is live (waiting for approval counts). On any
// failure the copy replaces the state directory again and the old supervisor
// is started again. Callers that give none of the three flags (the tray, for
// example) keep the behaviour they had. The old Hub is told (P6): before the
// new Worker starts, the old identity is kept as a pending revocation of the
// new profile, which the new Worker service holds back while the copy exists
// (agent.ReplaceBackupSuffix); after the commit the old Hub is asked to remove
// the Worker, and the new Worker service repeats the request until that Hub
// answers. A rollback takes the record away with the new profile.
//
// `minion worker up --server <url> --replace` replaces the Worker of this
// account and enrolls the new one with the code. The code is read (--code,
// typed at the prompt, or MINION_CODE_FILE) after the decision and before the
// old Worker is stopped, so that a missing code changes nothing; the cleared
// profile holds no enrolment resume record of the old Hub any more. With
// self-registration (epic E2: --register, or Enter at the code prompt) the
// new Worker registers by a sign-in instead (worker_register.go), and the
// replacement counts as live once the new Worker shows its request.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/presence"
	"github.com/patrick-1984/ai-minion/internal/worker/service"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// replaceBackupSuffix names the private copy of the old state directory.
const replaceBackupSuffix = agent.ReplaceBackupSuffix

// replaceClearKeys are the config keys that tie a profile to its Hub and that
// the replacement removes besides what "worker reset" removes: the Hub pin, the
// API key file of calls through the old Hub (it must never be sent to the new
// Hub), the accept list of Worker ids of the old Hub and the share lock.
var replaceClearKeys = []string{config.KeyHubFingerprint, config.KeyCallAPIKeyFile, config.KeyPipeAcceptFrom, config.KeyShareLock}

// replaceDeps are the seams of the replace flow that tests replace.
type replaceDeps struct {
	// tty opens the terminal for the question; nil means the real one.
	tty func() (io.ReadWriteCloser, error)
	// stopOld stops the running Worker of this user; startOld starts it again
	// (errNotInstalled when nothing can start it).
	stopOld, startOld func(ctx context.Context, out io.Writer) error
	// live reports whether a Worker holds the state directory.
	live func(stateDir string) bool
	// incumbentDirs returns the state directories of the Worker that runs or
	// is installed for the target, when they are not the default one: the
	// answer of the live Worker and the directory pinned in its service.
	incumbentDirs       func(ctx context.Context, target service.Target) []string
	restoreRegistration func() (func() error, error)
	// reload makes the service manager read a restored unit file.
	reload func(ctx context.Context)
	// sleep waits between polls.
	sleep func(time.Duration)
	// owned reports whether the user controls path (nil: the real check).
	owned func(path string) bool
	// clearPublished removes the published presence and usage files of the
	// profile in stateDir (nil: [presence.ClearProfile] of the default layout).
	clearPublished func(stateDir string) error
	// hubDialer connects to the old Hub with the old key to tell it about the
	// replacement; nil means the production dialer.
	hubDialer agent.Dialer
}

// clearPublishedFiles removes the presence record and the usage document the
// profile in stateDir published. A root Worker's copy is public, so it must go
// before the old owner's data can outlive the profile, and again when a failed
// candidate is rolled back. The public claim is keyed by the physical state
// directory, so the call must run while that directory is the one that
// published.
func (d replaceDeps) clearPublishedFiles(stateDir string) error {
	if d.clearPublished != nil {
		return d.clearPublished(stateDir)
	}
	l, err := presence.DefaultLayout(stateDir)
	if err != nil {
		return err
	}
	return presence.ClearProfile(l)
}

func (d replaceDeps) openTTY() (io.ReadWriteCloser, error) {
	if d.tty != nil {
		return d.tty()
	}
	return openReplaceTerminal()
}

func (d replaceDeps) isLive(dir string) bool {
	if d.live != nil {
		return d.live(dir)
	}
	return !agent.LifecycleAvailable(dir)
}

func (d replaceDeps) pause(t time.Duration) {
	if d.sleep != nil {
		d.sleep(t)
		return
	}
	time.Sleep(t)
}

// waitState waits until isLive(dir) == want, at most about 15 seconds.
func (d replaceDeps) waitState(dir string, want bool) bool {
	for i := 0; i < 60; i++ {
		if d.isLive(dir) == want {
			return true
		}
		d.pause(250 * time.Millisecond)
	}
	return d.isLive(dir) == want
}

func (d replaceDeps) stop(ctx context.Context, out io.Writer) error {
	if d.stopOld == nil {
		return errors.New("the Worker supervisor is unavailable")
	}
	return d.stopOld(ctx, out)
}

func (d replaceDeps) start(ctx context.Context, out io.Writer) error {
	if d.startOld == nil {
		return errNotInstalled
	}
	return d.startOld(ctx, out)
}

func (d replaceDeps) reloadUnits(ctx context.Context) {
	if d.reload != nil {
		d.reload(ctx)
	}
}

func defaultReplaceDeps() replaceDeps {
	return replaceDeps{
		incumbentDirs:       defaultIncumbentDirs,
		restoreRegistration: saveReplaceRegistration,
		stopOld: func(ctx context.Context, out io.Writer) error {
			c := &cobra.Command{}
			c.SetContext(ctx)
			c.SetOut(out)
			return runWorkerDown(c, defaultWorkerDownDeps())
		},
		startOld: func(ctx context.Context, out io.Writer) error {
			c := &cobra.Command{}
			c.SetContext(ctx)
			c.SetOut(out)
			clearLoginStopped()
			return runWorkerStart(c, defaultWorkerStartDeps())
		},
		reload: func(ctx context.Context) {
			if runtime.GOOS == "linux" {
				args := []string{"daemon-reload"}
				if os.Geteuid() != 0 {
					args = append([]string{"--user"}, args...)
				}
				_ = exec.CommandContext(ctx, "systemctl", args...).Run()
			}
		},
	}
}

func (d replaceDeps) isOwned(path string) bool {
	if d.owned != nil {
		return d.owned(path)
	}
	return ownedByCurrentUser(path)
}

// defaultIncumbentDirs asks the running Worker for its state directory and
// reads the one pinned in the user's service registration.
func defaultIncumbentDirs(ctx context.Context, target service.Target) []string {
	var out []string
	if target.UID == os.Geteuid() {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if raw, err := client.Local().Call(cctx, agent.OpLocalStatus, nil); err == nil {
			var reply agent.LiveStatusReply
			if json.Unmarshal(raw, &reply) == nil && reply.StateDir != "" {
				out = append(out, reply.StateDir)
			}
		}
		if dir := replaceAutostartState(); dir != "" {
			out = append(out, dir)
		}
	}
	for _, f := range registrationFiles(target) {
		if target.UID != os.Geteuid() && !strings.HasPrefix(f, "/etc/systemd/") {
			continue
		}
		fi, err := os.Lstat(f)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if b, err := os.ReadFile(f); err == nil {
			dir := replacementPinnedStateDir(string(b))
			if filepath.Base(f) == "worker-login" {
				lines := strings.SplitN(string(b), "\n", 3)
				if len(lines) >= 2 {
					dir = lines[1]
				}
			}
			if filepath.IsAbs(dir) {
				out = append(out, dir)
			}
		}
	}
	return out
}

// registrationFiles are the files that make a supervisor start the Worker.
func registrationFiles(target service.Target) []string {
	home := target.Home
	files := []string{
		filepath.Join(home, ".config", "systemd", "user", service.UserUnitName),
		service.PlistPath(home),
		filepath.Join(home, ".config", "minion", "worker-login"),
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		files = append(files, filepath.Join("/etc/systemd/system", service.SystemUnitFor(target.User)+".d", "10-minion-worker-up.conf"))
	}
	return files
}

var (
	unitStateRE  = regexp.MustCompile(`(?m)^Environment="?MINION_STATE_DIR=([^"\n]+)"?\s*$`)
	plistStateRE = regexp.MustCompile(`<key>MINION_STATE_DIR</key>\s*<string>([^<]+)</string>`)
)

// replacementPinnedStateDir reads the state directory a unit file or plist pins.
func replacementPinnedStateDir(text string) string {
	if m := unitStateRE.FindStringSubmatch(text); m != nil {
		if dir, err := strconv.Unquote(`"` + m[1] + `"`); err == nil {
			return strings.ReplaceAll(dir, "%%", "%")
		}
	}
	if m := plistStateRE.FindStringSubmatch(text); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

// fileSnap is a registration file as it was before the replacement.
type fileSnap struct {
	path    string
	data    []byte
	perm    fs.FileMode
	existed bool
}

func snapFiles(paths []string) []fileSnap {
	var out []fileSnap
	for _, p := range paths {
		sn := fileSnap{path: p}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			if b, err := os.ReadFile(p); err == nil {
				sn.data, sn.perm, sn.existed = b, info.Mode().Perm(), true
			}
		}
		out = append(out, sn)
	}
	return out
}

func restoreFiles(snaps []fileSnap) error {
	var first error
	for _, sn := range snaps {
		var err error
		if sn.existed {
			err = os.WriteFile(sn.path, sn.data, sn.perm)
		} else if rerr := os.Remove(sn.path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = rerr
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// addReplaceFlags adds the flags of the replace flow to "worker up"; they go
// with an invitation code.
func addReplaceFlags(cmd *cobra.Command) {
	const with = "With --server and an invitation code"
	f := cmd.Flags()
	f.Bool("replace", false, with+": replace an existing Worker of this account without asking")
	f.Bool("keep", false, with+": leave an existing Worker of this account unchanged (exit 0) without asking")
	f.Bool("interactive-replace", false, with+": show an existing Worker of this account and ask on the terminal whether to replace it (used by install.sh)")
	cmd.MarkFlagsMutuallyExclusive("replace", "keep")
}

func replaceRequested(cmd *cobra.Command) bool {
	for _, n := range []string{"replace", "keep", "interactive-replace"} {
		if f := cmd.Flags().Lookup(n); f != nil && f.Changed {
			return true
		}
	}
	return false
}

func boolFlag(cmd *cobra.Command, name string) bool {
	v, _ := cmd.Flags().GetBool(name)
	return v
}

// existingWorker is what a read-only look finds in a state directory.
type existingWorker struct {
	Account, StateDir string
	// Configured: a config file with settings. Enrolled: a Hub pairing.
	Configured, Enrolled, Paused, Live, HasKey bool
	Name, HubURL, HubWords                     string
	// rawURL and rawWords are what is saved, without the placeholders.
	rawURL, rawWords, workerID string
}

// sameHub reports whether the saved Hub is the new one.
func (e existingWorker) sameHub(url, words string) bool {
	return e.rawURL != "" && e.rawWords != "" && sameHubURL(e.rawURL, url) && e.rawWords == words
}

func (e existingWorker) present() bool {
	return e.Configured || e.Enrolled || e.Paused || e.Live || e.HasKey
}

func (e existingWorker) states() string {
	var s []string
	if e.Enrolled {
		s = append(s, "enrolled")
	}
	if e.Configured {
		s = append(s, "configured")
	}
	if e.HasKey && !e.Configured && !e.Enrolled {
		s = append(s, "identity saved")
	}
	if e.Paused {
		s = append(s, "paused")
	}
	if e.Live {
		s = append(s, "running")
	} else {
		s = append(s, "not running")
	}
	return strings.Join(s, ", ")
}

// inspectExisting looks at stateDir without creating, migrating or locking
// anything.
func inspectExisting(ctx context.Context, d replaceDeps, account, stateDir string) (existingWorker, error) {
	e := existingWorker{Account: account, StateDir: stateDir}
	if _, err := os.Stat(stateDir); errors.Is(err, fs.ErrNotExist) {
		return e, nil
	} else if err != nil {
		return e, fmt.Errorf("look at %s: %w", stateDir, err)
	}
	cfg, err := config.LoadFile(filepath.Join(stateDir, workerConfigName))
	if err != nil {
		return e, fmt.Errorf("read the config file of the Worker in %s: %w", stateDir, err)
	}
	for _, k := range cfg.Keys() {
		if k != config.KeyStateDir {
			e.Configured = true
		}
	}
	e.HubURL, _, _ = cfg.Lookup(config.KeyServer)
	e.Name, _, _ = cfg.Lookup(config.KeyName)
	if v, ok, _ := cfg.Lookup(config.KeyHubFingerprint); ok {
		if m, err := agent.ParseHubExpectation(v); err == nil {
			e.HubWords = m.Words()
		}
	}
	// A pause marker that cannot be read still counts as a paused Worker.
	e.Paused, _ = agent.ReadPause(stateDir)
	e.Live = d.isLive(stateDir)
	if _, err := os.Lstat(filepath.Join(stateDir, agent.WorkerKeyFile)); err == nil {
		e.HasKey = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return e, err
	}
	if _, err := os.Stat(filepath.Join(stateDir, store.DBFile)); err == nil {
		st, err := store.OpenReadOnlyContext(ctx, stateDir)
		if err != nil {
			return e, fmt.Errorf("inspect the existing Worker database: %w", err)
		}
		defer func() { _ = st.Close() }()
		if en, err := st.LoadEnrollment(ctx); err == nil {
			e.Enrolled = true
			e.workerID = en.WorkerID
			if en.Name != "" {
				e.Name = en.Name
			}
			if fp, err := identity.FingerprintOf(en.HubPub); err == nil {
				e.HubWords = fp.Words()
			}
		} else if !errors.Is(err, store.ErrNotEnrolled) {
			return e, fmt.Errorf("inspect the existing Worker enrollment: %w", err)
		}
	}
	e.rawURL, e.rawWords = e.HubURL, e.HubWords
	if e.Name == "" {
		e.Name = "(not named yet)"
	}
	if e.HubURL == "" {
		e.HubURL = "(not saved)"
	} else {
		e.HubURL = safeURL(e.HubURL)
	}
	if e.HubWords == "" {
		e.HubWords = "(none saved)"
	}
	return e, nil
}

// runWorkerUpReplace is "worker up --server <url>" with --replace, --keep or
// --interactive-replace (explicit) and an invitation code or a registration.
// handled is false when the caller continues with the ordinary enrollment.
func runWorkerUpReplace(cmd *cobra.Command, deps workerUpDeps, det service.Detection, asUser string, configureOnly, explicit bool) (handled bool, err error) {
	ctx := cmdContext(cmd)
	out := cmd.OutOrStdout()
	stderr := deps.run.stderr
	if stderr == nil {
		stderr = cmd.ErrOrStderr()
	}
	if configureOnly {
		if explicit {
			return true, errors.New("replacement flags do not work with --configure-only: the command does not start the new Worker")
		}
		return false, nil
	}
	if !explicit && deps.targetEnv.EUID == 0 {
		return false, nil
	}
	target, err := service.ResolveTarget(deps.targetEnv, asUser)
	if err != nil {
		return true, err
	}
	lookupEnv := deps.run.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	reg := deps.registry()
	pe := targetPathEnv(deps, target, lookupEnv)
	stateDir, err := pe.StateDir()
	if err != nil {
		return true, err
	}
	plain := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	stateRes, err := plain.Resolve(config.KeyStateDir)
	if err != nil {
		return true, err
	}
	explicitState := stateRes.Source != config.SourceDefault
	if explicitState {
		if stateDir, err = filepath.Abs(stateRes.Value); err != nil {
			return true, fmt.Errorf("setting %q: %w", config.KeyStateDir, err)
		}
	}
	// The incumbent may keep its state elsewhere than the default: the live
	// Worker says where, and so does the directory pinned in its service. That
	// directory is the one that is asked about and replaced, never silently
	// switched away from.
	var incumbent []string
	if deps.replace.incumbentDirs != nil {
		incumbent = deps.replace.incumbentDirs(ctx, target)
	}
	canon := func(dir string) (string, error) { return canonicalStateDir(dir, deps.replace) }
	realStateDir, err := canon(stateDir)
	if err != nil {
		return true, err
	}
	if realStateDir != stateDir {
		if err := cmd.Flags().Set("state-dir", realStateDir); err != nil {
			return true, err
		}
		stateDir = realStateDir
	}
	for _, d := range incumbent {
		real, err := canon(d)
		if err != nil {
			return true, err
		}
		if real == stateDir {
			continue
		}
		if explicitState {
			return true, fmt.Errorf("a Worker is set up for this account with its state in %s, but the command names %s; nothing was changed. "+
				"Run it again with --state-dir %s to replace that Worker", real, stateDir, real)
		}
		if err := cmd.Flags().Set("state-dir", real); err != nil {
			return true, err
		}
		stateDir, explicitState = real, true
	}

	privilegedForAnotherUser := deps.targetEnv.EUID == 0 && target.UID > 0
	if deps.targetEnv.EUID == 0 && !privilegedForAnotherUser {
		if _, err := os.Stat(stateDir); err == nil {
			if err := identity.CheckPrivateDir(stateDir); err != nil {
				return true, fmt.Errorf("inspect the root Worker's state: %w", err)
			}
		}
	}
	if relative, err := filepath.Rel(stateDir, target.Home); err == nil && relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return true, fmt.Errorf("the Worker state directory %s contains the account home. Use a dedicated state directory", stateDir)
	}
	// Check the parent even when the state directory is absent. Another
	// replacement can be between moving the old tree and creating the new one.
	parent := filepath.Dir(stateDir)
	if _, err := os.Stat(parent); err == nil && !privilegedForAnotherUser {
		unlock, err := lockConfigFileContext(ctx, filepath.Join(parent, ".minion-replace.lock"))
		if err != nil {
			return true, err
		}
		defer unlock()
	}
	if privilegedForAnotherUser {
		// Do not traverse an unprivileged user's profile as root. A fresh
		// setup uses the ownership-checked normal Worker up path.
		paths := registrationFiles(target)
		paths = append(paths, filepath.Join(stateDir, workerConfigName), filepath.Join(stateDir, store.DBFile),
			filepath.Join(stateDir, agent.WorkerKeyFile), filepath.Join(stateDir, agent.LifecycleLockFile))
		for _, path := range paths {
			if _, err := os.Lstat(path); err == nil {
				if boolFlag(cmd, "keep") {
					_, _ = fmt.Fprintln(out, "Nothing was changed: the existing Worker stays as it is.")
					return true, errReplaceDeclined
				}
				return true, fmt.Errorf("a Worker is already set up for %s. Review and reset its profile from that account before installing a system service", target.User)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return true, err
			}
		}
	}
	old := existingWorker{Account: target.User, StateDir: stateDir}
	if !privilegedForAnotherUser {
		old, err = inspectExisting(ctx, deps.replace, target.User, stateDir)
	}
	if err != nil {
		return true, err
	}
	// An invitation code: the Hub address is the one of this command (flag
	// or environment), and the code authenticates the Hub key.
	hub, err := config.ResolveWorkerHub(plain)
	if err != nil {
		return true, err
	}
	newHub, newWords := hub.Server, "checked with the invitation code"
	if deps.code != nil && deps.code.registerFlag {
		// Self-registration (epic E2): verified TLS or --hub-fingerprint.
		newWords = "checked by its certificate when this Worker registers"
	}
	if m, err := agent.ParseHubExpectation(hub.Fingerprint); err == nil && m.Words() != "" {
		newWords = m.Words()
	}
	if !old.present() || (!explicit && (old.sameHub(newHub, newWords) || (!old.Configured && !old.Enrolled && !old.HasKey))) {
		return false, nil
	}
	_, _ = fmt.Fprintf(out, "A Minion Worker is already set up here:\n  Account:    %s\n  State path: %s\n  Name:       %s\n  Hub:        %s\n  Hub key:    %s\n  State:      %s\n",
		old.Account, old.StateDir, old.Name, old.HubURL, old.HubWords, old.states())

	yes, err := decideReplace(ctx, cmd, deps.replace, out, newHub, newWords)
	if err != nil {
		return true, err
	}
	if !yes {
		_, _ = fmt.Fprintln(out, "Nothing was changed: the existing Worker stays as it is.")
		return true, errReplaceDeclined
	}
	// The invitation code is read before the old Worker is stopped or its
	// profile moved: without one nothing changes.
	if err := deps.code.read(ctx, cmd); err != nil {
		return true, err
	}
	return true, replaceTransaction(cmd, deps, det, asUser, configureOnly, old, target, stderr)
}

// refuseOtherIncumbent runs before a "worker up --server" without --replace,
// --keep or --interactive-replace enrolls or saves anything (the tray, for
// example). When the Worker that runs or is installed for this account keeps
// its state in another directory than the one this command would use (a
// custom state directory, pinned in its service or Windows Run entry), the
// command would set up a second Worker beside it and take its service over.
// It stops instead and names that directory; nothing is changed.
func refuseOtherIncumbent(cmd *cobra.Command, deps workerUpDeps, asUser string) error {
	if deps.replace.incumbentDirs == nil {
		return nil
	}
	lookupEnv := deps.run.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	reg := deps.registry()
	plain := &config.Resolver{Registry: reg, Role: config.ScopeWorker, Flags: changedFlags{cmd: cmd, reg: reg}, LookupEnv: lookupEnv}
	if hub, err := config.ResolveWorkerHub(plain); err != nil || hub.Server == "" {
		return nil // no new Hub is named: nothing is set up for another Hub
	}
	target, err := service.ResolveTarget(deps.targetEnv, asUser)
	if err != nil || (deps.targetEnv.EUID == 0 && target.UID > 0) {
		return nil // the plain set-up reports it; root does not read another account's profile
	}
	stateDir, err := targetPathEnv(deps, target, lookupEnv).StateDir()
	if err != nil {
		return nil
	}
	if res, err := plain.Resolve(config.KeyStateDir); err == nil && res.Source != config.SourceDefault {
		// A state directory that is named (flag, environment or configuration) is the person's
		// choice of a Worker, as in v0.33.0; the check is for a set-up that falls back to the default.
		return nil
	}
	if real, err := canonicalStateDir(stateDir, deps.replace); err == nil {
		stateDir = real
	}
	ctx := cmdContext(cmd)
	for _, d := range deps.replace.incumbentDirs(ctx, target) {
		real, err := canonicalStateDir(d, deps.replace)
		if err != nil || real == stateDir {
			continue
		}
		old, err := inspectExisting(ctx, deps.replace, target.User, real)
		if err != nil || (!old.Configured && !old.Enrolled && !old.HasKey) {
			continue
		}
		return fmt.Errorf("a Worker is set up for this account with its state in %s, but this command would set up a Worker in %s; nothing was changed. "+
			"Run it again with --state-dir %s, and with --replace or --keep to decide about that Worker", real, stateDir, real)
	}
	return nil
}

// errReplaceDeclined is returned by the flow when the person kept the existing
// Worker: it is a success for the exit status ("worker up" maps it to 0), and
// the installer tells it from a finished join by a marker on standard output.
var errReplaceDeclined = errors.New("replacement declined")

// declinedMarker is the line "worker up" prints after a decline, for install.sh.
const declinedMarker = "minion: join skipped: existing Worker kept"

// canonicalStateDir resolves symlinks of an existing state directory once and
// refuses one the user does not control (a link to a place others can change).
func canonicalStateDir(dir string, d replaceDeps) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if info, statErr := os.Lstat(dir); statErr == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("the Worker state path %s is a link to a missing directory", dir)
		}
		return dir, nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve the state directory %s: %w", dir, err)
	}
	if real != dir && !d.isOwned(real) {
		return "", fmt.Errorf("the state directory %s is a link to %s, which you do not control; nothing was changed", dir, real)
	}
	return real, nil
}

// decideReplace answers the question from the flags or, without one, on the
// terminal. Without either it refuses and names the flags. The read ends with
// ctx (Ctrl-C): the terminal is closed and the command stops with status 130.
func decideReplace(ctx context.Context, cmd *cobra.Command, d replaceDeps, out io.Writer, newHub, newWords string) (bool, error) {
	switch {
	case boolFlag(cmd, "replace"):
		return true, nil
	case boolFlag(cmd, "keep"):
		return false, nil
	}
	tty, err := d.openTTY()
	if err != nil {
		return false, errors.New("a Worker is already set up here and there is no terminal to ask on; nothing was changed. " +
			"Run the command again with --replace to replace it with the new Hub, or --keep to leave it as it is")
	}
	defer func() { _ = tty.Close() }()
	if _, err := fmt.Fprintf(tty, "The Hub it is enrolled with is asked to remove it for good; while that Hub cannot be reached, "+
		"the request is repeated until it answers.\nReplace it with %s (Hub key: %s)? [y/N] ", newHub, newWords); err != nil {
		return false, err
	}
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
		_, _ = fmt.Fprintln(out)
		return false, &exitCodeError{130}
	case a := <-ch:
		if ctx.Err() != nil {
			return false, &exitCodeError{130}
		}
		if a.err != nil {
			return false, nil // no answer is No
		}
		switch strings.ToLower(strings.TrimSpace(a.line)) {
		case "y", "yes":
			return true, nil
		}
		return false, nil
	}
}

// readTTYLine reads up to the first newline, one byte at a time.
func readTTYLine(r io.Reader) (string, error) {
	var buf []byte
	one := make([]byte, 1)
	for len(buf) < 256 {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return string(buf), nil
			}
			buf = append(buf, one[0])
		}
		if err != nil {
			if len(buf) > 0 && errors.Is(err, io.EOF) {
				return string(buf), nil
			}
			return "", err
		}
	}
	return string(buf), nil
}

// replaceTransaction stops the old Worker, keeps a copy of its profile, clears
// the trust settings, joins, and either commits or restores.
func replaceTransaction(cmd *cobra.Command, deps workerUpDeps, det service.Detection, asUser string, configureOnly bool, old existingWorker, target service.Target, stderr io.Writer) (err error) {
	ctx := cmdContext(cmd)
	out := cmd.OutOrStdout()
	rd := deps.replace
	backup := old.StateDir + replaceBackupSuffix
	original := filepath.Join(backup, "original")
	if _, err := os.Lstat(backup); err == nil {
		return fmt.Errorf("an earlier replacement left %s. Check for an original profile at %s before running this command again",
			backup, original)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	wasLive := old.Live
	regSnap := snapFiles(registrationFiles(target))
	restoreRegistration := func() error { return nil }
	if rd.restoreRegistration != nil {
		var err error
		restoreRegistration, err = rd.restoreRegistration()
		if err != nil {
			return fmt.Errorf("read the Worker registration: %w", err)
		}
	}
	if wasLive {
		if err := rd.stop(ctx, out); err != nil {
			return fmt.Errorf("the old Worker could not be stopped, nothing was changed: %w", err)
		}
		if !rd.waitState(old.StateDir, false) {
			return errors.New("the old Worker still holds its state after it was asked to stop; nothing was changed. Stop it with: minion worker down")
		}
	}
	// restart brings the old Worker back the way it was launched and reports
	// only what it verified.
	restart := func(ctx context.Context) string {
		rd.reloadUnits(ctx)
		if !wasLive {
			return ""
		}
		switch serr := rd.start(ctx, out); {
		case errors.Is(serr, errNotInstalled):
			return "It was running in the foreground, so nothing can start it for you: run `minion worker up --foreground` to start it again."
		case serr != nil:
			return fmt.Sprintf("It could not be started again (%v): run `minion worker start`.", serr)
		}
		if !rd.waitState(old.StateDir, true) {
			return "It did not come back within 15 seconds: check it with `minion worker status`."
		}
		return "The old Worker is running again."
	}
	// The enrollment lock of the profile is held from here until the new
	// profile is prepared, across the move of the directory (A1-19): an
	// enrollment of another process that waits for it continues only once
	// the new profile is complete, and then in it.
	lock, err := agent.LockEnrollmentOf(ctx, old.StateDir)
	if err != nil {
		restart(ctx)
		return fmt.Errorf("could not take the enrollment lock of the old profile, nothing was changed: %w", err)
	}
	defer func() { lock.Release() }()
	// A revocation that an interrupted reset staged in the old profile is
	// settled against its enrollment first (P6): the copy for the new Worker
	// must not carry it, because there it would find no enrollment and retire
	// the identity that a failed replacement restores.
	if err := settleStagedRevocations(ctx, old.StateDir, lock); err != nil {
		lock.Release()
		restart(ctx)
		return fmt.Errorf("the revocations an interrupted reset left in the old profile could not be settled, nothing was changed: %w", err)
	}
	// The old owner's published usage must not outlive the profile: clear it
	// while the old directory is still in place (the public claim follows the
	// directory's identity, which the move below keeps for the copy only).
	if err := rd.clearPublishedFiles(old.StateDir); err != nil {
		lock.Release()
		restart(ctx)
		return fmt.Errorf("the published presence files of the old Worker could not be removed, nothing was changed: %w", err)
	}
	if err := os.Mkdir(backup, 0o700); err != nil {
		lock.Release()
		restart(ctx)
		return fmt.Errorf("could not keep a copy of the old profile: %w", err)
	}
	// On Unix keep the existing lifecycle inode locked across the move. On
	// Windows the open lock file would prevent renaming its directory.
	move := func() error {
		if runtime.GOOS != "windows" {
			lc, err := agent.LockLifecycle(old.StateDir)
			if err != nil {
				return err
			}
			defer func() { _ = lc.Close() }()
		}
		lock.BeforeDirRename()
		return os.Rename(old.StateDir, original)
	}
	if err := move(); err != nil {
		lock.Release()
		_ = os.Remove(backup)
		restart(ctx)
		return fmt.Errorf("could not preserve the original Worker profile: %w", err)
	}
	// locked tells whether this process still holds the enrollment lock; it
	// is let go once the new profile is complete.
	locked := true
	rollback := func(cause error) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		// The enrollment lock is held until the candidate is gone: an
		// enrollment that waits for it must not commit into the directory
		// that is about to be deleted, and continues in the restored one.
		// The new Worker may hold it while it enrolls; then it is taken once
		// that Worker is stopped.
		if !locked {
			lctx, lcancel := context.WithTimeout(ctx, 10*time.Second)
			if l, lerr := agent.LockEnrollmentOf(lctx, old.StateDir); lerr == nil {
				lock, locked = l, true
			}
			lcancel()
		}
		// Whatever the failed join started (a unit, a login entry, a launchd
		// agent) stops first, so that nothing serves the new Hub from the
		// directory that is about to be replaced.
		_ = rd.stop(ctx, out)
		if !rd.waitState(old.StateDir, false) {
			return fmt.Errorf("%w; the new Worker could not be stopped, so the old profile was NOT restored: its copy is in %s", cause, original)
		}
		if !locked {
			l, lerr := agent.LockEnrollmentOf(ctx, old.StateDir)
			if lerr != nil {
				return fmt.Errorf("%w; the enrollment lock could not be taken (%v), so the old profile was NOT restored: its copy is in %s", cause, lerr, original)
			}
			lock, locked = l, true
		}
		// The failed candidate may have received usage from the Hub already; its
		// public copy must not outlive it.
		candidateErr := rd.clearPublishedFiles(old.StateDir)
		if runtime.GOOS == "windows" {
			// The open LockFileEx file would keep the directory from being
			// renamed; a process that waits for it keeps the rename from
			// happening instead.
			lock.Release()
		}
		if rerr := restoreTree(original, old.StateDir); rerr != nil {
			return fmt.Errorf("%w; the old profile could NOT be restored (%v): its copy is in %s, move it back over %s", cause, rerr, original, old.StateDir)
		}
		if candidateErr != nil {
			// The public claim follows the directory's identity, which the
			// restore changed: finish the candidate's cleanup through the
			// directory restoreTree set aside, which still has it.
			candidateErr = rd.clearPublishedFiles(filepath.Join(filepath.Dir(original), "candidate"))
		}
		_ = os.RemoveAll(backup)
		lock.Release()
		if candidateErr != nil {
			_, _ = fmt.Fprintf(stderr, "The published files of the failed new Worker could not be removed (%v); they stay readable until they are cleared.\n", candidateErr)
		}
		// The restored snapshot carries the old published files; they belong to
		// the pairing the replacement ended and are not brought back.
		if cerr := rd.clearPublishedFiles(old.StateDir); cerr != nil {
			_, _ = fmt.Fprintf(stderr, "The published files of the old Worker could not be removed (%v); run `minion worker reset` to clear them.\n", cerr)
		}
		if rerr := errors.Join(restoreFiles(regSnap), restoreRegistration()); rerr != nil {
			_, _ = fmt.Fprintf(stderr, "The old service registration could not be restored (%v); run `minion worker up` for the old Hub.\n", rerr)
		}
		msg := restart(ctx)
		_, _ = fmt.Fprintf(stderr, "The join failed and the old Worker profile was restored. %s\n", msg)
		return fmt.Errorf("%w; the old Worker was kept", cause)
	}
	if err := copyTree(original, old.StateDir, func() error { return lock.Relocate(ctx, original, old.StateDir) }); err != nil {
		return rollback(fmt.Errorf("preparing the new profile failed: %w", err))
	}
	if err := resetForJoin(ctx, old.StateDir, lock); err != nil {
		return rollback(fmt.Errorf("clearing the old profile failed: %w", err))
	}
	// The old identity becomes a pending revocation of the new profile before
	// the new Worker starts, held back while the copy exists: an exit at any
	// point leaves it with the profile that stays. The enrollment is read from
	// the stopped copy, not from before the confirmation: the old Worker may
	// have paired meanwhile.
	leaving, err := keepLeavingIdentity(ctx, original, old.StateDir)
	if err != nil {
		return rollback(fmt.Errorf("the old Hub could not be prepared to remove the old Worker: %w", err))
	}
	// The new profile is complete: the new Worker service takes the lock.
	lock.Release()
	locked = false
	_, _ = fmt.Fprintln(out, "Replacing the Worker: the old profile is kept until the new Worker is live.")
	deps.requireLive = true
	lookupEnv := deps.run.lookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	deps.run.lookupEnv = func(name string) (string, bool) {
		for _, key := range replaceClearKeys[1:] {
			if setting, ok := deps.registry().Lookup(key); ok && name == setting.EnvName() {
				return "", false
			}
		}
		return lookupEnv(name)
	}
	if err := installWorkerService(cmd, deps, det, asUser, configureOnly); err != nil {
		return rollback(err)
	}
	// The commit: the copy is renamed away in one step, which releases the
	// revocation of the old identity to the new Worker service (P6).
	done := backup + ".done"
	if err := os.Rename(backup, done); err != nil {
		done = backup
	}
	if err := os.RemoveAll(done); err != nil {
		_, _ = fmt.Fprintf(stderr, "The new Worker is live. The old profile copy %s could not be deleted (%v); delete it yourself.\n", done, err)
	}
	_, _ = fmt.Fprintln(out, "The Worker was replaced.")
	if leaving != "" {
		tellOldHub(ctx, out, rd.hubDialer, old.StateDir, leaving, old.Name)
	}
	return nil
}

// settleStagedRevocations runs [agent.ReconcileStagedRevocations] on the
// stopped profile dir, whose enrollment lock the caller holds; a profile
// without a database was never paired.
func settleStagedRevocations(ctx context.Context, dir string, lock *agent.EnrollmentLock) error {
	if _, err := os.Stat(filepath.Join(dir, store.DBFile)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	st, err := store.OpenReadOnlyContext(ctx, dir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return agent.ReconcileStagedRevocationsLocked(ctx, st, dir, lock)
}

// keepLeavingIdentity keeps the identity enrolled in the old profile copy from
// as a pending revocation of the profile in to, with the reason replace, and
// returns its fingerprint. It returns "" when the copy holds no enrollment, and
// an error when it holds one whose identity could not be kept (its key or Hub
// address cannot be read, or the record could not be saved).
func keepLeavingIdentity(ctx context.Context, from, to string) (string, error) {
	rec, ok, err := func() (agent.RetiredIdentity, bool, error) {
		if _, err := os.Stat(filepath.Join(from, store.DBFile)); errors.Is(err, fs.ErrNotExist) {
			return agent.RetiredIdentity{}, false, nil // never paired
		}
		st, err := store.OpenReadOnlyContext(ctx, from)
		if err != nil {
			return agent.RetiredIdentity{}, false, err
		}
		defer func() { _ = st.Close() }()
		rec, ok, err := agent.LeavingIdentity(ctx, st, from, ops.RetireReasonReplace)
		if err == nil && !ok {
			switch _, lerr := st.LoadEnrollment(ctx); {
			case errors.Is(lerr, store.ErrNotEnrolled):
			case lerr != nil:
				err = fmt.Errorf("read the enrollment: %w", lerr)
			default:
				err = errors.New("the old profile is enrolled, but its Worker key or Hub address cannot be read")
			}
		}
		return rec, ok, err
	}()
	if err == nil && ok {
		err = agent.NewRetiredStore(to).Add(rec)
	}
	if err != nil || !ok {
		return "", err
	}
	return rec.Fingerprint(), nil
}

// resetForJoin clears the profile for a new Hub: the pairing, the share
// choice, the Worker key and the Hub settings of the config file (what
// "worker reset" does), and also every setting that ties the profile to the old
// Hub (replaceClearKeys), and the pause marker, which "worker reset" keeps.
// The caller holds the enrollment lock of stateDir.
func resetForJoin(ctx context.Context, stateDir string, enrollLock *agent.EnrollmentLock) error {
	lock, err := agent.LockLifecycle(stateDir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	st, err := store.OpenContext(ctx, stateDir)
	if err != nil {
		return fmt.Errorf("open the Worker state in %s: %w", stateDir, err)
	}
	defer func() { _ = st.Close() }()
	cfgPath := filepath.Join(stateDir, workerConfigName)
	if _, err := agent.ResetWorker(ctx, agent.ResetOptions{StateDir: stateDir, ConfigPath: cfgPath, Store: st, EnrollmentLock: enrollLock}); err != nil {
		return err
	}
	cfg, err := config.LoadFile(cfgPath)
	if err != nil {
		return err
	}
	changed := false
	for _, k := range replaceClearKeys {
		if _, ok, _ := cfg.Lookup(k); ok {
			cfg.Delete(k)
			changed = true
		}
	}
	if changed {
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("write the config file: %w", err)
		}
	}
	if err := os.Remove(filepath.Join(stateDir, agent.PauseFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the pause marker: %w", err)
	}
	return nil
}

// copyTree clones the stopped profile into a new private state directory.
// Sockets and other special files are skipped. Links are copied as links. The
// files of the enrollment lock are not copied: created runs right after dst
// is made, before anything is copied, and gives dst its lock.
func copyTree(src, dst string, created func() error) error {
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	if err := store.ProtectStateDir(dst); err != nil {
		return err
	}
	if created != nil {
		if err := created(); err != nil {
			return err
		}
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		// The published presence files (record, usage document) are not part of
		// the profile: the replacement must not keep a copy of owner data.
		if d.IsDir() && rel == "presence" {
			return fs.SkipDir
		}
		if !d.IsDir() && agent.IsEnrollmentLockFile(rel) {
			return nil
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.Mkdir(to, 0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, to)
		case info.Mode().IsRegular():
			return copyFile(p, to, info.Mode().Perm())
		}
		return nil
	})
}

func copyFile(src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// restoreTree puts backup back as dir.
func restoreTree(backup, dir string) error {
	if info, err := os.Stat(backup); err != nil || !info.IsDir() {
		return fmt.Errorf("backup is unavailable: %s", backup)
	}
	candidate := filepath.Join(filepath.Dir(backup), "candidate")
	if err := os.Rename(dir, candidate); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(backup, dir); err != nil {
		_ = os.Rename(candidate, dir)
		return err
	}
	return nil
}
