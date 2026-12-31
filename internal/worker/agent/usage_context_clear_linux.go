//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

const (
	// usageContextClearIdle is the minimum time without lifecycle activity
	// (turn, task, subagent, dialog or idle notice) in the conversation.
	usageContextClearIdle = ops.UsageContextClearIdle
	// usageContextClearCommand is the only text this operation types.
	usageContextClearCommand = "/clear"
)

// usageContextClearConfirm bounds the wait for the new conversation after
// the clear command. A later observation cannot turn the outcome into a
// success: the attempt stays uncertain. A variable for the tests only.
var usageContextClearConfirm = 10 * time.Second

// usageContextClearState adds the store's write lock, held across the final
// checks and the keys.
type usageContextClearState interface {
	usageMaintenanceState
	HoldWrites(context.Context) (func(), error)
}

type usageContextClearHost interface {
	usageMonitorHost
	ClearUsageMonitor(context.Context, term.PaneRef, string, string, ops.Cursor, string) error
}

func (e *Executor) registerUsageContextClear() {
	host, hostOK := e.host.(usageContextClearHost)
	state, stateOK := e.state.(usageContextClearState)
	if hostOK && stateOK && host.UsageMonitorSupported() && host.UsageMonitorInputSupported() &&
		os.Geteuid() != 0 && os.Geteuid() == os.Getuid() {
		e.Handle(ops.OpUsageContextClear, func(ctx context.Context, rq Request) (any, error) {
			return e.usageContextClear(ctx, rq, host, state)
		})
	}
}

// usageContextClearKey keeps the local record of a clear apart from the
// maintenance receipt of the same selection.
func usageContextClearKey(session string) string {
	return ops.UsageID("usage-context-clear", session)
}

func (e *Executor) usageContextClear(ctx context.Context, rq Request, host usageContextClearHost, state usageContextClearState) (ops.UsageContextClearResult, error) {
	result := func(status string) (ops.UsageContextClearResult, error) {
		return ops.UsageContextClearResult{Status: status}, nil
	}
	denied := apiErr(proto.CodeForbidden, "", "only the current Worker owner's usage scheduler can clear a monitored conversation")
	link, linked := ctx.Value(usageMaintenanceLinkKey{}).(usageMaintenanceLink)
	owner := e.policy.OwnerID()
	origin := rq.Origin
	if !linked || link.ctx == nil || owner == "" || origin == nil || origin.Kind != proto.OriginUser ||
		origin.UserID != owner || origin.ActorID != "" || origin.Validate() != nil {
		return ops.UsageContextClearResult{}, denied
	}
	_, a, err := prepare[ops.UsageContextClearArgs](rq)
	if err != nil {
		return ops.UsageContextClearResult{}, err
	}
	workerID := a.Target.WorkerID
	if workerID != e.policy.WorkerID() || rq.TargetWorkerID != "" && rq.TargetWorkerID != workerID {
		return ops.UsageContextClearResult{}, denied
	}
	if !a.Monitor.Live(time.Now()) {
		return result("unavailable")
	}
	if a.Monitor.Harness != "claude" {
		// Only Claude Code has a clear command whose effect the Worker
		// can verify from its lifecycle hooks.
		return result("unsupported")
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(a.Monitor.ExpiresAt))
	defer cancel()
	defer context.AfterFunc(link.ctx, cancel)()
	grant, err := state.UsageMonitorGrantID(ctx, workerID, owner)
	if err != nil || grant == "" {
		return ops.UsageContextClearResult{}, denied
	}
	// Unlike a harness update, a clear never uses the access map to reach
	// an unshared session: the session must allow ordinary input.
	check := func(ctx context.Context) string {
		if ctx.Err() != nil || link.ctx.Err() != nil || !a.Monitor.Live(time.Now()) {
			return "unavailable"
		}
		if link.paused != nil && link.paused() || e.usageRestricted.Load() != nil || e.policy.WorkerID() != workerID ||
			e.policy.OwnerID() != owner || e.checkPolicy(ctx, a.Target, true) != nil || decideWriteAgain(ctx) != nil {
			return "not_shared"
		}
		if current, err := state.UsageMonitorGrantID(ctx, workerID, owner); err != nil || current != grant {
			return "not_shared"
		}
		return ""
	}
	if status := check(ctx); status != "" {
		return result(status)
	}
	unlock, err := e.locks.Lock(ctx, "usage-maintenance", 0)
	if err != nil {
		return result("busy")
	}
	defer unlock()
	key := usageContextClearKey(a.Monitor.SessionID)
	receipt, err := state.UsageMaintenanceReceipt(ctx, grant, key)
	if err != nil {
		return result("unavailable")
	}
	if receipt.Revision == a.Revision && receipt.Attempt == a.AttemptID {
		// The same attempt is never typed twice.
		if receipt.Phase == "clearing" || !ops.ValidUsageContextClearStatus(receipt.Phase) {
			return result("uncertain")
		}
		return result(receipt.Phase)
	}
	run := usageContextClearRun{executor: e, host: host, state: state, args: a, grant: grant, key: key, check: check, receipt: receipt}
	return result(run.clear(ctx))
}

