package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

var ErrUsageNoNativeReader = errors.New("this account has no supported native background query")

// Readers decode this body as a plain account. The Hub separately retains the
// login label and the profile observation that can unlock a legacy Ultra retry.
type storedUsageAccount struct {
	ops.UsageAccount
	Trends           []quota.Trend        `json:"quota_trends,omitempty"`
	Recent           []quota.RecentWindow `json:"quota_recent,omitempty"`
	Native           *nativeAnswer        `json:"native_answer,omitempty"`
	Arrivals         []arrival            `json:"arrivals,omitempty"`
	LoginLabel       string               `json:"login_label,omitempty"`
	UltraRetryAt     int64                `json:"ultra_retry_at,omitempty"`
	UltraInventoryAt int64                `json:"ultra_inventory_at,omitempty"`
}

// nativeAnswer is what the provider itself said last about each window. The
// windows of the account can come from a session instead, and an answer
// without a date must be recognised as a repetition of the one before it,
// whatever sessions reported in between.
type nativeAnswer struct {
	Plan    string            `json:"plan,omitempty"`
	Windows []ops.UsageWindow `json:"windows"`
}

// arrival is when a measurement arrived first whose own date (source) was
// still to come: its Worker has a clock ahead of the Hub. Every report of that
// Worker repeats the measurement, but it was made only once.
type arrival struct {
	Source int64 `json:"source"`
	At     int64 `json:"at"`
}

// arrivedBy is [ops.UsageAccount.ArrivedBy] for an account of which some
// measurements arrived before. It returns the arrivals to keep: every one this
// report still carries, and the latest of the others.
func arrivedBy(a ops.UsageAccount, before []arrival, now time.Time) (ops.UsageAccount, []arrival) {
	const kept = 16
	out, arrivals := a.ArrivedBy(now), slices.Clone(before)
	var carried []arrival
	out.Windows = slices.Clone(out.Windows)
	for i, w := range a.Windows {
		if w.MeasuredAt <= 0 || w.MeasuredAt > a.ObservedAt {
			continue
		}
		known := slices.IndexFunc(arrivals, func(b arrival) bool { return b.Source == w.MeasuredAt })
		if known < 0 && w.MeasuredAt > now.UnixMilli() {
			known, arrivals = len(arrivals), append(arrivals, arrival{w.MeasuredAt, now.UnixMilli()})
		}
		if known >= 0 {
			out.Windows[i].MeasuredAt = arrivals[known].At
			if !slices.Contains(carried, arrivals[known]) {
				carried = append(carried, arrivals[known])
			}
		}
	}
	arrivals = slices.DeleteFunc(arrivals, func(b arrival) bool { return slices.Contains(carried, b) })
	return out, append(arrivals[max(0, len(arrivals)-kept):], carried...)
}

// A positive UltraRetryAt dates an explicit native profile. UltraInventoryAt
// ties it to the scan which reported that profile. A newer scan can omit it.
// Once the Hub grants a native lease, later failures keep their full backoff.
const ultraRetryConsumed int64 = -1

