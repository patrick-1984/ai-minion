package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/diag"
)

// enableDebugRemoteHelp is the part of every refusal that says how to allow
// remote debug on the Worker machine.
const enableDebugRemoteHelp = "On the Worker machine start it with `minion worker up --foreground --allow-debug-remote` " +
	"(add your usual flags), or for the service run `minion worker config set allow_debug_remote true` and restart it " +
	"(`minion worker up`, or `minion worker down` and `minion worker up`). MINION_ALLOW_DEBUG_REMOTE=1 works as well."

// maxLogsBytes bounds the JSON size of the lines one worker_logs answer
// carries, well below the stream frame limit.
const maxLogsBytes = 700 << 10

// debugRemote serves worker_debug and worker_logs (v0.10.0): the owner of the
// Worker or an administrator switches debug logging on for a while and reads
// the recent log, through the Hub, and only when this Worker allows it
// (allow_debug_remote, off by default).
//
// A Worker with a diagnostics journal (the Android app, AND-10) also serves
// worker_logs read-only with debug off: the journal's records of the last
// hour, redacted; the in-memory log lines still need allow_debug_remote, and
// worker_debug (the mutation) stays refused without it.
type debugRemote struct {
	log      *slog.Logger
	allowed  bool
	live     *logx.Live
	journal  *diag.Journal
	workerID func() string
	now      func() time.Time
	// afterFunc runs f after d; the returned function cancels it (tests
	// replace it).
	afterFunc func(d time.Duration, f func()) (stop func() bool)

	mu     sync.Mutex
	until  time.Time
	cancel func() bool
}

// setupDebugRemote reads allow_debug_remote and registers the two ops on the
// executor. Without a runtime log control (tests, an embedded Worker) both ops
// answer that remote debug is not available.
func setupDebugRemote(log *slog.Logger, s Settings, ex *Executor) *debugRemote {
	d := &debugRemote{log: log, live: s.LogLive, now: time.Now, afterFunc: realAfterFunc}
	if p := ex.Policy(); p != nil {
		d.workerID = p.WorkerID
		p.OnIdentityChange(d.identityChanged)
	}
	if s.Resolver != nil {
		on, err := config.ResolveBool(s.Resolver, config.KeyAllowDebugRemote)
		if err != nil {
			log.Warn("remote debug stays off: the setting is invalid", "error", err.Error())
		}
		d.allowed = on && err == nil
	}
	log.Debug("remote debug", "allow_debug_remote", d.allowed, "log_control", d.live != nil)
	d.register(ex)
	return d
}

// withDebugFact adds whether remote debug is allowed to the hello facts, so
// that the Hub shows the Debug panel only where it works.
func withDebugFact(facts func() transport.WorkerFacts, d *debugRemote) func() transport.WorkerFacts {
	return func() transport.WorkerFacts {
		f := facts()
		f.DebugRemote = d.Allowed()
		return f
	}
}

func realAfterFunc(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }

func (d *debugRemote) register(e *Executor) {
	e.Handle(ops.OpWorkerDebug, d.handleDebug)
	e.Handle(ops.OpWorkerLogs, d.handleLogs)
}

// Allowed reports whether this Worker serves remote debug (the hello fact).
func (d *debugRemote) Allowed() bool { return d.allowed && d.live != nil }

// DiagRead reports whether this Worker serves its diagnostics journal
// (diag.read.v1).
func (d *debugRemote) DiagRead() bool { return d.journal != nil }

