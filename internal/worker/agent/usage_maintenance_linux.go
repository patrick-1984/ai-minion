//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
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
	authority := func(ctx context.Context) string {
		if link.paused != nil && link.paused() || e.usageRestricted.Load() != nil || e.policy.WorkerID() != workerID ||
			e.policy.OwnerID() != owner || e.checkPolicy(ctx, a.Target, rq.Map == nil) != nil || decideWriteByLastMap(ctx) != nil {
			return "not_shared"
		}
		if current, err := state.UsageMonitorGrantID(ctx, workerID, owner); err != nil || current != grant {
			return "not_shared"
		}
		return ""
	}
	check := func(ctx context.Context) string {
		if ctx.Err() != nil || link.ctx.Err() != nil || !a.Monitor.Live(time.Now()) {
			return "unavailable"
		}
		if decideWriteAgain(ctx) != nil {
			return "not_shared"
		}
		return authority(ctx)
	}
	if status := check(ctx); status != "" {
		return ops.UsageMaintenanceResult{Status: status}, nil
	}
	unlock, err := e.locks.Lock(ctx, "usage-maintenance", 0)
	if err != nil {
		return ops.UsageMaintenanceResult{Status: "busy"}, nil
	}
	defer unlock()
	m := usageMaintenanceRun{executor: e, host: host, state: state, args: a, grant: grant, check: check, authority: authority}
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
	// late: the confirmation runs for a receipt of an earlier attempt;
	// latePolicy is the policy of the process it verified.
	late       bool
	latePolicy string
	executor   *Executor
	host       usageMaintenanceHost
	state      usageMaintenanceState
	args       ops.UsageMaintenanceArgs
	grant      string
	check      func(context.Context) string
	// authority is check without the connection and the time of the request.
	authority func(context.Context) string
	receipt   store.UsageMaintenanceReceipt
}

