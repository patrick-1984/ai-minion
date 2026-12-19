//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type usageMaintenanceHost interface {
	usageMonitorHost
	RestartUsageMonitor(context.Context, term.PaneRef, string, ops.Cursor, string, int, string) error
}

type usageMaintenanceState interface {
	monitorGrantReader
	monitorStateReader
	UsageMaintenanceReceipt(context.Context, string, string) (store.UsageMaintenanceReceipt, error)
	AdvanceUsageMaintenance(context.Context, string, string, store.UsageMaintenanceReceipt, store.UsageMaintenanceReceipt) (bool, error)
}

const (
	maintenanceManaged         = "managed"
	maintenanceProtected       = "protected"
	maintenanceLaunchConfig    = "launch_config"
	maintenanceInstallerLayout = "installer_layout"
)

func maintenanceResult(status, detail string) ops.UsageMaintenanceResult {
	r := ops.UsageMaintenanceResult{Status: status}
	if status == "unsupported" {
		r.Detail = detail
	}
	return r
}

func (e *Executor) registerUsageMaintenance() {
	host, hostOK := e.host.(usageMaintenanceHost)
	state, stateOK := e.state.(usageMaintenanceState)
	if hostOK && stateOK && host.UsageMonitorInputSupported() && os.Geteuid() != 0 && os.Geteuid() == os.Getuid() &&
		(runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") {
		e.Handle(ops.OpUsageMaintenance, func(ctx context.Context, rq Request) (any, error) {
			return e.usageMaintenance(ctx, rq, host, state)
		})
	}
}

func (e *Executor) usageMaintenance(ctx context.Context, rq Request, host usageMaintenanceHost, state usageMaintenanceState) (ops.UsageMaintenanceResult, error) {
	denied := apiErr(proto.CodeForbidden, "", "only the current Worker owner's usage scheduler can request maintenance")
	link, linked := ctx.Value(usageMaintenanceLinkKey{}).(usageMaintenanceLink)
	owner := e.policy.OwnerID()
	origin := rq.Origin
	if !linked || link.ctx == nil || owner == "" || origin == nil || origin.Kind != proto.OriginUser ||
		origin.UserID != owner || origin.ActorID != "" || origin.Validate() != nil {
		return ops.UsageMaintenanceResult{}, denied
	}
	_, a, err := prepare[ops.UsageMaintenanceArgs](rq)
	if err != nil {
		return ops.UsageMaintenanceResult{}, err
	}
	workerID := a.Target.WorkerID
	if workerID != e.policy.WorkerID() || rq.TargetWorkerID != "" && rq.TargetWorkerID != workerID {
		return ops.UsageMaintenanceResult{}, denied
	}
	if !a.Monitor.Live(time.Now()) {
		return ops.UsageMaintenanceResult{Status: "unavailable"}, nil
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(a.Monitor.ExpiresAt))
	defer cancel()
	defer context.AfterFunc(link.ctx, cancel)()
	grant, err := state.UsageMonitorGrantID(ctx, workerID, owner)
	if err != nil || grant == "" {
		return ops.UsageMaintenanceResult{}, denied
	}
	// The Hub's typed, revision-bound maintenance job authorizes only this
	// harness. Its separate opt-in does not require opening the console.
	// Keep the authenticated link, pause, preview, access map and current
	// enrollment guards live through the last installation and restart step.
	// Older links without a current map retain the shared-only rule.
	check := func(ctx context.Context) string {
		if ctx.Err() != nil || link.ctx.Err() != nil || !a.Monitor.Live(time.Now()) {
			return "unavailable"
		}
		if link.paused != nil && link.paused() || e.usageRestricted.Load() != nil || e.policy.WorkerID() != workerID ||
			e.policy.OwnerID() != owner || e.checkPolicy(ctx, a.Target, rq.Map == nil) != nil || decideWriteAgain(ctx) != nil {
			return "not_shared"
		}
		if current, err := state.UsageMonitorGrantID(ctx, workerID, owner); err != nil || current != grant {
			return "not_shared"
		}
		return ""
	}
	if status := check(ctx); status != "" {
		return ops.UsageMaintenanceResult{Status: status}, nil
	}
	unlock, err := e.locks.Lock(ctx, "usage-maintenance", 0)
	if err != nil {
		return ops.UsageMaintenanceResult{Status: "busy"}, nil
	}
	defer unlock()
	m := usageMaintenanceRun{executor: e, host: host, state: state, args: a, grant: grant, check: check}
	m.receipt, err = state.UsageMaintenanceReceipt(ctx, grant, a.Monitor.SessionID)
	if err != nil {
		return ops.UsageMaintenanceResult{Status: "unavailable"}, nil
	}
	if a.Monitor.Harness == "codex" {
		return m.runCodex(ctx), nil
	}
	return m.runClaude(ctx), nil
}

