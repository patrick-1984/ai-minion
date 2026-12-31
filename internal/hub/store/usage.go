package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// SaveUsage binds the report to an approved Worker's authenticated identity.
// expectedOwner fences a report received across reassignment. A replayed or
// out-of-order report must never close a session that a newer report observed.
func (s *Store) SaveUsage(ctx context.Context, workerID, expectedOwner string, report ops.UsageReport, now time.Time) error {
	report = report.Sanitize()
	if err := report.Check(now); err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var owner string
		var seen int64
		err := tx.QueryRowContext(ctx, `SELECT w.owner_id,coalesce(u.observed_at,0) FROM workers w LEFT JOIN usage_workers u ON w.id=u.worker_id WHERE w.id=? AND w.approval='approved'`, workerID).Scan(&owner, &seen)
		if errors.Is(err, sql.ErrNoRows) || err == nil && owner != expectedOwner {
			return ErrWorkerNotFound
		}
		if err != nil {
			return err
		}
		if report.ObservedAt <= seen {
			// A newer background sample committed first. The session data
			// of this report is stale, but its inventory may be the newest.
			if report.Inventory != nil && report.InventoryAt != nil {
				b, err := json.Marshal(report.Inventory)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `UPDATE usage_workers SET inventory=?,inventory_at=? WHERE worker_id=? AND coalesce(inventory_at,0)<?`, string(b), *report.InventoryAt, workerID, *report.InventoryAt)
				return err
			}
			return nil
		}
		var inventory any
		if report.Inventory != nil {
			b, err := json.Marshal(report.Inventory)
			if err != nil {
				return err
			}
			inventory = string(b)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_workers(worker_id,observed_at,inventory,inventory_at,complete_at) VALUES(?,?,?,?,CASE WHEN ? THEN ? ELSE 0 END)
			ON CONFLICT(worker_id) DO UPDATE SET inventory_at=coalesce(excluded.inventory_at,usage_workers.inventory_at),status='ready',observed_at=excluded.observed_at,complete_at=max(usage_workers.complete_at,excluded.complete_at),inventory=coalesce(excluded.inventory,usage_workers.inventory)`, workerID, report.ObservedAt, inventory, report.InventoryAt, report.Complete, report.ObservedAt)
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(report.Sessions))
		// Workers that predate monitor bindings may re-date cached
		// percentages on redraw. Only a source named in this very report
		// can establish the newer freshness contract.
		bound := make(map[string]string)
		for _, row := range report.Sessions {
			if row.MonitorBinding != "" && row.StoppedAt == nil && row.Harness == "claude" &&
				row.AuthMode == "subscription" && row.Provider == "Anthropic" && !row.CustomEndpoint {
				bound[row.ID] = row.AccountID
			}
			row.ID = ops.UsageID("hub-session", workerID, row.ID)
			ids = append(ids, row.ID)
			if err := dropFormerAccess(ctx, tx, &row); err != nil {
				return err
			}
			if err := saveUsageWork(ctx, tx, workerID, row, report.ObservedAt); err != nil {
				return err
			}
			if err := saveUsageSession(ctx, tx, workerID, row, report.ObservedAt); err != nil {
				return err
			}
			if err := rememberMonitor(ctx, tx, workerID, owner, row); err != nil {
				return err
			}
		}
		if report.Complete {
			live, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE usage_sessions SET ended_at=? WHERE worker_id=? AND ended_at IS NULL AND id NOT IN (SELECT value FROM json_each(?))`, report.ObservedAt, workerID, string(live))
			if err != nil {
				return err
			}
		}
		for _, event := range report.Events {
			if event.Seq < 1 {
				return errors.New("usage event missing sequence")
			}
			if event.SessionID != "" {
				event.SessionID = ops.UsageID("hub-session", workerID, event.SessionID)
			}
			if event.NativeID != "" {
				event.NativeID = ops.UsageID("hub-native-session", workerID, event.NativeID)
			}
			body, err := json.Marshal(event)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO usage_events(worker_id,seq,session_id,observed_at,body) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, workerID, event.Seq, event.SessionID, event.ObservedAt, string(body))
			if err != nil {
				return err
			}
			if event.AccountID != "" && (event.Kind == "task_finished" || event.Kind == "subagent_finished" || event.Kind == "session_stopped") {
				_, err = tx.ExecContext(ctx, `UPDATE usage_collectors SET requested=1,
				 next_due=CASE WHEN failures=0 AND lease_id='' THEN min(next_due,last_probe+300000) ELSE next_due END
				 WHERE account_id=? AND EXISTS(SELECT 1 FROM usage_accounts WHERE account_id=? AND worker_id=?)`, event.AccountID, event.AccountID, workerID)
				if err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(ctx, `UPDATE usage_workers SET event_cursor=max(event_cursor,?) WHERE worker_id=?`, event.Seq, workerID)
			if err != nil {
				return err
			}
		}
		for _, h := range report.Inventory {
			if h.AccountStatus != "configured" && h.AccountStatus != "signed_out" {
				continue
			}
			switch h.Name {
			case "codex":
				if _, err := tx.ExecContext(ctx, `UPDATE usage_accounts SET can_poll=0
					WHERE worker_id=? AND can_poll=1 AND json_extract(body,'$.provider')='OpenAI'`, workerID); err != nil {
					return err
				}
			case "claude":
				if h.Status == "installed" && report.Complete {
					if err := revokeMissingClaudePollers(ctx, tx, workerID, report.Accounts); err != nil {
						return err
					}
				}
			}
		}
		for _, a := range report.Accounts {
			if err := saveUsageAccount(ctx, tx, workerID, a, now, a.ID != "" && bound[a.SourceSessionID] == a.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Reconcile Claude only after its own conclusive inventory and a full session
// listing. A separately attested profile or matching live pane keeps its
// eligibility even when the ambient profile is signed out.
func revokeMissingClaudePollers(ctx context.Context, tx *sql.Tx, workerID string, accounts []ops.UsageAccount) error {
	attested := make([]string, 0, len(accounts))
	for _, a := range accounts {
		if ops.UsageProvider(a.Provider) == "Anthropic" && a.AuthMode == "subscription" && !a.CustomEndpoint && a.EndpointOrigin == "" &&
			(a.Source == "claude-account" || a.Source == "claude-usage") {
			attested = append(attested, a.ID)
		}
	}
	ids, err := json.Marshal(attested)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_accounts AS a SET can_poll=0
		WHERE a.worker_id=? AND a.can_poll=1 AND json_extract(a.body,'$.provider')='Anthropic'
		  AND a.account_id NOT IN (SELECT value FROM json_each(?))
		  AND NOT EXISTS (SELECT 1 FROM usage_sessions s WHERE s.worker_id=a.worker_id AND s.ended_at IS NULL
		    AND json_extract(s.body,'$.account_id')=a.account_id AND json_extract(s.body,'$.harness')='claude'
		    AND json_extract(s.body,'$.provider')='Anthropic' AND json_extract(s.body,'$.auth_mode')='subscription'
		    AND coalesce(json_extract(s.body,'$.custom_endpoint'),0)=0)`, workerID, string(ids))
	return err
}

// dropFormerAccess leaves the account of a process unknown when the report names
// only API access beside metrics older than the stored ones: an earlier process
// in the same terminal can have used it. A subscription is always the one of the
// process itself.
func dropFormerAccess(ctx context.Context, tx *sql.Tx, row *ops.UsageSession) error {
	if row.MonitorBinding == "" || row.AccountID == "" || row.AuthMode == "subscription" {
		return nil
	}
	var former bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_sessions WHERE id=? AND observed_at>?
		AND coalesce(json_extract(body,'$.account_id'),'')<>?)`, row.ID, row.ObservedAt, row.AccountID).Scan(&former)
	if former {
		row.AccountID, row.AuthMode = "", "unknown"
	}
	return err
}

// saveUsageSession never reopens (or rewrites) an ended row unless the report
// proves it is the same host session (the same start time): a replayed or
// reused ID cannot revive an ended session. That it runs is what the Worker saw
// when it made the report (snapshot), and so is which process it is and its account: SaveUsage
// takes no older report. Its metrics keep their own time, which can be from
// before a scan that missed the session or saw only its shell.
func saveUsageSession(ctx context.Context, tx *sql.Tx, workerID string, row ops.UsageSession, snapshot int64) error {
	row.Provider = ops.UsageProvider(row.Provider)
	row.DropEndpoint()
	at := row.ObservedAt
	row.ObservedAt = 0 // stored separately; skip a rewrite when only the sample time changed
	// Kept beside the body, which usage lists return: only the monitor reads them.
	seat, conversation := row.MonitorSeat, row.MonitorConversation
	row.MonitorSeat, row.MonitorConversation = "", ""
	body, err := json.Marshal(row)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_sessions(id,worker_id,observed_at,ended_at,body,monitor_seat,monitor_conversation) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET observed_at=excluded.observed_at,ended_at=excluded.ended_at,body=excluded.body,
		 monitor_seat=excluded.monitor_seat,monitor_conversation=excluded.monitor_conversation
		WHERE CASE WHEN usage_sessions.ended_at IS NOT NULL AND excluded.ended_at IS NULL THEN ?>=usage_sessions.ended_at
		  ELSE excluded.observed_at>=coalesce(usage_sessions.ended_at,usage_sessions.observed_at)
		   OR usage_sessions.ended_at IS NULL AND excluded.ended_at IS NULL AND json_extract(excluded.body,'$.monitor_binding')<>''
		   AND (json_extract(excluded.body,'$.monitor_binding') IS NOT json_extract(usage_sessions.body,'$.monitor_binding')
		    OR excluded.monitor_seat<>usage_sessions.monitor_seat OR excluded.monitor_conversation NOT IN ('',usage_sessions.monitor_conversation)
		    OR coalesce(json_extract(excluded.body,'$.account_id'),'') NOT IN ('',coalesce(json_extract(usage_sessions.body,'$.account_id'),''))) END AND (excluded.body<>usage_sessions.body OR usage_sessions.ended_at IS NOT excluded.ended_at
		  OR excluded.monitor_seat<>usage_sessions.monitor_seat OR excluded.monitor_conversation<>usage_sessions.monitor_conversation)
		 AND NOT (usage_sessions.ended_at IS NOT NULL AND excluded.ended_at IS NULL
		  AND coalesce(json_extract(excluded.body,'$.started_at')=json_extract(usage_sessions.body,'$.started_at'),0)=0)`, row.ID, workerID, at, row.StoppedAt, string(body), seat, conversation, snapshot)
	if err != nil {
		return err
	}
	if row.UsageCounters == (ops.UsageCounters{}) {
		return nil
	}
	counters, err := json.Marshal(row.UsageCounters)
	if err != nil {
		return err
	}
	const hourMS = int64(time.Hour / time.Millisecond)
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_hours(session_id,hour,observed_at,counters,account_id) VALUES(?,?,?,?,?)
		ON CONFLICT(session_id,hour) DO UPDATE SET observed_at=excluded.observed_at,counters=excluded.counters,account_id=excluded.account_id
		WHERE excluded.observed_at>=usage_hours.observed_at AND (excluded.counters<>usage_hours.counters OR excluded.account_id<>usage_hours.account_id)`, row.ID, at/hourMS, at, string(counters), row.AccountID)
	return err
}

