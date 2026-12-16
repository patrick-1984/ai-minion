package diag

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Layout and bounds of the journal.
const (
	// DirName is the journal directory under the state directory.
	DirName = "diag"
	// WorkerFile is the Worker's own records; AppFile the Android app's
	// (contract C3). Each has one rotated copy with the suffix ".1".
	WorkerFile = "worker-events.jsonl"
	AppFile    = "app-events.jsonl"
	// MaxFileBytes is the size at which a file is rotated.
	MaxFileBytes = 256 << 10
	// RotateAge is the age of a file's first record at which it is rotated,
	// so a file never holds more than this span.
	RotateAge = time.Hour
	// Window is how far back a read looks by default: the last hour.
	Window = time.Hour
	// readTail bounds how much of one file a read parses.
	readTail = 512 << 10
	// DefaultRecords and MaxRecords bound the records of one read.
	DefaultRecords = 200
	MaxRecords     = 1000
)

// rotated is the name of the rotated copy of a file.
func rotated(name string) string { return name + ".1" }

// Journal is the Worker's diagnostics journal. Its methods are safe for
// concurrent use; a failed write is dropped (diagnostics are best effort and
// never stop the Worker).
type Journal struct {
	dir     string
	now     func() time.Time
	boot    string
	proc    string
	maxFile int64

	mu         sync.Mutex
	seq        uint64
	conn       string
	curStart   time.Time
	startKnown bool
}

// Open returns the journal of the state directory, creating <state>/diag.
func Open(stateDir string) (*Journal, error) {
	dir := filepath.Join(stateDir, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("diag: create the journal directory: %w", err)
	}
	return New(dir, time.Now), nil
}

// New returns a journal in dir with the clock now (tests).
func New(dir string, now func() time.Time) *Journal {
	if now == nil {
		now = time.Now
	}
	return &Journal{dir: dir, now: now, boot: BootID(), proc: ProcStart(), maxFile: MaxFileBytes}
}

// Dir is the journal directory.
func (j *Journal) Dir() string { return j.dir }

// BootID and Proc identify the device boot and the process of the records.
func (j *Journal) BootID() string { return j.boot }

// Proc is the start of the process, as the records name it.
func (j *Journal) Proc() string { return j.proc }

// Now is the journal's clock.
func (j *Journal) Now() time.Time { return j.now() }

// Seq is the sequence number of the last record this process wrote.
func (j *Journal) Seq() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.seq
}

// SetConn sets the connection id the following records are written under;
// "" while disconnected.
func (j *Journal) SetConn(id string) {
	j.mu.Lock()
	j.conn = id
	j.mu.Unlock()
}

// Generation returns a new connection generation: id, boot, process, the
// current sequence and the time.
func (j *Journal) Generation(id string) proto.ConnGeneration {
	j.mu.Lock()
	defer j.mu.Unlock()
	return proto.ConnGeneration{ID: id, BootID: j.boot, ProcStart: j.proc, Seq: j.seq, At: Stamp(j.now())}
}

