package ops

import (
	"reflect"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Names of the remote debug operations of a Worker (v0.10.0).
const (
	// OpWorkerDebug switches debug logging of a Worker on for a while, or off.
	// The Worker refuses it unless it was started with allow_debug_remote.
	OpWorkerDebug = "worker_debug"
	// OpWorkerLogs returns the Worker's diagnostics journal (a Worker that
	// announces diag.read.v1: the last hour of redacted connection and app
	// records, read-only, whether or not allow_debug_remote is on) and, when
	// allow_debug_remote is on, the most recent lines of the Worker's log from
	// its memory. A Worker with neither refuses it.
	OpWorkerLogs = "worker_logs"
)

// Bounds of the remote debug operations.
const (
	// DefaultDebugMinutes is how long debug logging stays on when the request
	// names no duration; MaxDebugMinutes is the longest a request may ask.
	DefaultDebugMinutes = 60
	MaxDebugMinutes     = 1440
	// DefaultLogLines is how many lines worker_logs returns when the request
	// names no number; MaxLogLines is the most it returns.
	DefaultLogLines = 500
	MaxLogLines     = 2000
)

// WorkerDebugArgs are the arguments of worker_debug.
type WorkerDebugArgs struct {
	// WorkerID names the Worker; required through the Hub.
	WorkerID string `json:"worker_id"`
	// Enabled switches debug logging on (true) or back to the configured level
	// (false).
	Enabled bool `json:"enabled"`
	// Minutes is how long debug logging stays on before it switches itself
	// off: 1 to MaxDebugMinutes, 0 means DefaultDebugMinutes. Ignored when
	// Enabled is false.
	Minutes int `json:"minutes,omitempty"`
}

// WorkerDebugState is the debug state of a Worker: the result of worker_debug
// and part of the result of worker_logs.
type WorkerDebugState struct {
	// Debug is true while the Worker logs at debug level, for any reason.
	Debug bool `json:"debug"`
	// Remote is true while debug logging that was switched on through the Hub
	// runs; Until is when it switches itself off.
	Remote bool       `json:"remote"`
	Until  *Timestamp `json:"until,omitempty"`
	// RemainingSeconds is the time left until Until, rounded down.
	RemainingSeconds int `json:"remaining_seconds,omitempty"`
	// Level is the level the Worker logs at now (debug, info, warn, error).
	Level string `json:"level"`
}

// WorkerLogsArgs are the arguments of worker_logs.
type WorkerLogsArgs struct {
	WorkerID string `json:"worker_id"`
	// Lines is how many of the most recent lines to return: 1 to MaxLogLines,
	// 0 means DefaultLogLines.
	Lines int `json:"lines,omitempty"`
	// Records is how many diagnostics records to return, newest kept: 1 to
	// MaxDiagRecords, 0 means DefaultDiagRecords (diag.read.v1).
	Records int `json:"records,omitempty"`
	// Before is the next_before of an earlier answer: the records older than
	// that answer's oldest (paging back through the hour).
	Before string `json:"before,omitempty"`
}

// Bounds of the diagnostics records of worker_logs.
const (
	DefaultDiagRecords = 200
	MaxDiagRecords     = 1000
)

// WorkerDiagJournal is the diagnostics journal part of worker_logs: records
// oldest first, redacted (no terminal content, keystrokes, codes,
// credentials, URLs with secrets or private paths).
type WorkerDiagJournal struct {
	Records []proto.DiagRecord `json:"records"`
	// Since is the start of the window read (the last hour).
	Since Timestamp `json:"since"`
	// NextBefore reads the older records of the window that did not fit;
	// Truncated says there are such records.
	NextBefore string `json:"next_before,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	// Partial says the journal no longer holds the whole window: older
	// records were rotated out by its size bound.
	Partial bool `json:"partial,omitempty"`
	// BootID and ProcStart identify the device boot and the Worker process
	// that answered.
	BootID    string `json:"boot_id,omitempty"`
	ProcStart string `json:"proc_start,omitempty"`
}

// WorkerLogsResult is the tail of the Worker's in-memory log.
type WorkerLogsResult struct {
	WorkerDebugState
	// Lines are the most recent log lines, oldest first, as key=value text.
	// The log never holds terminal content, message bodies or secrets.
	Lines []string `json:"lines"`
	// Kept is how many lines the Worker holds now; Dropped how many older
	// lines were pushed out since it started.
	Kept    int    `json:"kept"`
	Dropped uint64 `json:"dropped"`
	// LinesWithheld says why Lines is empty although the Worker answered:
	// it serves its diagnostics journal, and remote debug (the in-memory
	// log) is off.
	LinesWithheld string `json:"lines_withheld,omitempty"`
	// Diag is the diagnostics journal (diag.read.v1); absent from a Worker
	// without one.
	Diag *WorkerDiagJournal `json:"diag,omitempty"`
}

func init() {
	// The owner of the Worker (operate) or an administrator (manage). Both are
	// Mutates: POST-only and audited by the Hub, also worker_logs, which hands
	// out the Worker's log.
	owner := MustActionSet(ActionOperate, ActionManage)
	Register(Op{
		Name:    OpWorkerDebug,
		Summary: "Switch debug logging of a Worker on for a while (default 60 minutes, at most 1440) or off; the Worker must allow it (allow_debug_remote).",
		Scope:   ScopeWorker, Actions: owner, Mutates: true,
		Args: reflect.TypeFor[WorkerDebugArgs](), Result: reflect.TypeFor[WorkerDebugState](),
	})
	Register(Op{
		Name:    OpWorkerLogs,
		Summary: "Read a Worker's diagnostics journal (the last hour of redacted connection and app records; read-only, independent of debug) and, when it allows remote debug (allow_debug_remote), the most recent lines of its log from its memory (default 500, at most 2000).",
		Scope:   ScopeWorker, Actions: owner, Mutates: true,
		Args: reflect.TypeFor[WorkerLogsArgs](), Result: reflect.TypeFor[WorkerLogsResult](),
	})
}