type usageMaintenanceRun struct {
	executor *Executor
	host     usageMaintenanceHost
	state    usageMaintenanceState
	args     ops.UsageMaintenanceArgs
	grant    string
	check    func(context.Context) string
	receipt  store.UsageMaintenanceReceipt
}

func (m *usageMaintenanceRun) sameSelection() bool {
	return m.receipt.Revision == m.args.Revision && m.receipt.OldBinding == m.args.Monitor.Binding
}

func (m *usageMaintenanceRun) save(ctx context.Context, next store.UsageMaintenanceReceipt) bool {
	ok, err := m.state.AdvanceUsageMaintenance(ctx, m.grant, m.args.Monitor.SessionID, m.receipt, next)
	if err != nil || !ok {
		return false
	}
	m.receipt = next
	return true
}

func (m *usageMaintenanceRun) locate(ctx context.Context, before bool) (monitorSession, string) {
	return locateMonitorProcess(ctx, m.host, m.args.Target.WorkerID, m.args.Monitor, before)
}

func (m *usageMaintenanceRun) runClaude(ctx context.Context) ops.UsageMaintenanceResult {
	if m.sameSelection() && m.receipt.Phase == "restarting" {
		if m.receipt.Attempt == m.args.AttemptID {
			return m.confirmClaudeResume(ctx)
		}
		return ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: m.receipt.Running, AvailableVersion: m.receipt.Available}
	}
	if m.sameSelection() && m.receipt.Phase == "resumed" && m.receipt.Attempt == m.args.AttemptID {
		return m.confirmClaudeResume(ctx)
	}
	current, status := m.locate(ctx, true)
	if status != "" {
		return maintenanceResult(status, maintenanceLaunchConfig)
	}
	install, detail := readClaudeMaintenance(ctx, current)
	if detail != "" {
		return maintenanceResult("unsupported", detail)
	}
	result := ops.UsageMaintenanceResult{Status: "unavailable", RunningVersion: install.running}
	unlock, ok := install.lock()
	if !ok {
		result.Status = "busy"
		return result
	}
	defer unlock()
	bin, installedInfo, installedVersion, ok := install.installedBinary()
	if ok {
		defer func() { _ = bin.Close() }()
	}
	if m.sameSelection() && m.receipt.Phase == "installing" &&
		(!ok || installedVersion != m.receipt.Available || (install.dataHome != "" || install.profileLauncher != "") && m.receipt.Install != install.installID()) {
		return ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: m.receipt.Running, AvailableVersion: m.receipt.Available}
	}
	if !ok || compareHarnessVersions(installedVersion, install.running) < 0 {
		result.Status, result.Detail = "unsupported", maintenanceInstallerLayout
		return result
	}
	running, ok := verifiedRunningClaude(ctx, current, install, claudeReleaseHashes(ctx, install.running))
	if !ok {
		return result
	}
	defer func() { _ = running.Close() }()
	if reason := install.confirmAccount(ctx, running, m.args.Monitor); reason != "" {
		result.Status = reason
		if reason == "unsupported" {
			result.Detail = maintenanceLaunchConfig
		}
		return result
	}
	available := claudeReleaseChannel(ctx, install.channel)
	if available == "" {
		return result
	}
	if compareHarnessVersions(installedVersion, install.running) > 0 && compareHarnessVersions(installedVersion, available) < 0 &&
		len(claudeReleaseHashes(ctx, installedVersion)) > 0 {
		// A newer release is already installed (the scheduled claude
		// update): restart into it rather than installing another one.
		available = installedVersion
	}
	result.AvailableVersion = available
	if compareHarnessVersions(available, install.running) <= 0 {
		result.Status = "current"
		return result
	}
	if compareHarnessVersions(installedVersion, available) > 0 {
		result.Status, result.Detail = "unsupported", maintenanceManaged
		return result
	}
	wantedHashes := claudeReleaseHashes(ctx, available)
	if len(wantedHashes) == 0 {
		return result
	}
	if installedVersion != available {
		if install.profileLauncher != "" && !install.sharedPeersAllow(ctx, current.process.pid) {
			result.Status, result.Detail = "unsupported", maintenanceManaged
			return result
		}
		result.Status = m.installClaude(ctx, current, install, running, bin, installedInfo, installedVersion, available, wantedHashes)
		if result.Status != "installed" {
			if result.Status == "unsupported" {
				result.Detail = maintenanceInstallerLayout
			}
			return result
		}
	} else if !matchMaintenanceBinary(ctx, bin, wantedHashes) {
		return result
	}
	result.Status = "installed"
	// Native /restart was introduced in 2.1.288. A successful vendor
	// installation cannot add the command to the old running process.
	if compareHarnessVersions(install.running, "2.1.288") < 0 {
		return result
	}
	return m.restartClaude(ctx, current, install, wantedHashes, result)
}

