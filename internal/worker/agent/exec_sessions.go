package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// maxAutoNameTries bounds how often session_create picks another minion-N
// name because another creator took the free one first.
const maxAutoNameTries = 100

// listParallel bounds the concurrent pane inspections of sessions_list.
const listParallel = 8

// pane is one resolved and classified pane.
type pane struct {
	ref    term.PaneRef
	info   ops.PaneInfo
	class  agentdetect.Result
	screen ops.Screen
	// incomplete is set when the host could not give the whole visible screen
	// (term.ErrIncomplete). The screen is the partial one, the classification
	// is made on it, and no dialog digest is issued: a binding to a screen with
	// missing content would approve changes that nobody could see.
	incomplete bool
}

// resolve resolves a target to one pane (R88: the session name is the
// identity). A missing session or pane is a target_not_found API error.
func (e *Executor) resolve(ctx context.Context, t ops.Target) (term.PaneRef, error) {
	ref, err := e.host.ResolvePane(ctx, t)
	if err != nil {
		return term.PaneRef{}, hostErr("resolve target", err)
	}
	return ref, nil
}

// basicInfo is the pane info without window, index or classification.
func basicInfo(session string, ref term.PaneRef) ops.PaneInfo {
	return ops.PaneInfo{Session: session, ID: ref.ID, Command: ref.Command, PID: ref.PID}
}

// locate fills window, index and the session generation of a pane from the
// host's listing. It is best effort: the values stay zero when the listing
// fails or the pane has just gone. A caller that binds a write to the reviewed
// pane treats a zero generation as a mismatch, so a failed listing fails safe.
func (e *Executor) locate(ctx context.Context, info *ops.PaneInfo) {
	sessions, err := e.host.ListSessions(ctx)
	if err != nil {
		return
	}
	for _, s := range sessions {
		if s.Name != info.Session {
			continue
		}
		for _, p := range s.Panes {
			if p.Ref.ID == info.ID {
				info.Window, info.Index = p.Window, p.Index
				if !s.Created.IsZero() {
					info.SessionCreated = s.Created.Unix()
				}
				return
			}
		}
	}
}

// inspect reads the visible screen of the pane and classifies it. The
// classification is the only place that decides kind and state (AD-12).
func (e *Executor) inspect(ctx context.Context, session string, ref term.PaneRef) (*pane, error) {
	scr, err := e.host.Snapshot(ctx, ref)
	incomplete := false
	if err != nil {
		if !errors.Is(err, term.ErrIncomplete) {
			return nil, hostErr("read the pane", err)
		}
		incomplete = true
	}
	p := &pane{ref: ref, screen: scr, info: basicInfo(session, ref), incomplete: incomplete}
	if kind, state, ok := paneStateOf(e.host, ref); ok {
		// A host without screens (a Claude app connection) reports kind and
		// state itself; its screen is a status card it wrote, never
		// classified and never a dialog. A read of it carries name and
		// state only, not the attach time (drift v3 item 7).
		p.info.Kind, p.info.State, p.info.InputKind = kind, state, kind
		return p, nil
	}
	p.class = e.classify.Classify(ctx, agentdetect.Input{Command: ref.Command, PID: ref.PID, Screen: scr})
	p.info.Kind, p.info.State, p.info.InputKind = p.class.Shown(), p.class.State, p.class.Kind // Shown is for display; authorization reads p.class.Kind
	if !incomplete {
		p.info.DialogDigest = agentdetect.DialogDigest(p.class, scr)
	}
	e.locate(ctx, &p.info)
	return p, nil
}

// requireShared refuses a read of an unshared session (R75, A-9). The refusal
// names no content.
func (e *Executor) requireShared(ctx context.Context, session string) error {
	ok, err := e.policy.Shared(ctx, session)
	if err != nil {
		return internalErr("read the share selection", err)
	}
	if !ok {
		return apiErr(proto.CodeForbidden, proto.CodeNotShared, "the session is not shared")
	}
	return nil
}

