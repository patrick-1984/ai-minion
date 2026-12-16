package proto

import (
	"encoding/json"
	"regexp"
)

// Diagnostics of a Worker's connection and device (Android hands-off plan,
// AND-08, AND-10, AND-29 and contract C2).
const (
	// FeatureDiagReadV1: the Worker keeps a bounded, redacted diagnostics
	// journal of its own connection events and of the app's lifecycle
	// records, and serves it read-only through worker_logs (the records
	// member) to the owner and administrators the Hub authorised, whether or
	// not allow_debug_remote is on. Debug mutation (worker_debug) still
	// needs allow_debug_remote.
	FeatureDiagReadV1 = "diag.read.v1"
	// FeatureDiagReportV1: the Worker sends [OpDiagReportV1] on a connection
	// whose welcome sets diag_report_v1: a bounded close notice before a
	// planned close, the journal tail it could not send before, and (with
	// FeatureAndroidStatusV1) changes of its device status.
	FeatureDiagReportV1 = "diag.report.v1"
	// FeatureAndroidStatusV1: the Worker reads the Android app's device
	// status (<state>/device/android-status.json, contract C2), puts it into
	// its hello (android_status) and sends every change live.
	FeatureAndroidStatusV1 = "android.status.v1"
	// FeatureUsageRestrictedV1: a Worker whose usage registration is not
	// resolved stays connected in a restricted state (no usage collection or
	// export, only diagnosis and signed updates) instead of closing the link,
	// once the welcome sets usage_restricted_v1.
	FeatureUsageRestrictedV1 = "usage.restricted.v1"
)

// OpDiagReportV1 is the private call op with which a connected Worker reports
// diagnostics about itself to the Hub: a close notice, a replayed journal
// tail and its device status. It carries no terminal content, credential,
// URL with secrets or private path. The Worker sends it only to a Hub whose
// welcome sets diag_report_v1, without an API key.
const OpDiagReportV1 = "diag_report_v1"

// Limits of the diagnostics wire.
const (
	// MaxDiagReplay is the most journal records one report replays.
	MaxDiagReplay = 200
	// MaxAndroidStatus bounds the device status document in bytes.
	MaxAndroidStatus = 16 << 10
	// MaxDiagDetail bounds the detail text of one record.
	MaxDiagDetail = 240
	// MaxClosingWithin is the longest window of a close notice in seconds.
	MaxClosingWithin = 3600
)

// Planned close reasons of a close notice and of the journal record
// planned_close.
const (
	ClosingStop              = "stop"
	ClosingRestart           = "restart"
	ClosingPause             = "pause"
	ClosingUpdate            = "update"
	ClosingEnrollmentChanged = "enrollment_changed"
)

// ValidClosingReason reports whether r is a planned close reason.
func ValidClosingReason(r string) bool {
	switch r {
	case ClosingStop, ClosingRestart, ClosingPause, ClosingUpdate, ClosingEnrollmentChanged:
		return true
	}
	return false
}

// ConnGeneration identifies one connection of a Worker process (AND-08): a
// new ID per connection attempt, the boot of the device, the start of the
// process, the process's monotonic record sequence at that moment and the
// UTC time. It is part of the signed hello (WorkerFacts.Conn), so the Hub
// can tie a later report to exactly this connection and never to the one
// that replaced it.
type ConnGeneration struct {
	ID        string `json:"id"`
	BootID    string `json:"boot_id,omitempty"`
	ProcStart string `json:"proc_start,omitempty"`
	Seq       uint64 `json:"seq"`
	At        string `json:"at"`
}

// DiagRecord is one record of the diagnostics journal (contract C3). Src is
// "worker" for the Worker's own records and "app" for the Android app's.
// Conn is the connection a Worker record was written under (empty while
// disconnected). Kind and Reason are short codes; Detail is redacted text.
type DiagRecord struct {
	TS     string `json:"ts"`
	Src    string `json:"src"`
	BootID string `json:"boot_id,omitempty"`
	Proc   string `json:"proc,omitempty"`
	Seq    uint64 `json:"seq"`
	Conn   string `json:"conn,omitempty"`
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Sources of a [DiagRecord].
const (
	DiagSrcWorker = "worker"
	DiagSrcApp    = "app"
)

// DiagClosing is a close notice: the connection named by the report ends
// for Reason within WithinSeconds.
type DiagClosing struct {
	Reason        string `json:"reason"`
	WithinSeconds int    `json:"within_s"`
}

// DiagReportArgs are the arguments of [OpDiagReportV1]. Conn is the ID of the
// connection the report is about; the Hub applies a close notice and a device
// status only to that connection when it is the current one, and a replay
// only to the ended connection it names.
type DiagReportArgs struct {
	Conn          string           `json:"conn"`
	Closing       *DiagClosing     `json:"closing,omitempty"`
	AndroidStatus *json.RawMessage `json:"android_status,omitempty"`
	// ReplayConn is the earlier connection the replayed records belong to;
	// Replay are the records (oldest first).
	ReplayConn string       `json:"replay_conn,omitempty"`
	Replay     []DiagRecord `json:"replay,omitempty"`
	// UsageRestricted is the restriction the connection Conn negotiated
	// after its hello (AND-29): a reason code, or "" when it serves
	// normally. Absent says nothing.
	UsageRestricted *string `json:"usage_restricted,omitempty"`
	// FileTransfer is the Worker's own file_transfer switch (on,
	// send_only, receive_only, off) when it changed on the connection Conn
	// (gate finding 24): the hello states it once, this keeps it live.
	// Absent says nothing.
	FileTransfer *string `json:"file_transfer,omitempty"`
}

var diagCodeRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,47}$`)

// ValidDiagCode reports whether s is a well-formed kind or reason code.
func ValidDiagCode(s string) bool { return diagCodeRE.MatchString(s) }