func verifiedRunningClaude(ctx context.Context, current monitorSession, install claudeMaintenanceProcess, hashes []string) (*os.File, bool) {
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return nil, false
	}
	defer func() { _ = dir.Close() }()
	f, info, release, ok := install.runningBinary(dir)
	if !ok {
		return nil, false
	}
	if release != install.running || !os.SameFile(info, install.binary) || !matchMaintenanceBinary(ctx, f, hashes) ||
		agentdetect.ProcessBirth(current.process.pid) != current.process.birth {
		_ = f.Close()
		return nil, false
	}
	return f, true
}

func (m *usageMaintenanceRun) installClaude(ctx context.Context, current monitorSession, install claudeMaintenanceProcess,
	running, bin *os.File, info os.FileInfo, previous, desired string, hashes []string) string {
	if !matchMaintenanceBinary(ctx, bin, claudeReleaseHashes(ctx, previous)) {
		return "unsupported"
	}
	shared := install.profileLauncher != ""
	if !shared && !install.exclusive(ctx, current.process.pid) {
		return "busy"
	}
	verify := func() bool {
		checked, reason := m.locate(ctx, true)
		if reason != "" || checked.process != current.process || !checked.pane.Same(current.pane) {
			return false
		}
		fresh, detail := readClaudeMaintenance(ctx, checked)
		if detail != "" || fresh.policy != install.policy || fresh.installID() != install.installID() || !os.SameFile(fresh.binary, install.binary) {
			return false
		}
		file, now, v, ok := fresh.installedBinary()
		if ok {
			_ = file.Close()
		}
		return ok && v == previous && os.SameFile(now, info)
	}
	if !verify() || install.confirmAccount(ctx, running, m.args.Monitor) != "" || m.check(ctx) != "" {
		return "busy"
	}
	var stagedHash string
	if shared {
		stagedHash = install.stageSharedVersion(ctx, running, desired)
		if stagedHash == "" {
			return "unavailable"
		}
		if !install.sharedPeersAllow(ctx, current.process.pid) {
			return "busy"
		}
	}
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "installing", OldBinding: m.args.Monitor.Binding,
		Running: install.running, Available: desired, Install: install.installID(), StartedAt: time.Now().UnixNano()}
	if !m.save(ctx, next) {
		return "unavailable"
	}
	if !verify() || m.check(ctx) != "" {
		next.Phase = "deferred"
		if !m.save(ctx, next) {
			return "uncertain"
		}
		return "busy"
	}
	if shared {
		if !install.activateSharedVersion(ctx, desired, stagedHash, func() bool {
			return verify() && install.sharedPeersAllow(ctx, current.process.pid) && m.check(ctx) == ""
		}) {
			return "uncertain"
		}
	} else {
		// Verify the installer output even when it reports failure.
		install.install(ctx, bin, desired)
	}
	if !install.verifiedInstalled(ctx, desired, hashes) {
		return "uncertain"
	}
	next.Phase = "installed"
	if !m.save(ctx, next) {
		return "uncertain"
	}
	return "installed"
}

func (m claudeMaintenanceProcess) verifiedInstalled(ctx context.Context, desired string, hashes []string) bool {
	f, _, release, ok := m.installedBinary()
	if !ok {
		return false
	}
	defer func() { _ = f.Close() }()
	return release == desired && matchMaintenanceBinary(ctx, f, hashes)
}

