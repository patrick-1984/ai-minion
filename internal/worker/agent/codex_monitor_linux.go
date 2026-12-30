//go:build linux && !android

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

const codexMonitorRefresh = 30 * time.Second

// codexMonitorRestoreMax is the longest time between two tries to start a
// reader again (restore).
const codexMonitorRestoreMax = 15 * time.Minute
const maxCodexMonitorLeases = 8
const codexRemoteControlOff = "CODEX_INTERNAL_APP_SERVER_REMOTE_CONTROL_DISABLED"

// codexMonitorBeat is codexMonitorRefresh; tests shorten it.
var codexMonitorBeat = codexMonitorRefresh

// A lease has one local foreground caller and one dedicated stdio child. No
// terminal input or remote request is ever relayed to the child.
type codexMonitorRegistry struct {
	mu     sync.Mutex
	leases map[string]*codexOwnedMonitor
}

type codexOwnedMonitor struct {
	ctx    context.Context
	worker string
	owner  string
	grant  string
	pane   monitorSession
	pkg    codexMaintenanceInstall

	mu      sync.Mutex
	child   *codexMonitorChild
	account ops.UsageAccount
	summary atomic.Pointer[codexMonitorObservation]
	handoff atomic.Bool
	stopped chan struct{}
	// The next try to start the reader again and the wait after it.
	restoreAt    time.Time
	restoreAfter time.Duration
}

type codexMonitorObservation struct {
	account ops.UsageAccount
	readAt  time.Time
	child   *codexMonitorChild
}

type codexMonitorChild struct {
	process  *os.Process
	birth    string
	binary   os.FileInfo
	version  string
	started  time.Time
	stdin    *os.File
	stdout   *os.File
	pipe     codexStatusPipe
	sequence int
	done     chan struct{}
	exitErr  error // published by closing done
	disabled bool  // updated only by the owner of the stdio request lock
	unsafe   bool  // a non-disabled state cannot be recovered in this child
	// failed: the exchange with this child broke off (a request timed out
	// or was not answered as expected). Its scanner and encoder keep such
	// an error for good, so this child answers nothing any more. Updated
	// only by the owner of the stdio request lock.
	failed bool
}

func (registry *codexMonitorRegistry) open(ctx context.Context, e *Executor, rq localapi.Request, progress func(json.RawMessage)) (json.RawMessage, error) {
	if args := bytes.TrimSpace(rq.Args); len(args) != 0 && !bytes.Equal(args, []byte("null")) && !bytes.Equal(args, []byte("{}")) {
		return nil, apiErr(proto.CodeInvalidArgument, "", "the dedicated Codex monitor takes no request arguments")
	}
	pane, raw, ok := e.dedicatedCodexCaller(ctx, rq)
	if !ok {
		return nil, apiErr(proto.CodeForbidden, "", "run codex-monitor in a foreground pane on this Worker's tmux server")
	}
	reader, ok := e.state.(monitorGrantReader)
	worker, owner := e.policy.WorkerID(), e.policy.OwnerID()
	if !ok || worker == "" || owner == "" || e.usageRestricted.Load() != nil {
		return nil, apiErr(proto.CodeForbidden, "", "the Worker needs an approved usage enrollment")
	}
	grant, err := reader.UsageMonitorGrantID(ctx, worker, owner)
	if err != nil || grant == "" {
		return nil, apiErr(proto.CodeForbidden, "", "the Worker needs an approved usage enrollment")
	}
	pkg, ok := dedicatedCodexInstall(pane.process, raw)
	if !ok {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "use a supported user-local Codex package and a profile without custom Codex settings")
	}
	lease := &codexOwnedMonitor{ctx: ctx, stopped: make(chan struct{}, 1), worker: worker, owner: owner, grant: grant, pane: pane, pkg: pkg}
	if !registry.register(lease) {
		return nil, apiErr(proto.CodeConflict, "", "a dedicated monitor already uses this pane or installation")
	}
	defer registry.unregister(lease)
	defer lease.close()
	lease.mu.Lock()
	started := lease.launch(ctx, "", "")
	lease.mu.Unlock()
	if !started {
		return nil, apiErr(proto.CodeConflict, "", "the supported dedicated Codex process could not verify a subscription login")
	}
	if progress != nil {
		progress(json.RawMessage(`{"status":"ready"}`))
	}
	tick := time.NewTicker(codexMonitorBeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return json.RawMessage(`{}`), nil
		case <-lease.stopped:
			return nil, apiErr(proto.CodeConflict, "", "the dedicated Codex reader stopped. Check the subscription and run minion worker codex-monitor again")
		case <-tick.C:
			if !e.validCodexLease(ctx, lease) {
				return nil, apiErr(proto.CodeForbidden, "", "the foreground monitor lease or enrollment ended")
			}
			lease.refresh(ctx)
			lease.restore(ctx)
		}
	}
}

