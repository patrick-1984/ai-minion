package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Pause work (AND-09) is the connected pause: the Worker keeps its
// authenticated Hub link and its heartbeats, refuses new work the Hub sends,
// and still answers status reads, diagnostics, cancellations and the
// owner's or an administrator's Resume work. It is separate from the hard
// pause of pause.json (minion worker pause), which closes the link and stays
// local: a disconnected Worker cannot receive a Resume on that link.

// WorkPauseFile is the file in the state directory that holds the work
// pause, its revision and who changed it last.
const WorkPauseFile = "pause-work.json"

// OpLocalPauseWork is the op of the local control socket that pauses or
// resumes work ({"paused": true|false}). Like OpLocalPause it is not part of
// the op catalog.
const OpLocalPauseWork = "worker_pause_work"

// Sources of a work pause change.
const (
	WorkPauseSourceLocal = "local"
	WorkPauseSourceHub   = "hub"
)

// workPauseRecord is the content of WorkPauseFile.
type workPauseRecord struct {
	Paused    *bool  `json:"paused"`
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Source    string `json:"source,omitempty"`
}

// ReadWorkPause reads the work pause of the state directory; a missing file
// is "not paused" at revision 0. A file that cannot be read or is not valid
// keeps work paused and returns the error, so that the device can show it
// and offer Resume work, which writes a valid file again.
func ReadWorkPause(stateDir string) (ops.WorkPauseState, error) {
	path := filepath.Join(stateDir, WorkPauseFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ops.WorkPauseState{}, nil
	}
	if err != nil {
		return ops.WorkPauseState{Paused: true, Error: "unreadable"}, fmt.Errorf("the work pause file %s cannot be read, so work stays paused: %w", path, err)
	}
	var r workPauseRecord
	if err := json.Unmarshal(b, &r); err != nil || r.Paused == nil || r.Revision < 0 {
		return ops.WorkPauseState{Paused: true, Error: "corrupt"}, fmt.Errorf("the work pause file %s is not valid, so work stays paused; resume work to repair it", path)
	}
	st := ops.WorkPauseState{Paused: *r.Paused, Revision: r.Revision, Source: r.Source}
	if t, err := time.Parse(time.RFC3339Nano, r.UpdatedAt); err == nil {
		ts := ops.Timestamp(t)
		st.UpdatedAt = &ts
	}
	return st, nil
}

// writeWorkPause saves the record durably (temporary file, fsync, rename).
func writeWorkPause(stateDir string, st ops.WorkPauseState) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	paused := st.Paused
	rec := workPauseRecord{Paused: &paused, Revision: st.Revision, Source: st.Source}
	if st.UpdatedAt != nil {
		rec.UpdatedAt = time.Time(*st.UpdatedAt).UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(stateDir, ".pause-work-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(append(b, '\n'))
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, filepath.Join(stateDir, WorkPauseFile)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(stateDir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// WorkPause is the connected pause of the running Worker.
type WorkPause struct {
	dir string
	now func() time.Time

	mu sync.Mutex
	st ops.WorkPauseState
}

// newWorkPause loads the saved work pause of dir. A file that cannot be read
// keeps work paused and reports the problem in the state.
func newWorkPause(dir string) (*WorkPause, error) {
	st, err := ReadWorkPause(dir)
	return &WorkPause{dir: dir, now: time.Now, st: st}, err
}

// State returns the authoritative state now.
func (w *WorkPause) State() ops.WorkPauseState {
	if w == nil {
		return ops.WorkPauseState{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.st
}

// Paused reports whether work is paused now. A nil WorkPause is never paused.
func (w *WorkPause) Paused() bool { return w.State().Paused }

// Set pauses or resumes work. It is idempotent: a request for the state in
// force changes nothing and returns it with the same revision, except that it
// repairs an unreadable file. The change is saved before it applies; a
// failed save changes nothing.
func (w *WorkPause) Set(paused bool, source string) (ops.WorkPauseState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.st.Paused == paused && w.st.Error == "" {
		return w.st, nil
	}
	ts := ops.Timestamp(w.now().UTC())
	next := ops.WorkPauseState{Paused: paused, Revision: w.st.Revision + 1, UpdatedAt: &ts, Source: source}
	if err := writeWorkPause(w.dir, next); err != nil {
		return w.st, fmt.Errorf("cannot save the work pause: %w", err)
	}
	w.st = next
	return next, nil
}

// workPauseAdmits reports whether a Hub request for op runs while work is
// paused: reads (status, lists, logs), diagnostics, cancellations and Resume
// work. Every other op that changes state is new work and is refused.
func workPauseAdmits(op string) bool {
	switch op {
	case ops.OpWorkerResumeWork, ops.OpWorkerPauseState, ops.OpWorkerLogs, ops.OpWorkerDebug,
		ops.OpWorkerUpdateStatus, ops.OpAppInstallStatus:
		return true
	}
	if strings.HasSuffix(op, "_cancel") {
		return true
	}
	o, ok := ops.Lookup(op)
	if !ok {
		// Not a catalog op: the executor refuses it on its own.
		return true
	}
	return !o.ChangesState()
}

// workPausedRefusal is the error of a Hub request that work pause refuses.
func workPausedRefusal() error {
	return apiErr(proto.CodePaused, "", "work is paused on this Worker: it stays connected but takes no new work; "+
		"the owner or an administrator can Resume work on the Worker's page, or resume it on the device")
}

// workPauseRemote serves worker_pause_state and worker_resume_work for the
// Hub: only a request the Hub routed to this Worker, decided by the Hub for
// the owner or an administrator.
type workPauseRemote struct {
	wp       *WorkPause
	workerID func() string
	onChange func(ops.WorkPauseState)
}

func (r *workPauseRemote) register(e *Executor) {
	e.Handle(ops.OpWorkerPauseState, r.handleState)
	e.Handle(ops.OpWorkerResumeWork, r.handleResume)
}

func (r *workPauseRemote) check(rq Request, workerID string) error {
	if rq.Origin == nil {
		return apiErr(proto.CodeForbidden, "", "this op is run through the Hub; on this machine use `minion worker resume-work`")
	}
	if r.workerID == nil || workerID == "" || workerID != r.workerID() {
		return apiErr(proto.CodeForbidden, "", "worker_id names another Worker")
	}
	return nil
}

func (r *workPauseRemote) handleState(_ context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.WorkerPauseStateArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := r.check(rq, args.WorkerID); err != nil {
		return nil, err
	}
	return r.wp.State(), nil
}

func (r *workPauseRemote) handleResume(ctx context.Context, rq Request) (any, error) {
	_, args, err := prepare[ops.WorkerResumeWorkArgs](rq)
	if err != nil {
		return nil, err
	}
	if err := r.check(rq, args.WorkerID); err != nil {
		return nil, err
	}
	if err := decideWriteAgain(ctx); err != nil {
		return nil, err
	}
	before := r.wp.State()
	st, err := r.wp.Set(false, WorkPauseSourceHub)
	if err != nil {
		return nil, apiErr(proto.CodeInternal, "", err.Error())
	}
	if st.Revision != before.Revision && r.onChange != nil {
		r.onChange(st)
	}
	return st, nil
}