func saveUsageAccount(ctx context.Context, tx *sql.Tx, workerID string, a ops.UsageAccount, now time.Time, boundSource bool) error {
	a.Provider = ops.UsageProvider(a.Provider)
	a.Windows = ops.SubscriptionWindows(a)
	nativeRead := a.AuthMode == "subscription" && !a.CustomEndpoint && a.EndpointOrigin == "" &&
		(a.Provider == "OpenAI" && (a.Source == "codex-account" || a.Source == "codex-app-server") ||
			a.Provider == "Anthropic" && (a.Source == "claude-account" || a.Source == "claude-usage"))
	claudeProfile := a.Provider == "Anthropic" && (a.Source == "claude-account" || a.Source == "native-account") && a.SourceSessionID == ""
	verifiedClaude := claudeProfile && nativeRead && a.NativeLabel != ""
	verifiedUltra := verifiedClaude && a.Plan == "ultra"
	nativeIdentity := a.AuthMode == "subscription" && (nativeRead || a.Provider == "Anthropic" && a.Source == "native-account")
	if !nativeIdentity {
		a.NativeLabel = ""
	}
	if a.SourceSessionID != "" {
		a.SourceSessionID = ops.UsageID("hub-session", workerID, a.SourceSessionID)
	}
	if a.AuthMode == "subscription" && a.Source != "claude-statusline" && (a.Source != "claude-usage" || !nativeRead) && a.Source != "gemini-quota" && a.Source != "codex-app-server" {
		a.Source = "native-account"
		a.Windows = nil
	}
	discovery := a.Source == "native-account"
	measurement := a
	var preferredWorker, preferredSession string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(preferred_worker,''),preferred_session FROM usage_collectors WHERE account_id=?`, a.ID).Scan(&preferredWorker, &preferredSession)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if a.Source != "native-account" && (preferredWorker != "" && preferredWorker != workerID || preferredSession != "" && preferredSession != a.SourceSessionID) {
		// Retain account discovery on this Worker while the designated
		// source supplies the authoritative quota windows.
		a.Source = "native-account"
		a.Windows = nil
	}
	// The login identity comes from native discovery and is stored apart
	// from the quota observations: a quota sample of the same account carries
	// only a generic label, however many samples follow, and must not replace it.
	var stored string
	var inventoryAt int64
	err = tx.QueryRowContext(ctx, `SELECT coalesce(a.body,''),coalesce(w.inventory_at,0) FROM usage_workers w
		LEFT JOIN usage_accounts a ON a.worker_id=w.worker_id AND a.account_id=? WHERE w.worker_id=?`, a.ID, workerID).Scan(&stored, &inventoryAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var old storedUsageAccount
	login := ""
	if stored != "" && json.Unmarshal([]byte(stored), &old) == nil {
		login = old.LoginLabel
		if login == "" && old.Source == "native-account" {
			login = old.Label
		}
	}
	a, arrivals := arrivedBy(a, old.Arrivals, now)
	ultraRetryAt, ultraInventoryAt := old.UltraRetryAt, old.UltraInventoryAt
	if claudeProfile && ultraRetryAt != ultraRetryConsumed {
		ultraRetryAt, ultraInventoryAt = 0, 0
		if verifiedUltra {
			ultraRetryAt, ultraInventoryAt = a.ObservedAt, inventoryAt
		}
	}
	if a.NativeLabel == "" {
		a.NativeLabel = old.NativeLabel
	}
	if discovery && a.Label != "" && (nativeIdentity || old.NativeLabel == "") {
		login = a.Label
	} else if login != "" {
		a.Label = login
	}
	// A discovery can refresh the display identity without replacing the
	// quota observation selected for this account.
	if discovery && stored != "" && old.Source != "native-account" &&
		(login != old.LoginLabel || a.NativeLabel != old.NativeLabel) {
		if _, err := tx.ExecContext(ctx, `UPDATE usage_accounts SET body=json_set(body,'$.label',?,'$.login_label',?,'$.native_label',?) WHERE worker_id=? AND account_id=?`,
			a.Label, login, a.NativeLabel, workerID, a.ID); err != nil {
			return err
		}
	}
	// Date each returned window before combining it with older ones.
	// An unrelated or repeated reading cannot restore a carried limit.
	incoming, prior, native := a, old.UsageAccount, old.Native
	if native == nil && len(old.Windows) > 0 && a.Provider == "Anthropic" && a.AuthMode == "subscription" {
		// Stored by an earlier Hub, which kept no answer apart. This report,
		// whoever made it, can replace the last trace of that answer.
		if native, err = earlierNativeAnswer(ctx, tx, workerID, old.UsageAccount); err != nil {
			return err
		}
	}
	if a.Source == "claude-usage" && native != nil {
		prior.Source, prior.Plan, prior.Windows = a.Source, native.Plan, native.Windows
	}
	ops.DateClaudeWindows(&a, &prior, boundSource)
	if a.Source == "claude-usage" {
		measurement = a
		answer := nativeAnswer{Plan: a.Plan, Windows: a.Windows}
		if native != nil && native.Plan == a.Plan {
			answer.Windows = ops.LatestUsageWindows(now, native.Windows, a.Windows)
		}
		native = &answer
	}
	// The limits merge per window with the stored reading of this Worker,
	// by the time each was measured, instead of the latest write replacing
	// it: sessions re-send old readings.
	merged := false
	if stored != "" && ops.MergeableUsageAccounts(old.UsageAccount, a) {
		a.Windows = ops.MergeUsageWindows(now, a.Windows, old.DatedWindows())
		a.ObservedAt = max(a.ObservedAt, old.ObservedAt)
		merged = true
	}
	// Keep bounded checkpoints and a smoothed rate for each cycle under the
	// same ownership, source selection and retention as the account itself.
	trends := quota.Record(old.UsageAccount, old.Trends, incoming, a, now.UnixMilli())
	b, err := json.Marshal(storedUsageAccount{UsageAccount: a, LoginLabel: login, Trends: trends, Recent: quota.RecordRecent(old.Recent, incoming, a, now.UnixMilli()), Native: native, Arrivals: arrivals, UltraRetryAt: ultraRetryAt, UltraInventoryAt: ultraInventoryAt})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_accounts(worker_id,account_id,observed_at,body,can_poll) VALUES(?,?,?,?,?)
	 ON CONFLICT(worker_id,account_id) DO UPDATE SET observed_at=excluded.observed_at,body=excluded.body,can_poll=max(usage_accounts.can_poll,excluded.can_poll)
	 WHERE (excluded.observed_at>usage_accounts.observed_at OR ? OR
	    (json_extract(usage_accounts.body,'$.source')='native-account' AND json_extract(excluded.body,'$.source')<>'native-account')) AND
	  (json_extract(excluded.body,'$.source')<>'native-account' OR json_extract(usage_accounts.body,'$.source')='native-account')`, workerID, a.ID, a.ObservedAt, string(b), nativeRead, merged)
	if err == nil && nativeRead {
		_, err = tx.ExecContext(ctx, `UPDATE usage_accounts SET can_poll=1 WHERE worker_id=? AND account_id=? AND can_poll=0`, workerID, a.ID)
	}
	if err == nil && (ultraRetryAt != old.UltraRetryAt || ultraInventoryAt != old.UltraInventoryAt) {
		// Discovery may share a timestamp with an older Hub's stored profile
		// or be kept behind a real window. Only update the private evidence.
		_, err = tx.ExecContext(ctx, `UPDATE usage_accounts SET body=json_set(body,'$.ultra_retry_at',?1,'$.ultra_inventory_at',?2)
			WHERE worker_id=?3 AND account_id=?4 AND (coalesce(json_extract(body,'$.ultra_retry_at'),0)<>?1 OR coalesce(json_extract(body,'$.ultra_inventory_at'),0)<>?2)`,
			ultraRetryAt, ultraInventoryAt, workerID, a.ID)
	}
	if err != nil || a.AuthMode != "subscription" {
		return err
	}
	// Older Hubs applied the same exponential delay to an empty Claude
	// response as to a provider rejection. Only a newer, live observation
	// of that exact reader can recover the old local failure. A provider
	// cooldown, an active lease or a passive selection remains untouched.
	if verifiedClaude && a.ObservedAt >= now.Add(-ops.UsageMeterMaxAge).UnixMilli() && a.ObservedAt <= now.UnixMilli() {
		_, err = tx.ExecContext(ctx, `UPDATE usage_collectors SET next_due=last_probe+300000
			WHERE account_id=?1 AND active_worker=?2 AND status='unavailable' AND last_probe>0 AND last_probe<?3
			AND next_due>=last_probe+600000 AND lease_id='' AND preferred_session=''
			AND (preferred_worker IS NULL OR preferred_worker=?2)
			AND EXISTS (SELECT 1 FROM usage_sessions WHERE worker_id=?2 AND ended_at IS NULL
				AND json_extract(body,'$.account_id')=?1 AND json_extract(body,'$.harness')='claude'
				AND json_extract(body,'$.auth_mode')='subscription' AND json_extract(body,'$.provider')='Anthropic'
				AND coalesce(json_extract(body,'$.custom_endpoint'),0)=0)`, a.ID, workerID, a.ObservedAt)
		if err != nil {
			return err
		}
	}
	if err := saveMonitorReading(ctx, tx, workerID, measurement, boundSource); err != nil {
		return err
	}
	status := "passive"
	if nativeRead {
		status = "waiting"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_collectors(account_id,status) VALUES(?,?) ON CONFLICT DO NOTHING`, a.ID, status)
	if err == nil && a.SourceSessionID != "" && a.Source != "native-account" {
		_, err = tx.ExecContext(ctx, `UPDATE usage_collectors SET active_worker=?,last_success=?,hide_previous_schedule=0,status='passive' WHERE account_id=? AND lease_id='' AND (last_success IS NULL OR last_success<?)`, workerID, a.ObservedAt, a.ID, a.ObservedAt)
	}
	return err
}

type UsageLease struct{ ID, AccountID, WorkerID, OwnerID, Provider string }

// ClaimUsagePoll puts a short cross-Worker lease on a due native query. Two
// Workers seeing the same login cannot both claim it. A crash consumes the
// five-minute interval even if the provider received a request before failure.
func (s *Store) ClaimUsagePoll(ctx context.Context, workerID, owner string, now time.Time) (UsageLease, error) {
	return s.ClaimUsagePollFor(ctx, workerID, owner, now, false)
}

// After a successful automatic check, let that reader take the next
// lease first. Several Workers can report the same subscription, but each
// reader has its own history. This allows three ordinary five-second loops
// before failover. Refresh enters the waiting state and bypasses this hold.
const automaticReaderGrace = 15 * time.Second

// ClaimUsagePollFor only admits a Claude account on a compatible connection.
// Its fallback paths never ask an older Worker to probe an unknown profile.
func (s *Store) ClaimUsagePollFor(ctx context.Context, workerID, owner string, now time.Time, claude bool) (lease UsageLease, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		// A session chosen as the only source that has ended, that shows only
		// its shell, or that has signed in to another account, reports
		// nothing any more. After a while the account returns to its native
		// readers, unless it names the account again: a report that leaves the
		// account out proves neither. The Worker was part of that choice and may have no login
		// or session left to read it with, so it does not stay chosen on its
		// own.
		if _, err := tx.ExecContext(ctx, `UPDATE usage_collectors AS c SET source_lost_at=CASE source_lost_at WHEN 0 THEN ?1 ELSE 0 END
			WHERE preferred_session<>'' AND EXISTS(SELECT 1 FROM usage_sessions s WHERE s.id=c.preferred_session
				AND CASE source_lost_at WHEN 0 THEN s.ended_at IS NOT NULL OR coalesce(json_extract(s.body,'$.harness'),'')=''
				  OR coalesce(json_extract(s.body,'$.account_id'),'') NOT IN ('',c.account_id)
				 ELSE s.ended_at IS NULL AND coalesce(json_extract(s.body,'$.account_id'),'')=c.account_id END)`, now.UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_collectors AS c SET preferred_session='',preferred_worker=NULL,status='waiting',source_lost_at=0
			WHERE preferred_session<>'' AND lease_id=''
			AND EXISTS(SELECT 1 FROM usage_accounts a WHERE a.worker_id=?1 AND a.account_id=c.account_id AND a.can_poll=1)
			AND (source_lost_at BETWEEN 1 AND ?2 OR NOT EXISTS(SELECT 1 FROM usage_sessions s WHERE s.id=c.preferred_session
				AND (s.ended_at>?2 OR s.ended_at IS NULL)))`,
			workerID, now.Add(-ops.UsageMeterMaxAge).UnixMilli()); err != nil {
			return err
		}
		var account, provider string
		// The early retry applies only to the same Worker's rejected profile.
		// Keep the shared deadline intact for every other source.
		err := tx.QueryRowContext(ctx, `SELECT c.account_id,json_extract(a.body,'$.provider') FROM usage_collectors c
		 JOIN usage_accounts a ON a.account_id=c.account_id AND a.worker_id=?1 JOIN workers w ON w.id=a.worker_id
		 WHERE w.owner_id=?2 AND w.approval='approved' AND a.can_poll=1 AND c.preferred_session=''
		   AND (c.preferred_worker IS NULL OR c.preferred_worker=w.id) AND c.lease_until<=?3
		   AND (c.status<>'ready' OR c.preferred_worker IS NOT NULL OR c.active_worker IS NULL
		       OR c.active_worker=w.id OR c.next_due<=?7)
		   AND (c.next_due<=?3 OR (c.status='account_changed' AND c.active_worker=w.id AND c.lease_id=''
		       AND json_extract(a.body,'$.provider')='Anthropic' AND c.last_probe>0 AND c.last_probe<=?5
		       AND json_extract(a.body,'$.ultra_retry_at')>c.last_probe
		       AND coalesce(json_extract(a.body,'$.ultra_inventory_at'),0)=coalesce((SELECT inventory_at FROM usage_workers WHERE worker_id=w.id),0)
		       AND json_extract(a.body,'$.ultra_retry_at') BETWEEN ?6 AND ?3))
		   AND (json_extract(a.body,'$.provider')='OpenAI' OR (?4 AND json_extract(a.body,'$.provider')='Anthropic'
		       AND EXISTS (SELECT 1 FROM usage_sessions active WHERE active.worker_id=w.id AND active.ended_at IS NULL
		         AND json_extract(active.body,'$.harness')='claude' AND json_extract(active.body,'$.auth_mode')='subscription'
		         AND json_extract(active.body,'$.account_id')=a.account_id
		         AND (c.next_due<=?3 OR (json_extract(active.body,'$.provider')='Anthropic' AND coalesce(json_extract(active.body,'$.custom_endpoint'),0)=0)))))
		   AND json_extract(a.body,'$.auth_mode')='subscription'
		   ORDER BY c.requested DESC,c.next_due,c.account_id LIMIT 1`, workerID, owner, now.UnixMilli(), claude,
			now.Add(-5*time.Minute).UnixMilli(), now.Add(-ops.UsageMeterMaxAge).UnixMilli(),
			now.Add(-automaticReaderGrace).UnixMilli()).Scan(&account, &provider)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if provider == "Anthropic" {
			if _, err := tx.ExecContext(ctx, `UPDATE usage_accounts SET body=json_set(body,'$.ultra_retry_at',?,'$.ultra_inventory_at',0)
				WHERE worker_id=? AND account_id=? AND json_extract(body,'$.ultra_retry_at')>0`, ultraRetryConsumed, workerID, account); err != nil {
				return err
			}
		}
		lease = UsageLease{ID: NewID(), AccountID: account, WorkerID: workerID, OwnerID: owner, Provider: provider}
		_, err = tx.ExecContext(ctx, `UPDATE usage_collectors SET active_worker=?,lease_id=?,lease_until=?,next_due=?,last_probe=?,requested=0,hide_previous_schedule=0,status='querying' WHERE account_id=?`, workerID, lease.ID, now.Add(time.Minute).UnixMilli(), now.Add(5*time.Minute).UnixMilli(), now.UnixMilli(), account)
		return err
	})
	return lease, err
}