type usageContextClearRun struct {
	executor *Executor
	host     usageContextClearHost
	state    usageContextClearState
	args     ops.UsageContextClearArgs
	grant    string
	key      string
	check    func(context.Context) string
	receipt  store.UsageMaintenanceReceipt
	// cleared is the clearedMark of the conversation a confirmed clear began.
	cleared string
	// credentials is the profile's credential generation around the last
	// exact-account proof.
	credentials profileIdentityFiles
}

// credentialGeneration identifies the profile's stored login. Bookkeeping in
// the metadata file is ignored; only the credential file counts.
func credentialGeneration(p monitorProcess) profileIdentityFiles {
	files := profileFiles(usageAccountProfile{"claude", p.profile}, p.home)
	return profileIdentityFiles{first: files.first, valid: files.valid}
}

// record keeps a local outcome of the attempt. It holds no conversation
// content, only the grant-scoped digest of the conversation that was cleared.
func (r *usageContextClearRun) record(ctx context.Context, next store.UsageMaintenanceReceipt) bool {
	ok, err := r.state.AdvanceUsageMaintenance(context.WithoutCancel(ctx), r.grant, r.key, r.receipt, next)
	if err != nil || !ok {
		return false
	}
	r.receipt = next
	return true
}

func (r *usageContextClearRun) finish(ctx context.Context, status string) string {
	next := r.receipt
	next.Phase, next.Cleared = status, r.cleared
	if !r.record(ctx, next) && status == "cleared" {
		return "uncertain"
	}
	return status
}

func contextClearReason(reason string) string {
	switch reason {
	case "editor_unavailable":
		return "busy"
	case "terminal_upgrade":
		return "unsupported"
	}
	if !ops.ValidUsageContextClearStatus(reason) {
		return "unavailable"
	}
	return reason
}

// verify repeats every guard of the monitored pane: the owner's authority,
// the attested process, the selected subscription login and the idle
// lifecycle state of its current conversation. Identity, idle time and
// pending work all come from one lifecycle snapshot. It types nothing.
func (r *usageContextClearRun) verify(ctx context.Context, original *monitorSession) (monitorSession, store.HarnessState, string) {
	e := r.executor
	if status := r.check(ctx); status != "" {
		return monitorSession{}, store.HarnessState{}, status
	}
	found, reason := locateMonitorProcess(ctx, r.host, r.args.Target.WorkerID, r.args.Monitor, true)
	if reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	if original != nil && (!found.pane.Same(original.pane) || found.process != original.process || found.session.Name != original.session.Name) {
		return monitorSession{}, store.HarnessState{}, "busy"
	}
	// The same exact-account proof as the guarded quota path: a sign-out
	// or another login keeps the process binding but not the selection.
	before := credentialGeneration(found.process)
	switch status := nativeMonitorStatus(ctx, r.args.Monitor, found.process); status {
	case "ready":
		r.credentials = credentialGeneration(found.process)
		if !before.matches(r.credentials) {
			// The login changed while it was being checked.
			return monitorSession{}, store.HarnessState{}, "unavailable"
		}
	case "signed_out", "changed", "unsupported":
		return monitorSession{}, store.HarnessState{}, status
	default:
		return monitorSession{}, store.HarnessState{}, "unavailable"
	}
	if reason := e.monitorAuthReason(ctx, found); reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	now := time.Now()
	evidence, reason := r.conversation(ctx, found, now)
	if reason != "" && reason != "fresh" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	if reason == "fresh" {
		return found, evidence, reason
	}
	if evidence.Source == clearLeftAlone {
		if reason := e.monitorIdleHost(ctx, found); reason != "" {
			return monitorSession{}, store.HarnessState{}, reason
		}
		return found, evidence, ""
	}
	if reason := e.monitorIdleState(ctx, found, evidence, true, now); reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	if now.Sub(evidence.LastEvent) < usageContextClearIdle {
		return monitorSession{}, store.HarnessState{}, "recent"
	}
	return found, evidence, ""
}