func (e *Executor) dedicatedCodexCaller(ctx context.Context, rq localapi.Request) (monitorSession, []byte, bool) {
	c := callerPane{Pane: rq.Pane, Socket: rq.TmuxSocket, ServerPID: rq.TmuxServerPID, SocketUnknown: rq.TmuxSocketUnknown, PeerPID: rq.PeerPID}
	if c.PeerPID <= 1 || !filepath.IsAbs(c.Socket) || c.ServerPID <= 0 || !e.servesTmuxServer(c.Socket) {
		return monitorSession{}, nil, false
	}
	name := e.sourceSession(ctx, c)
	host, ok := e.monitorHost()
	if !ok || name == "" {
		return monitorSession{}, nil, false
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return monitorSession{}, nil, false
	}
	for _, s := range sessions {
		if s.Name != name || s.Instance == "" || s.HostID == "" || s.Created.IsZero() {
			continue
		}
		pane, ok := s.ActivePane()
		if !ok || pane.Ref.ID != c.Pane || !codexLeaseForeground(ctx, c.PeerPID, pane.Ref.PID) {
			return monitorSession{}, nil, false
		}
		birth := agentdetect.ProcessBirth(c.PeerPID)
		dir := openOwnedProc(c.PeerPID)
		if dir == nil || birth == "" {
			if dir != nil {
				_ = dir.Close()
			}
			return monitorSession{}, nil, false
		}
		raw, read := readProcFile(dir, "environ", processEnvLimit)
		unsafe := protectedHarnessProcess(dir, raw)
		_ = dir.Close()
		if !read || unsafe || !usageCodexDedicatedEnv(raw) || agentdetect.ProcessBirth(c.PeerPID) != birth {
			return monitorSession{}, nil, false
		}
		home := procEnvValue(raw, "HOME")
		profile := sessionUsageProfile("codex", filterProcessEnv(raw))
		if !ownedMaintenanceDir(home) || !ownedMaintenanceDir(profile) {
			return monitorSession{}, nil, false
		}
		return monitorSession{session: s, pane: pane.Ref, process: monitorProcess{pid: c.PeerPID, birth: birth, profile: profile, home: home, processHome: home}}, raw, true
	}
	return monitorSession{}, nil, false
}

func codexLeaseForeground(ctx context.Context, peerPID, panePID int) bool {
	ps, err := (agentdetect.ProcSource{}).Ancestors(ctx, peerPID, panePID)
	if err != nil || len(ps) == 0 {
		return false
	}
	peer, root := ps[0], ps[len(ps)-1]
	return root.PID == panePID && peer.PID == peerPID && peer.Running() && peer.Foreground() &&
		peer.TTY != "" && peer.TTY == root.TTY && peer.TPGID == root.TPGID
}