// CompleteUsagePoll never revives a replaced lease or writes a report from
// an enrollment that changed owner. Retry-After is a lower bound. The Worker's
// clock may be ahead of the Hub as far as in any other report.
func (s *Store) CompleteUsagePoll(ctx context.Context, lease UsageLease, a *ops.UsageAccount, status string, retryAfter time.Duration, now time.Time) error {
	if a != nil {
		r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: max(now.UnixMilli(), a.ObservedAt), Accounts: []ops.UsageAccount{*a}}
		if err := r.Check(now); err != nil {
			return err
		}
		a = new(a.ArrivedBy(now))
		if a.ID != lease.AccountID || a.Provider != lease.Provider {
			return ErrNotFound
		}
		if lease.Provider == "Anthropic" && !validClaudeQuota(*a, now) {
			a, status = nil, "unavailable"
		}
	}
	switch status {
	case "ready", "unavailable", "rate_limited", "account_changed", "unsupported":
	default:
		return errors.New("invalid collector status")
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var failures int
		var probeAt, leaseUntil int64
		var reader bool
		err := tx.QueryRowContext(ctx, `SELECT failures,last_probe,lease_until,
			EXISTS(SELECT 1 FROM usage_accounts a WHERE a.worker_id=w.id AND a.account_id=c.account_id AND a.can_poll=1)
			FROM usage_collectors c JOIN workers w ON w.id=c.active_worker
			WHERE c.account_id=? AND lease_id=? AND lease_until>? AND w.id=? AND w.owner_id=? AND w.approval='approved'`,
			lease.AccountID, lease.ID, now.UnixMilli(), lease.WorkerID, lease.OwnerID).Scan(&failures, &probeAt, &leaseUntil, &reader)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if a != nil && !reader {
			// A newer inventory found this login gone from the Worker.
			a, status = nil, "unavailable"
		}
		// The receipt dates only what the provider returned in this check.
		// Account saving may carry an omitted window or retain an old date.
		nativeWindows, err := nativeWindowsFromPoll(ctx, tx, lease, a, status, probeAt, leaseUntil, now.UnixMilli())
		if err != nil {
			return err
		}
		if status == "account_changed" {
			if _, err := tx.ExecContext(ctx, `UPDATE usage_accounts SET can_poll=0 WHERE worker_id=? AND account_id=?`, lease.WorkerID, lease.AccountID); err != nil {
				return err
			}
		}
		var success any
		delay := 5 * time.Minute
		if a != nil {
			if err = saveUsageAccount(ctx, tx, lease.WorkerID, *a, now, false); err != nil {
				return err
			}
			if status == "ready" {
				if lease.Provider == "Anthropic" {
					// Only the saved, possibly de-duplicated provider time is
					// visible to the monitor. Never restamp a cached measurement.
					var observed int64
					var body string
					if err := tx.QueryRowContext(ctx, `SELECT observed_at,body FROM usage_accounts
						WHERE worker_id=? AND account_id=?`, lease.WorkerID, lease.AccountID).Scan(&observed, &body); err != nil {
						return err
					}
					if len(nativeWindows) > 0 {
						nativeWindows, err = acceptedUsageNativeWindows(body, nativeWindows)
						if err != nil {
							return err
						}
					}
					v := *a
					v.ObservedAt = observed
					a = &v
				}
				if err := recordNativeMonitorEvidence(ctx, tx, lease, *a, now); err != nil {
					return err
				}
			}
			success = a.ObservedAt
			failures = 0
		} else {
			// A temporary absence of measurements says nothing about the
			// subscription. Keep the ordinary native cadence for that case.
			// Never classify an explicit provider delay as locally recoverable.
			if lease.Provider == "Anthropic" && status == "unavailable" && retryAfter == 0 {
				failures = 0
			} else {
				if lease.Provider == "Anthropic" && retryAfter > 0 && (status == "unavailable" || status == "account_changed") {
					status = "rate_limited"
				}
				failures = min(8, failures+1)
				delay = min(6*time.Hour, delay*time.Duration(1<<failures))
			}
		}
		if lease.Provider == "Anthropic" && lease.ID != "" {
			if err := writeUsageNativeCheck(ctx, tx, lease, a, probeAt, nativeWindows); err != nil {
				return err
			}
		}
		delay = max(retryAfter, delay) + time.Duration(rand.IntN(15000))*time.Millisecond
		_, err = tx.ExecContext(ctx, `UPDATE usage_collectors SET lease_id='',lease_until=0,next_due=?1,status=?2,failures=?3,
			last_success=coalesce(?4,last_success),answered_at=CASE WHEN ?4 IS NULL THEN answered_at ELSE ?5 END,
			answered_by=CASE WHEN ?4 IS NULL THEN answered_by ELSE ?7 END WHERE account_id=?6`,
			now.Add(delay).UnixMilli(), status, failures, success, now.UnixMilli(), lease.AccountID, lease.WorkerID)
		return err
	})
}

