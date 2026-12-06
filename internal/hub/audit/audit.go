package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// MaxFieldLen is the longest value of any audit field, in characters. The
// limit guards against content (message bodies, terminal output) leaking into
// the log (AD-20).
const MaxFieldLen = ops.MaxAuditFieldLen

// ErrInvalid is matched by errors.Is for every rejected event, filter or
// cursor. A [FieldError] also matches ops.ErrInvalidArgument, which the
// adapter edge maps to the invalid_argument code.
var ErrInvalid = errors.New("audit: invalid argument")

// FieldError describes one rejected field. It never contains the value.
type FieldError struct {
	Field  string
	Reason string
}

// Error implements error.
func (e *FieldError) Error() string { return "audit: " + e.Field + ": " + e.Reason }

// Is makes errors.Is true for ErrInvalid and ops.ErrInvalidArgument.
func (e *FieldError) Is(target error) bool {
	return target == ErrInvalid || target == ops.ErrInvalidArgument
}

// Event is what a caller records. Actor, Action and Outcome are required.
type Event struct {
	// Actor is who did it: a user id, an API key id, a Worker id or "system".
	Actor string
	// ActingAs is the user an admin acted as (R45); empty otherwise.
	ActingAs string
	// Action is a dotted verb such as "login", "role.set" or "worker.remove".
	Action string
	// Target is what the action touched (a resource id); may be empty.
	Target string
	// Outcome is how it ended, for example "success", "denied" or "failed".
	Outcome string
	// Source is the session a brokered call came from, or the session a
	// control change names, as "<worker_id>:<session>"; may be empty.
	Source string
	// GrantID is the id of the grant that allowed the call; may be empty.
	GrantID string
	// Detail is a closed list of space-separated k=v pairs (see
	// [ValidDetail]): flags, counts and identifiers, never a name or content.
	Detail string
	// ID is the id of the record when the caller named it elsewhere first
	// (a Worker removal names it in its line of the withdrawal list); empty
	// means a new id.
	ID string
}

// Validate checks every field: required fields are non-empty, and no field is
// longer than [MaxFieldLen] characters, invalid UTF-8 or contains a control
// character.
func (e Event) Validate() error {
	for _, f := range []struct {
		name     string
		v        string
		required bool
	}{
		{"actor", e.Actor, true},
		{"acting_as", e.ActingAs, false},
		{"action", e.Action, true},
		{"target", e.Target, false},
		{"outcome", e.Outcome, true},
		{"source", e.Source, false},
		{"grant_id", e.GrantID, false},
		{"detail", e.Detail, false},
	} {
		if err := checkField(f.name, f.v, f.required); err != nil {
			return err
		}
	}
	if strings.ContainsAny(e.GrantID, " \t") {
		return &FieldError{"grant_id", "is not an identifier"}
	}
	if !ValidDetail(e.Detail) {
		return &FieldError{"detail", "must be space-separated key=value pairs (keys a-z and _, values without spaces)"}
	}
	return nil
}

// ValidDetail reports whether s is empty or a list of key=value pairs
// separated by one space each: a key is one or more of a-z and "_", a value
// is non-empty printable text without a space, "=" or a quote. The grammar is
// closed so that a detail carries flags and identifiers, never content.
func ValidDetail(s string) bool {
	if s == "" {
		return true
	}
	if utf8.RuneCountInString(s) > MaxFieldLen {
		return false
	}
	for _, pair := range strings.Split(s, " ") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" || v == "" {
			return false
		}
		for _, r := range k {
			if r != '_' && (r < 'a' || r > 'z') {
				return false
			}
		}
		for _, r := range v {
			if r == '=' || r == '"' || r == '\'' || unicode.IsSpace(r) || !unicode.IsPrint(r) {
				return false
			}
		}
	}
	return true
}

func checkField(name, v string, required bool) error {
	if v == "" {
		if required {
			return &FieldError{name, "is required"}
		}
		return nil
	}
	if !utf8.ValidString(v) {
		return &FieldError{name, "is not valid UTF-8"}
	}
	if utf8.RuneCountInString(v) > MaxFieldLen {
		return &FieldError{name, fmt.Sprintf("is longer than %d characters; audit events carry identifiers, never content", MaxFieldLen)}
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return &FieldError{name, "contains a control character"}
		}
	}
	return nil
}

// Entry is a stored event.
type Entry struct {
	ID   string    // UUIDv7
	Time time.Time // UTC, millisecond precision
	Event
}