func usageCodexDedicatedEnv(raw []byte) bool {
	return !hasMonitorEnv(raw, "OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_AUTH_TOKEN", "CODEX_ACCESS_TOKEN",
		"CODEX_APP_SERVER_URL", "CODEX_REMOTE_CONTROL", "LD_PRELOAD", "LD_LIBRARY_PATH")
}

func dedicatedCodexInstall(process monitorProcess, raw []byte) (codexMaintenanceInstall, bool) {
	if !dedicatedCodexProfileAllowed(process.profile) {
		return codexMaintenanceInstall{}, false
	}
	if candidate, ok := standaloneCodexInstall(process, raw); ok {
		if !standaloneDedicatedProfileAllowed(process.profile) {
			return codexMaintenanceInstall{}, false
		}
		return candidate, true
	}
	link, _ := ownedStandaloneLink(filepath.Join(process.processHome, ".local", "bin", "codex"))
	if procEnvValue(raw, "CODEX_INSTALL_DIR") != "" || standaloneCodexLauncher(link) {
		return codexMaintenanceInstall{}, false
	}
	for _, candidate := range codexMaintenanceCandidates(process.home) {
		if candidate.supportsNPMConfig(raw) && candidate.launcherOK() {
			return candidate, true
		}
	}
	return codexMaintenanceInstall{}, false
}

func (m *codexOwnedMonitor) standaloneLeaseInstallCurrent(current monitorSession) bool {
	if !m.pkg.standalone() {
		return true
	}
	p := current.process
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	raw, read := readProcFile(dir, "environ", processEnvLimit)
	if !read || protectedHarnessProcess(dir, raw) || agentdetect.ProcessBirth(p.pid) != p.birth || !standaloneDedicatedProfileAllowed(p.profile) {
		return false
	}
	fresh, ok := standaloneCodexInstall(p, raw)
	return ok && fresh == m.pkg
}

func standaloneDedicatedProfileAllowed(profile string) bool {
	_, err := os.Lstat(filepath.Join(profile, "hooks.json"))
	return errors.Is(err, os.ErrNotExist) && dedicatedCodexProfileAllowed(profile)
}

func dedicatedCodexProfileAllowed(profile string) bool {
	if !ownedMaintenanceDir(profile) {
		return false
	}
	for _, path := range []string{filepath.Join(profile, "config.toml"), filepath.Join(profile, "requirements.toml"),
		"/etc/codex/config.toml", "/etc/codex/requirements.toml", "/etc/codex/managed_config.toml"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

func dedicatedCodexCapabilities(ctx context.Context, exe *os.File, release string) bool {
	if _, ok := stableHarnessVersion(release); !ok || compareHarnessVersions(release, "0.178.0") < 0 {
		return false
	}
	info, err := exe.Stat()
	if err != nil || !ownedNativeBinary(info) {
		return false
	}
	// The bytes are an early capability gate on the opened executable. A
	// fresh protocol notification must independently attest that the marker
	// is actually effective in this process.
	marker, stdio := []byte(codexRemoteControlOff), []byte("stdio://")
	buf := make([]byte, 256<<10)
	reader := io.NewSectionReader(exe, 0, info.Size())
	var offset int
	var haveMarker, haveStdio bool
	for ctx.Err() == nil {
		n, err := reader.Read(buf[offset:])
		data := buf[:offset+n]
		haveMarker = haveMarker || bytes.Contains(data, marker)
		haveStdio = haveStdio || bytes.Contains(data, stdio)
		if haveMarker && haveStdio {
			return true
		}
		if err != nil {
			return false
		}
		offset = copy(buf, data[max(0, len(data)-len(marker)):])
	}
	return false
}

func (r *codexMonitorRegistry) register(m *codexOwnedMonitor) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.leases == nil {
		r.leases = make(map[string]*codexOwnedMonitor)
	}
	if len(r.leases) >= maxCodexMonitorLeases {
		return false
	}
	for _, existing := range r.leases {
		if existing.pane.session.Instance == m.pane.session.Instance ||
			existing.pkg.packageDir == m.pkg.packageDir || existing.pane.process.profile == m.pane.process.profile {
			return false
		}
	}
	r.leases[m.pane.session.Instance] = m
	return true
}

func (r *codexMonitorRegistry) unregister(m *codexOwnedMonitor) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.leases, m.pane.session.Instance)
}

