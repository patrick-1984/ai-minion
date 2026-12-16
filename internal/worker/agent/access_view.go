package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// "Who can access this Worker" on the Worker (epic E4, change map item A17,
// proposal P9): [OpLocalAccess] returns the access map of the current
// connection in readable form and the newest rows of the policy log.
// `minion worker status` shows the map, `minion worker access log` the rows.

// OpLocalAccess is the op of the local control socket that returns who can
// access this Worker. Like [OpLocalStatus] it is served by the local socket
// module and is not part of the AD-2 op catalog: it is never announced to the
// Hub and never reaches the Executor.
const OpLocalAccess = "worker_access"

// AccessLogRows is how many of the newest rows of the policy log
// [OpLocalAccess] returns (the Worker keeps store.PolicyLogCap).
const AccessLogRows = 100

// Values of [AccessReply].Enforcement and [StatusAccess].Enforcement: the
// enforcement model of the current connection.
const (
	// AccessOffline: the Worker has no connection to its Hub; the map comes
	// with each connection.
	AccessOffline = "offline"
	// AccessLegacy: the Hub stated no map enforcement; the Hub decides, as
	// before epic E4.
	AccessLegacy = "legacy"
	// AccessMapEnforced: the connection is in map enforcement; the Worker
	// decides every request of the Hub by its map.
	AccessMapEnforced = "map"
	// AccessUnknown: no running Worker reported it (status only).
	AccessUnknown = "unknown"
)

// AccessReply is the JSON result of [OpLocalAccess].
type AccessReply struct {
	// StateDir is the state directory of the answering Worker, so that a
	// client asking about another one can tell the answer is not its own.
	StateDir string `json:"state_dir"`
	// Enforcement is AccessOffline, AccessLegacy or AccessMapEnforced.
	Enforcement string `json:"enforcement"`
	// Map is the access map the connection holds; absent before the first
	// map and outside map enforcement.
	Map *ops.WorkerAccessMap `json:"map,omitempty"`
	// Log holds the newest rows of the policy log, newest first.
	Log []AccessLogEntry `json:"log"`
	// LogError says why the policy log could not be read; Log is then empty
	// and the map is still the one the connection holds (C20).
	LogError string `json:"log_error,omitempty"`
}

// AccessLogEntry is one row of the policy log: a map the Worker applied that
// changed its access list, or a map it refused.
type AccessLogEntry struct {
	// At is when the map arrived.
	At ops.Timestamp `json:"at"`
	// Serial is the serial of the map; absent for a refused map whose serial
	// was not read.
	Serial uint64 `json:"serial,omitempty"`
	// MapSHA256 is the SHA-256 of the map bytes (hex) and Sig the Hub's
	// signature over it (purpose policy-map); absent when the frame did not
	// carry them readably.
	MapSHA256 string       `json:"map_sha256,omitempty"`
	Sig       identity.B64 `json:"sig,omitempty"`
	// CertSerial is the serial of the Hub certificate the frame names.
	CertSerial uint64 `json:"cert_serial"`
	// Verdict is applied or refused.
	Verdict string `json:"verdict"`
	// Summary is the change against the map logged before, or why the map
	// was refused.
	Summary string `json:"summary"`
}

// PolicyLogReader lists the policy log; *store.Store implements it.
type PolicyLogReader interface {
	ListPolicyLog(ctx context.Context, limit int) ([]store.PolicyLogRow, error)
}

var _ PolicyLogReader = (*store.Store)(nil)

// AccessMap returns the enforcement model of the current connection
// (AccessOffline, AccessLegacy or AccessMapEnforced) and the access map it
// holds: nil before the first map and outside map enforcement.
func (c *Connector) AccessMap() (string, *policymap.Map) {
	c.mu.Lock()
	r := c.cur
	c.mu.Unlock()
	switch {
	case r == nil:
		return AccessOffline, nil
	case r.link.maps == nil:
		return AccessLegacy, nil
	}
	return AccessMapEnforced, r.link.accessMap()
}

// accessOp serves [OpLocalAccess]. A Worker without a connector reports
// AccessOffline; one without a policy log reports no rows.
func accessOp(ctx context.Context, stateDir string, conn *Connector, log PolicyLogReader) (json.RawMessage, error) {
	reply := AccessReply{StateDir: stateDir, Enforcement: AccessOffline, Log: []AccessLogEntry{}}
	if conn != nil {
		var m *policymap.Map
		reply.Enforcement, m = conn.AccessMap()
		if m != nil {
			v := m.View()
			reply.Map = &v
		}
	}
	if log != nil {
		// The live map never depends on the history: a log that cannot be
		// read is named in the reply, the map is still shown (C20).
		if rows, err := log.ListPolicyLog(ctx, AccessLogRows); err != nil {
			reply.LogError = err.Error()
		} else {
			reply.Log = AccessLogEntries(rows)
		}
	}
	b, err := json.Marshal(reply)
	if err != nil {
		return nil, internalErr("encode who can access this Worker", err)
	}
	return b, nil
}

// AccessLogEntries are rows of the policy log as [OpLocalAccess] returns
// them, in the same order.
func AccessLogEntries(rows []store.PolicyLogRow) []AccessLogEntry {
	out := make([]AccessLogEntry, 0, len(rows))
	for _, row := range rows {
		e := AccessLogEntry{At: ops.Timestamp(row.ReceivedAt.UTC()), Serial: row.Serial, Sig: row.Sig,
			CertSerial: row.CertSerial, Verdict: row.Verdict, Summary: row.Summary}
		if row.MapSHA256 != nil {
			e.MapSHA256 = hex.EncodeToString(row.MapSHA256)
		}
		out = append(out, e)
	}
	return out
}

// Status is the part of the reply that `minion worker status` shows.
func (r AccessReply) Status() StatusAccess {
	return StatusAccess{Enforcement: r.Enforcement, Map: r.Map}
}

// accessAt formats the time of a map for the views.
func accessAt(t ops.Timestamp) string { return t.Time().Format(time.RFC3339) }
