package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// usageVisible narrows a previously authorized list again at read time.
// Matching both ID and owner fences Worker reassignments between authorization
// and query execution. A Worker filter narrows what is listed (visible), not
// what the caller may know about a listed account (authorized).
const usageVisible = `WITH authorized AS (
 SELECT w.id,w.name,coalesce(json_extract(a.value,'$.online'),0) online FROM json_each(?) a JOIN workers w
 ON w.id=json_extract(a.value,'$.id') AND w.owner_id=json_extract(a.value,'$.owner_id')
 WHERE w.approval='approved'
), visible AS (SELECT * FROM authorized WHERE ?='' OR id=?) `

// usageAccountKnown is the SQL condition that any Worker the caller may see
// reports the subscription or API account a session row s names. A Worker can
// name the account of a session without reporting the account itself.
const usageAccountKnown = `EXISTS(SELECT 1 FROM authorized known JOIN usage_accounts own ON own.worker_id=known.id
 WHERE own.account_id=json_extract(s.body,'$.account_id')
  AND json_extract(own.body,'$.auth_mode')=json_extract(s.body,'$.auth_mode')
  AND json_extract(own.body,'$.provider')=json_extract(s.body,'$.provider'))`

type usageVisibleWorker struct {
	ID      string `json:"id"`
	OwnerID string `json:"owner_id"`
	Online  bool   `json:"online,omitempty"`
}

func usageVisibleJSON(workers []ops.WorkerInfo) (string, error) {
	list := make([]usageVisibleWorker, 0, len(workers))
	for _, w := range workers {
		if !w.Pending {
			list = append(list, usageVisibleWorker{w.ID, w.OwnerID, w.Online})
		}
	}
	b, err := json.Marshal(list)
	return string(b), err
}

const usageWorkerProfilesLimit = 8

// The correlated Worker-row projection keeps only the requested page's own
// live subscription rows. The account ID groups rows inside SQL and never
// enters the profile summary. The second parameter is the viewer.
var usageWorkerProfiles = `CASE WHEN ? AND v.online AND u.status='ready' THEN (
	SELECT json_group_array(json_object('harness',harness,'native_label',native_label,'account_alias',CASE WHEN known THEN ` +
	usageAccountName("profile.account_id", "?") + ` ELSE '' END,'sessions',sessions,'total',total))
	FROM (
		SELECT json_extract(s.body,'$.harness') harness,
		       coalesce(json_extract(s.body,'$.account_id'),'') account_id,
		       coalesce(max(json_extract(a.body,'$.native_label')),'') native_label,
		       max(` + usageAccountKnown + `) known,
		       count(*) sessions, count(*) OVER () total
		FROM usage_sessions s LEFT JOIN usage_accounts a
		  ON a.worker_id=s.worker_id AND a.account_id=json_extract(s.body,'$.account_id')
		 AND json_extract(a.body,'$.auth_mode')='subscription'
		 AND json_extract(a.body,'$.provider')=json_extract(s.body,'$.provider')
		WHERE s.worker_id=v.id AND s.ended_at IS NULL
		  AND json_extract(s.body,'$.auth_mode')='subscription'
		  AND json_extract(s.body,'$.harness') IN ('claude','codex')
		  AND coalesce(json_extract(s.body,'$.custom_endpoint'),0)=0
		GROUP BY 1,2
		ORDER BY sessions DESC,harness,native_label,account_id
		LIMIT ?
	) profile
) ELSE '[]' END`

const usageRankedAccounts = `, ranked AS (
			   SELECT a.*,row_number() OVER (PARTITION BY a.account_id ORDER BY
			    (a.worker_id=settings.preferred_worker AND (settings.preferred_session='' OR json_extract(a.body,'$.source_session_id')=settings.preferred_session)) DESC,
			    (json_extract(a.body,'$.source')<>'native-account') DESC,a.observed_at DESC,a.worker_id) rn
		   FROM visible v JOIN usage_accounts a ON a.worker_id=v.id LEFT JOIN usage_collectors settings ON settings.account_id=a.account_id
		 )`

// A provider bucket selects direct account membership. A session bucket
// projects only visible sessions onto the corresponding account IDs.
const usageAccountBucketFilter = `(?='' OR coalesce(m.bucket_id,'unassigned')=?
 OR EXISTS(SELECT 1 FROM usage_sessions linked JOIN visible sw ON sw.id=linked.worker_id
 JOIN usage_members sm ON sm.member_id=linked.id AND sm.kind='session' AND sm.owner_id=?
 WHERE json_extract(linked.body,'$.account_id')=a.account_id AND sm.bucket_id=?))`

// Position zero is automatic. Sort these accounts after the numbered positions
// (1 through 1,000,000) and use account identity to break ties throughout paging.
const usageAccountOrderKey = `printf('%07d:%s',coalesce(nullif(pref.position,0),1000001),a.account_id)`

// accountExpr is always a static column expression selected by this package.
func usageSessionBucketFilter(accountExpr string) string {
	return `(?='' OR coalesce(m.bucket_id,'unassigned')=? OR EXISTS(SELECT 1 FROM usage_members pm
	 WHERE pm.owner_id=? AND pm.kind='provider' AND pm.member_id=` + accountExpr + ` AND pm.bucket_id=?))`
}