func (r *codexMonitorRegistry) list() []*codexOwnedMonitor {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*codexOwnedMonitor, 0, len(r.leases))
	for _, lease := range r.leases {
		out = append(out, lease)
	}
	return out
}

func (r *codexMonitorRegistry) get(instance string) *codexOwnedMonitor {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leases[instance]
}

func (e *Executor) validCodexLease(ctx context.Context, m *codexOwnedMonitor) bool {
	if ctx.Err() != nil || m.ctx.Err() != nil || agentdetect.ProcessBirth(m.pane.process.pid) != m.pane.process.birth ||
		!codexLeaseForeground(ctx, m.pane.process.pid, m.pane.pane.PID) || e.policy.WorkerID() != m.worker || e.policy.OwnerID() != m.owner ||
		e.usageRestricted.Load() != nil || !dedicatedCodexProfileAllowed(m.pane.process.profile) {
		return false
	}
	r, ok := e.state.(monitorGrantReader)
	if !ok {
		return false
	}
	grant, err := r.UsageMonitorGrantID(ctx, m.worker, m.owner)
	return err == nil && grant == m.grant
}

func (m *codexOwnedMonitor) launch(ctx context.Context, release, accountID string) bool {
	if m.child != nil || ctx.Err() != nil || m.ctx.Err() != nil || !m.pkg.launcherOK() || !dedicatedCodexProfileAllowed(m.pane.process.profile) {
		return false
	}
	f, info, version, ok := m.dedicatedExecutable(ctx, release)
	if !ok {
		return false
	}
	defer func() { _ = f.Close() }()
	return m.launchVerified(ctx, f, info, version, accountID) == ""
}

func (m *codexOwnedMonitor) dedicatedExecutable(ctx context.Context, release string) (*os.File, os.FileInfo, string, bool) {
	f, version, ok := m.pkg.installedBinary(m.pkg.packageDir)
	if !ok {
		return nil, nil, "", false
	}
	info, err := f.Stat()
	if err != nil || release != "" && release != version || m.pkg.standalone() && !m.pkg.verifyStandaloneExecutable(ctx, f, version) ||
		!dedicatedCodexCapabilities(ctx, f, version) ||
		m.pkg.version(ctx, f) != version || !verifyCodexStdioStartup(ctx, f, info, version) {
		_ = f.Close()
		return nil, nil, "", false
	}
	return f, info, version, true
}

// launchVerified starts the reader and returns "" once it reported the
// account; "changed" when that is another account than accountID, and
// "unavailable" for everything that another try may not meet again.
func (m *codexOwnedMonitor) launchVerified(ctx context.Context, f *os.File, info os.FileInfo, version, accountID string) string {
	if m.child != nil || ctx.Err() != nil || m.ctx.Err() != nil || !dedicatedCodexProfileAllowed(m.pane.process.profile) {
		return "unavailable"
	}
	current, installed, ok := m.pkg.installedBinary(m.pkg.packageDir)
	if !ok {
		return "unavailable"
	}
	currentInfo, err := current.Stat()
	_ = current.Close()
	if err != nil || installed != version || !os.SameFile(info, currentInfo) {
		return "unavailable"
	}
	child := startCodexMonitorChild(f, info, m.pkg.home, m.pane.process.profile, "", version)
	if child == nil {
		return "unavailable"
	}
	m.child = child
	account, err := child.account(ctx, "", true)
	if err != nil || accountID != "" && account.ID != accountID || !child.live() {
		m.summary.Store(nil)
		stop, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		if child.stop(stop) {
			m.child = nil
		}
		if err == nil && accountID != "" && account.ID != accountID {
			return "changed"
		}
		return "unavailable"
	}
	m.publishAccount(account)
	return ""
}