func (s *Store) SetUsageCollector(ctx context.Context, workers []ops.WorkerInfo, a ops.UsageCollectorSetArgs) (ops.UsageCollector, error) {
	if err := a.Validate(); err != nil {
		return ops.UsageCollector{}, err
	}
	visible, err := usageVisibleJSON(workers)
	if err != nil {
		return ops.UsageCollector{}, err
	}
	var result ops.UsageCollector
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if a.KeepSource {
			// Read-modify-write: the saved source, not the one a page showed.
			var w string
			err := tx.QueryRowContext(ctx, `SELECT coalesce(preferred_worker,''),preferred_session FROM usage_collectors WHERE account_id=?`, a.AccountID).Scan(&w, &a.SessionID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			a.WorkerID = w
			if a.SessionID != "" {
				a.Start = false
			}
		}
		result = ops.UsageCollector{PreferredWorker: a.WorkerID, PreferredSession: a.SessionID}
		// Every source of a shared credential must be in this caller's
		// authorized Worker set to alter its domain-wide polling schedule.
		var allowed bool
		err := tx.QueryRowContext(ctx, usageVisible+`SELECT EXISTS(SELECT 1 FROM usage_accounts a JOIN visible v ON v.id=a.worker_id WHERE a.account_id=? AND (?='' OR a.worker_id=?))
		  AND NOT EXISTS(SELECT 1 FROM usage_accounts a WHERE a.account_id=? AND a.worker_id NOT IN (SELECT id FROM visible))
		  AND (?='' OR EXISTS(SELECT 1 FROM usage_sessions s WHERE s.worker_id=? AND s.id=? AND s.ended_at IS NULL AND json_extract(s.body,'$.account_id')=?))`, visible, "", "", a.AccountID, a.WorkerID, a.WorkerID, a.AccountID, a.SessionID, a.WorkerID, a.SessionID, a.AccountID).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrNotFound
		}
		var capable bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_accounts WHERE account_id=? AND can_poll=1 AND (?='' OR worker_id=?))`, a.AccountID, a.WorkerID, a.WorkerID).Scan(&capable); err != nil {
			return err
		}
		if a.KeepSource && !capable {
			a.Start = false
		}
		if a.Start && !capable {
			return ErrUsageNoNativeReader
		}
		r, err := tx.ExecContext(ctx, `WITH target(w,s,start,native,now) AS (VALUES(?,?,?,?,?))
		 UPDATE usage_collectors SET
		 preferred_worker=nullif(target.w,''),preferred_session=target.s,source_lost_at=0,
		 lease_id=CASE WHEN coalesce(preferred_worker,'')=target.w AND preferred_session=target.s THEN lease_id ELSE '' END,
		 lease_until=CASE WHEN coalesce(preferred_worker,'')=target.w AND preferred_session=target.s THEN lease_until ELSE 0 END,
		 requested=max(requested,target.start),
		 next_due=CASE WHEN target.start AND failures=0 AND lease_id='' THEN min(next_due,last_probe+300000) ELSE next_due END,
		 status=CASE WHEN target.s<>'' OR NOT target.native THEN 'passive'
		   WHEN coalesce(preferred_worker,'')=target.w AND preferred_session=target.s AND (lease_id<>'' OR (failures>0 AND next_due>target.now)) THEN status
		   ELSE 'waiting' END
		 FROM target WHERE account_id=?`, a.WorkerID, a.SessionID, a.Start, capable, time.Now().UnixMilli(), a.AccountID)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		result.CanStart = capable
		result.Mode = "passive_events"
		if capable && a.SessionID == "" {
			result.Mode = "native_background"
		}
		err = tx.QueryRowContext(ctx, `SELECT coalesce(active_worker,''),status,CASE WHEN hide_previous_schedule=0 THEN nullif(next_due,0) END,last_success,CASE WHEN hide_previous_schedule=0 THEN nullif(last_probe,0) END FROM usage_collectors WHERE account_id=?`, a.AccountID).Scan(&result.ActiveWorker, &result.Status, &result.NextDue, &result.LastSuccess, &result.LastProbe)
		return err
	})
	return result, err
}