// ReadUsage returns at most limit items. An account visible on multiple
// Workers is chosen only among authorized observations, preferring quota
// reports over discovery and the newest among comparable observations.
// bucketOwner is empty when private organization is outside the caller's rights.
func (s *Store) ReadUsage(ctx context.Context, workers []ops.WorkerInfo, bucketOwner string, args ops.UsageListArgs, now time.Time) (ops.UsageListResult, error) {
	return s.readUsageSnapshot(ctx, workers, bucketOwner, args, now, nil)
}

// ReadUsageWithMetricKeys decorates authorized account rows with the caller's
// opaque metrics keys. Decoration is included in the existing page byte budget.
func (s *Store) ReadUsageWithMetricKeys(ctx context.Context, workers []ops.WorkerInfo, bucketOwner string, args ops.UsageListArgs, now time.Time, addKeys func(*ops.UsageAccountRow)) (ops.UsageListResult, error) {
	return s.readUsageSnapshot(ctx, workers, bucketOwner, args, now, addKeys)
}

func (s *Store) readUsageSnapshot(ctx context.Context, workers []ops.WorkerInfo, bucketOwner string, args ops.UsageListArgs, now time.Time, addMetricKeys func(*ops.UsageAccountRow)) (ops.UsageListResult, error) {
	if args.Section != "sessions" && args.Section != "accounts" && args.Section != "overview" {
		return s.readUsage(ctx, s.db, workers, bucketOwner, args, now, false, nil)
	}
	// Compound reads must agree on visibility and bucket membership across
	// the session order, account measurements, totals and summary.
	var out ops.UsageListResult
	err := s.Tx(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.readUsage(ctx, tx, workers, bucketOwner, args, now, false, addMetricKeys)
		return err
	})
	return out, err
}

// ReadUsageWorkerProfiles enables the profile projection only for the
// authorized browser's Worker list. This choice is outside the wire arguments.
func (s *Store) ReadUsageWorkerProfiles(ctx context.Context, workers []ops.WorkerInfo, owner string, args ops.UsageListArgs, now time.Time) (ops.UsageListResult, error) {
	if owner == "" || args.Section != "workers" {
		return s.ReadUsage(ctx, workers, owner, args, now)
	}
	return s.readUsage(ctx, s.db, workers, owner, args, now, true, nil)
}