// requireTargetWorker refuses a session operation of the Hub that names another
// Worker (audit B-13, story W5). The terminal host resolves a target by its
// session name alone, so without this check a request that the Hub authorized
// for Worker Y and routed to Worker X by mistake would run on X's session of
// the same name. The refusal is the one of the share operations
// ([Executor.requireSelf]): forbidden, and nothing is read or written.
//
// named is the worker_id of the request's arguments. The Hub also names, in
// the op.request frame and outside the arguments, the Worker it authorized
// and routed the request to (target_worker_id, [routedWorker]); the arguments
// of sessions_list and session_create usually name none. Each that is named
// must be this Worker; a request that names neither (an older Hub) is served
// as before. So is a local caller (no Hub origin): the local entry point
// forwards what names another Worker to the Hub before it gets here. A Worker
// that has no Hub id cannot compare and serves the request as before; a Hub
// request reaches only a Worker that the Hub's welcome gave its id.
func (e *Executor) requireTargetWorker(ctx context.Context, named string) error {
	routed := routedWorker(ctx)
	if named == "" && routed == "" || hubOrigin(ctx) == nil {
		return nil
	}
	self := e.policy.WorkerID()
	if self == "" {
		return nil
	}
	if named != "" && named != self {
		return apiErr(proto.CodeForbidden, "", "worker_id names another Worker; a Worker only reads and writes its own sessions")
	}
	if routed != "" && routed != self {
		return apiErr(proto.CodeForbidden, "", "the Hub routed a request for another Worker here; a Worker only reads and writes its own sessions")
	}
	return nil
}

// argsWorkerID returns the worker_id member of the arguments of an op whose
// arguments have no target (sessions_list, session_create), or "".
func argsWorkerID(raw json.RawMessage) string {
	var a struct {
		WorkerID string `json:"worker_id"`
	}
	_ = json.Unmarshal(raw, &a) // an absent or malformed member names no Worker
	return a.WorkerID
}

// sessionsList lists the shared sessions with their active pane's kind and
// state. Unshared sessions are omitted whatever the caller holds.
func (e *Executor) sessionsList(ctx context.Context, rq Request) (any, error) {
	if _, _, err := prepare[ops.SessionsListArgs](rq); err != nil {
		return nil, err
	}
	if err := e.requireTargetWorker(ctx, argsWorkerID(rq.Args)); err != nil {
		return nil, err
	}
	return readStable(e, ctx, "", func(sel store.ShareState) (any, error) { return e.listShared(ctx, sel) })
}

// maxStableReads bounds how often a read is started again because the share
// rule changed while it ran.
const maxStableReads = 3

// sameShare reports whether two states are the same share choice: the same
// revision, mode and selected names.
func sameShare(a, b store.ShareState) bool {
	return a.Revision == b.Revision && a.Mode == b.Mode && slices.Equal(a.Sessions, b.Sessions)
}