// Append writes one Worker record and returns it. A reason that is not a
// code is moved into the detail; the detail is redacted.
func (j *Journal) Append(kind, reason, detail string) proto.DiagRecord {
	if !proto.ValidDiagCode(reason) && reason != "" {
		if detail != "" {
			detail = reason + ": " + detail
		} else {
			detail = reason
		}
		reason = ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	now := j.now()
	rec := proto.DiagRecord{
		TS: Stamp(now), Src: proto.DiagSrcWorker, BootID: j.boot, Proc: j.proc, Seq: j.seq, Conn: j.conn,
		Kind: Code(kind, "event"), Reason: reason, Detail: Redact(detail),
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return rec
	}
	line = append(line, '\n')
	j.rotateLocked(now, int64(len(line)))
	f, err := os.OpenFile(filepath.Join(j.dir, WorkerFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return rec
	}
	if _, err := f.Write(line); err == nil && j.curStart.IsZero() {
		j.curStart = now
	}
	_ = f.Close()
	return rec
}

// rotateLocked moves the Worker file to its rotated copy when adding n bytes
// would exceed the size bound or its first record is older than RotateAge.
func (j *Journal) rotateLocked(now time.Time, n int64) {
	cur := filepath.Join(j.dir, WorkerFile)
	if !j.startKnown {
		j.curStart, _ = firstStamp(cur)
		j.startKnown = true
	}
	fi, err := os.Stat(cur)
	if err != nil || fi.Size() == 0 {
		return
	}
	if fi.Size()+n <= j.maxFile && (j.curStart.IsZero() || now.Sub(j.curStart) < RotateAge) {
		return
	}
	if err := os.Rename(cur, filepath.Join(j.dir, rotated(WorkerFile))); err == nil {
		j.curStart = time.Time{}
	}
}

// RotateApp rotates the app's file by the same bounds. The app appends to
// it (opening it for every record), so a rename between two records is
// safe.
func (j *Journal) RotateApp() {
	cur := filepath.Join(j.dir, AppFile)
	fi, err := os.Stat(cur)
	if err != nil || fi.Size() == 0 {
		return
	}
	start, _ := firstStamp(cur)
	if fi.Size() <= j.maxFile && (start.IsZero() || j.now().Sub(start) < RotateAge) {
		return
	}
	_ = os.Rename(cur, filepath.Join(j.dir, rotated(AppFile)))
}

// firstStamp reads the time of the first record of a file.
func firstStamp(path string) (time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	line, err := bufio.NewReaderSize(io.LimitReader(f, 8<<10), 8<<10).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return time.Time{}, err
	}
	var r struct {
		TS string `json:"ts"`
	}
	if json.Unmarshal(bytes.TrimSpace(line), &r) != nil {
		return time.Time{}, errors.New("diag: unreadable first record")
	}
	t, ok := parseStamp(r.TS)
	if !ok {
		return time.Time{}, errors.New("diag: unreadable first record time")
	}
	return t, nil
}

// Purge removes every journal file: the Worker's enrollment or owner
// changed, so nothing recorded before may reach the new owner.
func (j *Journal) Purge() {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, name := range []string{WorkerFile, rotated(WorkerFile), AppFile, rotated(AppFile), ReplayFile} {
		_ = os.Remove(filepath.Join(j.dir, name))
	}
	j.curStart, j.startKnown = time.Time{}, true
}

// Query selects records of a read.
type Query struct {
	// Since is the oldest record time; zero means Window before now.
	Since time.Time
	// Until, when set, is the newest record time.
	Until time.Time
	// Before is the cursor of an earlier read (Result.NextBefore): only
	// records older than it.
	Before string
	// Limit is the most records; 0 means DefaultRecords, capped at
	// MaxRecords.
	Limit int
	// MaxBytes bounds the JSON size of the records; 0 means no bound.
	MaxBytes int
}

// Result is a read of the journal: records oldest first.
type Result struct {
	Records []proto.DiagRecord
	Since   time.Time
	// NextBefore is the cursor of the older records that did not fit;
	// empty when the read reached Since.
	NextBefore string
	// Truncated is true when records of the window were left out (by the
	// limit or the byte bound): NextBefore reads them.
	Truncated bool
	// Partial is true when the journal no longer holds the whole window:
	// older records were rotated out by the size bound.
	Partial bool
}

type keyed struct {
	rec proto.DiagRecord
	at  time.Time
}

// cursor is the position of a record in the read order.
func cursor(k keyed) string {
	return strconv.FormatInt(k.at.UnixNano(), 10) + "|" + k.rec.Src + "|" + strconv.FormatUint(k.rec.Seq, 10)
}

func less(a, b keyed) bool {
	if !a.at.Equal(b.at) {
		return a.at.Before(b.at)
	}
	if a.rec.Src != b.rec.Src {
		return a.rec.Src < b.rec.Src
	}
	return a.rec.Seq < b.rec.Seq
}

func parseCursor(s string) (keyed, bool) {
	parts := strings.Split(s, "|")
	if len(parts) != 3 {
		return keyed{}, false
	}
	ns, err1 := strconv.ParseInt(parts[0], 10, 64)
	seq, err2 := strconv.ParseUint(parts[2], 10, 64)
	if err1 != nil || err2 != nil {
		return keyed{}, false
	}
	return keyed{rec: proto.DiagRecord{Src: parts[1], Seq: seq}, at: time.Unix(0, ns).UTC()}, true
}

// Read returns the records of q from both sources, redacted.
func (j *Journal) Read(q Query) (Result, error) {
	j.RotateApp()
	now := j.now()
	since := q.Since
	if since.IsZero() {
		since = now.Add(-Window)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultRecords
	}
	limit = min(limit, MaxRecords)
	var before *keyed
	if q.Before != "" {
		k, ok := parseCursor(q.Before)
		if !ok {
			return Result{}, errors.New("diag: invalid cursor")
		}
		before = &k
	}
	res := Result{Since: since}
	var all []keyed
	for _, src := range []struct{ name, src string }{
		{rotated(WorkerFile), proto.DiagSrcWorker}, {WorkerFile, proto.DiagSrcWorker},
		{rotated(AppFile), proto.DiagSrcApp}, {AppFile, proto.DiagSrcApp},
	} {
		recs, clipped, err := readFile(filepath.Join(j.dir, src.name), src.src)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Result{}, err
		}
		if clipped {
			res.Partial = true
		}
		if strings.HasSuffix(src.name, ".1") && len(recs) > 0 && recs[0].at.After(since) {
			// The rotated copy starts inside the window: what was before it
			// was rotated out.
			res.Partial = true
		}
		for _, k := range recs {
			if k.at.Before(since) || (!q.Until.IsZero() && k.at.After(q.Until)) {
				continue
			}
			if before != nil && !less(k, *before) {
				continue
			}
			all = append(all, k)
		}
	}
	sort.SliceStable(all, func(a, b int) bool { return less(all[a], all[b]) })
	size, from := 0, len(all)
	for from > 0 && len(all)-from < limit {
		b, _ := json.Marshal(all[from-1].rec)
		if q.MaxBytes > 0 && size+len(b)+1 > q.MaxBytes {
			break
		}
		size += len(b) + 1
		from--
	}
	if from > 0 {
		res.Truncated = true
		res.NextBefore = cursor(all[from])
	}
	res.Records = make([]proto.DiagRecord, 0, len(all)-from)
	for _, k := range all[from:] {
		res.Records = append(res.Records, k.rec)
	}
	return res, nil
}