func (s *Store) readUsage(ctx context.Context, db usageQuerier, workers []ops.WorkerInfo, bucketOwner string, args ops.UsageListArgs, now time.Time, includeProfiles bool, addMetricKeys func(*ops.UsageAccountRow)) (ops.UsageListResult, error) {
	out := ops.UsageListResult{Version: ops.UsageVersion, AsOf: now.UnixMilli()}
	if err := args.Validate(); err != nil {
		return out, err
	}
	visible, err := usageVisibleJSON(workers)
	if err != nil {
		return out, err
	}
	limit := args.Limit
	if limit == 0 {
		limit = 100
	}
	bind := []any{visible, args.WorkerID, args.WorkerID}
	var q string
	var sessionCursor map[string]string
	var accountPage []usageAccountEvidence
	switch args.Section {
	case "overview":
		rows, err := db.QueryContext(ctx, usageVisible+usageRankedAccounts+`SELECT a.body FROM ranked a
		 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='provider' AND m.member_id=a.account_id
		 WHERE rn=1 AND json_extract(a.body,'$.auth_mode')='subscription' AND `+usageAccountBucketFilter, append(bind, bucketOwner, args.BucketID, args.BucketID, bucketOwner, args.BucketID)...)
		if err != nil {
			return out, err
		}
		defer func() { _ = rows.Close() }()
		var all []ops.UsageAccountRow
		for rows.Next() {
			var body string
			var a ops.UsageAccountRow
			if err := rows.Scan(&body); err != nil {
				return out, err
			}
			if err := json.Unmarshal([]byte(body), &a.UsageAccount); err != nil {
				return out, err
			}
			a.Windows = ops.SubscriptionWindows(a.UsageAccount)
			all = append(all, a)
		}
		if err := rows.Err(); err != nil {
			return out, err
		}
		_ = rows.Close()
		if err := mergeWorkerLimits(ctx, db, usageVisible, bind, all, now, ops.MergeUsageWindows); err != nil {
			return out, err
		}
		checks, err := readUsageNativeChecks(ctx, db, usageVisible, bind, all, out.AsOf)
		if err != nil {
			return out, err
		}
		attachUsageOverviewNativeChecks(all, checks, out.AsOf)
		summary := ops.SummarizeUsage(all, now)
		summary.Budget = quota.Summary(all, now.UnixMilli())
		summary.Tokens, err = usageTokenSummary(ctx, db, visible, bucketOwner, args)
		if err != nil {
			return out, err
		}
		out.Overview = &summary
		return out, nil
	case "sessions":
		var ids string
		ids, sessionCursor, err = usageSessionOrder(ctx, db, visible, bind, bucketOwner, args, limit)
		if err != nil {
			return out, err
		}
		q = usageVisible + `SELECT s.id,s.worker_id,s.body,s.observed_at,s.ended_at,max(s.observed_at,uw.complete_at),coalesce(m.bucket_id,''),
		  coalesce(json_extract(native.body,'$.native_label'),''),
		  CASE WHEN ` + usageAccountKnown + ` THEN ` + usageAccountName(`json_extract(s.body,'$.account_id')`, "?") + ` ELSE '' END
		 FROM json_each(?) k JOIN usage_sessions s ON s.id=k.value JOIN visible v ON s.worker_id=v.id JOIN usage_workers uw ON uw.worker_id=s.worker_id
		 LEFT JOIN usage_accounts native ON native.worker_id=s.worker_id AND native.account_id=json_extract(s.body,'$.account_id')
		  AND json_extract(s.body,'$.auth_mode')='subscription' AND json_extract(native.body,'$.auth_mode')='subscription'
		  AND json_extract(native.body,'$.provider')=json_extract(s.body,'$.provider')
		 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='session' AND m.member_id=s.id
		 ORDER BY k.key`
		bind = append(bind, bucketOwner, ids, bucketOwner)
	case "accounts":
		after := args.After
		// A cursor from an older Hub can still continue through unnumbered accounts.
		if accountID, legacy := strings.CutPrefix(after, "0000000:"); legacy {
			after = "1000001:" + accountID
		}
		q = usageVisible + usageRankedAccounts + `SELECT ` + usageAccountOrderKey + ` AS sort_key,a.worker_id,(SELECT name FROM visible WHERE id=a.worker_id),a.body,coalesce(m.bucket_id,''),coalesce(c.status,''),coalesce(pw.id,''),coalesce(aw.id,''),
		 CASE WHEN pw.id IS NULL THEN '' ELSE c.preferred_session END,CASE WHEN c.hide_previous_schedule=0 THEN nullif(c.next_due,0) END,c.last_success,CASE WHEN c.hide_previous_schedule=0 THEN nullif(c.last_probe,0) END,EXISTS(SELECT 1 FROM usage_accounts cap JOIN visible cv ON cap.worker_id=cv.id WHERE cap.account_id=a.account_id AND cap.can_poll=1),
		 CASE WHEN d.account_id IS NULL THEN coalesce(pref.label,'') ELSE ` + usageAccountName("a.account_id", "pref.owner_id") + ` END,
		 d.account_id IS NOT NULL,coalesce(d.updated_at,0)>0,coalesce(` + usageAccountOwner + `=?,0),coalesce(pref.position,0),
		 (SELECT json_group_array(json_object('worker_id',worker,'session_id',sid,'label',label)) FROM (
		  SELECT v2.id worker,'' sid,v2.name label FROM visible v2 JOIN usage_accounts u2 ON u2.worker_id=v2.id WHERE u2.account_id=a.account_id
		  UNION ALL
		  SELECT v3.id,s3.id,v3.name || ' / ' || json_extract(s3.body,'$.name') FROM visible v3 JOIN usage_sessions s3 ON s3.worker_id=v3.id
		  WHERE s3.ended_at IS NULL AND json_extract(s3.body,'$.account_id')=a.account_id ORDER BY label LIMIT 256))
		 FROM ranked a
		 LEFT JOIN usage_collectors c ON c.account_id=a.account_id AND (c.active_worker IS NULL OR c.active_worker IN (SELECT id FROM visible))
		 AND (c.preferred_worker IS NULL OR c.preferred_worker IN (SELECT id FROM visible)) LEFT JOIN visible pw ON c.preferred_worker=pw.id LEFT JOIN visible aw ON c.active_worker=aw.id
		 LEFT JOIN usage_account_prefs pref ON pref.account_id=a.account_id AND pref.owner_id=?
		 LEFT JOIN usage_account_descriptions d ON d.account_id=a.account_id
		 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='provider' AND m.member_id=a.account_id
		 WHERE rn=1 AND ` + usageAccountOrderKey + `>? AND (?=0 OR json_extract(a.body,'$.auth_mode')='subscription')
		   AND ` + usageAccountBucketFilter + ` ORDER BY sort_key`
		bind = append(bind, bucketOwner, bucketOwner, bucketOwner, after, args.SubscriptionOnly, args.BucketID, args.BucketID, bucketOwner, args.BucketID)
	case "events":
		q = usageVisible + `, events AS (SELECT e.*,printf('%019d:%s:%019d',e.observed_at,e.worker_id,e.id) cursor FROM visible v JOIN usage_events e ON e.worker_id=v.id)
		  SELECT e.cursor,e.worker_id,e.body,coalesce(json_extract(s.body,'$.name'),'') FROM events e
		  LEFT JOIN usage_sessions s ON s.id=e.session_id AND s.worker_id=e.worker_id LEFT JOIN usage_members m ON m.kind='session' AND m.owner_id=? AND m.member_id=e.session_id
		  WHERE (?='' OR e.cursor<?) AND ` + usageSessionBucketFilter(`json_extract(e.body,'$.account_id')`) + ` ORDER BY cursor DESC`
		bind = append(bind, bucketOwner, args.After, args.After, args.BucketID, args.BucketID, bucketOwner, args.BucketID)
	case "history":
		q = usageVisible + `, samples AS (SELECT h.*,s.worker_id,coalesce(json_extract(s.body,'$.name'),'') session_name,printf('%019d:%s',h.hour,h.session_id) cursor FROM visible v JOIN usage_sessions s ON s.worker_id=v.id JOIN usage_hours h ON h.session_id=s.id)
		  SELECT h.cursor,h.session_id,h.worker_id,h.hour*3600000,h.observed_at,h.counters,h.session_name FROM samples h
		  LEFT JOIN usage_members m ON m.kind='session' AND m.owner_id=? AND m.member_id=h.session_id
		  WHERE (?='' OR h.cursor<?) AND ` + usageSessionBucketFilter(`h.account_id`) + ` ORDER BY cursor DESC`
		bind = append(bind, bucketOwner, args.After, args.After, args.BucketID, args.BucketID, bucketOwner, args.BucketID)
	case "workers":
		q = usageVisible + `SELECT v.id,v.name,nullif(u.observed_at,0),u.inventory,coalesce(u.status,'waiting'),u.inventory_at,` +
			usageWorkerProfiles + `,h.report,nullif(h.reported_at,0),coalesce(h.enabled,1) FROM visible v LEFT JOIN usage_workers u ON u.worker_id=v.id
 LEFT JOIN worker_harness_updates h ON h.worker_id=v.id WHERE v.id>? ORDER BY v.id`
		bind = append(bind, includeProfiles, bucketOwner, usageWorkerProfilesLimit, args.After)
	}

	rows, err := db.QueryContext(ctx, q+" LIMIT ?", append(bind, limit+1)...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	last := ""
	size := 0
page:
	for i := 0; rows.Next(); i++ {
		if i == limit {
			out.Next = last
			break
		}
		previous := last
		fits := func(row any) bool {
			b, err := json.Marshal(row)
			if err != nil || (i > 0 && size+len(b) > 700<<10) {
				out.Next = previous
				return false
			}
			size += len(b) + 1
			return true
		}
		switch args.Section {
		case "sessions":
			var row ops.UsageSessionRow
			var body string
			var sampleAt, workerAt int64
			var ended *int64
			if err := rows.Scan(&last, &row.WorkerID, &body, &sampleAt, &ended, &workerAt, &row.BucketID, &row.NativeLabel, &row.AccountAlias); err != nil {
				return out, err
			}
			last = sessionCursor[last]
			if err := json.Unmarshal([]byte(body), &row.UsageSession); err != nil {
				return out, err
			}
			row.DropEndpoint()
			row.ObservedAt = sampleAt
			if ended != nil {
				row.StopSource = "native"
				if row.StoppedAt == nil {
					row.StopSource = "first_absent_scan"
				}
			}
			row.StoppedAt = ended
			row.LastSeen = sampleAt
			if ended == nil {
				row.LastSeen = workerAt
			}
			if row.DurationMS != nil {
				row.DurationSource = "native"
			} else if row.StartedAt != nil {
				stop := row.LastSeen
				if ended != nil {
					stop = *ended
				}
				if stop >= *row.StartedAt {
					v := stop - *row.StartedAt
					row.DurationMS = &v
					row.DurationSource = "observed_host_lifetime"
				}
			}
			if !fits(row) {
				break page
			}
			out.Sessions = append(out.Sessions, row)
		case "accounts":
			var row ops.UsageAccountRow
			var body string
			var collector ops.UsageCollector
			var sources string
			var individual, saved bool
			if err := rows.Scan(&last, &row.WorkerID, &row.WorkerName, &body, &row.BucketID, &collector.Status, &collector.PreferredWorker, &collector.ActiveWorker, &collector.PreferredSession, &collector.NextDue, &collector.LastSuccess, &collector.LastProbe, &collector.CanStart, &row.Alias, &individual, &saved, &row.AliasEditable, &row.Position, &sources); err != nil {
				return out, err
			}
			var original storedUsageAccount
			if err := json.Unmarshal([]byte(body), &original); err != nil {
				return out, err
			}
			row.UsageAccount = original.UsageAccount
			if err := json.Unmarshal([]byte(sources), &row.Sources); err != nil {
				return out, err
			}
			// Accounts stored before the redaction may still carry an endpoint origin or a label with its host.
			row.DropEndpoint()
			if row.Alias != "" {
				row.Label = row.Alias
			}
			row.AliasPrivate = bucketOwner != "" && (!individual || row.AliasEditable && !saved && row.Alias != "")
			if collector.Status != "" {
				collector.Mode = "passive_events"
				if collector.CanStart && collector.PreferredSession == "" {
					collector.Mode = "native_background"
				}
				row.Collector = &collector
			}
			if !fits(row) {
				break page
			}
			accountPage = append(accountPage, usageAccountEvidence{cursor: last, original: original})
			out.Accounts = append(out.Accounts, row)
		case "events":
			var row ops.UsageEventRow
			var b string
			if err := rows.Scan(&last, &row.WorkerID, &b, &row.SessionName); err != nil {
				return out, err
			}
			if err := json.Unmarshal([]byte(b), &row.UsageEvent); err != nil {
				return out, err
			}
			if !fits(row) {
				break page
			}
			out.Events = append(out.Events, row)
		case "history":
			var row ops.UsageHistoryRow
			var b string
			if err := rows.Scan(&last, &row.SessionID, &row.WorkerID, &row.Hour, &row.ObservedAt, &b, &row.SessionName); err != nil {
				return out, err
			}
			if err := json.Unmarshal([]byte(b), &row.Counters); err != nil {
				return out, err
			}
			if !fits(row) {
				break page
			}
			out.History = append(out.History, row)
		case "workers":
			var row ops.UsageWorkerRow
			var inventory sql.NullString
			var profiles string
			var updates sql.NullString
			var updatesOn bool
			if err := rows.Scan(&row.ID, &row.Name, &row.ObservedAt, &inventory, &row.Status, &row.InventoryAt, &profiles,
				&updates, &row.HarnessUpdatesAt, &updatesOn); err != nil {
				return out, err
			}
			row.HarnessUpdatesOff = !updatesOn
			if updates.Valid {
				var report ops.HarnessUpdatesResult
				if json.Unmarshal([]byte(updates.String), &report) == nil && report.Validate() == nil {
					row.HarnessUpdates = &report
				} else {
					row.HarnessUpdatesAt = nil
				}
			} else {
				row.HarnessUpdatesAt = nil
			}
			if profiles != "[]" {
				var summaries []struct {
					ops.UsageProfileSummary
					Total int `json:"total"`
				}
				if err := json.Unmarshal([]byte(profiles), &summaries); err != nil {
					return out, err
				}
				for _, item := range summaries {
					row.Profiles = append(row.Profiles, item.UsageProfileSummary)
				}
				if len(summaries) > 0 {
					row.ProfilesOmitted = max(0, summaries[0].Total-len(summaries))
				}
			}
			if inventory.Valid {
				if err := json.Unmarshal([]byte(inventory.String), &row.Inventory); err != nil {
					return out, err
				}
			}
			if row.Status == "unavailable" || row.Status == "registration_required" {
				row.LastIssue = row.Status
			}
			for _, w := range workers {
				if w.ID == row.ID {
					row.Online = w.Online
					if !w.Online {
						row.Status = "offline"
					} else if !slices.Contains(w.Ops, ops.OpWorkerUsage) {
						row.Status = "unsupported"
					}
					break
				}
			}
			last = row.ID
			if !fits(row) {
				break page
			}
			out.Workers = append(out.Workers, row)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if args.Section == "accounts" {
		_ = rows.Close()
		bind := []any{visible, args.WorkerID, args.WorkerID}
		if err = mergeWorkerLimits(ctx, db, usageVisible, bind, out.Accounts, now, ops.MergeUsageWindows); err != nil {
			return out, err
		}
		if err := addAccountTotals(ctx, db, visible, bucketOwner, args, out.Accounts); err != nil {
			return out, err
		}
		if args.SubscriptionOnly {
			if err := addUsageRecent(ctx, db, usageVisible, bind, out.Accounts, accountPage, now); err != nil {
				return out, err
			}
		}
		checks, readErr := readUsageNativeChecks(ctx, db, usageVisible, bind, out.Accounts, out.AsOf)
		if readErr != nil {
			return out, readErr
		}
		err = enrichUsagePage(&out, accountPage, workers, checks, addMetricKeys)
	}
	return out, err
}

// mergeWorkerLimits merges the status-line limits of each subscription
// account across the visible Workers that report it, per window
// (ops.MergeUsageWindows, or ops.LatestUsageWindows for a reader that judges
// expiry itself), and dates them by the newest of those readings. An account
// the owner bound to one collector Worker or session takes its limits from
// that source only. workerScope is a static visible Workers CTE and bind holds
// its parameters.
func mergeWorkerLimits(ctx context.Context, q usageQuerier, workerScope string, bind []any, accounts []ops.UsageAccountRow, now time.Time,
	merge func(time.Time, ...[]ops.UsageWindow) []ops.UsageWindow) error {
	for i := range accounts {
		a := &accounts[i]
		if a.AuthMode != "subscription" || !a.ClaudeQuotaSource() {
			continue
		}
		rows, err := q.QueryContext(ctx, workerScope+usageWorkerLimitRows("?"), append(slices.Clone(bind), a.ID)...)
		if err != nil {
			return err
		}
		readings := [][]ops.UsageWindow{a.DatedWindows()}
		latest := a.ObservedAt
		for rows.Next() {
			var body string
			if err := rows.Scan(&body); err != nil {
				_ = rows.Close()
				return err
			}
			var other ops.UsageAccount
			if json.Unmarshal([]byte(body), &other) != nil || !ops.MergeableUsageAccounts(a.UsageAccount, other) {
				continue
			}
			readings = append(readings, other.DatedWindows())
			latest = max(latest, other.ObservedAt)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		if len(readings) > 1 {
			a.Windows = merge(now, readings...)
			a.ObservedAt = latest
		}
	}
	return nil
}

// accountExpr is a static SQL expression identifying the ranked account.
func usageWorkerLimitRows(accountExpr string) string {
	return `SELECT a.body FROM visible v JOIN usage_accounts a ON a.worker_id=v.id
		 LEFT JOIN usage_collectors c ON c.account_id=a.account_id
		 WHERE a.account_id=` + accountExpr + ` AND json_extract(a.body,'$.source') IN ('claude-statusline','claude-usage')
		  AND (coalesce(c.preferred_worker,'')='' OR a.worker_id=c.preferred_worker
		   AND (coalesce(c.preferred_session,'')='' OR json_extract(a.body,'$.source_session_id')=c.preferred_session))
		 ORDER BY a.worker_id LIMIT 64`
}

// addAccountTotals sums the sessions of every API-key and custom-endpoint
// account in the page, once for the running sessions and once for the history
// (running and ended within retention), over the same Worker and bucket predicates that the
// Sessions view applies. Subscription accounts report limits instead.
func addAccountTotals(ctx context.Context, q usageQuerier, visible, bucketOwner string, args ops.UsageListArgs, accounts []ops.UsageAccountRow) error {
	for i := range accounts {
		a := &accounts[i]
		if a.AuthMode != "api" {
			continue
		}
		var t ops.UsageAccountTotals
		err := q.QueryRowContext(ctx, usageVisible+`SELECT count(*),sum(json_extract(s.body,'$.input_tokens')),sum(json_extract(s.body,'$.output_tokens')),
		  sum(json_extract(s.body,'$.cost_usd')),sum(json_extract(s.body,'$.estimated_cost_usd')),
		  count(CASE WHEN s.ended_at IS NULL THEN 1 END),
		  sum(CASE WHEN s.ended_at IS NULL THEN json_extract(s.body,'$.input_tokens') END),sum(CASE WHEN s.ended_at IS NULL THEN json_extract(s.body,'$.output_tokens') END),
		  sum(CASE WHEN s.ended_at IS NULL THEN json_extract(s.body,'$.cost_usd') END),sum(CASE WHEN s.ended_at IS NULL THEN json_extract(s.body,'$.estimated_cost_usd') END)
		 FROM visible v JOIN usage_sessions s ON s.worker_id=v.id
		 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='session' AND m.member_id=s.id
		 WHERE json_extract(s.body,'$.account_id')=? AND `+usageSessionBucketFilter(`json_extract(s.body,'$.account_id')`),
			visible, args.WorkerID, args.WorkerID, bucketOwner, a.ID, args.BucketID, args.BucketID, bucketOwner, args.BucketID).Scan(&t.Sessions, &t.InputTokens, &t.OutputTokens, &t.CostUSD, &t.EstimatedCostUSD,
			&t.LiveSessions, &t.LiveInputTokens, &t.LiveOutputTokens, &t.LiveCostUSD, &t.LiveEstimatedCostUSD)
		if err != nil {
			return err
		}
		a.Totals = &t
	}
	return nil
}

// usageQuerier is the read side shared by the pool and a transaction, so one
// document can be built from one snapshot.
type usageQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// UsageSlotSpec is one slot a Worker's owner receives: a nominated bucket and
// the publisher whose publication rights bound what it may include.
type UsageSlotSpec struct {
	Scope, Kind, BucketID, Label, Publisher string
}

// usageRecipientOwner is the SQL condition that the Worker owner ?1 may
// receive read-back: an active account that still holds a grant.
const usageRecipientOwner = `EXISTS(SELECT 1 FROM users ro WHERE ro.id=?1 AND ro.active=1
 AND EXISTS(SELECT 1 FROM user_roles rr WHERE rr.user_id=ro.id))`

// ReadbackRecipientEligible returns the Worker's current owner and whether the
// Worker may receive the nominated usage document right now: it is approved
// and its owner is an active account that still holds a grant (user or admin).
// The owner is returned even when the Worker is not eligible, so that delivery
// can tell "lost eligibility" (send the clear) from "reassigned" (end the
// connection). An unknown Worker has an empty owner. Delivery calls it before
// it builds and again before it sends each document.
func (s *Store) ReadbackRecipientEligible(ctx context.Context, workerID string) (owner string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT w.owner_id, w.approval='approved'
	 AND EXISTS(SELECT 1 FROM users ro WHERE ro.id=w.owner_id AND ro.active=1
	  AND EXISTS(SELECT 1 FROM user_roles rr WHERE rr.user_id=ro.id))
	 FROM workers w WHERE w.id=?1`, workerID).Scan(&owner, &ok)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return owner, ok, nil
}

// UsageReadbackSlots lists the effective slots for the Workers of owner, the
// domain pair first, each kind in order session, provider. The recipient must
// be an active account with a grant. A domain slot counts only while its
// publisher is an active administrator; a user slot only while its owner is
// active.
func (s *Store) UsageReadbackSlots(ctx context.Context, owner string) ([]UsageSlotSpec, error) {
	return usageReadbackSlots(ctx, s.db, owner)
}

func usageReadbackSlots(ctx context.Context, q usageQuerier, owner string) ([]UsageSlotSpec, error) {
	rows, err := q.QueryContext(ctx, `SELECT n.scope,n.kind,n.bucket_id,b.label,n.owner_id
	 FROM usage_nominations n JOIN usage_buckets b ON b.owner_id=n.owner_id AND b.kind=n.kind AND b.id=n.bucket_id
	 JOIN users u ON u.id=n.owner_id AND u.active=1
	 WHERE `+usageRecipientOwner+` AND ((n.scope='user' AND n.owner_id=?1)
	    OR (n.scope='domain' AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id AND r.role='admin')))
	 ORDER BY CASE n.scope WHEN 'domain' THEN 0 ELSE 1 END, CASE n.kind WHEN 'session' THEN 0 ELSE 1 END`, owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []UsageSlotSpec
	for rows.Next() {
		var sp UsageSlotSpec
		if err := rows.Scan(&sp.Scope, &sp.Kind, &sp.BucketID, &sp.Label, &sp.Publisher); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// NominatedUsage is the authorized raw material of one slot.
type NominatedUsage struct {
	Accounts []ops.UsageAccount            // provider slot: best observation per account
	Sessions []ops.UsageSessionObservation // session slot
	Linked   []ops.UsageAccount            // session slot: accounts the sessions are linked to
}

// ReadbackSlot is one slot with its publishable sources and, when asked for,
// its raw data, all read from one snapshot.
type ReadbackSlot struct {
	UsageSlotSpec
	Sources []UsagePublishableSource
	Data    NominatedUsage
}

// UsageReadbackSnapshot reads the slots of owner, their publishable sources
// and (withData) the raw observations in ONE transaction, so consent
// withdrawn between two reads cannot let a later observation into a document
// built from an earlier answer. visible maps a publisher to the Worker ids the
// publisher may view now (the ordinary Usage visibility, decided by the
// caller). A publisher without an entry may publish only the sources of
// their own Workers. A source owned by somebody else is publishable only when
// its owner allowed republishing AND the publisher may still view its Worker.
func (s *Store) UsageReadbackSnapshot(ctx context.Context, owner string, visible map[string][]string, withData bool) ([]ReadbackSlot, error) {
	var out []ReadbackSlot
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		out = nil
		specs, err := usageReadbackSlots(ctx, tx, owner)
		if err != nil {
			return err
		}
		for _, sp := range specs {
			src, err := usagePublishableSources(ctx, tx, sp.Publisher, sp.Kind, sp.BucketID, true, visible[sp.Publisher])
			if err != nil {
				return err
			}
			slot := ReadbackSlot{UsageSlotSpec: sp, Sources: src}
			if withData {
				if slot.Data, err = readNominatedUsage(ctx, tx, sp.Kind, src); err != nil {
					return err
				}
			}
			out = append(out, slot)
		}
		return nil
	})
	return out, err
}

type usageSourcePair struct {
	M string `json:"m"`
	W string `json:"w"`
}

func usagePairsJSON(pairs []usageSourcePair) (string, error) {
	b, err := json.Marshal(pairs)
	return string(b), err
}

// readUsageAccounts returns the best observation of each requested
// (account, Worker) pair on an approved Worker. Only the listed pairs are
// read, so what was not authorized for publication cannot influence which
// observation wins. Among the listed Workers a row that reports windows beats
// a discovery-only row, then the collector the owner designated wins, then a
// non-native observation, then the newest. The status-line limits of the other
// listed rows of the same account (within the designation) merge into it per
// window, as on the Usage page.
func readUsageAccounts(ctx context.Context, q usageQuerier, pairs []usageSourcePair) ([]ops.UsageAccount, error) {
	arg, err := usagePairsJSON(pairs)
	if err != nil {
		return nil, err
	}
	// A discovery-only row has no source_session_id; coalesce keeps the
	// eligibility a plain 0/1 so such a row is ineligible instead of NULL.
	rows, err := q.QueryContext(ctx, `SELECT a.account_id,a.observed_at,a.body,
	  coalesce(coalesce(settings.preferred_worker,'')='' OR a.worker_id=settings.preferred_worker
	   AND (coalesce(settings.preferred_session,'')='' OR json_extract(a.body,'$.source_session_id')=settings.preferred_session),0)
	 FROM json_each(?) p
	 JOIN workers w ON w.id=json_extract(p.value,'$.w') AND w.approval='approved'
	 JOIN usage_accounts a ON a.worker_id=w.id AND a.account_id=json_extract(p.value,'$.m')
	 LEFT JOIN usage_collectors settings ON settings.account_id=a.account_id
	 ORDER BY a.account_id,
	  (json_extract(a.body,'$.auth_mode')='subscription' AND json_array_length(a.body,'$.windows')>0) DESC,
	  (a.worker_id=settings.preferred_worker AND (settings.preferred_session='' OR json_extract(a.body,'$.source_session_id')=settings.preferred_session)) DESC,
	  (json_extract(a.body,'$.source')<>'native-account') DESC,
	  a.observed_at DESC,a.worker_id`, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ops.UsageAccount
	last := ""
	for rows.Next() {
		var id, body string
		var observed int64
		var eligible bool
		if err := rows.Scan(&id, &observed, &body, &eligible); err != nil {
			return nil, err
		}
		var a ops.UsageAccount
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			return nil, err
		}
		a.ObservedAt = observed
		if id == last {
			// Another listed Worker's status-line reading of the same
			// account: merge its limits per window (mergeWorkerLimits).
			best := &out[len(out)-1]
			if eligible && ops.MergeableUsageAccounts(*best, a) {
				// The meters judge expiry against their own clock.
				best.Windows = ops.LatestUsageWindows(time.Now(), best.DatedWindows(), a.DatedWindows())
				best.ObservedAt = max(best.ObservedAt, a.ObservedAt)
			}
			continue
		}
		last = id
		a.Windows = ops.SubscriptionWindows(a)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ReadNominatedUsage reads the raw rows of one slot from its publishable
// sources (UsagePublishableSources, applied before anything is deduplicated
// or aggregated). A session slot also reads the subscription accounts its
// sessions are linked to, from the same Workers. Prefer UsageReadbackSnapshot,
// which reads the sources and the rows in one transaction.
func (s *Store) ReadNominatedUsage(ctx context.Context, kind string, sources []UsagePublishableSource) (NominatedUsage, error) {
	return readNominatedUsage(ctx, s.db, kind, sources)
}

func readNominatedUsage(ctx context.Context, q usageQuerier, kind string, sources []UsagePublishableSource) (NominatedUsage, error) {
	var out NominatedUsage
	pairs := make([]usageSourcePair, len(sources))
	for i, p := range sources {
		pairs[i] = usageSourcePair{p.MemberID, p.WorkerID}
	}
	if kind == "provider" {
		var err error
		out.Accounts, err = readUsageAccounts(ctx, q, pairs)
		return out, err
	}
	arg, err := usagePairsJSON(pairs)
	if err != nil {
		return out, err
	}
	rows, err := q.QueryContext(ctx, `SELECT s.worker_id,s.observed_at,s.ended_at,s.body FROM json_each(?) p
	 JOIN workers w ON w.id=json_extract(p.value,'$.w') AND w.approval='approved'
	 JOIN usage_sessions s ON s.worker_id=w.id AND s.id=json_extract(p.value,'$.m') ORDER BY s.id`, arg)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	var links []usageSourcePair
	for rows.Next() {
		var worker, body string
		var observed int64
		var ended *int64
		if err := rows.Scan(&worker, &observed, &ended, &body); err != nil {
			return out, err
		}
		var o ops.UsageSessionObservation
		if err := json.Unmarshal([]byte(body), &o.UsageSession); err != nil {
			return out, err
		}
		o.DropEndpoint()
		o.ObservedAt, o.Ended = observed, ended != nil
		out.Sessions = append(out.Sessions, o)
		if o.AccountID != "" {
			links = append(links, usageSourcePair{o.AccountID, worker})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	_ = rows.Close()
	if len(links) > 0 {
		out.Linked, err = readUsageAccounts(ctx, q, links)
	}
	return out, err
}

// usageSessionCursor encodes the sort key of the last row of a page, so the
// next page starts after that key whether or not the row still exists.
func usageSessionCursor(worker, name, id string) string {
	b, _ := json.Marshal([3]string{worker, name, id})
	return "k1:" + base64.RawURLEncoding.EncodeToString(b)
}

func parseUsageSessionCursor(c string) (k usageSessionKey, err error) {
	raw, ok := strings.CutPrefix(c, "k1:")
	if !ok {
		return k, ops.ErrUsageCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	var f [3]string
	if err != nil || json.Unmarshal(b, &f) != nil {
		return k, ops.ErrUsageCursor
	}
	return usageSessionKey{worker: f[0], name: f[1], id: f[2]}, nil
}

type usageSessionKey struct{ id, worker, name string }

func compareUsageSessionKey(a, b usageSessionKey) int {
	if c := strings.Compare(a.worker, b.worker); c != 0 {
		return c
	}
	if c := ops.NaturalCompare(a.name, b.name); c != 0 {
		return c
	}
	return strings.Compare(a.id, b.id)
}

// usageSessionOrder returns, as a JSON array, the IDs of the page that follows
// the cursor in one fixed order: Worker name, natural session name, ID. The
// order is built in Go because SQLite has no natural collation. The cursor
// holds the full sort key, so a row that disappeared between two requests
// moves nothing: the page resumes at the first key after it. It returns the
// cursor of each ID as well.
func usageSessionOrder(ctx context.Context, q usageQuerier, visible string, bind []any, bucketOwner string, args ops.UsageListArgs, limit int) (string, map[string]string, error) {
	var after usageSessionKey
	if args.After != "" {
		var err error
		if after, err = parseUsageSessionCursor(args.After); err != nil {
			return "", nil, err
		}
	}
	rows, err := q.QueryContext(ctx, usageVisible+`SELECT s.id,v.name,coalesce(json_extract(s.body,'$.name'),'')
	 FROM visible v JOIN usage_sessions s ON s.worker_id=v.id JOIN usage_workers uw ON uw.worker_id=s.worker_id
	 LEFT JOIN usage_members m ON m.owner_id=? AND m.kind='session' AND m.member_id=s.id
	 WHERE (?='' OR (s.ended_at IS NULL AND json_extract(s.body,'$.name')=?)) AND `+usageSessionBucketFilter(`json_extract(s.body,'$.account_id')`), append(slices.Clone(bind), bucketOwner, args.LiveSession, args.LiveSession, args.BucketID, args.BucketID, bucketOwner, args.BucketID)...)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []usageSessionKey
	for rows.Next() {
		var k usageSessionKey
		if err := rows.Scan(&k.id, &k.worker, &k.name); err != nil {
			return "", nil, err
		}
		if args.After == "" || compareUsageSessionKey(k, after) > 0 {
			all = append(all, k)
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	slices.SortFunc(all, compareUsageSessionKey)
	ids := []string{}
	cursors := map[string]string{}
	for _, k := range all[:min(len(all), limit+1)] {
		ids = append(ids, k.id)
		cursors[k.id] = usageSessionCursor(k.worker, k.name, k.id)
	}
	b, err := json.Marshal(ids)
	return string(b), cursors, err
}