func (m *usageMaintenanceRun) restartClaude(ctx context.Context, original monitorSession, install claudeMaintenanceProcess,
	hashes []string, result ops.UsageMaintenanceResult) ops.UsageMaintenanceResult {
	// Any package installation has already been checked and verified.
	// The guarded native restart adopts it only in the selected process.
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < 6*time.Second {
		return result
	}
	// A pane whose own start command resumes this conversation can be
	// started again by tmux if Claude leaves instead of restarting in place.
	wrapped, isWrapped := claudeWrappedPane(ctx, original)
	if deadline, _ := ctx.Deadline(); isWrapped && time.Until(deadline) < harnessRestartExit+harnessRespawnConfirm+5*time.Second {
		return result
	}
	unlock, err := m.executor.locks.Lock(ctx, PaneKey(original.pane.ID), 0)
	if err != nil {
		return result
	}
	defer unlock()
	current, reason := m.locate(ctx, true)
	if reason != "" || current.process != original.process || !current.pane.Same(original.pane) ||
		!claudeMaintenanceForeground(ctx, current) {
		return result
	}
	// What the restart waits for is named for the Hub where a code fits.
	shared := func() bool { return m.check(ctx) == "not_shared" }
	if m.check(ctx) != "" {
		if shared() {
			return m.waiting(result, "wait_shared")
		}
		return result
	}
	fresh, detail := readClaudeMaintenance(ctx, current)
	if detail != "" || fresh.policy != install.policy || !os.SameFile(fresh.binary, install.binary) {
		return result
	}
	installed, installedInfo, installedVersion, ok := fresh.installedBinary()
	if !ok {
		return result
	}
	defer func() { _ = installed.Close() }()
	if installedVersion != result.AvailableVersion || !matchMaintenanceBinary(ctx, installed, hashes) ||
		fresh.confirmAccount(ctx, installed, m.args.Monitor) != "" || m.executor.monitorAuthReason(ctx, current) != "" {
		return result
	}
	switch m.executor.monitorIdleHost(ctx, current) {
	case "":
	case "busy":
		return m.waiting(result, "wait_typing")
	default:
		return result
	}
	// The conversation the process holds: from the lifecycle evidence, or,
	// for a session left alone, from Claude Code's own registry. When the
	// pane's start command names another one (after /clear), tmux would
	// have to resume this one by its id (target.respawn).
	target, wait, ok := m.claudeRestartConversation(ctx, current, wrapped, isWrapped)
	if !ok {
		return m.waiting(result, wait)
	}
	if target.unobserved && !m.ordinaryInput(ctx, current) {
		// Without lifecycle evidence the keys need a session that allows
		// ordinary input, as a context clear does.
		return m.waiting(result, "wait_shared")
	}
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	if !holds {
		return result
	}
	composer, view, ok := m.claudeComposer(ctx, current)
	if !ok {
		return m.waiting(result, "wait_screen")
	}
	offerRow, offer := claudeRestartOffer(view, composer.cursor.Row)
	if offer == "" {
		return m.waiting(result, "wait_offer")
	}
	mode := claudePermissionMode(view, composer.cursor.Row)
	if mode == "" {
		return result
	}
	if m.check(ctx) != "" {
		if shared() {
			return m.waiting(result, "wait_shared")
		}
		return result
	}
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "restarting", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: fresh.installID(),
		Pane: maintenancePane(current), Conversation: target.conversation, Policy: fresh.policy, PermissionMode: mode, StartedAt: time.Now().UnixNano(),
		Unobserved: target.unobserved}
	if !m.save(ctx, next) {
		return result
	}
	if m.check(ctx) != "" {
		return m.claudeRestartRefused(ctx, result)
	}
	checked, reason := m.locate(ctx, true)
	if reason != "" || checked.process != current.process || !checked.pane.Same(current.pane) ||
		!claudeMaintenanceForeground(ctx, checked) || m.executor.monitorIdleHost(ctx, checked) != "" {
		return m.claudeRestartRefused(ctx, result)
	}
	checkedInstall, detail := readClaudeMaintenance(ctx, checked)
	if detail != "" || checkedInstall.policy != fresh.policy || !os.SameFile(checkedInstall.binary, fresh.binary) {
		return m.claudeRestartRefused(ctx, result)
	}
	launcher, launcherInfo, launcherVersion, ok := checkedInstall.installedBinary()
	if !ok {
		return m.claudeRestartRefused(ctx, result)
	}
	_ = launcher.Close()
	if launcherVersion != result.AvailableVersion || !os.SameFile(launcherInfo, installedInfo) || m.check(ctx) != "" {
		return m.claudeRestartRefused(ctx, result)
	}
	if isWrapped {
		// The plan is fixed before the keys: Claude may leave at once.
		if again, ok := claudeWrappedPane(ctx, checked); !ok || again != wrapped {
			return m.claudeRestartRefused(ctx, result)
		}
	}
	// Hold the store's write lock from the last evidence read through the
	// keys: a lifecycle event (a turn, a wakeup, a /clear) or a share change
	// lands before, and refuses, or after the keys.
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return m.claudeRestartRefused(ctx, result)
	}
	if claudeBeforeFinalCheck != nil {
		claudeBeforeFinalCheck()
	}
	final := func() bool {
		// The exact process, still the pane's foreground and unattended.
		last, reason := m.locate(ctx, true)
		if reason != "" || last.process != checked.process || !last.pane.Same(checked.pane) ||
			agentdetect.ProcessBirth(checked.process.pid) != checked.process.birth ||
			!claudeMaintenanceForeground(ctx, last) || m.executor.monitorIdleHost(ctx, last) != "" {
			return false
		}
		// The same conversation by the same evidence (or the same silence).
		if again, _, ok := m.claudeRestartConversation(ctx, last, wrapped, isWrapped); !ok || again != target {
			return false
		}
		if m.check(ctx) != "" || target.unobserved && !m.ordinaryInput(ctx, last) {
			return false
		}
		// The same empty editor, offer and permission mode.
		now, screen, ok := m.claudeComposer(ctx, last)
		if !ok || now.digest != composer.digest || now.cursor != composer.cursor || now.row != composer.row {
			return false
		}
		row, text := claudeRestartOffer(screen, now.cursor.Row)
		return row == offerRow && text == offer && claudePermissionMode(screen, now.cursor.Row) == mode
	}
	if !final() {
		release()
		return m.claudeRestartRefused(ctx, result)
	}
	err = m.host.RestartUsageMonitor(ctx, current.pane, current.session.HostID, composer.cursor, composer.row, offerRow, offer)
	release()
	if err != nil {
		if errors.Is(err, term.ErrPaneChanged) || errors.Is(err, term.ErrNotFound) {
			return m.claudeRestartRefused(ctx, result)
		}
		result.Status = "uncertain"
		return result
	}
	if isWrapped {
		return m.finishWrappedClaude(ctx, current, wrapped, target.respawn)
	}
	return m.confirmClaudeResume(ctx)
}

