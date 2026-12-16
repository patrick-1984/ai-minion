package ops

import (
	"encoding/json"
	"reflect"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OpWorkerDiagStatus reads what the Hub knows of a Worker's connection and
// device (Android hands-off plan, AND-08, AND-29, AND-32 and contract C2):
// the device status (live while connected, last known while offline) with
// the effective state of each capability, the layer that blocks it and the
// next action; the last disconnect with the observed transport reason kept
// apart from the confirmed cause (or unknown); the last verified connection,
// whether the Worker reconnects by itself and any pending removal deadline.
// The owner of the Worker and administrators (operate or manage); read only.
const OpWorkerDiagStatus = "worker_diag_status"

// WorkerDiagStatusArgs are the arguments of worker_diag_status.
type WorkerDiagStatusArgs struct {
	WorkerID string `json:"worker_id"`
}

// Validate checks the Worker id.
func (a WorkerDiagStatusArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// Observed transport reasons of a disconnect (WorkerDisconnect.Observed):
// what the Hub saw, never a claim about the cause.
const (
	ObservedEOF       = "eof"
	ObservedKeepalive = "keepalive_timeout"
	ObservedReset     = "reset"
	ObservedClosed    = "closed"
	ObservedHubStop   = "hub_shutdown"
	ObservedError     = "error"
)

// CauseUnknown is WorkerDisconnect.Cause when nothing confirmed a cause.
const CauseUnknown = "unknown"

// Sources of a confirmed cause.
const (
	CauseSourceNotice  = "close_notice"
	CauseSourceJournal = "journal"
)

// WorkerDisconnect is the last end of a Worker's connection.
type WorkerDisconnect struct {
	// Conn identifies the connection that ended (its generation, AD AND-08);
	// BootID and ProcStart the device boot and Worker process.
	Conn        string     `json:"conn,omitempty"`
	BootID      string     `json:"boot_id,omitempty"`
	ProcStart   string     `json:"proc_start,omitempty"`
	ConnectedAt *Timestamp `json:"connected_at,omitempty"`
	EndedAt     Timestamp  `json:"ended_at"`
	// Observed is the transport reason the Hub saw (Observed*);
	// ObservedDetail its short text.
	Observed       string `json:"observed"`
	ObservedDetail string `json:"observed_detail,omitempty"`
	// Cause is the confirmed cause (a planned close reason: stop, restart,
	// pause, update, enrollment_changed) or CauseUnknown; CauseSource says
	// what confirmed it (CauseSource*).
	Cause       string `json:"cause"`
	CauseSource string `json:"cause_source,omitempty"`
	// Evidence are the journal records the Worker replayed for this
	// connection after it reconnected (redacted, oldest first).
	Evidence []proto.DiagRecord `json:"evidence,omitempty"`
}

// DeviceStateRow is one effective capability or state of the device: its
// state, and for a blocked one the layer that blocks it, the reason code,
// since when and the shortest next action.
type DeviceStateRow struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Blocked    bool   `json:"blocked,omitempty"`
	Layer      string `json:"layer,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Since      string `json:"since,omitempty"`
	NextAction string `json:"next_action,omitempty"`
}

// Reconnect states of WorkerDiagStatusResult.Reconnect.
const (
	ReconnectConnected     = "connected"
	ReconnectReconnectable = "reconnectable"
	ReconnectLocalAction   = "local_action_required"
)

// WorkerDiagStatusResult is the result of worker_diag_status.
type WorkerDiagStatusResult struct {
	WorkerID string `json:"worker_id"`
	Online   bool   `json:"online"`
	// CurrentConn is the generation id of the current connection.
	CurrentConn string `json:"current_conn,omitempty"`
	// DeviceStatus is the device status document (contract C2):
	// DeviceLive is true when it came on the current connection, false for
	// the last known one; DeviceStatusAt is when the Hub received it.
	DeviceStatus   json.RawMessage  `json:"device_status,omitempty"`
	DeviceStatusAt *Timestamp       `json:"device_status_at,omitempty"`
	DeviceLive     bool             `json:"device_live,omitempty"`
	Device         []DeviceStateRow `json:"device,omitempty"`
	// LastDisconnect is the last end of a connection; nil when none is
	// known (or it was recorded under a former owner).
	LastDisconnect *WorkerDisconnect `json:"last_disconnect,omitempty"`
	// LastVerified is the last time the Worker was seen connected.
	LastVerified *Timestamp `json:"last_verified,omitempty"`
	// Reconnect is connected, reconnectable (the Worker reconnects by
	// itself) or local_action_required; ReconnectReason says why.
	Reconnect       string `json:"reconnect"`
	ReconnectReason string `json:"reconnect_reason,omitempty"`
	// RemovalDeadline is when the Hub's automatic removal of offline
	// Workers would remove this Worker; nil when it is off or online.
	RemovalDeadline *Timestamp `json:"removal_deadline,omitempty"`
	// UsageRestricted is the reason code of a connected restricted state
	// (AND-29); UsageRestrictedText the reason for a person.
	UsageRestricted     string `json:"usage_restricted,omitempty"`
	UsageRestrictedText string `json:"usage_restricted_text,omitempty"`
	// DiagRead is true when the connected Worker serves its diagnostics
	// journal through worker_logs (diag.read.v1).
	DiagRead bool `json:"diag_read,omitempty"`
}

func init() {
	Register(Op{
		Name:    OpWorkerDiagStatus,
		Summary: "Read what the Hub knows of a Worker's connection and device: the live or last-known device status with each blocked capability's layer and next action, the last disconnect (observed transport reason apart from the confirmed cause or unknown), the last verified connection, whether it reconnects by itself and any pending removal deadline. The owner or an administrator.",
		Scope:   ScopeHub, Actions: MustActionSet(ActionOperate, ActionManage),
		Args: reflect.TypeFor[WorkerDiagStatusArgs](), Result: reflect.TypeFor[WorkerDiagStatusResult](),
	})
}
