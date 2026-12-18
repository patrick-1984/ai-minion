//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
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
	// usageContextClearConfirm bounds the wait for the new conversation
	// after the clear command. A later observation cannot turn the outcome
	// into a success: the attempt stays uncertain.
	usageContextClearConfirm = 10 * time.Second
	// usageContextClearCommand is the only text this operation types.
	usageContextClearCommand = "/clear"
)

type usageContextClearHost interface {
	usageMonitorHost
	ClearUsageMonitor(context.Context, term.PaneRef, string, ops.Cursor, string) error
}

func (e *Executor) registerUsageContextClear() {
	host, hostOK := e.host.(usageContextClearHost)
	state, stateOK := e.state.(usageMaintenanceState)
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

func (e *Executor) usageContextClear(ctx context.Context, rq Request, host usageContextClearHost, state usageMaintenanceState) (ops.UsageContextClearResult, error) {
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
	state    usageMaintenanceState
	args     ops.UsageContextClearArgs
	grant    string
	key      string
	check    func(context.Context) string
	receipt  store.UsageMaintenanceReceipt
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
	next.Phase = status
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
// the attested process, its login evidence and the idle lifecycle state of
// its current conversation. It types nothing.
func (r *usageContextClearRun) verify(ctx context.Context, original *monitorSession) (monitorSession, store.HarnessState, string) {
	e := r.executor
	if status := r.check(ctx); status != "" {
		return monitorSession{}, store.HarnessState{}, status
	}
	found, reason := locateMonitorProcess(ctx, r.host, r.args.Target.WorkerID, r.args.Monitor, true)
	if reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	if original != nil && (!found.pane.Same(original.pane) || found.process != original.process) {
		return monitorSession{}, store.HarnessState{}, "busy"
	}
	if reason := e.monitorAuthReason(ctx, found); reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	evidence, ok, err := r.state.MonitorHarnessState(ctx, found.session.Name, found.pane.ID, "claude", found.session.Created.Unix(), time.Now())
	if err != nil {
		return monitorSession{}, store.HarnessState{}, "unavailable"
	}
	if !ok || evidence.NativeID == "" || evidence.ProcessPID != found.process.pid || evidence.ProcessBirth != found.process.birth {
		return monitorSession{}, store.HarnessState{}, "needs_turn"
	}
	if !evidence.SessionStarted.IsZero() && !evidence.TurnSeen && evidence.State == ops.PaneStateStable {
		return found, evidence, "fresh"
	}
	if reason := e.monitorIdle(ctx, found); reason != "" {
		return monitorSession{}, store.HarnessState{}, reason
	}
	if time.Since(evidence.LastEvent) < usageContextClearIdle {
		return monitorSession{}, store.HarnessState{}, "recent"
	}
	return found, evidence, ""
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
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < usageContextClearConfirm+2*time.Second {
		return "busy"
	}
	checked, again, reason := r.verify(ctx, &current)
	if reason != "" {
		return contextClearReason(reason)
	}
	if again.NativeID != evidence.NativeID {
		return "busy"
	}
	composer, reason := e.monitorComposer(ctx, checked, "")
	if reason != "" {
		return contextClearReason(reason)
	}
	if composer.digest != empty.digest || composer.cursor != empty.cursor || composer.row != empty.row {
		return "busy"
	}
	sent := time.Now()
	if !r.record(ctx, store.UsageMaintenanceReceipt{Revision: r.args.Revision, Attempt: r.args.AttemptID, Phase: "clearing",
		OldBinding: r.args.Monitor.Binding, Pane: maintenancePane(checked), Conversation: evidence.NativeID, StartedAt: sent.UnixNano()}) {
		return "unavailable"
	}
	if status := r.check(ctx); status != "" {
		return r.finish(ctx, status)
	}
	if err := r.host.ClearUsageMonitor(ctx, checked.pane, checked.session.HostID, composer.cursor, composer.row); err != nil {
		if errors.Is(err, term.ErrPaneChanged) || errors.Is(err, term.ErrNotFound) {
			return r.finish(ctx, "busy")
		}
		return r.finish(ctx, "uncertain")
	}
	return r.finish(ctx, r.confirm(ctx, checked, evidence.NativeID, sent))
}

// confirm accepts only the lifecycle start of a different conversation in
// the same attested process after the command was sent. A missing or late
// start leaves the outcome uncertain and is never retried automatically.
func (r *usageContextClearRun) confirm(ctx context.Context, original monitorSession, before string, sent time.Time) string {
	observe, stop := context.WithTimeout(context.WithoutCancel(ctx), usageContextClearConfirm)
	defer stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		current, reason := locateMonitorProcess(observe, r.host, r.args.Target.WorkerID, r.args.Monitor, true)
		if reason == "" && current.pane.Same(original.pane) && current.process == original.process {
			state, found, err := r.state.MonitorHarnessState(observe, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), time.Now())
			if err == nil && found && state.NativeID != "" && state.NativeID != before &&
				state.ProcessPID == original.process.pid && state.ProcessBirth == original.process.birth &&
				!state.SessionStarted.Before(sent) {
				return "cleared"
			}
		}
		select {
		case <-observe.Done():
			return "uncertain"
		case <-tick.C:
		}
	}
}