// finishing is for the steps after a harness was asked to leave. It may be
// gone by now, and a lost connection to the Hub or a request that ran out of
// time must not leave its terminal at a shell. The owner, the pause, the
// sharing and the enrollment still decide every step.
func (m *usageMaintenanceRun) finishing(ctx context.Context) (context.Context, context.CancelFunc) {
	least, until := time.Now().Add(harnessRestartExit+2*harnessShellReady+harnessRespawnConfirmMin+3*time.Second), time.Time{}
	if deadline, ok := ctx.Deadline(); ok {
		until = deadline
	}
	if until.Before(least) {
		until = least
	}
	m.check = m.authority
	return context.WithDeadline(context.WithoutCancel(ctx), until)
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
		// The keys of an earlier attempt may have been typed: nothing is
		// typed again on the strength of this receipt. Once it is old
		// enough, a later attempt looks what became of that restart.
		if !m.receiptStale() {
			return ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: m.receipt.Running, AvailableVersion: m.receipt.Available}
		}
		if result, settled := m.lateClaudeResume(ctx); settled {
			return result
		}
		// The restart never took effect and the receipt says "installed"
		// again: the ordinary flow below decides anew, under all its checks.
	}
	if m.sameSelection() && m.receipt.Phase == "resumed" && m.receipt.Attempt == m.args.AttemptID {
		return m.confirmClaudeResume(ctx)
	}
	if m.sameSelection() && m.receipt.Phase == "resumed" && m.receipt.NewBinding != "" {
		// The restart of this selection was confirmed and the answer did
		// not arrive: the Hub asks again for the old process. While the
		// confirmed successor still runs, the stored receipt answers.
		if result, ok := m.storedClaudeResume(ctx); ok {
			return result
		}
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
		Running: install.running, Available: desired, Install: install.installID(), StartedAt: time.Now().UnixNano(), Rearmed: m.rearmed()}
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
	// A pane that was started fresh (its start command names no
	// conversation) and ends in a login shell, or a plain shell that runs
	// Claude Code as its job: that shell can start Claude Code again with the
	// conversation. startWait names why not.
	var started claudeFreshStart
	isFresh, startWait := false, "wait_start_shape"
	if !isWrapped {
		started, startWait = claudeShellStart(ctx, original, install.bin)
		isFresh = startWait == ""
	}
	if deadline, _ := ctx.Deadline(); (isWrapped || isFresh) && time.Until(deadline) < harnessRestartLeast+harnessRespawnConfirmMin+5*time.Second {
		return result
	}
	unlock, err := m.executor.locks.Lock(ctx, PaneKey(original.pane.ID), 0)
	if err != nil {
		return result
	}
	// The pane lock is given up before the long wait after a respawn.
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	current, reason := m.locate(ctx, true)
	if reason != "" || current.process != original.process || !current.pane.Same(original.pane) ||
		!install.maintenanceForeground(ctx, current) {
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
	// Without Claude Code's own restart offer (it shows none in a session
	// nobody uses), a pane whose start command resumes the conversation can
	// still be restarted: Claude Code leaves by its own exit command and
	// tmux runs the start command again. Any other pane waits for the offer.
	exits, leaves := m.host.(claudeExitHost)
	// typed: the exit of a fresh-start pane or a plain shell, after which a
	// command line is typed into its shell.
	typed := offer == "" && isFresh
	if offer == "" {
		_, respawns := current.starts.(paneRespawnHost)
		_, types := m.host.(claudeShellHost)
		switch {
		case !isWrapped && !isFresh:
			// Neither kind of start: only Claude Code's own offer helps.
			return m.waiting(result, startWait)
		case !leaves || isWrapped && !respawns || isFresh && !types:
			return m.waiting(result, "wait_terminal")
		}
	}
	mode := claudePermissionMode(view, composer.cursor.Row)
	if mode == "" {
		return result
	}
	// The start command decides the permission mode of a Claude Code that
	// is started again. The exit is sent only when that is known to be the
	// mode on the screen: never a start into a more permissive one.
	startWords := started.words()
	if isWrapped {
		startWords, _ = startInvocation(wrapped.script, "claude")
	}
	startsInMode := func(install claudeMaintenanceProcess) bool { return install.startsInMode(startWords, mode) }
	if offer == "" && !startsInMode(fresh) {
		return m.waiting(result, "wait_start_mode")
	}
	// Claude Code's own /restart keeps the model and the effort of the
	// session by naming them on its new command line. A start by tmux has
	// to do the same, or the launcher's default would replace what the
	// person chose: the exit is sent only when the status row tells both
	// and the start command can name them.
	var keeps claudeStartOptions
	// The held conversation by its plain id. Every restart resumes it by
	// that id, Claude Code's own /restart included, so it must be known and
	// (below) have something to resume. The evidence names it only as a
	// digest: the id comes from the start command, the process's own
	// arguments or Claude Code's record of this process, whichever the
	// digest confirms.
	held := ""
	recorded, _ := claudeRegistered(current.process)
	for _, id := range []string{target.respawn, recorded.SessionID, wrapped.id, fresh.launch.resume} {
		if id != "" && ops.UsageID("claude-state-session", m.grant, id) == target.conversation {
			held = id
			break
		}
	}
	if held == "" {
		return m.waiting(result, "wait_conversation")
	}
	if offer == "" {
		var ok bool
		if keeps, ok = claudeStatusOptions(view, composer.cursor.Row); !ok {
			return m.waiting(result, "wait_status_row")
		}
	}
	// line is what the login shell of a fresh-start pane gets after the exit.
	line := ""
	if typed {
		// The plain id of the held conversation is Claude Code's own record
		// of this process; with lifecycle evidence both name the same.
		registered, known := claudeRegistered(current.process)
		if !known || ops.UsageID("claude-state-session", m.grant, registered.SessionID) != target.conversation {
			return m.waiting(result, "wait_conversation")
		}
		held = registered.SessionID
		var wait string
		if line, wait = started.line(held, keeps); wait != "" {
			return m.waiting(result, wait)
		}
		// A command line typed into a shell needs a session that allows
		// ordinary input, with or without lifecycle evidence.
		if !m.ordinaryInput(ctx, current) {
			return m.waiting(result, "wait_shared")
		}
	}
	// A job of the pane's shells would still run after the exit, or end with
	// the pane. Claude Code's own /restart can end in that exit too.
	jobs := func(s monitorSession) bool { return isWrapped && shellRunsMore(maintenanceForegroundLineage(ctx, s)) }
	if jobs(current) {
		return m.waiting(result, "wait_activity")
	}
	if offer == "" && isWrapped {
		words, ok := wrapped.restarting("claude", held, keeps, claudeResumeOf)
		if !ok {
			// The start command names a model or effort of its own that
			// is not the session's, or it cannot be changed safely.
			if named, found := startInvocation(wrapped.script, "claude"); found {
				if launch, parsed := parseClaudeMaintenanceArgs(named); parsed && launch.model != "" && launch.effort != "" &&
					(launch.model != keeps.model || launch.effort != keeps.effort) {
					return m.waiting(result, "wait_start_model")
				}
			}
			return m.waiting(result, "wait_start_command")
		}
		if _, replaces := current.starts.(paneReplaceHost); words != nil && !replaces {
			return m.waiting(result, "wait_terminal")
		}
	}
	// Whatever the terminal host could refuse about the respawn itself (the
	// start directory, the command it has to pass on) is asked before any
	// key, while Claude Code is still running.
	respawnable := func(s monitorSession) bool {
		if !isWrapped {
			return true
		}
		checker, ok := s.starts.(paneRespawnChecker)
		if !ok {
			return false
		}
		words, ok := wrapped.restarting("claude", held, keeps, claudeResumeOf)
		if !ok {
			return false
		}
		return checker.CheckRespawnUsageMonitor(ctx, wrapped.pane, s.session.HostID, s.session.Name, wrapped.start, wrapped.dir, words) == nil
	}
	if !respawnable(current) {
		result.Status, result.Detail = "unsupported", maintenanceLaunchConfig
		return result
	}
	// Every restart resumes the conversation by its id: Claude Code's own
	// /restart, a respawn by tmux and a line typed into the shell alike. A
	// conversation that was never used has nothing to resume: Claude Code
	// would end with "No conversation found" and leave the terminal at a
	// shell. So nothing is typed before its transcript is seen.
	// Claude Code's own /restart may still end in the shell of a pane that
	// tmux can start again. That start is under the rules of the exit: the
	// mode on the screen, the session's own model and effort. Where they are
	// not all known, only a restart in place counts.
	fallback := func(screen ops.Screen, row int, install claudeMaintenanceProcess) (claudeStartOptions, bool) {
		if !isWrapped || offer == "" {
			return keeps, isWrapped
		}
		shown, ok := claudeStatusOptions(screen, row)
		if !ok || !startsInMode(install) {
			return claudeStartOptions{}, false
		}
		words, ok := wrapped.restarting("claude", held, shown, claudeResumeOf)
		if _, replaces := current.starts.(paneReplaceHost); !ok || words != nil && !replaces {
			return claudeStartOptions{}, false
		}
		return shown, true
	}
	var again claudeStartOptions
	respawns := false
	resumable := func(install claudeMaintenanceProcess) bool {
		return claudeTranscript(install.profile, install.cwd, held)
	}
	if !resumable(fresh) {
		return m.waiting(result, "wait_unused")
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
		Unobserved: target.unobserved, Rearmed: m.rearmed(), Model: keeps.modelFor(namedModel(startWords)), Effort: keeps.effort}
	if !m.save(ctx, next) {
		return result
	}
	if m.check(ctx) != "" {
		return m.claudeRestartRefused(ctx, result)
	}
	checked, reason := m.locate(ctx, true)
	if reason != "" || checked.process != current.process || !checked.pane.Same(current.pane) ||
		!install.maintenanceForeground(ctx, checked) || m.executor.monitorIdleHost(ctx, checked) != "" {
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
	if typed {
		if again, wait := claudeShellStart(ctx, checked, install.bin); wait != "" || again != started {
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
			!install.maintenanceForeground(ctx, last) || m.executor.monitorIdleHost(ctx, last) != "" {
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
		if row != offerRow || text != offer || claudePermissionMode(screen, now.cursor.Row) != mode {
			return false
		}
		// The respawn is still possible, and after an exit still gives the
		// mode on the screen (a settings file may have changed).
		if !respawnable(last) || !resumable(checkedInstall) {
			return false
		}
		if typed {
			// The same start, the same line, the same conversation in
			// Claude Code's own record, and a session that may be typed in.
			again, wait := claudeShellStart(ctx, last, install.bin)
			registered, known := claudeRegistered(last.process)
			if wait != "" || again != started || !known || registered.SessionID != held || !m.ordinaryInput(ctx, last) {
				return false
			}
			if now, wait := again.line(held, keeps); wait != "" || now != line {
				return false
			}
		}
		if jobs(last) {
			return false
		}
		again, respawns = fallback(screen, now.cursor.Row, checkedInstall)
		if offer != "" {
			return true
		}
		// After an exit the start still gives the mode on the screen (a
		// settings file may have changed) and the model and effort the
		// status row still shows.
		shown, ok := claudeStatusOptions(screen, now.cursor.Row)
		return ok && shown == keeps && startsInMode(checkedInstall)
	}
	if !final() {
		release()
		return m.claudeRestartRefused(ctx, result)
	}
	// Where the keys rest on the session allowing ordinary input, that was
	// decided for a session of this name: the terminal host sends them only
	// while the session still has it, in the same command queue.
	name := ""
	if target.unobserved || typed {
		name = current.session.Name
	}
	named, names := m.host.(claudeNamedRestartHost)
	switch {
	case offer == "":
		err = exits.ExitUsageMonitor(ctx, current.pane, current.session.HostID, name, composer.cursor, composer.row)
	case name == "":
		err = m.host.RestartUsageMonitor(ctx, current.pane, current.session.HostID, composer.cursor, composer.row, offerRow, offer)
	case names:
		err = named.RestartUsageMonitorNamed(ctx, current.pane, current.session.HostID, name, composer.cursor, composer.row, offerRow, offer)
	default:
		err = term.ErrPaneChanged
	}
	release()
	if err != nil {
		if errors.Is(err, term.ErrPaneChanged) || errors.Is(err, term.ErrNotFound) {
			return m.claudeRestartRefused(ctx, result)
		}
		result.Status = "uncertain"
		return result
	}
	ctx, stop := m.finishing(ctx)
	defer stop()
	sameStart := func() bool { return startsInMode(checkedInstall) }
	if isWrapped {
		return m.finishWrappedClaude(ctx, current, wrapped, target.respawn, again, respawns, sameStart, hashes, unlock)
	}
	if typed {
		return m.finishFreshClaude(ctx, current, started, line, sameStart, hashes, unlock)
	}
	return m.confirmClaudeResumeWithin(ctx, hashes, claudeRestartConfirm)
}

// namedModel is the model a command line names, "" for none.
func namedModel(words []string) string {
	if len(words) == 0 {
		return ""
	}
	launch, _ := parseClaudeMaintenanceArgs(append([]string{"claude"}, words[1:]...))
	return launch.model
}

// claudeBeforeFinalCheck runs, in tests, once the store's write lock is held
// and before the last checks.
var claudeBeforeFinalCheck func()

// paneRespawnChecker validates the values of a respawn without doing it.
type paneRespawnChecker interface {
	CheckRespawnUsageMonitor(context.Context, term.PaneRef, string, string, string, string, []string) error
}

// sameClaudeMode compares permission modes by the names of
// claudePermissionMode. "default" and "manual" are one mode: the older and
// the newer name of asking before every action.
func sameClaudeMode(a, b string) bool {
	plain := func(s string) string {
		if s == "manual" {
			return "default"
		}
		return s
	}
	return a != "" && plain(a) == plain(b)
}

// claudeExitHost types Claude Code's own exit command under the guards of
// the restart keys.
type claudeExitHost interface {
	// The name, when not empty, is the session name the keys are bound to.
	ExitUsageMonitor(context.Context, term.PaneRef, string, string, ops.Cursor, string) error
}

// claudeNamedRestartHost sends the restart keys only to a session that
// still has the given name.
type claudeNamedRestartHost interface {
	RestartUsageMonitorNamed(context.Context, term.PaneRef, string, string, ops.Cursor, string, int, string) error
}

// restartLateAfter is how old a "restarting" receipt of an earlier attempt
// must be before a later attempt looks what became of that restart. Until
// then the first attempt may still be confirming it. Tests shorten it.
var restartLateAfter = 2 * time.Minute

// rearmed reports that the receipt of this selection was already set back
// once after a restart that did not happen. Every receipt the selection
// writes afterwards carries it on.
func (m *usageMaintenanceRun) rearmed() bool {
	return m.sameSelection() && m.receipt.Rearmed
}

// reopened is the Reopened mark of the receipt while it names the process
// of this request; every restart receipt for that process carries it on.
func (m *usageMaintenanceRun) reopened() string {
	if m.receipt.Reopened != "" && m.receipt.Reopened == m.args.Monitor.Binding {
		return m.receipt.Reopened
	}
	return ""
}

func (m *usageMaintenanceRun) receiptStale() bool {
	return m.receipt.StartedAt > 0 && time.Since(time.Unix(0, m.receipt.StartedAt)) > restartLateAfter
}

// storedClaudeResume answers a later attempt for a selection whose restart
// this Worker already confirmed (the receipt says "resumed" with the binding
// of the new process). Nothing is typed and nothing is confirmed anew: the
// process in the pane must be exactly the one of the receipt (its binding
// names pid and birth), in the same pane and installation, verified to run
// the release of the receipt. The receipt is then saved for this attempt.
// Otherwise ok is false and the caller goes on as without the receipt.
func (m *usageMaintenanceRun) storedClaudeResume(ctx context.Context) (ops.UsageMaintenanceResult, bool) {
	r := m.receipt
	current, status := m.locate(ctx, false)
	if status != "" || m.check(ctx) != "" || maintenancePane(current) != r.Pane ||
		current.process.binding(current.session, current.pane, "claude") != r.NewBinding {
		return ops.UsageMaintenanceResult{}, false
	}
	install, detail := readClaudeMaintenance(ctx, current)
	if detail != "" || r.Available == "" || install.running != r.Available || install.installID() != r.Install {
		return ops.UsageMaintenanceResult{}, false
	}
	running, ok := verifiedRunningClaude(ctx, current, install, claudeReleaseHashes(ctx, r.Available))
	if !ok {
		return ops.UsageMaintenanceResult{}, false
	}
	_ = running.Close()
	next := r
	next.Attempt = m.args.AttemptID
	if m.check(ctx) != "" || !m.save(ctx, next) {
		return ops.UsageMaintenanceResult{}, false
	}
	return ops.UsageMaintenanceResult{Status: "resumed", Binding: r.NewBinding, RunningVersion: r.Available, AvailableVersion: r.Available}, true
}

// lateClaudeResume settles a "restarting" receipt of an earlier attempt
// without typing anything. It runs the confirmation of a restart once: when
// the process in the pane is the verified restarted one, the receipt becomes
// "resumed" for this attempt. When instead the very process of the receipt
// still runs the old release, the restart never took effect: the receipt
// goes back to "installed" and settled is false, so that the caller's
// ordinary flow decides anew. Anything else stays uncertain.
func (m *usageMaintenanceRun) lateClaudeResume(ctx context.Context) (ops.UsageMaintenanceResult, bool) {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	if m.check(ctx) != "" || r.Running == "" || r.Available == "" {
		return uncertain, true
	}
	if hashes := claudeReleaseHashes(ctx, r.Available); len(hashes) > 0 {
		m.late = true
		binding := m.resumedClaudeBinding(ctx, hashes)
		m.late = false
		if binding != "" {
			next := r
			next.Phase, next.NewBinding, next.Attempt, next.Policy = "resumed", binding, m.args.AttemptID, m.latePolicy
			if !m.save(ctx, next) {
				return uncertain, true
			}
			return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: r.Available, AvailableVersion: r.Available}, true
		}
	}
	// The same process as before the keys (the binding names its birth),
	// in the same pane and installation, verified to run the old release.
	// That sets the receipt back once per selection. A second restart that
	// did not happen is only observed: nothing is typed a third time.
	if r.Rearmed {
		return uncertain, true
	}
	current, status := m.locate(ctx, true)
	if status != "" || maintenancePane(current) != r.Pane {
		return uncertain, true
	}
	install, detail := readClaudeMaintenance(ctx, current)
	if detail != "" || install.running != r.Running || install.installID() != r.Install {
		return uncertain, true
	}
	running, ok := verifiedRunningClaude(ctx, current, install, claudeReleaseHashes(ctx, r.Running))
	if !ok {
		return uncertain, true
	}
	_ = running.Close()
	next := r
	next.Phase, next.Attempt, next.Rearmed = "installed", m.args.AttemptID, true
	if m.check(ctx) != "" || !m.save(ctx, next) {
		return uncertain, true
	}
	return ops.UsageMaintenanceResult{}, false
}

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
	return m.confirmClaudeResumeWithin(ctx, claudeReleaseHashes(ctx, m.receipt.Available), claudeRestartConfirm)
}

// claudeRestartConfirm bounds the wait for a Claude Code that restarts in
// place.
const claudeRestartConfirm = 10 * time.Second

// confirmClaudeResumeWithin waits for the restarted process. hashes are those
// of the release the restart is for, verified before the restart: nothing is
// fetched once the harness may have left.
func (m *usageMaintenanceRun) confirmClaudeResumeWithin(ctx context.Context, hashes []string, within time.Duration) ops.UsageMaintenanceResult {
	receipt := m.receipt
	result := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: receipt.Running, AvailableVersion: receipt.Available}
	observe, stop := context.WithTimeout(ctx, within)
	defer stop()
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
	// A late confirmation does not compare the policy of the receipt: an
	// earlier release wrote another digest (with the model and the effort).
	// The process, its arguments, its installation and its account are
	// verified all the same.
	if detail != "" || install.running != r.Available || !m.late && install.policy != r.Policy || install.installID() != r.Install ||
		install.launch.resume == "" || ops.UsageID("claude-state-session", m.grant, install.launch.resume) != r.Conversation {
		return ""
	}
	if (r.Model != "" || r.Effort != "") && (install.launch.model != r.Model || install.launch.effort != r.Effort) {
		// The start command was to name the model and effort of the session.
		return ""
	}
	m.latePolicy = install.policy
	read := m.state.MonitorHarnessState
	if retained, ok := m.state.(interface {
		MonitorHarnessStateRetained(context.Context, string, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	}); m.late && ok {
		// The start of the restarted process may be hours old by now.
		read = func(ctx context.Context, session, pane, harness string, created int64, now time.Time) (store.HarnessState, bool, error) {
			return retained.MonitorHarnessStateRetained(ctx, session, pane, harness, "", created, now)
		}
	}
	state, found, err := read(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), time.Now())
	if err != nil {
		return ""
	}
	if m.late && found && state.SessionStarted.UnixNano() < r.StartedAt {
		// Only an earlier generation is retained (a restart in place keeps
		// the process): it is no evidence of this restart, for or against.
		// Whether anything was recorded since the receipt decides below.
		found = false
	}
	if found {
		// Late, the person may have cleared the conversation since: the
		// harness reported that start as its own clear, in this process,
		// whose arguments still name the conversation it resumed.
		cleared := m.late && state.StartedByClear
		if state.NativeID != r.Conversation && !cleared || state.ProcessBirth != current.process.birth ||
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