// clearLeftAlone is the source of the evidence for a session that recorded
// nothing for a long time (leftAlone).
const clearLeftAlone = "claude-registry"

// conversation is the evidence of the conversation the process holds, by the
// rules of the guarded restart (claudeRestartConversation): the lifecycle
// events of this process, which Claude Code's own registry must not
// contradict; or, for a session left alone (an old enough process, silent
// for restartAloneAfter, with no work an older event left open), the
// registry alone. "fresh": a clear began it, nothing was said in it since, and
// it can be resumed. A start without a turn is not enough: an earlier
// conversation that was opened again (by a harness update, for example) still
// holds everything. A conversation without a transcript is not fresh in that
// sense: Claude Code writes none before the first input, and cannot resume
// it after an update. Its clear command counts as input and loses nothing,
// when its events show that it was never used (recoverable).
func (r *usageContextClearRun) conversation(ctx context.Context, found monitorSession, now time.Time) (store.HarnessState, string) {
	none := store.HarnessState{}
	evidence, ok, err := r.state.MonitorHarnessState(ctx, found.session.Name, found.pane.ID, "claude", found.session.Created.Unix(), now)
	if err != nil {
		return none, "unavailable"
	}
	registered, known := claudeRegistered(found.process)
	held := ""
	if known {
		held = ops.UsageID("claude-state-session", r.grant, registered.SessionID)
	}
	file, transcript := claudeTranscriptFile{}, transcriptUnknown
	if known {
		file, transcript = r.transcript(found, registered.SessionID)
	}
	// What this Worker's last clear began, untouched since.
	untouched := known && r.receipt.Cleared != "" && transcript != transcriptUnknown && r.receipt.Cleared == clearedMark(held, file)
	if ok && evidence.NativeID != "" && evidence.ProcessPID == found.process.pid && evidence.ProcessBirth == found.process.birth {
		if known && (registered.Status != "" && registered.Status != "idle" || held != evidence.NativeID) {
			// Claude Code itself does not call the session idle, or the
			// events are behind the conversation it holds.
			return none, "busy"
		}
		if !known || !recoverable(found.process, transcript, registered.Untouched, evidence) {
			return none, "needs_turn"
		}
		if !evidence.TurnSeen && evidence.State == ops.PaneStateStable &&
			(untouched || evidence.StartedByClear && transcript != transcriptAbsent) {
			return evidence, "fresh"
		}
		return evidence, ""
	}
	run := usageMaintenanceRun{executor: r.executor, state: r.state}
	switch {
	case run.leftAlone(ctx, found, "claude", held, now) != "":
		return none, "recent"
	case !known:
		return none, "needs_turn"
	case registered.Status != "idle":
		return none, "busy"
	}
	evidence = store.HarnessState{ProcessPID: found.process.pid, ProcessBirth: found.process.birth, NativeID: held,
		State: ops.PaneStateStable, Source: clearLeftAlone}
	if untouched {
		return evidence, "fresh"
	}
	old, seen, err := run.retained(ctx, found, held, now)
	if err != nil {
		return none, "unavailable"
	}
	seen = seen && old.NativeID == held && old.ProcessBirth == found.process.birth
	if !seen {
		old = store.HarnessState{}
	}
	if !recoverable(found.process, transcript, registered.Untouched, old) {
		return none, "needs_turn"
	}
	if transcript == transcriptPresent && seen && old.StartedByClear && !old.TurnSeen {
		return evidence, "fresh"
	}
	return evidence, ""
}

// recoverable: a clear loses nothing. The conversation has a transcript and
// can be opened again, or it has none because nothing was ever said in it:
// Claude Code's own registry shows a process nobody used, which was started
// for no earlier conversation, and no turn is recorded. Everything else, a
// transcript that cannot be read included, may have been used.
func recoverable(p monitorProcess, transcript transcriptState, untouched bool, events store.HarnessState) bool {
	if transcript != transcriptAbsent {
		return transcript == transcriptPresent
	}
	if !untouched || events.TurnSeen {
		return false
	}
	dir := openOwnedProc(p.pid)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	launch, ok := parseClaudeMaintenanceArgs(procCommandArgs(dir))
	return ok && launch.resume == "" && !launch.continueRecent
}

// clearedMark names a conversation together with its transcript as it stood
// when the clear that began it was confirmed.
func clearedMark(conversation string, file claudeTranscriptFile) string {
	return ops.UsageID("usage-context-cleared", conversation, strconv.FormatInt(file.size, 10), strconv.FormatInt(file.written, 10))
}