// TrimUsage keeps closed-session detail for 90 days and hourly snapshots for
// 30 days. Each statement limits the rows selected, allowing ingestion to
// resume between periodic maintenance runs.
func (s *Store) TrimUsage(ctx context.Context, now time.Time) error {
	const batch = 256
	// A busy 50-session installation can finish 600 events per minute.
	// Give expiration enough throughput while releasing the writer lock
	// after each batch. Short backlogs finish in one maintenance tick.
	for range 16 {
		result, err := s.db.ExecContext(ctx, `DELETE FROM usage_events WHERE id IN (SELECT id FROM usage_events WHERE observed_at<? ORDER BY observed_at LIMIT ?)`, now.Add(-7*24*time.Hour).UnixMilli(), batch)
		if err != nil {
			return err
		}
		removed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if removed < batch {
			break
		}
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM usage_work WHERE slot<?`, now.UnixMilli()/quota.RecentSlot-2*quota.RecentSpan/quota.RecentSlot)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM usage_hours WHERE (session_id,hour) IN (SELECT session_id,hour FROM usage_hours WHERE hour<? ORDER BY hour LIMIT ?)`, now.Add(-30*24*time.Hour).UnixMilli()/3600000, batch)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM usage_sessions WHERE id IN (SELECT id FROM usage_sessions WHERE ended_at<? ORDER BY ended_at LIMIT ?)`, now.Add(-90*24*time.Hour).UnixMilli(), batch)
	return err
}

func (s *Store) UsageCursor(ctx context.Context, id string) (int64, error) {
	var cursor int64
	err := s.db.QueryRowContext(ctx, `SELECT event_cursor FROM usage_workers WHERE worker_id=?`, id).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return cursor, err
}

func (s *Store) UsageFailure(ctx context.Context, workerID, owner, status string) error {
	switch status {
	case "registration_required", "unavailable":
	default:
		return errors.New("invalid Worker usage status")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO usage_workers(worker_id,observed_at,status)
	 SELECT id,0,? FROM workers WHERE id=? AND owner_id=? AND approval='approved'
	 ON CONFLICT(worker_id) DO UPDATE SET status=excluded.status WHERE status<>excluded.status`, status, workerID, owner)
	return err
}