// checkRead admits a worker_logs request: one the Hub routed to this Worker,
// served from the journal with debug off, or from the in-memory log when
// remote debug is allowed.
func (d *debugRemote) checkRead(rq Request, workerID string) error {
	if d.journal == nil {
		return d.check(rq, workerID)
	}
	if rq.Origin == nil {
		return apiErr(proto.CodeForbidden, "", "diagnostics are read through the Hub; on this machine read the files under the state directory's diag folder")
	}
	if d.workerID == nil || workerID == "" || workerID != d.workerID() {
		return apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	return nil
}

// check admits only a request the Hub routed to this Worker, and only when the
// Worker allows remote debug.
func (d *debugRemote) check(rq Request, workerID string) error {
	if rq.Origin == nil {
		return apiErr(proto.CodeForbidden, "", "remote debug is run through the Hub; on this machine use `minion worker up --foreground --debug` instead")
	}
	if d.workerID == nil || workerID == "" || workerID != d.workerID() {
		return apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	if !d.allowed {
		return apiErr(proto.CodeForbidden, "", "this Worker does not allow remote debug (allow_debug_remote is off). "+enableDebugRemoteHelp)
	}
	if d.live == nil {
		return apiErr(proto.CodeForbidden, "", "this Worker runs without a switchable log, so remote debug is not available")
	}
	return nil
}

func (d *debugRemote) handleDebug(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.WorkerDebugArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := d.check(rq, args.WorkerID); err != nil {
		return nil, err
	}
	// The switch is decided again by the access map in force (A18).
	if err := decideWriteAgain(ctx); err != nil {
		return nil, err
	}
	if !args.Enabled {
		st := d.set(false, 0)
		d.log.Info("debug logging switched off through the Hub")
		return st, nil
	}
	minutes := args.Minutes
	switch {
	case minutes == 0:
		minutes = ops.DefaultDebugMinutes
	case minutes < 0 || minutes > ops.MaxDebugMinutes:
		return nil, apiErr(proto.CodeInvalidArgument, "minutes", "minutes must be 1 to 1440")
	}
	st := d.set(true, time.Duration(minutes)*time.Minute)
	d.log.Info("debug logging switched on through the Hub", "minutes", minutes)
	return st, nil
}

// set switches debug logging; on keeps it for dur, then it switches itself
// off. It returns the state it left, sampled under the same lock, so that a
// concurrent request cannot change the answer of this one.
func (d *debugRemote) set(on bool, dur time.Duration) ops.WorkerDebugState {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopLocked()
	d.live.SetDebug(on)
	if on {
		d.until = d.now().Add(dur)
		until := d.until
		d.cancel = d.afterFunc(dur, func() { d.expire(until) })
	}
	return d.stateLocked()
}

// stopLocked cancels the auto-off timer of a remote debug period; d.mu is held.
func (d *debugRemote) stopLocked() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.until = time.Time{}
}

// identityChanged runs when the Worker's id or owner changes (re-pairing,
// reassignment, removal): the recent log of the former ownership must not
// reach the new owner, and a debug period the former owner started ends.
func (d *debugRemote) identityChanged() {
	if d.journal != nil {
		// The journal of the former enrollment or owner must not reach the
		// new owner either.
		d.journal.Purge()
	}
	if d.live == nil {
		return
	}
	d.mu.Lock()
	wasRemote := !d.until.IsZero()
	d.stopLocked()
	if wasRemote {
		d.live.SetDebug(false)
	}
	d.live.Ring.Reset()
	d.mu.Unlock()
	d.log.Info("the Worker's enrollment or owner changed: its in-memory log was cleared and remote debug logging is off")
}

// expire ends the remote debug that was switched on until until, unless a
// later request replaced it.
func (d *debugRemote) expire(until time.Time) {
	d.mu.Lock()
	if !d.until.Equal(until) {
		d.mu.Unlock()
		return
	}
	d.until, d.cancel = time.Time{}, nil
	d.live.SetDebug(false)
	d.mu.Unlock()
	d.log.Info("remote debug logging ended (its time was up)")
}

func (d *debugRemote) state() ops.WorkerDebugState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stateLocked()
}

// stateLocked is state with d.mu held.
func (d *debugRemote) stateLocked() ops.WorkerDebugState {
	st := ops.WorkerDebugState{Debug: d.live.Debug(), Level: strings.ToLower(d.live.Level.Level().String())}
	if !d.until.IsZero() {
		at := ops.Timestamp(d.until)
		st.Remote, st.Until = true, &at
		if left := d.until.Sub(d.now()); left > 0 {
			st.RemainingSeconds = int(left / time.Second)
		}
	}
	return st
}

func (d *debugRemote) handleLogs(_ context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.WorkerLogsArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := d.checkRead(rq, args.WorkerID); err != nil {
		return nil, err
	}
	n := args.Lines
	switch {
	case n == 0:
		n = ops.DefaultLogLines
	case n < 0 || n > ops.MaxLogLines:
		return nil, apiErr(proto.CodeInvalidArgument, "lines", "lines must be 1 to 2000")
	}
	if args.Records < 0 || args.Records > ops.MaxDiagRecords {
		return nil, apiErr(proto.CodeInvalidArgument, "records", "records must be 1 to 1000")
	}
	res := ops.WorkerLogsResult{Lines: []string{}}
	budget := maxLogsBytes
	if d.journal != nil {
		limit := args.Records
		if limit == 0 {
			limit = ops.DefaultDiagRecords
		}
		max := budget
		if d.Allowed() {
			max = budget / 2
		}
		jr, err := d.journal.Read(diag.Query{Before: args.Before, Limit: limit, MaxBytes: max})
		if err != nil {
			return nil, apiErr(proto.CodeInvalidArgument, "before", "before is not a cursor of an earlier answer")
		}
		res.Diag = &ops.WorkerDiagJournal{Records: jr.Records, Since: ops.Timestamp(jr.Since), NextBefore: jr.NextBefore,
			Truncated: jr.Truncated, Partial: jr.Partial, BootID: d.journal.BootID(), ProcStart: d.journal.Proc()}
		if res.Diag.Records == nil {
			res.Diag.Records = []proto.DiagRecord{}
		}
		for _, r := range jr.Records {
			b, _ := json.Marshal(r)
			budget -= len(b) + 1
		}
	}
	if !d.Allowed() {
		res.LinesWithheld = "the in-memory log needs remote debug (allow_debug_remote), which is off; the diagnostics journal is shown"
		if d.live != nil {
			res.WorkerDebugState = d.state()
		}
		return res, nil
	}
	lines := d.live.Ring.Tail(n)
	// Keep the newest lines that fit into one answer.
	size, from := 0, len(lines)
	for from > 0 {
		b, _ := json.Marshal(lines[from-1])
		if size+len(b)+1 > budget {
			break
		}
		size += len(b) + 1
		from--
	}
	kept, _, dropped := d.live.Ring.Stats()
	res.WorkerDebugState, res.Lines, res.Kept, res.Dropped = d.state(), append([]string{}, lines[from:]...), kept, dropped
	return res, nil
}

// errString is err's text for a log attribute, the remote log or the update
// status, or "" for nil. Every URL in it is cut to scheme and host
// ([logx.ErrorText], which rebuilds a *url.Error with [logx.SafeURL]): a dial
// or download error can quote a proxy, mirror or reverse-proxy URL with a
// credential in its user information, path or query.
func errString(err error) string { return logx.ErrorText(err) }