// readStable runs a read of private content (a session list, a snapshot, a
// capture) so that nothing it collects after the share rule changed is ever
// delivered. The rule, with its revision, is read before the read starts and
// again after the read has collected its data and before anything is returned.
// When it differs (a share_set, or a local change, committed while the read was
// running) the data is discarded, whatever it holds, and the read is made again
// against the rule that is then in force: for a session that is no longer
// shared that is the not_shared refusal. session is the session the read is
// about; empty for a list, which read filters by the rule it is given.
//
// An error never carries data: the read returns the error and nothing else.
func readStable[T any](e *Executor, ctx context.Context, session string, read func(st store.ShareState) (T, error)) (T, error) {
	var zero T
	for range maxStableReads {
		before, err := e.policy.State(ctx)
		if err != nil {
			return zero, internalErr("read the share selection", err)
		}
		if session != "" && !before.Includes(session) {
			return zero, apiErr(proto.CodeForbidden, proto.CodeNotShared, "the session is not shared")
		}
		res, err := read(before)
		if err != nil {
			return zero, err
		}
		after, err := e.policy.State(ctx)
		if err != nil {
			return zero, internalErr("read the share selection", err)
		}
		if sameShare(before, after) {
			return res, nil
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
	}
	return zero, apiErr(proto.CodeConflict, "", "the share rule of this Worker kept changing while the session was read; ask again")
}

// listShared lists the sessions that sel shares.
func (e *Executor) listShared(ctx context.Context, sel store.ShareState) (any, error) {
	all, err := e.host.ListSessions(ctx)
	if err != nil {
		return nil, hostErr("list sessions", err)
	}
	var shared []term.Session
	for _, s := range all {
		if sel.Includes(s.Name) {
			shared = append(shared, s)
		}
	}
	out := make([]ops.SessionInfo, len(shared))
	sem := make(chan struct{}, listParallel)
	var wg sync.WaitGroup
	reader, _ := e.state.(nativeStateReader)
	kept := e.keptNames(ctx)
	for i, s := range shared {
		out[i] = ops.SessionInfo{
			Name: s.Name, Created: ops.Timestamp(s.Created), Windows: s.Windows,
			Attached: s.Attached, Task: s.Task, Probe: s.Probe, InstanceID: s.Instance,
			Keep: kept[s.Name],
		}
		p, ok := s.ActivePane()
		if !ok {
			continue
		}
		info := basicInfo(s.Name, p.Ref)
		info.Window, info.Index = p.Window, p.Index
		info.Kind, info.State = ops.PaneKindUnknown, ops.PaneStateUnknown
		out[i].Pane = &info
		if kind, state, ok := paneStateOf(e.host, p.Ref); ok {
			info.Kind, info.State, info.InputKind = kind, state, kind
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(info *ops.PaneInfo, ref term.PaneRef, session term.Session) {
			defer wg.Done()
			defer func() { <-sem }()
			// Native state can still be read if the pane capture failed.
			if scr, err := e.host.Snapshot(ctx, ref); err == nil {
				r := e.classify.Classify(ctx, agentdetect.Input{Command: ref.Command, PID: ref.PID, Screen: scr})
				info.Kind, info.State, info.InputKind = r.Shown(), r.State, r.Kind
				reportState(ctx, reader, e.classify, info, scr, session.Created.Unix(), r.Background)
			} else {
				reportUnreadablePane(ctx, reader, e.classify, info, session.Created.Unix())
			}
		}(&info, p.Ref, s)
	}
	wg.Wait()
	return withInstanceIDsThatFit(ops.SessionsListResult{Sessions: out}), nil
}

// paneStateOf returns the kind and state of pane from a host that reports
// them itself (term.StateReporter, a host without screens); ok is false for
// every other host, whose panes are read and classified.
func paneStateOf(host term.SessionHost, pane term.PaneRef) (kind, state string, ok bool) {
	r, is := host.(term.StateReporter)
	if !is {
		return "", "", false
	}
	return r.PaneState(pane)
}

// maxListingWithInstanceIDs is the largest encoded session listing that keeps
// its instance ids: the smallest response limit a listing meets on its way,
// the bound-master result cap of the Hub (64 KiB, master_calls.go), which is
// far below the stream frame limit (proto.StreamFrameLimit) with its envelope.
const maxListingWithInstanceIDs = 64 << 10

// withInstanceIDsThatFit returns res without its instance ids when they would
// make the encoded listing larger than [maxListingWithInstanceIDs] (review
// r2). The ids are additive and informational: without them the listing is
// the one a release before them returned, so a listing that fit before still
// fits. A Hub filters a listing for a bound master and encodes it again in
// the same form, so what fits here fits there.
func withInstanceIDsThatFit(res ops.SessionsListResult) ops.SessionsListResult {
	if !slices.ContainsFunc(res.Sessions, func(s ops.SessionInfo) bool { return s.InstanceID != "" }) {
		return res
	}
	if b, err := json.Marshal(res); err == nil && len(b) <= maxListingWithInstanceIDs {
		return res
	}
	for i := range res.Sessions {
		res.Sessions[i].InstanceID = ""
	}
	return res
}

// readTarget is the shared start of snapshot and capture: share check,
// resolution, screen and classification.
func (e *Executor) readTarget(ctx context.Context, t ops.Target) (*pane, error) {
	if err := e.requireShared(ctx, t.SessionName); err != nil {
		return nil, err
	}
	ref, err := e.resolve(ctx, t)
	if err != nil {
		return nil, err
	}
	p, err := e.inspect(ctx, t.SessionName, ref)
	if _, reports := e.host.(term.StateReporter); err == nil && !reports {
		reader, _ := e.state.(nativeStateReader)
		reportState(ctx, reader, e.classify, &p.info, p.screen, p.info.SessionCreated, p.class.Background)
	}
	return p, err
}

func (e *Executor) sessionSnapshot(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.SessionSnapshotArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := e.requireTargetWorker(ctx, args.Target.WorkerID); err != nil {
		return nil, err
	}
	return readStable(e, ctx, args.Target.SessionName, func(store.ShareState) (any, error) {
		p, err := e.readTarget(ctx, args.Target)
		if err != nil {
			return nil, err
		}
		return ops.SessionSnapshotResult{Pane: p.info, Screen: p.screen}, nil
	})
}

func (e *Executor) sessionCapture(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.SessionCaptureArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := e.requireTargetWorker(ctx, args.Target.WorkerID); err != nil {
		return nil, err
	}
	return readStable(e, ctx, args.Target.SessionName, func(store.ShareState) (any, error) {
		p, err := e.readTarget(ctx, args.Target)
		if err != nil {
			return nil, err
		}
		scr, err := e.host.Capture(ctx, p.ref, args.EffectiveLines())
		if err != nil {
			return nil, hostErr("capture the pane", err)
		}
		// The review metadata and the content must be one observation. The digest
		// is the one of the visible screen that p was classified on; the capture is a
		// second read. The caller may bind a write to it only when the capture shows
		// that very screen as its last rows, otherwise it is not what the digest is
		// about, and no digest is given (the caller takes a snapshot, which is one
		// observation by construction).
		info := p.info
		if info.DialogDigest != "" && !captureShowsScreen(scr, p.screen) {
			info.DialogDigest = ""
		}
		return ops.SessionCaptureResult{Pane: info, Screen: scr}, nil
	})
}

// captureShowsScreen reports whether capture holds the visible screen visible
// as its last rows, row for row, ignoring only the blank rows at the bottom of
// both (a capture ends with the last non-blank row). A capture of fewer rows
// than the visible screen needs cannot show it.
func captureShowsScreen(capture, visible ops.Screen) bool {
	want := trimBottomBlank(visible.Lines)
	got := trimBottomBlank(capture.Lines)
	if len(want) == 0 || len(got) < len(want) {
		return false
	}
	tail := got[len(got)-len(want):]
	for i := range want {
		if want[i] != tail[i] {
			return false
		}
	}
	return true
}

func trimBottomBlank(lines []string) []string {
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[:end]
}

// sessionCreate creates a detached session. Without a name it takes the lowest
// free minion-N on a host that reports session instances, the next number of
// the persisted counter on any other (see [Executor.freeSessionName], R74); a
// name that is taken is a conflict and the existing session is never touched
// (R86).
func (e *Executor) sessionCreate(ctx context.Context, rq Request) (any, error) {
	// The local block of new sessions (allow_new_sessions off) holds for every
	// origin: this is the one entry point of the Hub, the local socket, mn and
	// MCP, and the Hub cannot lift it.
	if !e.policy.NewSessionsAllowed() {
		return nil, apiErr(proto.CodeForbidden, proto.CodeNewSessionsBlocked, "new sessions are blocked on this Worker (allow_new_sessions is off); existing sessions keep working")
	}
	e.createMu.RLock()
	defer e.createMu.RUnlock()
	if reason := e.createHold.Load(); reason != nil {
		return nil, apiErr(proto.CodeConflict, "", *reason+"; create the session after the restart")
	}
	op, args, err := prepareWrite(e, ctx, rq, func(a ops.SessionCreateArgs) (ops.WriteArgs, ops.Target) {
		return a.WriteArgs, ops.Target{SessionName: a.Name}
	})
	if err != nil {
		return nil, err
	}
	if err := e.requireTargetWorker(ctx, argsWorkerID(rq.Args)); err != nil {
		// session_create has no target, so the write frame cannot check it.
		e.record(ctx, op.Name, args.WriteArgs, ops.Target{SessionName: args.Name}, ops.WriteResult{}, err)
		return nil, err
	}
	return e.write(ctx, op, args.WriteArgs, ops.Target{SessionName: args.Name}, false,
		func(ctx context.Context) (ops.WriteResult, error) {
			cwd := args.Cwd
			if cwd == "" {
				cwd = e.cwd
			}
			sess, err := e.createSession(ctx, args.Name, cwd, args.Argv)
			var amb *ambiguousCreate
			if errors.As(err, &amb) {
				// The program may have started: report unknown and let the
				// request id keep the answer (AD-15).
				return ops.WriteResult{
					Outcome: ops.OutcomeUnknown, Reason: proto.CodeInternal.String(),
					Pane: &ops.PaneInfo{Session: amb.name},
				}, nil
			}
			if err != nil {
				return ops.WriteResult{}, err
			}
			res := ops.WriteResult{Outcome: ops.OutcomeDelivered}
			if p, ok := sess.ActivePane(); ok {
				info := basicInfo(sess.Name, p.Ref)
				info.Window, info.Index = p.Window, p.Index
				r := e.classify.Classify(ctx, agentdetect.Input{Command: p.Ref.Command, PID: p.Ref.PID})
				info.Kind, info.State, info.InputKind = r.Shown(), r.State, r.Kind
				res.Pane = &info
			}
			return res, nil
		})
}

func (e *Executor) createSession(ctx context.Context, name, cwd string, argv []string) (term.Session, error) {
	auto := name == ""
	tried := map[string]bool{}
	for try := 0; try < maxAutoNameTries; try++ {
		if auto {
			var err error
			if name, err = e.freeSessionName(ctx, tried); err != nil {
				return term.Session{}, err
			}
			tried[name] = true
		}
		exists, err := e.sessionExists(ctx, name)
		if err != nil {
			return term.Session{}, hostErr("list sessions", err)
		}
		if !exists {
			sess, err := e.host.CreateSession(ctx, name, cwd, argv)
			if err == nil {
				return sess, nil
			}
			switch {
			case errors.Is(err, ops.ErrInvalidArgument):
				return term.Session{}, hostErr("create the session", err)
			case errors.Is(err, term.ErrHostDown):
				// The managed host is not running and ran nothing: a plain
				// failure that a repeat may retry once the supervisor is back.
				return term.Session{}, hostErr("create the session", err)
			case nameTaken(err, name):
				// Another creator took the name since the check, and the
				// adapter guarantees nothing was started.
			default:
				// Any other failure may come after the session was created
				// and its program started, and the program may even have
				// exited already (a timeout, a failed readback, a program that
				// is gone before the readback). A session that is not there
				// proves nothing, so only an error that says nothing was
				// started (above) is a plain failure. The result is unknown
				// and the request id keeps it: a repeat must not start the
				// program again, and retrying under another name would.
				e.log.Warn("create session failed, the session may have been created", "err", err)
				return term.Session{}, &ambiguousCreate{name: name}
			}
		}
		if !auto {
			return term.Session{}, apiErr(proto.CodeConflict, "", "a session with this name already exists")
		}
	}
	return term.Session{}, apiErr(proto.CodeConflict, "", "no free minion-N name was found")
}

// freeSessionName returns the name of a new session that has none.
//
// On a host that reports session instances (tmux, term.ReportsInstances) it is
// the lowest minion-N (N from 1) that is free on this Worker now: no session of
// the terminal has it, no row of the keep list holds it (a kept session that is
// not running yet is recreated under its name), the saved share selection does
// not name it in any mode (a selection made for a gone session must not share
// a new one, also once it is restored after "none") and it is not in skip
// (names this call already lost to another creator). A gone session's name is
// taken again, so a Worker whose sessions ended with a reboot starts at
// minion-1 again; the Hub tells the new session from the gone one by its
// instance and treats it as new (first-seen fence, session purge). Any of the
// three reads that fails fails the create: a name picked without them could
// take one that is not free.
//
// A host without instances (psmux, ConPTY, tmux where the boot id cannot be
// read, such as macOS, or a tmux too old for them) keeps the persisted
// counter, whose numbers are never handed out twice, and passes over the names
// that are taken or reserved as above: there the Hub could not tell a new
// session under a gone session's name from the gone one, and what was granted
// for the gone one would reach the new one. The lowest-free path raises the
// counter to every number it gives, so a host that loses its instances never
// gives such a number again.
func (e *Executor) freeSessionName(ctx context.Context, skip map[string]bool) (string, error) {
	all, err := e.host.ListSessions(ctx)
	if err != nil {
		return "", hostErr("list sessions", err)
	}
	taken := make(map[string]bool, len(all)+len(skip))
	for n := range skip {
		taken[n] = true
	}
	for _, s := range all {
		taken[s.Name] = true
	}
	if k := e.keepService(); k != nil {
		kept, err := k.Kept(ctx)
		if err != nil {
			return "", internalErr("read the keep list", err)
		}
		for n, ok := range kept {
			taken[n] = taken[n] || ok
		}
	}
	st, err := e.policy.State(ctx)
	if err != nil {
		return "", internalErr("read the share selection", err)
	}
	for _, n := range st.Sessions {
		taken[n] = true
	}
	// Asked after the listing: tmux answers from it (a server that leaves a
	// session without an instance turns it off).
	if !term.ReportsInstances(e.host) {
		// The counter hands out every number once; numbers whose name is
		// taken or reserved are passed over (at most len(taken) of them).
		for range len(taken) + 1 {
			n, err := e.state.NextSessionNumberContext(ctx)
			if err != nil {
				return "", internalErr("take the next session number", err)
			}
			if name := store.SessionName(n); !taken[name] {
				return name, nil
			}
		}
		return "", apiErr(proto.CodeConflict, "", "no free minion-N name was found")
	}
	// At most len(taken) numbers are taken, so one of the first
	// len(taken)+1 is free.
	for n := int64(1); ; n++ {
		if name := store.SessionName(n); !taken[name] {
			// The counter of a host without instances (this one, should it
			// lose them) never hands out a number this path gave.
			if err := e.state.RaiseSessionCounterContext(ctx, n); err != nil {
				return "", internalErr("record the session number", err)
			}
			return name, nil
		}
	}
}

// ambiguousCreate is returned by createSession when it cannot tell whether the
// session was created. It never leaves the package.
type ambiguousCreate struct{ name string }

func (a *ambiguousCreate) Error() string { return "agent: the session may have been created" }

// nameTaken reports whether a CreateSession error says that the name was
// taken, which both adapters report before they start anything. The tmux
// adapter wraps tmux.ErrSessionExists; the ConPTY host returns the exact text
// "conpty: session <name> already exists" (a sentinel would live in another
// story's package). Text matching must never be looser than that: an error
// that merely mentions "already exists" (a session whose own name says so, a
// failed readback after its program ran) is a post-launch failure, and
// treating it as a name conflict would let the same request id start the
// program twice.
func nameTaken(err error, name string) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, tmux.ErrSessionExists) || err.Error() == fmt.Sprintf("conpty: session %q already exists", name)
}

func (e *Executor) sessionExists(ctx context.Context, name string) (bool, error) {
	all, err := e.host.ListSessions(ctx)
	if err != nil {
		return false, err
	}
	for _, s := range all {
		if s.Name == name {
			return true, nil
		}
	}
	return false, nil
}
