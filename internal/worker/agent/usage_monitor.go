package agent

import (
	"context"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type usageMonitorHost interface {
	usageProfileHost
	UsageMonitorSupported() bool
	UsageMonitorSnapshot(context.Context, term.PaneRef) (ops.Screen, error)
	UsageMonitorInputSupported() bool
	ConfirmUsageMonitorIdle(context.Context, term.PaneRef, string, ops.Cursor, string) bool
}

type monitorGrantReader interface {
	UsageMonitorGrantID(context.Context, string, string) (string, error)
}

type monitorStateReader interface {
	MonitorHarnessState(context.Context, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	MonitorAuthEvidence(context.Context, string, string, int64, int, string, time.Time, time.Time) (string, error)
}

// Set only by the authenticated operation server. A direct Executor
// request, a console grant or a copied JSON body cannot supply this proof.
type usageMonitorLinkKey struct{}
type usageMonitorLink struct {
	ctx           context.Context
	owner, worker string
	paused        func() bool
}

type monitorSession struct {
	session term.Session
	pane    term.PaneRef
	process monitorProcess
	// target is the selection this session was located for.
	target ops.UsageMonitorTarget
	// starts reads the pane's start command where the host can (tmux).
	starts paneStartHost
}

func (e *Executor) monitorHost() (usageMonitorHost, bool) {
	h, ok := e.host.(usageMonitorHost)
	return h, ok && h.UsageMonitorSupported()
}

func usageHostSessionID(s term.Session) string {
	return ops.UsageID("host-session", s.Name, s.HostID, s.Created.UTC().Format(time.RFC3339Nano))
}

func locateMonitor(ctx context.Context, host usageMonitorHost, workerID string, target ops.UsageMonitorTarget) (monitorSession, string) {
	return locateMonitorProcess(ctx, host, workerID, target, true)
}

func locateMonitorProcess(ctx context.Context, host usageMonitorHost, workerID string, target ops.UsageMonitorTarget, requireBinding bool) (monitorSession, string) {
	if !target.Live(time.Now()) {
		return monitorSession{}, "unavailable"
	}
	if target.AccountID == "" || target.AuthMode != "subscription" || usageHarnessProvider[target.Harness] != target.Provider {
		return monitorSession{}, "unsupported"
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return monitorSession{}, "unavailable"
	}
	for _, session := range sessions {
		if session.Name != target.Name {
			continue
		}
		if session.Instance == "" || session.HostID == "" || session.Created.IsZero() {
			return monitorSession{}, "unavailable"
		}
		if ops.UsageID("hub-session", workerID, usageHostSessionID(session)) != target.SessionID {
			return monitorSession{}, "changed"
		}
		pane, ok := session.ActivePane()
		if !ok {
			return monitorSession{}, "unavailable"
		}
		detector := usageDetector.Snapshot(usageProcTimeout)
		pid := detector.ForegroundPID(ctx, pane.Ref.PID, target.Harness)
		if pid <= 0 {
			return monitorSession{}, "unavailable"
		}
		process, reason := readMonitorProcess(target.Harness, pid)
		if reason != "" {
			if reason == "changed" {
				// An unreadable or exited process cannot prove a replacement.
				reason = "unavailable"
			}
			return monitorSession{}, reason
		}
		binding := process.binding(session, pane.Ref, target.Harness)
		if binding == "" {
			return monitorSession{}, "unavailable"
		}
		if requireBinding && binding != target.Binding {
			return monitorSession{}, "changed"
		}
		starts, _ := host.(paneStartHost)
		return monitorSession{session: session, pane: pane.Ref, process: process, target: target, starts: starts}, ""
	}
	return monitorSession{}, "unavailable"
}

func (e *Executor) inspectMonitor(ctx context.Context, workerID string, target ops.UsageMonitorTarget) (string, bool) {
	if status, verified, handled := e.inspectCodexMonitor(ctx, workerID, target); handled {
		return status, verified
	}
	host, ok := e.monitorHost()
	if !ok {
		return "unsupported", false
	}
	current, reason := locateMonitor(ctx, host, workerID, target)
	if reason != "" {
		return reason, false
	}
	status := nativeMonitorStatus(ctx, target, current.process)
	current, reason = locateMonitor(ctx, host, workerID, target)
	if reason != "" {
		return reason, false
	}
	if status == "signed_out" || status == "changed" {
		return status, false
	}
	if target.Harness == "claude" && e.monitorAuthReason(ctx, current) == "signed_out" {
		return "signed_out", false
	}
	if status != "ready" {
		return status, status == "native"
	}
	return e.monitorAllowed(ctx, current, target.PrivatePrompt), true
}

// monitorAuthReason reads the last login failure the console reported. It
// stands until a later turn of the console succeeds, or until the profile's
// stored login was written again after it and is proven to be the selected
// account's: an idle console reports no turn, only that it is still there.
func (e *Executor) monitorAuthReason(ctx context.Context, current monitorSession) string {
	reader, ok := e.state.(monitorStateReader)
	if !ok {
		return "unavailable"
	}
	now := time.Now()
	read := func(loginSince time.Time) (string, error) {
		return reader.MonitorAuthEvidence(ctx, current.session.Name, current.pane.ID, current.session.Created.Unix(),
			current.process.pid, current.process.birth, now, loginSince)
	}
	evidence, err := read(time.Time{})
	if err != nil {
		return "unavailable"
	}
	if written := current.process.loginWritten(); evidence != "" && !written.IsZero() && !written.After(now) {
		if later, err := read(written); err == nil && later == "" &&
			nativeMonitorStatus(ctx, current.target, current.process) == "ready" && current.process.loginWritten().Equal(written) {
			return ""
		}
	}
	switch evidence {
	case "failed":
		return "signed_out"
	case "pending":
		return "needs_turn"
	default:
		return ""
	}
}

// monitorAllowed is the local authority for the refresh message: "ready", or
// "not_shared" for a session that takes no ordinary input and that the owner
// did not select privately. The message is sent by a process of its own
// (runClaudeMonitor) and never enters the console, so what the console shows,
// who is attached to it and when it last worked say nothing about it.
func (e *Executor) monitorAllowed(ctx context.Context, current monitorSession, private bool) string {
	if e.checkPolicy(ctx, ops.Target{SessionName: current.session.Name}, !private) != nil {
		return "not_shared"
	}
	return "ready"
}

func (e *Executor) sendUsageMonitor(ctx context.Context, rq Request, op ops.Op, args ops.SendTextArgs) (ops.WriteResult, error) {
	target := *args.Monitor
	workerID := e.policy.WorkerID()
	var initialGrant string
	check := func(ctx context.Context) error {
		owner := e.policy.OwnerID()
		origin := rq.Origin
		reader, ok := e.state.(monitorGrantReader)
		// The Hub omits its redundant frame stamp when target.worker_id
		// already names the authorized Worker. If present both must match.
		if !ok || workerID == "" || e.policy.WorkerID() != workerID || args.Target.WorkerID != workerID ||
			rq.TargetWorkerID != "" && rq.TargetWorkerID != workerID ||
			owner == "" || origin == nil || origin.Kind != proto.OriginUser || origin.UserID != owner || origin.ActorID != "" ||
			origin.Validate() != nil || e.usageRestricted.Load() != nil {
			return apiErr(proto.CodeForbidden, "", "only the current Worker owner can authorize a monitor write")
		}
		link, linked := ctx.Value(usageMonitorLinkKey{}).(usageMonitorLink)
		if !linked && (target.PrivatePrompt || rq.FrameRequestID != "") || target.PrivatePrompt && rq.Map == nil {
			return apiErr(proto.CodeForbidden, "", "monitor refresh requires the current owner's live monitor")
		}
		if linked && (link.ctx == nil || link.ctx.Err() != nil || link.owner != owner || link.worker != workerID ||
			link.paused != nil && link.paused() || rq.FrameRequestID != args.RequestID || !target.Live(time.Now())) {
			return apiErr(proto.CodeForbidden, "", "monitor refresh requires the current owner's live monitor")
		}
		if err := e.checkPolicy(ctx, args.Target, !target.PrivatePrompt); err != nil {
			return err
		}
		grant, err := reader.UsageMonitorGrantID(ctx, workerID, owner)
		if err != nil {
			return internalErr("read usage monitor grant", err)
		}
		if grant == "" || initialGrant != "" && grant != initialGrant {
			return apiErr(proto.CodeForbidden, "", "the usage enrollment changed")
		}
		initialGrant = grant
		return decideWriteAgain(ctx)
	}
	return e.writeChecked(ctx, op, args.WriteArgs, args.Target, check, func(ctx context.Context) (ops.WriteResult, error) {
		return e.runUsageMonitor(ctx, rq, op, args.Target, target, check)
	})
}

func monitorOutcome(outcome ops.Outcome, reason string) (ops.WriteResult, error) {
	if reason != "" {
		reason = "monitor_" + reason
	}
	return ops.WriteResult{Outcome: outcome, Reason: reason}, nil
}

func (e *Executor) runUsageMonitor(ctx context.Context, rq Request, op ops.Op, dest ops.Target, target ops.UsageMonitorTarget, check func(context.Context) error) (ops.WriteResult, error) {
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(target.ExpiresAt))
	defer cancel()
	host, ok := e.monitorHost()
	if !ok || target.Harness != "claude" {
		return monitorOutcome(ops.OutcomeFailedNotSent, "unsupported")
	}
	current, reason := locateMonitor(ctx, host, dest.WorkerID, target)
	if reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	unlock, err := e.locks.Lock(ctx, PaneKey(current.pane.ID), e.lockWait)
	if err != nil {
		return monitorOutcome(ops.OutcomeFailedNotSent, "busy")
	}
	defer unlock()
	if err := authorizeWrite(op.Actions, rq.Actions, ops.PaneKindAgentPrefix+"claude"); err != nil {
		return ops.WriteResult{}, err
	}
	checkReady := func() string {
		if ctx.Err() != nil || !target.Live(time.Now()) {
			return "unavailable"
		}
		if err := check(ctx); err != nil {
			if ae, ok := AsAPIError(err); ok && ae.Code == proto.CodeForbidden {
				return "not_shared"
			}
			return "unavailable"
		}
		return ""
	}
	verify := func() (monitorSession, string) {
		if reason := checkReady(); reason != "" {
			return monitorSession{}, reason
		}
		found, reason := locateMonitor(ctx, host, dest.WorkerID, target)
		if reason != "" {
			return monitorSession{}, reason
		}
		if !found.pane.Same(current.pane) || found.process != current.process {
			// The binding still matched. Require a later check if a local
			// pane field fluctuated without establishing a replacement.
			return monitorSession{}, "busy"
		}
		// An older failed turn of the console that no later turn resolved
		// ("needs_turn") does not count: the message's own process proves
		// the login with the provider before it sends anything.
		if e.monitorAuthReason(ctx, found) == "signed_out" {
			return monitorSession{}, "signed_out"
		}
		if reason := e.monitorAllowed(ctx, found, target.PrivatePrompt); reason != "ready" {
			return monitorSession{}, reason
		}
		return found, ""
	}
	if _, reason := verify(); reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	if status := nativeMonitorStatus(ctx, target, current.process); status != "ready" {
		return monitorOutcome(ops.OutcomeFailedNotSent, status)
	}
	current, reason = verify()
	if reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	recheck := func() string {
		_, reason := verify()
		return reason
	}
	// The recheck lists sessions and reads the login after its own look at
	// the authority. A pause or a withdrawal meanwhile must still count, so
	// the authority alone is read once more right before the message.
	outcome, reason := runClaudeMonitor(ctx, current.process, target, recheck, checkReady)
	return monitorOutcome(outcome, reason)
}

// paneStartHost reads a pane's start command and start directory.
type paneStartHost interface {
	UsageMonitorStart(context.Context, term.PaneRef) (string, string, bool)
}