func (m *codexOwnedMonitor) publishAccount(account ops.UsageAccount) {
	m.account = account
	m.summary.Store(&codexMonitorObservation{account: account, readAt: time.Now(), child: m.child})
}

type codexScratch struct{ root, home, profile, tmp string }

func newCodexScratch() (codexScratch, bool) {
	root, err := os.MkdirTemp("", ".minion-codex-probe-")
	if err != nil {
		return codexScratch{}, false
	}
	s := codexScratch{root: root, home: filepath.Join(root, "home"), profile: filepath.Join(root, "profile"), tmp: filepath.Join(root, "tmp")}
	for _, path := range []string{s.home, s.profile, s.tmp} {
		if err := os.Mkdir(path, 0o700); err != nil {
			s.clean()
			return codexScratch{}, false
		}
	}
	return s, true
}

func (s codexScratch) clean() { _ = os.RemoveAll(s.root) }

func verifyCodexStdioStartup(ctx context.Context, file *os.File, info os.FileInfo, version string) bool {
	s, ok := newCodexScratch()
	if !ok {
		return false
	}
	defer s.clean()
	c := startCodexMonitorChild(file, info, s.home, s.profile, s.tmp, version)
	if c == nil {
		return false
	}
	_, err := c.account(ctx, "", true)
	var auth nativeAuthStatus
	verified := c.disabled && !c.unsafe && errors.As(err, &auth) && auth.status == "signed_out"
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if !c.stop(stop) {
		// Only this disposable, credential-free probe is owned here.
		_ = c.process.Kill()
		return false
	}
	return verified && ctx.Err() == nil
}

func startCodexMonitorChild(file *os.File, info os.FileInfo, home, profile, temporary, version string) *codexMonitorChild {
	cmd := exec.Command("/proc/self/fd/3", "app-server", "--listen", "stdio://")
	cmd.Args[0] = file.Name()
	cmd.ExtraFiles = []*os.File{file}
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + profile, "PATH=/usr/bin:/bin", "TERM=dumb",
		codexRemoteControlOff + "=1"}
	if temporary != "" {
		cmd.Dir = home
		cmd.Env = append(cmd.Env, "TMPDIR="+temporary)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil
	}
	stdin, inOK := input.(*os.File)
	stdout, outOK := output.(*os.File)
	if !inOK || !outOK || cmd.Start() != nil {
		_ = input.Close()
		_ = output.Close()
		return nil
	}
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 128<<10)
	c := &codexMonitorChild{process: cmd.Process, birth: agentdetect.ProcessBirth(cmd.Process.Pid), binary: info, version: version, started: time.Now(),
		stdin: stdin, stdout: stdout, sequence: 2, done: make(chan struct{})}
	c.pipe = codexStatusPipe{scanner: scan, input: json.NewEncoder(stdin), remoteControl: func(status string) {
		if status != "disabled" {
			c.unsafe = true
		}
		c.disabled = status == "disabled"
	}}
	go func() {
		c.exitErr = cmd.Wait()
		close(c.done)
	}()
	return c
}

func (c *codexMonitorChild) live() bool {
	if c == nil || c.birth == "" || closed(c.done) || agentdetect.ProcessBirth(c.process.Pid) != c.birth {
		return false
	}
	f := filepath.Join(procRoot, strconv.Itoa(c.process.Pid), "exe")
	info, err := os.Stat(f)
	return err == nil && os.SameFile(info, c.binary)
}