// Filter selects events for [Log.List]. The zero value selects everything.
type Filter struct {
	Actor  string // exact match; empty matches any
	Action string // exact match; empty matches any
	// GrantID keeps only the events of this grant; empty matches any.
	GrantID string
	From    time.Time // events at or after From; zero means no lower bound
	To      time.Time // events before To; zero means no upper bound
	Cursor  string    // NextCursor of the previous page; empty starts at the newest
	Limit   int       // 0 means [ops.DefaultAuditListLimit]
}

// Page is one page of events, newest first. NextCursor is empty on the last
// page.
type Page struct {
	Events     []Entry
	NextCursor string
}

// Repository is the storage port of the log; *store.Store implements it.
type Repository interface {
	InsertAudit(ctx context.Context, ex store.Execer, row store.AuditRow) error
	ListAudit(ctx context.Context, q store.AuditQuery) ([]store.AuditRow, error)
}

// Option changes how [New] builds a [Log]. They exist for tests.
type Option func(*Log)

// WithClock sets the clock that stamps events.
func WithClock(c store.Clock) Option { return func(l *Log) { l.clock = c } }

// WithIDFunc sets the identifier generator (default: [store.NewID]).
func WithIDFunc(f func() string) Option { return func(l *Log) { l.newID = f } }

// WithLogger makes every recorded event also a structured log record: INFO,
// or WARN when the outcome is a denial or a failure. The record carries the
// actor, the acting-as user, the action, the target, the outcome and the
// request id of the context, never more than the audit row itself.
func WithLogger(lg *slog.Logger) Option { return func(l *Log) { l.logger = lg } }

// WithExportQueue sets how many log records may wait for the log output
// (default 4096).
func WithExportQueue(n int) Option { return func(l *Log) { l.queueSize = n } }

// WithNamer makes [Log.ListOp] add the name of an actor, acting-as user or
// target: namer returns the name for an id, or "" when it knows none.
func WithNamer(namer func(ctx context.Context, id string) string) Option {
	return func(l *Log) { l.namer = namer }
}

// Log writes and reads audit events. It is safe for concurrent use.
type Log struct {
	repo   Repository
	clock  store.Clock
	newID  func() string
	logger *slog.Logger
	namer  func(ctx context.Context, id string) string
	// observed is true when the repository reports committed rows itself.
	observed bool

	// The log records are written by one goroutine from a bounded queue, so
	// a stalled log output never holds up the transaction that committed
	// the row (and the caller waiting for it); a full queue drops records
	// and counts them. The rows themselves are always in the database.
	exportOnce sync.Once
	export     chan func()
	queueSize  int
	dropped    atomic.Uint64
}

// exportQueue bounds the log records waiting for a slow log output.
const exportQueue = 4096

type auditObservable interface {
	SetAuditObserver(obs store.AuditObserver)
}

type requestIDKey struct{}

// WithRequestID returns a context that carries the id of the request, so that
// the log record of an audit event can be tied to the request that caused it.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the id set by [WithRequestID], or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// BadOutcome reports whether an audit outcome is a denial or a failure, which
// the log carries at WARN.
func BadOutcome(outcome string) bool {
	o := strings.ToLower(outcome)
	for _, w := range []string{"denied", "fail", "refus", "rate_limited", "unknown", "error", "invalid", "inactive", "unauthor", "forbidden", "reject", "expired", "mismatch", "locked", "partial", "bad_", "wrong"} {
		if strings.Contains(o, w) {
			return true
		}
	}
	return false
}

// Tracker notes whether an event was recorded under a context made by
// [WithTracker]. The REST dispatcher uses it to write its own audit row only
// for a handler that wrote none, so one change leaves one row.
type Tracker struct{ n atomic.Int32 }

// Recorded reports whether an event was recorded under the tracked context.
func (t *Tracker) Recorded() bool { return t.n.Load() > 0 }

type trackerKey struct{}

// WithTracker returns a context whose recorded events are noted by the
// returned Tracker.
func WithTracker(ctx context.Context) (context.Context, *Tracker) {
	t := &Tracker{}
	return context.WithValue(ctx, trackerKey{}, t), t
}

// observe is told about every committed audit row: it notes the row on the
// tracker of ctx at once and queues the log record (see [Log.enqueue]). It runs only after the row's
// transaction committed, so a rolled-back change exports nothing and leaves
// the dispatcher free to record the failure.
func (l *Log) observe(ctx context.Context, row store.AuditRow) {
	if t, ok := ctx.Value(trackerKey{}).(*Tracker); ok {
		t.n.Add(1)
	}
	l.emit(ctx, Event{Actor: row.Actor, ActingAs: row.ActingAs, Action: row.Action, Target: row.Target, Outcome: row.Outcome,
		Source: row.Source, GrantID: row.GrantID, Detail: row.Detail})
}