// mark is the clearedMark of the conversation a confirmed clear began, once
// Claude Code has written what it writes by itself at its start. "" when the
// registry does not name that conversation.
func (r *usageContextClearRun) mark(ctx context.Context, found monitorSession, conversation string) string {
	settled, stop := context.WithTimeout(context.WithoutCancel(ctx), usageContextClearSettle)
	defer stop()
	last := ""
	for {
		registered, known := claudeRegistered(found.process)
		if !known || ops.UsageID("claude-state-session", r.grant, registered.SessionID) != conversation {
			return ""
		}
		file, transcript := r.transcript(found, registered.SessionID)
		if transcript == transcriptUnknown {
			return ""
		}
		now := clearedMark(conversation, file)
		if now == last && transcript == transcriptPresent {
			return now
		}
		last = now
		select {
		case <-settled.Done():
			return last
		case <-time.After(usageContextClearSettle / 4):
		}
	}
}

// usageContextClearSettle bounds the wait for the first writes of a new
// conversation.
const usageContextClearSettle = 2 * time.Second

// transcript is what is known about the transcript of a conversation.
func (r *usageContextClearRun) transcript(found monitorSession, id string) (claudeTranscriptFile, transcriptState) {
	dir := openOwnedProc(found.process.pid)
	if dir == nil {
		return claudeTranscriptFile{}, transcriptUnknown
	}
	src, ok := procClaudeSrc(dir)
	_ = dir.Close()
	if !ok || src.Cwd == "" {
		return claudeTranscriptFile{}, transcriptUnknown
	}
	return claudeTranscriptAnywhere(found.process.profile, src.Cwd, id)
}