func (c *codexMonitorChild) account(ctx context.Context, expected string, initialize bool) (ops.UsageAccount, error) {
	if ctx.Err() != nil || !c.live() || c.failed {
		return ops.UsageAccount{}, errors.New("the dedicated Codex monitor is unavailable")
	}
	deadline := time.Now().Add(2 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if c.stdin.SetWriteDeadline(deadline) != nil || c.stdout.SetReadDeadline(deadline) != nil {
		return ops.UsageAccount{}, errors.New("the dedicated Codex monitor cannot bound its account read")
	}
	if initialize {
		if err := initializeCodexAccountPipe(c.pipe); err != nil {
			c.failed = true
			return ops.UsageAccount{}, err
		}
	}
	id := c.sequence
	c.sequence += 2
	account, err := readInitializedCodexAccount(c.pipe, id, expected, time.Now(), true)
	if c.unsafe || !c.disabled {
		c.failed = true
		return ops.UsageAccount{}, errors.New("the dedicated Codex monitor lacks disabled remote-control evidence")
	}
	var auth nativeAuthStatus
	var refused nativeFailure
	if err != nil && !errors.As(err, &auth) && !errors.As(err, &refused) {
		// No answer to this request: neither an account, nor a sign-in
		// state, nor a refusal.
		c.failed = true
	}
	return account, err
}

func (c *codexMonitorChild) stop(ctx context.Context) bool {
	_ = c.stdin.Close()
	select {
	case <-c.done:
		return c.exitErr == nil
	case <-ctx.Done():
		return false
	}
}

func (m *codexOwnedMonitor) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.child == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !m.child.stop(ctx) {
		// The user closed the foreground lease. Retire only the owned child;
		// a handoff to a new release never takes this cancellation path.
		_ = m.child.process.Kill()
	}
}

// End the local lease explicitly when a handoff found another account: this
// lease was opened for the old one, and the terminal must not keep displaying
// "ready" for it.
func (m *codexOwnedMonitor) readerStopped() {
	m.summary.Store(nil)
	select {
	case m.stopped <- struct{}{}:
	default:
	}
}

func (m *codexOwnedMonitor) refresh(ctx context.Context) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.child.live() {
		m.summary.Store(nil)
		return "unavailable"
	}
	account, err := m.child.account(ctx, "", false)
	if err != nil || ctx.Err() != nil {
		m.summary.Store(nil)
		return dedicatedCodexAccountStatus(err)
	}
	if account.ID != m.account.ID {
		m.summary.Store(nil)
		return "changed"
	}
	m.publishAccount(account)
	return ""
}

// restore starts the reader again under the existing lease when its child
// ended or its exchange broke off (codexMonitorChild.failed). Only the
// heartbeat of the lease calls it, right after it verified the lease. The new
// child passes the checks of the first start and must report the account of
// the old one. A handoff whose new reader failed leaves it to this too. The
// first try follows at once; after each try the next one waits longer, up to
// codexMonitorRestoreMax, until a heartbeat finds a reader that answers.
func (m *codexOwnedMonitor) restore(lease context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.child.live() && !m.child.failed {
		m.restoreAt, m.restoreAfter = time.Time{}, 0
		return
	}
	m.summary.Store(nil)
	if lease.Err() != nil || time.Now().Before(m.restoreAt) {
		return
	}
	m.restoreAfter = min(max(2*m.restoreAfter, codexMonitorBeat), codexMonitorRestoreMax)
	m.restoreAt = time.Now().Add(m.restoreAfter)
	if m.child != nil {
		stop, done := context.WithTimeout(lease, 2*time.Second)
		defer done()
		if !m.child.stop(stop) && !closed(m.child.done) {
			if lease.Err() != nil {
				return
			}
			// It does not even notice the end of its input. It is this
			// lease's own metadata reader: it never held a conversation, a
			// prompt or user input, so ending it loses nothing.
			_ = m.child.process.Kill()
			select {
			case <-m.child.done:
			case <-time.After(2 * time.Second):
				return
			}
		}
		m.child = nil
	}
	ctx, cancel := context.WithTimeout(lease, 15*time.Second)
	defer cancel()
	if !m.launch(ctx, "", m.account.ID) && m.child != nil {
		// A child that could not be verified and did not leave at once.
		m.child.failed = true
	}
}