func (l *Log) emit(ctx context.Context, ev Event) {
	if l.logger == nil {
		return
	}
	level := slog.LevelInfo
	if BadOutcome(ev.Outcome) {
		level = slog.LevelWarn
	}
	attrs := []any{"actor", ev.Actor, "action", ev.Action, "target", ev.Target, "outcome", ev.Outcome}
	if ev.ActingAs != "" {
		attrs = append(attrs, "acting_as", ev.ActingAs)
	}
	if ev.Source != "" {
		attrs = append(attrs, "source", ev.Source)
	}
	if ev.GrantID != "" {
		attrs = append(attrs, "grant_id", ev.GrantID)
	}
	if ev.Detail != "" {
		attrs = append(attrs, "detail", ev.Detail)
	}
	if id := RequestID(ctx); id != "" {
		attrs = append(attrs, "request_id", id)
	}
	ctx = context.WithoutCancel(ctx)
	l.enqueue(func() { l.logger.Log(ctx, level, "audit", attrs...) })
}

// enqueue hands fn to the export goroutine without blocking; a full queue
// drops it.
func (l *Log) enqueue(fn func()) {
	l.startExport()
	select {
	case l.export <- fn:
	default:
		l.dropped.Add(1)
	}
}

func (l *Log) startExport() {
	l.exportOnce.Do(func() {
		n := l.queueSize
		if n <= 0 {
			n = exportQueue
		}
		l.export = make(chan func(), n)
		go l.exportLoop()
	})
}

func (l *Log) exportLoop() {
	var reported uint64
	for fn := range l.export {
		if n := l.dropped.Load(); n > reported {
			reported = n
			l.logger.Warn("audit log records dropped: the log output is too slow; the audit trail in the database is complete", "dropped_total", n)
		}
		fn()
	}
}

// Dropped is the number of audit log records dropped because the log output
// could not keep up. The audit rows are not affected.
func (l *Log) Dropped() uint64 { return l.dropped.Load() }

// Flush waits until the log records of the events recorded so far are
// written, or ctx ends.
func (l *Log) Flush(ctx context.Context) error {
	if l.logger == nil {
		return nil
	}
	done := make(chan struct{})
	l.startExport()
	select {
	case l.export <- func() { close(done) }:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// New returns a Log on repo.
func New(repo Repository, opts ...Option) *Log {
	l := &Log{repo: repo, clock: time.Now, newID: store.NewID}
	for _, o := range opts {
		o(l)
	}
	if l.clock == nil {
		l.clock = time.Now
	}
	// A store that reports its committed audit rows (the Hub store) sends
	// every row, including those its domain methods write directly (API keys,
	// Worker approval, invitations), through observe: one export per row.
	if o, ok := repo.(auditObservable); ok {
		o.SetAuditObserver(l.observe)
		l.observed = true
	}
	return l
}

// Record validates ev and writes it as one row with a UUIDv7 id and the
// current time in unix milliseconds, in a transaction of its own. A rejected
// event is not written; the error matches [ErrInvalid].
func (l *Log) Record(ctx context.Context, ev Event) error {
	return l.record(ctx, nil, ev)
}

// RecordTx is [Log.Record] inside the caller's open transaction tx, so the
// audit row and the change it describes commit or roll back together.
func (l *Log) RecordTx(ctx context.Context, tx store.Execer, ev Event) error {
	if tx == nil {
		return errors.New("audit: RecordTx needs a transaction")
	}
	return l.record(ctx, tx, ev)
}

func (l *Log) record(ctx context.Context, ex store.Execer, ev Event) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	id := ev.ID
	if id == "" {
		id = l.newID()
	}
	row := store.AuditRow{
		ID:       id,
		TS:       store.UnixMS(l.clock()),
		Actor:    ev.Actor,
		ActingAs: ev.ActingAs,
		Action:   ev.Action,
		Target:   ev.Target,
		Outcome:  ev.Outcome,
		Source:   ev.Source,
		GrantID:  ev.GrantID,
		Detail:   ev.Detail,
	}
	if err := l.repo.InsertAudit(ctx, ex, row); err != nil {
		return err
	}
	if !l.observed {
		store.AfterCommit(ex, func() { l.observe(ctx, row) })
	}
	return nil
}

// List returns one page of events, newest first.
func (l *Log) List(ctx context.Context, f Filter) (Page, error) {
	limit := f.Limit
	if limit == 0 {
		limit = ops.DefaultAuditListLimit
	}
	if limit < 0 || limit > ops.MaxAuditListLimit {
		return Page{}, &FieldError{"limit", fmt.Sprintf("must be between 0 and %d", ops.MaxAuditListLimit)}
	}
	for _, v := range []struct{ name, v string }{{"actor", f.Actor}, {"action", f.Action}, {"grant_id", f.GrantID}} {
		if utf8.RuneCountInString(v.v) > MaxFieldLen || !utf8.ValidString(v.v) {
			return Page{}, &FieldError{v.name, fmt.Sprintf("must be valid UTF-8 of at most %d characters", MaxFieldLen)}
		}
	}
	q := store.AuditQuery{Actor: f.Actor, Action: f.Action, GrantID: f.GrantID, Limit: limit + 1}
	if !f.From.IsZero() {
		ms := store.UnixMS(f.From)
		q.From = &ms
	}
	if !f.To.IsZero() {
		ms := store.UnixMS(f.To)
		q.To = &ms
	}
	if q.From != nil && q.To != nil && *q.From >= *q.To {
		return Page{}, &FieldError{"to", "must be after from"}
	}
	if f.Cursor != "" {
		pos, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page{}, err
		}
		q.After = &pos
	}

	rows, err := l.repo.ListAudit(ctx, q)
	if err != nil {
		return Page{}, err
	}
	var next string
	if len(rows) > limit { // one extra row proves there is a next page
		rows = rows[:limit]
		last := rows[limit-1]
		next = encodeCursor(store.AuditPos{TS: last.TS, ID: last.ID})
	}
	page := Page{Events: make([]Entry, len(rows)), NextCursor: next}
	for i, r := range rows {
		page.Events[i] = Entry{
			ID:   r.ID,
			Time: store.FromUnixMS(r.TS),
			Event: Event{
				Actor: r.Actor, ActingAs: r.ActingAs, Action: r.Action, Target: r.Target, Outcome: r.Outcome,
				Source: r.Source, GrantID: r.GrantID, Detail: r.Detail,
			},
		}
	}
	return page, nil
}