// claudeBeforeFinalCheck runs, in tests, once the store's write lock is held
// and before the last checks.
var claudeBeforeFinalCheck func()

func (m *usageMaintenanceRun) claudeRestartRefused(ctx context.Context, result ops.UsageMaintenanceResult) ops.UsageMaintenanceResult {
	next := m.receipt
	next.Phase = "installed"
	if !m.save(ctx, next) {
		result.Status = "uncertain"
	}
	return result
}

func maintenancePane(s monitorSession) string {
	return ops.UsageID("maintenance-pane", s.session.Instance, s.session.HostID, s.pane.ID)
}

func (m *usageMaintenanceRun) claudeComposer(ctx context.Context, current monitorSession) (monitorComposer, ops.Screen, bool) {
	screen, err := m.host.UsageMonitorSnapshot(ctx, current.pane)
	if err != nil {
		return monitorComposer{}, ops.Screen{}, false
	}
	composer, clean, reason := claudeMonitorComposer(screen, "")
	if reason != "" {
		return monitorComposer{}, ops.Screen{}, false
	}
	class := m.executor.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: clean})
	return composer, screen, class.Kind == ops.PaneKindAgentPrefix+"claude" && class.State == ops.PaneStateStable && !class.Background
}

var claudeUpdateOffer = regexp.MustCompile(`(?i)(?:^|[[:space:]·✔✓])(?:(?:run[[:space:]]+)?/restart[[:space:]]+to[[:space:]]+(?:update|apply|(?:apply|finish|install|use)[[:space:]]+(?:the[[:space:]]+)?(?:update|upgrade|new[[:space:]]+version))|(?:update ready|update installed|new version installed)[[:space:][:punct:]·–—]+(?:(?:run|use)[[:space:]]+)?/restart(?:[[:space:]]+to[[:space:]]+(?:apply|update))?)(?:[.!]|$)`)