func dedicatedCodexAccountStatus(err error) string {
	var status nativeAuthStatus
	if errors.As(err, &status) && status.status == "signed_out" {
		return "signed_out"
	}
	return "unavailable"
}

func (e *Executor) codexMonitorSummary(ctx context.Context, session term.Session, pane term.PaneRef) (ops.UsageAccount, string, bool) {
	m := e.codexMonitors.get(session.Instance)
	if m == nil || !pane.Same(m.pane.pane) || !e.validCodexLease(ctx, m) {
		return ops.UsageAccount{}, "", false
	}
	observation := m.summary.Load()
	if observation == nil || time.Since(observation.readAt) > 2*codexMonitorRefresh || !m.handoff.Load() && !observation.child.live() {
		return ops.UsageAccount{}, "", false
	}
	return observation.account, m.pane.process.binding(session, pane, "codex"), true
}

func (e *Executor) dedicatedMonitorTarget(ctx context.Context, worker string, target ops.UsageMonitorTarget) (*codexOwnedMonitor, monitorSession, string) {
	if target.Harness != "codex" || !target.Live(time.Now()) {
		return nil, monitorSession{}, ""
	}
	var chosen *codexOwnedMonitor
	for _, m := range e.codexMonitors.list() {
		if worker == m.worker && ops.UsageID("hub-session", worker, usageHostSessionID(m.pane.session)) == target.SessionID {
			chosen = m
			break
		}
	}
	if chosen == nil {
		return nil, monitorSession{}, ""
	}
	if !e.validCodexLease(ctx, chosen) {
		return chosen, monitorSession{}, "unavailable"
	}
	if chosen.pane.process.binding(chosen.pane.session, chosen.pane.pane, "codex") != target.Binding {
		return chosen, monitorSession{}, "changed"
	}
	host, ok := e.monitorHost()
	if !ok {
		return chosen, monitorSession{}, "unavailable"
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return chosen, monitorSession{}, "unavailable"
	}
	for _, s := range sessions {
		if s.Name != target.Name || s.Instance != chosen.pane.session.Instance || s.HostID != chosen.pane.session.HostID {
			continue
		}
		if p, ok := s.ActivePane(); ok && p.Ref.Same(chosen.pane.pane) {
			return chosen, monitorSession{session: s, pane: p.Ref, process: chosen.pane.process, starts: chosen.pane.starts}, ""
		}
	}
	return chosen, monitorSession{}, "unavailable"
}

func (e *Executor) inspectCodexMonitor(ctx context.Context, worker string, target ops.UsageMonitorTarget) (string, bool, bool) {
	m, _, status := e.dedicatedMonitorTarget(ctx, worker, target)
	if m == nil {
		return "", false, false
	}
	if status != "" {
		return status, false, true
	}
	if status := m.refresh(ctx); status != "" {
		return status, false, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.account.ID != target.AccountID || m.account.Provider != target.Provider {
		return "changed", false, true
	}
	return "native", true, true
}

func (e *Executor) codexMonitorLimits(ctx context.Context, accountID string) (ops.UsageAccount, error, bool) {
	for _, m := range e.codexMonitors.list() {
		observation := m.summary.Load()
		if observation == nil || observation.account.ID != accountID || !e.validCodexLease(ctx, m) {
			continue
		}
		if !m.mu.TryLock() {
			return ops.UsageAccount{}, errors.New("the dedicated Codex monitor is busy"), true
		}
		if !m.child.live() {
			m.mu.Unlock()
			return ops.UsageAccount{}, io.EOF, true
		}
		account, err := m.child.account(ctx, accountID, false)
		if err == nil {
			m.publishAccount(account)
		}
		m.mu.Unlock()
		return account, err, true
	}
	return ops.UsageAccount{}, nil, false
}