// ListOp serves the audit_list operation: it maps the catalog arguments to a
// [Filter] and the page to the catalog result. The caller (the REST
// dispatcher) has already checked that the caller holds the manage action.
func (l *Log) ListOp(ctx context.Context, args ops.AuditListArgs) (ops.AuditListResult, error) {
	if err := args.Validate(); err != nil {
		return ops.AuditListResult{}, err
	}
	f := Filter{Actor: args.Actor, Action: args.Action, GrantID: args.GrantID, Cursor: args.Cursor, Limit: args.Limit}
	if args.From != nil {
		f.From = args.From.Time()
	}
	if args.To != nil {
		f.To = args.To.Time()
	}
	page, err := l.List(ctx, f)
	if err != nil {
		return ops.AuditListResult{}, err
	}
	res := ops.AuditListResult{Events: make([]ops.AuditEvent, len(page.Events)), NextCursor: page.NextCursor}
	names := map[string]string{}
	name := func(id string) string {
		if l.namer == nil || id == "" {
			return ""
		}
		if n, ok := names[id]; ok {
			return n
		}
		n := l.namer(ctx, id)
		names[id] = n
		return n
	}
	for i, e := range page.Events {
		res.Events[i] = ops.AuditEvent{
			ID: e.ID, TS: ops.Timestamp(e.Time),
			Actor: e.Actor, ActingAs: e.ActingAs, Action: e.Action, Target: e.Target, Outcome: e.Outcome,
			Source: e.Source, GrantID: e.GrantID, Detail: e.Detail,
			ActorName: name(e.Actor), ActingAsName: name(e.ActingAs), TargetName: name(e.Target),
		}
	}
	return res, nil
}

// The cursor is the position (ts, id) of the last event of a page, as
// base64url("<ts>:<id>"). It is opaque to callers.
func encodeCursor(p store.AuditPos) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(p.TS, 10) + ":" + p.ID))
}

func decodeCursor(s string) (store.AuditPos, error) {
	bad := &FieldError{"cursor", "is not a cursor returned by the audit log"}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return store.AuditPos{}, bad
	}
	tsText, id, ok := strings.Cut(string(raw), ":")
	if !ok || id == "" || len(id) > 64 {
		return store.AuditPos{}, bad
	}
	ts, err := strconv.ParseInt(tsText, 10, 64)
	if err != nil {
		return store.AuditPos{}, bad
	}
	return store.AuditPos{TS: ts, ID: id}, nil
}