// claudeRestartOffer finds Claude's own restart offer below the editor or,
// in newer releases, right above its upper rule.
func claudeRestartOffer(screen ops.Screen, composerRow int) (int, string) {
	for _, i := range []int{composerRow + 2, composerRow + 3, composerRow + 4, composerRow - 2} {
		if i < 0 || i >= len(screen.Lines) {
			continue
		}
		row := strings.TrimRight(screen.Lines[i], " ")
		if claudeUpdateOffer.MatchString(row) {
			return i, row
		}
	}
	return 0, ""
}

func claudePermissionMode(screen ops.Screen, composerRow int) string {
	mode := ""
	for i := composerRow + 2; i < len(screen.Lines); i++ {
		line := strings.TrimSpace(screen.Lines[i])
		switch {
		case strings.Contains(line, "bypass permissions"), strings.Contains(line, "don't ask"), strings.Contains(line, "plan mode"):
			return ""
		case strings.HasPrefix(line, "⏸ manual mode on"):
			return "manual"
		case strings.HasPrefix(line, "⏵⏵ auto mode on"):
			return "auto"
		case strings.HasPrefix(line, "⏵⏵ accept edits on"):
			return "accept-edits"
		case strings.Contains(line, "? for shortcuts"):
			mode = "default"
		}
	}
	return mode
}

func (m *usageMaintenanceRun) confirmClaudeResume(ctx context.Context) ops.UsageMaintenanceResult {
	return m.confirmClaudeResumeWithin(ctx, 10*time.Second)
}

func (m *usageMaintenanceRun) confirmClaudeResumeWithin(ctx context.Context, within time.Duration) ops.UsageMaintenanceResult {
	receipt := m.receipt
	result := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: receipt.Running, AvailableVersion: receipt.Available}
	observe, stop := context.WithTimeout(ctx, within)
	defer stop()
	hashes := claudeReleaseHashes(observe, receipt.Available)
	if len(hashes) == 0 {
		return result
	}
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for observe.Err() == nil && m.check(observe) == "" {
		if binding := m.resumedClaudeBinding(observe, hashes); binding != "" {
			receipt.Phase, receipt.NewBinding = "resumed", binding
			if m.save(observe, receipt) {
				return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: receipt.Available, AvailableVersion: receipt.Available}
			}
			return result
		}
		select {
		case <-observe.Done():
			return result
		case <-tick.C:
		}
	}
	return result
}

func (m *usageMaintenanceRun) resumedClaudeBinding(ctx context.Context, hashes []string) string {
	current, status := m.locate(ctx, false)
	r := m.receipt
	if status != "" || maintenancePane(current) != r.Pane || !m.executor.monitorUnattended(ctx, current) {
		return ""
	}
	install, detail := readClaudeMaintenance(ctx, current)
	if detail != "" || install.running != r.Available || install.policy != r.Policy || install.installID() != r.Install ||
		install.launch.resume == "" || ops.UsageID("claude-state-session", m.grant, install.launch.resume) != r.Conversation {
		return ""
	}
	state, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), time.Now())
	if err != nil {
		return ""
	}
	if found {
		if state.NativeID != r.Conversation || state.ProcessBirth != current.process.birth ||
			state.SessionStarted.UnixNano() < r.StartedAt || state.LastHeartbeat.UnixNano() < r.StartedAt || state.State != ops.PaneStateStable {
			return ""
		}
	} else if !m.claudeUnobservedResume(ctx, current) {
		// Without events from the restarted process only a restart that
		// began without them can be confirmed, from Claude Code's registry.
		return ""
	}
	composer, screen, ok := m.claudeComposer(ctx, current)
	if !ok || claudePermissionMode(screen, composer.cursor.Row) != r.PermissionMode {
		return ""
	}
	f, ok := verifiedRunningClaude(ctx, current, install, hashes)
	if !ok {
		return ""
	}
	defer func() { _ = f.Close() }()
	if install.confirmAccount(ctx, f, m.args.Monitor) != "" || m.check(ctx) != "" {
		return ""
	}
	checked, status := m.locate(ctx, false)
	if status != "" || checked.process != current.process || !checked.pane.Same(current.pane) || maintenancePane(checked) != r.Pane {
		return ""
	}
	verified, detail := readClaudeMaintenance(ctx, checked)
	if detail != "" || verified.policy != install.policy || verified.launch.resume != install.launch.resume ||
		verified.running != install.running || !os.SameFile(verified.binary, install.binary) {
		return ""
	}
	return checked.process.binding(checked.session, checked.pane, "claude")
}