// Last returns the newest Worker record of kind, if any.
func (j *Journal) Last(kind string) (proto.DiagRecord, time.Time, bool) {
	var out keyed
	found := false
	for _, name := range []string{rotated(WorkerFile), WorkerFile} {
		recs, _, _ := readFile(filepath.Join(j.dir, name), proto.DiagSrcWorker)
		for _, k := range recs {
			if k.rec.Kind == kind && (!found || !less(k, out)) {
				out, found = k, true
			}
		}
	}
	return out.rec, out.at, found
}

// readFile parses the tail of one file; clipped is true when the file was
// longer than the part read.
func readFile(path, src string) (recs []keyed, clipped bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	var off int64
	if fi.Size() > readTail {
		off, clipped = fi.Size()-readTail, true
	}
	buf := make([]byte, fi.Size()-off)
	n, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, clipped, err
	}
	buf = buf[:n]
	if off > 0 {
		// The first line is cut: skip it.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		} else {
			buf = nil
		}
	}
	for _, line := range bytes.Split(buf, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r proto.DiagRecord
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		at, ok := parseStamp(r.TS)
		if !ok {
			continue
		}
		recs = append(recs, keyed{rec: clean(r, src, at), at: at})
	}
	return recs, clipped, nil
}

// clean redacts a record read from a file: the app's records are written by
// another process and the Worker's could predate a redaction change.
func clean(r proto.DiagRecord, src string, at time.Time) proto.DiagRecord {
	out := proto.DiagRecord{TS: Stamp(at), Src: src, Seq: r.Seq, Kind: Code(r.Kind, "event")}
	out.BootID = proto.SafeText(r.BootID, 64)
	out.Proc = proto.SafeText(r.Proc, 64)
	out.Conn = proto.SafeText(r.Conn, 64)
	detail := r.Detail
	if r.Reason != "" {
		if proto.ValidDiagCode(r.Reason) {
			out.Reason = r.Reason
		} else if detail == "" {
			detail = r.Reason
		} else {
			detail = r.Reason + ": " + detail
		}
	}
	out.Detail = Redact(detail)
	return out
}