// retained is the state the pane's still kept lifecycle events show for the
// held conversation.
func (m *usageMaintenanceRun) retained(ctx context.Context, current monitorSession, held string, now time.Time) (store.HarnessState, bool, error) {
	state, ok := m.state.(interface {
		MonitorHarnessStateRetained(context.Context, string, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	})
	if !ok {
		return store.HarnessState{}, false, nil
	}
	return state.MonitorHarnessStateRetained(ctx, current.session.Name, current.pane.ID, "claude", held, current.session.Created.Unix(), now)
}

// monitorIdleState applies the idle checks to one lifecycle snapshot, so a
// caller can use the same snapshot for its other decisions.
func (e *Executor) monitorIdleState(ctx context.Context, current monitorSession, s store.HarnessState, found bool, now time.Time) string {
	if reason := e.monitorIdleHost(ctx, current); reason != "" {
		return reason
	}
	return monitorIdleEvidence(current, s, found, now)
}

// sameEvidence reports whether nothing happened in the conversation between
// two snapshots.
func sameEvidence(a, b store.HarnessState) bool {
	return a.Source == b.Source && a.NativeID == b.NativeID && a.LastEvent.Equal(b.LastEvent) && a.State == b.State &&
		a.Reason == b.Reason && a.PendingSchedules == b.PendingSchedules && a.SessionStarted.Equal(b.SessionStarted)
}

func (r *usageContextClearRun) clear(ctx context.Context) string {
	e := r.executor
	first, _, reason := r.verify(ctx, nil)
	if reason != "" {
		return contextClearReason(reason)
	}
	unlock, err := e.locks.Lock(ctx, PaneKey(first.pane.ID), 0)
	if err != nil {
		return "busy"
	}
	defer unlock()
	current, evidence, reason := r.verify(ctx, &first)
	if reason != "" {
		return contextClearReason(reason)
	}
	// The editor must be the current, empty Claude composer. A draft,
	// a dialog or a running turn refuses without typing.
	empty, reason := e.monitorComposer(ctx, current, "")
	if reason != "" {
		return contextClearReason(reason)
	}
	if !r.host.ConfirmUsageMonitorIdle(ctx, current.pane, current.session.HostID, empty.cursor, empty.row) {
		return "busy"
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < usageContextClearConfirm+5*time.Second {
		return "busy"
	}
	if !r.record(ctx, store.UsageMaintenanceReceipt{Revision: r.args.Revision, Attempt: r.args.AttemptID, Phase: "clearing",
		OldBinding: r.args.Monitor.Binding, Pane: maintenancePane(current), Conversation: evidence.NativeID, StartedAt: time.Now().UnixNano()}) {
		return "unavailable"
	}
	// Revalidate everything after the receipt write, immediately before
	// the keys: a turn, wakeup, dialog or draft that began meanwhile refuses.
	checked, again, reason := r.verify(ctx, &current)
	if reason != "" {
		return r.finish(ctx, contextClearReason(reason))
	}
	if !sameEvidence(evidence, again) {
		return r.finish(ctx, "busy")
	}
	composer, reason := e.monitorComposer(ctx, checked, "")
	if reason != "" {
		return r.finish(ctx, contextClearReason(reason))
	}
	if composer.digest != empty.digest || composer.cursor != empty.cursor || composer.row != empty.row {
		return r.finish(ctx, "busy")
	}
	// Hold the store's write lock from the last checks through the keys.
	// A share change (Hub or local command) and a lifecycle hook event are
	// committed through this store, so they land either before the re-reads
	// below, which then refuse, or after the keys. The pane lock is held too.
	release, err := r.state.HoldWrites(ctx)
	if err != nil {
		return r.finish(ctx, "busy")
	}
	sent, status := r.submit(ctx, checked, again, composer)
	release()
	if status != "" {
		return r.finish(ctx, status)
	}
	status, began := r.confirm(ctx, checked, evidence, sent)
	if status == "cleared" {
		r.cleared = r.mark(ctx, checked, began)
	}
	return r.finish(ctx, status)
}

// submit makes the last re-reads, in this order: the credential generation
// of the account proof, one lifecycle snapshot and the share and access
// policy. Then it sends the keys in the tmux command queue that checks the
// editor and the session name again. A change that lands within the few
// milliseconds between these re-reads and the keys and is not serialized by
// the store (a credential file written by another process) is not caught.
func (r *usageContextClearRun) submit(ctx context.Context, checked monitorSession, evidence store.HarnessState, composer monitorComposer) (time.Time, string) {
	if !r.credentials.matches(credentialGeneration(checked.process)) {
		return time.Time{}, "changed"
	}
	final, reason := r.conversation(ctx, checked, time.Now())
	if reason != "" || !sameEvidence(evidence, final) {
		return time.Time{}, "busy"
	}
	if status := r.check(ctx); status != "" {
		return time.Time{}, status
	}
	sent := time.Now()
	if err := r.host.ClearUsageMonitor(ctx, checked.pane, checked.session.HostID, checked.session.Name, composer.cursor, composer.row); err != nil {
		if errors.Is(err, term.ErrPaneChanged) || errors.Is(err, term.ErrNotFound) {
			return time.Time{}, "busy"
		}
		return time.Time{}, "uncertain"
	}
	return sent, ""
}

// confirm accepts only the start of a different conversation that the
// harness reported as the result of its clear command, in the same attested
// process, after the keys were sent; it returns that conversation. A launch
// or resume, another process generation or a missing start leaves the
// outcome uncertain. A session left alone may have an exporter that reports
// nothing at all: with complete silence since the keys, Claude Code's own
// registry names the conversation the same process holds now.
func (r *usageContextClearRun) confirm(ctx context.Context, original monitorSession, before store.HarnessState, sent time.Time) (string, string) {
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), usageContextClearConfirm)
	defer stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	began := ""
	for {
		current, reason := locateMonitorProcess(observe, r.host, r.args.Target.WorkerID, r.args.Monitor, true)
		if reason == "" && current.pane.Same(original.pane) && current.process == original.process {
			state, found, err := r.state.MonitorHarnessState(observe, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), time.Now())
			if err == nil && found && state.NativeID != "" && state.NativeID != before.NativeID && state.StartedByClear &&
				state.ProcessPID == original.process.pid && state.ProcessBirth == original.process.birth &&
				!state.SessionStarted.Before(sent) {
				return "cleared", state.NativeID
			}
			if before.Source == clearLeftAlone {
				began = r.registryCleared(observe, current, before, sent)
			}
		}
		select {
		case <-observe.Done():
			if began != "" {
				return "cleared", began
			}
			return "uncertain", ""
		case <-tick.C:
		}
	}
}

// registryCleared is the conversation Claude Code's registry names for the
// process after the keys, when it is another one than before and no
// lifecycle event was recorded since.
func (r *usageContextClearRun) registryCleared(ctx context.Context, current monitorSession, before store.HarnessState, sent time.Time) string {
	quiet, ok := r.state.(interface {
		MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
	})
	if !ok {
		return ""
	}
	if silent, err := quiet.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), sent); err != nil || !silent {
		return ""
	}
	registered, known := claudeRegistered(current.process)
	if !known || registered.Status != "idle" {
		return ""
	}
	if now := ops.UsageID("claude-state-session", r.grant, registered.SessionID); now != before.NativeID {
		return now
	}
	return ""
}
