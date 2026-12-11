package store

// What the conversion (access_convert.go) reads from the tables of Minion
// control. It runs only on a database that is not converted, before
// migration 0054 drops these tables: a database that skipped v0.34.0 is
// converted at the start of the Hub with the same code and check.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Reasons of a [ConvertDropped] entry.
const (
	// The Worker of a nomination, an acceptance or a setting no longer exists.
	ConvertDropSourceWorkerGone = "source_worker_gone"
	ConvertDropTargetWorkerGone = "target_worker_gone"
	// A bound nomination that is not active, or whose owner or key no longer
	// matches its Worker, reaches nothing today.
	ConvertDropBoundInactive = "bound_inactive"
	ConvertDropBoundStale    = "bound_stale"
	// A v0.8 limit that names the master's own Worker: a grant inside one
	// Worker is refused (D2). This is the only entry that reaches LESS than
	// before; TargetSession "" means the whole Worker.
	ConvertDropOwnWorker = "own_worker"
	// A v0.8 limit that cannot be read, or that names nothing any more,
	// allows nothing.
	ConvertDropLimitUnreadable = "limit_unreadable"
	ConvertDropLimitEmpty      = "limit_empty"
	// An acceptance limited to no session stays "nothing" (it still keeps
	// the source out of an accept-all rule, see ConvertedRule.Except).
	ConvertDropAcceptEmpty = "accept_empty"
	// An empty session name never matched a session; as a grant it would
	// mean "all sessions".
	ConvertDropEmptySessionName = "empty_session_name"
)

// ConvertDropped reports something that is not carried over, with the reason.
type ConvertDropped struct {
	Reason            string
	SourceWorkerID    string
	SourceSession     string
	SourceIncarnation string
	TargetWorkerID    string
	TargetSession     string
	Detail            string
}

// BoundMasterRow is one row of bound_master_session.
type BoundMasterRow struct {
	WorkerID, OwnerID, SessionName, IncarnationID string
	WorkerPub                                     []byte
	Generation                                    uint64
	Active                                        bool
	LegacyTargetsJSON                             string
}

const boundMasterColumns = `worker_id,owner_id,session_name,incarnation_id,worker_pub,generation,active,legacy_targets_json`

func scanBoundMaster(q rowScanner) (BoundMasterRow, error) {
	var r BoundMasterRow
	err := q.Scan(&r.WorkerID, &r.OwnerID, &r.SessionName, &r.IncarnationID, &r.WorkerPub, &r.Generation, &r.Active, &r.LegacyTargetsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

// controlResource is one target of a computed grant, in the JSON shape of an
// API-key scope resource (ops.KeyResource).
type controlResource struct {
	Kind        string `json:"kind"`
	WorkerID    string `json:"worker_id,omitempty"`
	SessionName string `json:"session_name,omitempty"`
}

type controlQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func controlTargetsFrom(ctx context.Context, db controlQueryer, source, legacy string) ([]controlResource, error) {
	type accept struct {
		target   string
		sessions *string
	}
	rows, err := db.QueryContext(ctx,
		`SELECT target_worker_id, sessions_json FROM control_accept WHERE source_worker_id = ?1 AND target_worker_id <> ?1
		 UNION
		 SELECT worker_id, NULL FROM worker_control WHERE accept_all = 1 AND worker_id <> ?1
		   AND worker_id NOT IN (SELECT target_worker_id FROM control_accept WHERE source_worker_id = ?1)`, source)
	if err != nil {
		return nil, fmt.Errorf("store: compute control targets: %w", err)
	}
	var acc []accept
	for rows.Next() {
		var a accept
		var sess sql.NullString
		if err := rows.Scan(&a.target, &sess); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if sess.Valid {
			v := sess.String
			a.sessions = &v
		}
		acc = append(acc, a)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []controlResource
	for _, a := range acc {
		if a.sessions == nil {
			out = append(out, controlResource{Kind: "worker", WorkerID: a.target})
			continue
		}
		var names []string
		_ = json.Unmarshal([]byte(*a.sessions), &names)
		for _, n := range names {
			out = append(out, controlResource{Kind: "session", WorkerID: a.target, SessionName: n})
		}
	}
	if legacy != "" {
		// A migrated v0.8 grant could reach its own Worker: keep that, within
		// its limit. New nominations never reach their own Worker.
		out = append(out, controlResource{Kind: "worker", WorkerID: source})
		out = intersectLegacy(out, legacy)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkerID != out[j].WorkerID {
			return out[i].WorkerID < out[j].WorkerID
		}
		return out[i].SessionName < out[j].SessionName
	})
	return out, nil
}

// intersectLegacy narrows computed targets to the exact targets of a migrated
// v0.8 grant: nothing a v0.8 grant did not reach becomes reachable.
func intersectLegacy(computed []controlResource, legacy string) []controlResource {
	var lim []controlResource
	if err := json.Unmarshal([]byte(legacy), &lim); err != nil {
		return nil // an unreadable limit allows nothing
	}
	everything := false
	whole := map[string]bool{}
	sessions := map[string][]string{}
	for _, l := range lim {
		switch l.Kind {
		case "everything":
			everything = true
		case "worker":
			whole[l.WorkerID] = true
		case "session":
			sessions[l.WorkerID] = append(sessions[l.WorkerID], l.SessionName)
		}
	}
	var out []controlResource
	for _, c := range computed {
		switch {
		case everything || whole[c.WorkerID]:
			out = append(out, c)
		case c.Kind == "worker":
			for _, n := range sessions[c.WorkerID] {
				out = append(out, controlResource{Kind: "session", WorkerID: c.WorkerID, SessionName: n})
			}
		default:
			for _, n := range sessions[c.WorkerID] {
				if n == c.SessionName {
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// convertLimit is a parsed v0.8 limit.
type convertLimit struct {
	limited  bool
	whole    map[string]bool
	sessions map[string][]string
}

// parseConvertLimit reads legacy_targets_json as today's reader does: "" is
// no limit, an unreadable value allows nothing, "everything" lifts the limit.
func parseConvertLimit(legacy string) (lim convertLimit, readable bool) {
	if legacy == "" {
		return convertLimit{}, true
	}
	lim = convertLimit{limited: true, whole: map[string]bool{}, sessions: map[string][]string{}}
	var items []struct {
		Kind        string `json:"kind"`
		WorkerID    string `json:"worker_id"`
		SessionName string `json:"session_name"`
	}
	if err := json.Unmarshal([]byte(legacy), &items); err != nil {
		return lim, false
	}
	for _, it := range items {
		switch it.Kind {
		case "everything":
			return convertLimit{}, true
		case "worker":
			lim.whole[it.WorkerID] = true
		case "session":
			lim.sessions[it.WorkerID] = append(lim.sessions[it.WorkerID], it.SessionName)
		}
	}
	return lim, true
}

// narrow returns what the limit leaves of one accepted target: all reports
// the whole Worker, otherwise the named sessions. session "" asks for the
// whole Worker.
func (l convertLimit) narrow(worker, session string) (all bool, names []string) {
	switch {
	case !l.limited || l.whole[worker]:
		if session == "" {
			return true, nil
		}
		return false, []string{session}
	case session == "":
		return false, l.sessions[worker]
	}
	for _, n := range l.sessions[worker] {
		if n == session {
			return false, []string{session}
		}
	}
	return false, nil
}
