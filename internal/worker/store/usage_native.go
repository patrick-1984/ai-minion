package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// nativeUsageAccount keeps the proof for a retained Claude reading in the
// local Worker database. It is independent of the latest session row.
type nativeUsageAccount struct {
	ops.UsageAccount
	ClaudeScope string `json:"local_claude_scope,omitempty"`
	Carried     bool   `json:"local_carried,omitempty"`
	// Explicit marks a subscription the operator selected (a manual record
	// or an exporter bound to an account or profile), not one an exporter
	// discovered from the profile's login. Rows without it are ambiguous.
	Explicit bool `json:"local_explicit,omitempty"`
	// ExplicitWindows are the windows of an operator-selected row merged
	// only from readings of operator-selected rows. A Worker without process
	// access publishes these, never windows carried from an unmarked row.
	ExplicitWindows []ops.UsageWindow `json:"local_explicit_windows,omitempty"`
}

// NativeUsageSave qualifies a native observation the Worker stores.
type NativeUsageSave struct {
	// ClaudeScope is the verified local profile and process of the reading.
	ClaudeScope string
	// Explicit is true when the operator selected the subscription account.
	Explicit bool
}

// SaveNativeUsage is called locally by an explicitly configured exporter.
// Its transaction fences registration changes and accepts only typed metadata.
func (s *Store) SaveNativeUsage(ctx context.Context, enrollment Enrollment, r ops.UsageReport, now time.Time) error {
	return s.SaveNativeUsageWithClaudeScope(ctx, enrollment, r, now, "")
}

// SaveNativeUsageWithClaudeScope permits an empty redraw to retain a measured
// reading from the same verified local profile and process. It leaves access
// mode and account attribution to the current session snapshot.
func (s *Store) SaveNativeUsageWithClaudeScope(ctx context.Context, enrollment Enrollment, r ops.UsageReport, now time.Time, claudeScope string) error {
	return s.SaveNativeUsageWith(ctx, enrollment, r, now, NativeUsageSave{ClaudeScope: claudeScope})
}

// SaveNativeUsageWith is [Store.SaveNativeUsageWithClaudeScope] that also
// records whether the operator selected the subscription account.
func (s *Store) SaveNativeUsageWith(ctx context.Context, enrollment Enrollment, r ops.UsageReport, now time.Time, save NativeUsageSave) error {
	claudeScope := save.ClaudeScope
	if err := r.Check(now); err != nil {
		return err
	}
	if len(r.Sessions) != 1 || len(r.Accounts) > 1 || len(r.Events) > 1 {
		return errors.New("native usage needs one session and at most one account and event")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var granted bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM effective_usage_enrollment
 WHERE id=1 AND worker_id=? AND owner=? AND owner_id=? AND hub_pub=?)`, enrollment.WorkerID, enrollment.Owner, enrollment.OwnerID, []byte(enrollment.HubPub)).Scan(&granted); err != nil || !granted {
		return errors.New("usage monitoring is not enabled for this approved enrollment")
	}
	row := r.Sessions[0]
	for _, e := range r.Events {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		change, err := tx.ExecContext(ctx, `INSERT INTO usage_native_events(event_id,at,body) VALUES(?,?,?) ON CONFLICT(event_id) DO NOTHING`, e.ID, e.ObservedAt, string(b))
		if err != nil {
			return err
		}
		if n, _ := change.RowsAffected(); n == 0 && row.Source == "deepseek-response" {
			return tx.Commit()
		}
	}
	if row.Source == "deepseek-response" {
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT body FROM usage_native WHERE session_name=? AND native_id=?`, row.Name, row.NativeID).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			var old ops.UsageSession
			if err := json.Unmarshal([]byte(previous), &old); err != nil {
				return err
			}
			combine := func(a, b *int64) *int64 {
				if a == nil || b == nil || *a > math.MaxInt64-*b {
					return nil
				}
				v := *a + *b
				return &v
			}
			row.InputTokens = combine(row.InputTokens, old.InputTokens)
			row.OutputTokens = combine(row.OutputTokens, old.OutputTokens)
			row.CacheReadTokens = combine(row.CacheReadTokens, old.CacheReadTokens)
			row.ReasoningTokens = combine(row.ReasoningTokens, old.ReasoningTokens)
		}
	}
	if len(r.Accounts) == 0 && row.Source != "claude-hook" && (row.AuthMode == "unknown" || row.AuthMode == "") {
		// A session that was seen on an API key keeps that account when a later
		// document of it carries no access evidence.
		if err := keepAPIAccount(ctx, tx, &row, &r); err != nil {
			return err
		}
	}
	body, err := json.Marshal(row)
	if err != nil {
		return err
	}
	var account any
	if len(r.Accounts) > 0 {
		measuredScope := ""
		a := &r.Accounts[0]
		if row.Source == "claude-statusline" {
			if a.Provider == "Anthropic" && a.AuthMode == "subscription" &&
				a.Source == "claude-statusline" && len(a.Windows) > 0 {
				measuredScope = claudeScope
			}
			if err := keepLimitsTime(ctx, tx, row, a, claudeScope); err != nil {
				return err
			}
		}
		explicit := save.Explicit && a.AuthMode == "subscription"
		clean := a.Windows // carried only from operator-selected rows
		if row.Source != "claude-hook" {
			if clean, err = keepClaudeWindows(ctx, tx, a, now, claudeScope); err != nil {
				return err
			}
		}
		measured := nativeUsageAccount{UsageAccount: *a, ClaudeScope: measuredScope, Explicit: explicit}
		if explicit {
			measured.ExplicitWindows = clean
		}
		b, err := json.Marshal(measured)
		if err != nil {
			return err
		}
		account = string(b)
	} else if claudeScope != "" && row.Source == "claude-statusline" && row.AuthMode == "unknown" {
		reading, err := retainClaudeRedraw(ctx, tx, row, claudeScope)
		if err != nil {
			return err
		}
		if reading != "" {
			account = reading
		}
	}
	// A lifecycle event has its own table; it must never erase a cumulative
	// metric snapshot from the same native session.
	if row.Source != "claude-hook" {
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_native(session_name,native_id,observed_at,body,account) VALUES(?,?,?,?,?)
		 ON CONFLICT(session_name,native_id) DO UPDATE SET observed_at=excluded.observed_at,body=excluded.body,account=excluded.account WHERE excluded.observed_at>=usage_native.observed_at`, row.Name, row.NativeID, row.ObservedAt, string(body), account)
		if err != nil {
			return err
		}
	}
	cut := now.Add(-7 * 24 * time.Hour).UnixMilli()
	if _, err = tx.ExecContext(ctx, `DELETE FROM usage_native WHERE (session_name,native_id) IN (SELECT session_name,native_id FROM usage_native WHERE observed_at<? ORDER BY observed_at LIMIT 128)`, cut); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM usage_native_events WHERE seq IN (SELECT seq FROM usage_native_events WHERE at<? ORDER BY at LIMIT 128)`, cut); err != nil {
		return err
	}
	return tx.Commit()
}

func retainClaudeRedraw(ctx context.Context, tx *sql.Tx, row ops.UsageSession, scope string) (string, error) {
	var raw sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT account FROM usage_native WHERE session_name=? AND native_id=?`,
		row.Name, row.NativeID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var measured nativeUsageAccount
	if !raw.Valid || json.Unmarshal([]byte(raw.String), &measured) != nil ||
		measured.ClaudeScope != scope || measured.Provider != "Anthropic" ||
		measured.AuthMode != "subscription" || measured.Source != "claude-statusline" ||
		len(measured.Windows) == 0 || measured.ObservedAt > row.ObservedAt {
		return "", nil
	}
	measured.Carried = true
	body, err := json.Marshal(measured)
	return string(body), err
}

// NativeUsage returns one latest safe observation per requested host session.
// Reusing a tmux name cannot restore an earlier incarnation's native metrics.
func (s *Store) NativeUsage(ctx context.Context, report *ops.UsageReport, after int64) error {
	return s.NativeUsageWithClaudeScopes(ctx, report, after, nil)
}

// NativeUsageWithClaudeScopes rechecks retained readings against the current
// process, active profile and exact subscription before adding any window.
func (s *Store) NativeUsageWithClaudeScopes(ctx context.Context, report *ops.UsageReport, after int64, scopes map[string]string) error {
	return s.NativeUsageWith(ctx, report, after, NativeUsageRead{ClaudeScopes: scopes})
}

// NativeUsageRead says what the Worker could verify about its live sessions
// when it merges the retained native observations into a report. The zero
// value is the rule of a platform that reads the access of a session's own
// process (Linux).
type NativeUsageRead struct {
	// ClaudeScopes are the verified quota scopes per host session id.
	ClaudeScopes map[string]string
	// NoProcessAccess is true on a platform whose Worker can never read the
	// access (environment and settings) of a session's process, so a
	// session there has no independently verified account by construction.
	// An operator-selected subscription observation then keeps its account
	// while the session's access is unknown and no other run of the same
	// host session contradicts it; observed API access and a different
	// verified account still win, and a queued event never moves to it.
	NoProcessAccess bool
}

// NativeUsageWith is [Store.NativeUsageWithClaudeScopes] with the platform's
// process-access capability.
func (s *Store) NativeUsageWith(ctx context.Context, report *ops.UsageReport, after int64, read NativeUsageRead) error {
	scopes := read.ClaudeScopes
	wanted := make(map[string]int, len(report.Sessions))
	names := make([]string, 0, len(report.Sessions))
	for i, row := range report.Sessions {
		wanted[row.Name] = i
		names = append(names, row.Name)
	}
	filter, err := json.Marshal(names)
	if err != nil {
		return err
	}
	// Without process access every run of the session is read as evidence:
	// one statement, so the selected observation and that evidence come from
	// the same snapshot.
	query := `SELECT body,account,rn FROM (
	SELECT body,account,row_number() OVER(PARTITION BY session_name ORDER BY observed_at DESC,native_id) rn
	FROM usage_native WHERE session_name IN (SELECT value FROM json_each(?)))`
	if !read.NoProcessAccess {
		query += ` WHERE rn=1`
	}
	rows, err := s.db.QueryContext(ctx, query, string(filter))
	if err != nil {
		return err
	}
	type nativeRow struct {
		body    string
		account sql.NullString
	}
	var latest []nativeRow
	others := map[string][]ops.UsageSession{} // every run per host session, without process access
	for rows.Next() {
		var r nativeRow
		var rn int64
		if err = rows.Scan(&r.body, &r.account, &rn); err != nil {
			break
		}
		if nativeUsageReadHook != nil {
			nativeUsageReadHook()
		}
		if read.NoProcessAccess {
			var o ops.UsageSession
			if err = json.Unmarshal([]byte(r.body), &o); err != nil {
				break
			}
			others[o.Name] = append(others[o.Name], o)
		}
		if rn == 1 {
			latest = append(latest, r)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return err
	}
	known := map[string]string{}
	runs := map[string]int{}              // native run of each requested session
	live := map[int]ops.UsageSession{}    // sessions whose harness process this report attests, as reported
	sessionAccount := map[string]string{} // the account each native session finally has
	accountRows := map[string]ops.UsageAccount{}
	for _, a := range report.Accounts {
		accountRows[a.ID+"|"+a.SourceSessionID] = a
	}
	for _, r := range latest {
		body, account := r.body, r.account
		var n ops.UsageSession
		if err = json.Unmarshal([]byte(body), &n); err != nil {
			break
		}
		idx, ok := wanted[n.Name]
		if !ok {
			continue
		}
		base := report.Sessions[idx]
		if base.StartedAt == nil || n.ObservedAt < *base.StartedAt || n.ObservedAt > report.ObservedAt {
			continue
		}
		// The host session can outlive the harness process. A prior
		// exporter cannot establish the account of the live pane.
		hostHasOtherHarness := base.Harness != "" && n.Harness != "" && base.Harness != n.Harness
		hostHasUnknownHarness := base.Source == "session-host" && base.Harness == "" &&
			n.AuthMode == "subscription" && (n.Harness == "claude" || n.Harness == "codex")
		hostHasOtherAccount := base.AuthMode == "subscription" && base.AccountID != "" &&
			n.AccountID != "" && n.AccountID != base.AccountID
		if hostHasOtherHarness || hostHasUnknownHarness || hostHasOtherAccount {
			sessionAccount[n.NativeID] = ""
			continue
		}
		if n.Folder == "" {
			n.Folder = base.Folder
		}
		if n.Harness == "" {
			n.Harness = base.Harness
		}
		if n.Version == "" {
			n.Version = base.Version
		}
		// The access read from the session's own process wins over a profile
		// default: a session that uses an API key or a custom endpoint is not
		// the profile's subscription, whatever the status line (which knows
		// only the profile's login) says. The subscription account of that
		// observation is dropped with it.
		// Where process access can be read, a harness session without a
		// verified account cannot take a subscription from an exporter.
		// Where it can never be read, unknown access is no evidence against
		// the observation's own explicit attribution.
		excused := read.NoProcessAccess && base.AuthMode == "unknown" && n.AuthMode == "subscription" &&
			explicitAccount(account, n.AccountID) && !contradicted(others[n.Name], n, base, report.ObservedAt)
		unverified := (base.Harness == "claude" || base.Harness == "codex") && base.AccountID == "" && !excused
		conflict := (base.AuthMode == "api" || unverified) && n.AuthMode == "subscription"
		if conflict {
			n.AuthMode, n.AccountID, n.Provider, n.CustomEndpoint = base.AuthMode, base.AccountID, base.Provider, base.CustomEndpoint
		}
		if n.AuthMode == "unknown" || n.AuthMode == "" {
			// The native document names no credential; keep the access kind
			// the Worker read from the session's own process.
			n.AuthMode, n.CustomEndpoint = base.AuthMode, base.CustomEndpoint
			if n.AccountID == "" {
				n.AccountID = base.AccountID
			}
			if n.Provider == "" {
				n.Provider = base.Provider
			}
		}
		if n.AuthMode == "api" && n.AccountID == "" && base.AuthMode == "api" {
			// Older exporters recorded API access without the endpoint kind.
			n.AccountID, n.CustomEndpoint = base.AccountID, base.CustomEndpoint
		}
		if n.AuthMode == "api" && n.AccountID == "" {
			// Rows saved by v0.20.0 name no account: group them in the
			// aggregate API account of their provider, so the totals stay.
			provider := n.Provider
			if provider == "" {
				provider = base.Provider
			}
			if provider != "" {
				legacy := AggregateAPIAccount(provider, n.CustomEndpoint, n.ObservedAt)
				legacy.SourceSessionID = base.ID
				n.AccountID, n.Provider = legacy.ID, provider
				if _, ok := accountRows[legacy.ID+"|"+base.ID]; !ok && !account.Valid {
					accountRows[legacy.ID+"|"+base.ID] = legacy
				}
			}
		}
		n.ID = base.ID
		n.StartedAt = base.StartedAt
		n.MonitorBinding = base.MonitorBinding
		n.MonitorSeat, n.MonitorConversation = base.MonitorSeat, base.MonitorConversation
		report.Sessions[idx] = n
		runs[n.NativeID] = idx
		if base.MonitorBinding != "" {
			live[idx] = base
		}
		known[n.NativeID] = base.ID
		sessionAccount[n.NativeID] = n.AccountID
		if account.Valid && !conflict {
			var reading nativeUsageAccount
			if err = json.Unmarshal([]byte(account.String), &reading); err != nil {
				break
			}
			a := reading.UsageAccount
			if excused {
				// Without process access only operator-selected readings
				// count: never quota carried from an auto-discovered row.
				a.Windows = reading.ExplicitWindows
			}
			if reading.ClaudeScope != "" || reading.Carried {
				if reading.ClaudeScope == "" || scopes[base.ID] != reading.ClaudeScope ||
					base.Source != "session-host" || base.Harness != "claude" || base.Provider != a.Provider ||
					base.AuthMode != "subscription" || base.AccountID == "" || base.AccountID != a.ID {
					continue
				}
				a.Windows = slices.DeleteFunc(a.Windows, func(w ops.UsageWindow) bool {
					return w.ResetsAt != nil && *w.ResetsAt <= report.ObservedAt
				})
				if len(a.Windows) == 0 {
					continue
				}
			}
			a.SourceSessionID = base.ID
			key := a.ID + "|" + a.SourceSessionID
			previous, found := accountRows[key]
			if !found || previous.Source == "native-account" || a.ObservedAt > previous.ObservedAt {
				accountRows[key] = a
			}
		}
	}
	if err != nil {
		return err
	}
	if err := s.markStoppedRuns(ctx, report, runs, live); err != nil {
		return err
	}
	mergeSessionLimits(accountRows, time.UnixMilli(report.ObservedAt))
	report.Accounts = report.Accounts[:0]
	for _, a := range accountRows {
		report.Accounts = append(report.Accounts, a)
	}
	slices.SortFunc(report.Accounts, func(a, b ops.UsageAccount) int {
		if a.ID == b.ID {
			return strings.Compare(a.SourceSessionID, b.SourceSessionID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	events, err := s.db.QueryContext(ctx, `SELECT seq,body FROM usage_native_events WHERE seq>? AND at<=? ORDER BY seq LIMIT 128`, after, report.ObservedAt)
	if err != nil {
		return err
	}
	defer func() { _ = events.Close() }()
	for events.Next() {
		var seq int64
		var b string
		if err := events.Scan(&seq, &b); err != nil {
			return err
		}
		var e ops.UsageEvent
		if err := json.Unmarshal([]byte(b), &e); err != nil {
			return err
		}
		e.Seq = seq
		e.SessionID = known[e.NativeID]
		// An event never names an account other than its session's own: a
		// session corrected to API access must not feed a subscription bucket.
		// Without process access the event keeps only the account it was
		// recorded with, and only when that is still the session's; it never
		// moves to another one, subscription or API.
		if acct, ok := sessionAccount[e.NativeID]; ok && e.AccountID != acct {
			if read.NoProcessAccess {
				e.AccountID = ""
			} else {
				e.AccountID = acct
			}
		}
		report.Events = append(report.Events, e)
	}
	return events.Err()
}

// nativeUsageReadHook runs after each stored observation is read (tests).
var nativeUsageReadHook func()

// explicitAccount reports whether the stored account of an observation is the
// operator-selected subscription the observation names.
func explicitAccount(raw sql.NullString, id string) bool {
	var stored nativeUsageAccount
	return raw.Valid && id != "" && json.Unmarshal([]byte(raw.String), &stored) == nil &&
		stored.Explicit && stored.ID == id && stored.AuthMode == "subscription"
}

// contradicted reports whether another native run of the same live host
// session (several panes, or an earlier run) observed API access or another
// subscription: the session's own access is then ambiguous.
func contradicted(runs []ops.UsageSession, n, base ops.UsageSession, now int64) bool {
	for _, o := range runs {
		if o.NativeID == n.NativeID || base.StartedAt == nil || o.ObservedAt < *base.StartedAt || o.ObservedAt > now {
			continue
		}
		if o.AuthMode == "api" || o.AuthMode == "subscription" && o.AccountID != n.AccountID {
			return true
		}
	}
	return false
}

// markStoppedRuns ends the Claude run of a session whose SessionEnd hook was
// observed after its last status line, and that no later SessionStart (a
// resume) reopened. The pane can outlive the run; the run is still over.
//
// A harness process attested in this very report (live) is not that run: it
// was started after it, or began another conversation, and has not drawn a
// status line of its own yet. Its row is the one of the process, without the
// metrics, the identity and the time of the run before it.
func (s *Store) markStoppedRuns(ctx context.Context, report *ops.UsageReport, runs map[string]int, live map[int]ops.UsageSession) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(runs))
	for id := range runs {
		ids = append(ids, id)
	}
	filter, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT json_extract(body,'$.native_id') nid,
	  max(CASE WHEN json_extract(body,'$.kind')='session_stopped' THEN at END),
	  max(CASE WHEN json_extract(body,'$.kind')='session_started' THEN at END)
	 FROM usage_native_events WHERE at<=? AND json_extract(body,'$.kind') IN ('session_stopped','session_started')
	  AND json_extract(body,'$.native_id') IN (SELECT value FROM json_each(?)) GROUP BY nid`, report.ObservedAt, string(filter))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var native string
		var stopped, started sql.NullInt64
		if err := rows.Scan(&native, &stopped, &started); err != nil {
			return err
		}
		idx, ok := runs[native]
		if !ok || !stopped.Valid || started.Valid && started.Int64 > stopped.Int64 {
			continue
		}
		row := &report.Sessions[idx]
		// A status line drawn well after the stop belongs to a resumed run.
		if row.StartedAt == nil || stopped.Int64 < *row.StartedAt || row.ObservedAt > stopped.Int64+5000 {
			continue
		}
		if process, ok := live[idx]; ok {
			*row = process
			continue
		}
		at := stopped.Int64
		row.StoppedAt = &at
		row.ObservedAt = max(row.ObservedAt, at)
	}
	return rows.Err()
}

// mergeSessionLimits gives every session's row of one subscription account the
// same limits: each window merged across those sessions (ops.MergeUsageWindows)
// and the newest limits time among them. Whichever row the Hub keeps, an idle
// session's old reading cannot replace an active one's.
func mergeSessionLimits(rows map[string]ops.UsageAccount, now time.Time) {
	groups := map[string][]string{}
	for key, a := range rows {
		if a.AuthMode == "subscription" && a.Source == "claude-statusline" {
			// A window carried from another session can be the newer one.
			for _, w := range a.Windows {
				a.ObservedAt = max(a.ObservedAt, w.MeasuredAt)
			}
			rows[key] = a
			groups[a.ID+"\x00"+a.Plan] = append(groups[a.ID+"\x00"+a.Plan], key)
		}
	}
	for _, keys := range groups {
		if len(keys) < 2 {
			continue
		}
		slices.Sort(keys)
		readings := make([][]ops.UsageWindow, 0, len(keys))
		var latest int64
		for _, k := range keys {
			readings = append(readings, rows[k].DatedWindows())
			latest = max(latest, rows[k].ObservedAt)
		}
		merged := ops.MergeUsageWindows(now, readings...)
		for _, k := range keys {
			a := rows[k]
			a.Windows = slices.Clone(merged)
			a.ObservedAt = latest
			rows[k] = a
		}
	}
}

// keepAPIAccount gives a document without access evidence the API account its
// native session already had.
func keepAPIAccount(ctx context.Context, tx *sql.Tx, row *ops.UsageSession, r *ops.UsageReport) error {
	var body string
	var account sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT body,account FROM usage_native WHERE session_name=? AND native_id=?`, row.Name, row.NativeID).Scan(&body, &account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var old ops.UsageSession
	if json.Unmarshal([]byte(body), &old) != nil || old.AuthMode != "api" || old.AccountID == "" || !account.Valid {
		return nil
	}
	var a ops.UsageAccount
	if json.Unmarshal([]byte(account.String), &a) != nil || a.ID != old.AccountID {
		return nil
	}
	row.AuthMode, row.AccountID, row.Provider, row.CustomEndpoint = old.AuthMode, old.AccountID, old.Provider, old.CustomEndpoint
	a.ObservedAt, a.TimeSource = row.ObservedAt, row.TimeSource
	r.Accounts = []ops.UsageAccount{a}
	return nil
}

// keepLimitsTime dates a status line's account limits by the API response
// they came from, not by the status-line run. Claude Code re-runs the status
// line every few seconds in every session, idle ones too, each time with the
// rate limits of that session's last API response. A run that shows no new
// API activity of the same native session (the same API time, cost and last
// response) is a re-send: it keeps the time at which those limits were first
// seen, so an idle session never looks newer than an active one.
func keepLimitsTime(ctx context.Context, tx *sql.Tx, row ops.UsageSession, a *ops.UsageAccount, scope string) error {
	var body string
	var account sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT body,account FROM usage_native WHERE session_name=? AND native_id=?`, row.Name, row.NativeID).Scan(&body, &account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var old ops.UsageSession
	var previous nativeUsageAccount
	if json.Unmarshal([]byte(body), &old) != nil || !account.Valid || json.Unmarshal([]byte(account.String), &previous) != nil {
		return nil
	}
	if previous.ID != a.ID || previous.Plan != a.Plan || previous.Source != "claude-statusline" ||
		len(a.Windows) == 0 || len(previous.Windows) == 0 || previous.ClaudeScope != scope {
		return nil
	}
	// A new API response of a session the Worker already follows dates its
	// limits. The first sight of a session does not: it may have been idle.
	active, counted := apiActivity(old, row)
	if active {
		for i := range a.Windows {
			a.Windows[i].MeasuredAt, a.Windows[i].Basis = a.ObservedAt, ops.UsageBasisSession
		}
		return nil
	}
	// A missing counter cannot attest a new response. A window that says
	// more than the stored ones still can, for itself alone: every other
	// window keeps the age it had. Compare what the merged windows say, at
	// one time: expiry, a subset of old data or a reset reported a second
	// apart is no measurement.
	at := time.UnixMilli(a.ObservedAt)
	prior := ops.UndatedUsageWindows(previous.Windows)
	shown := ops.MergeUsageWindows(at, prior)
	saysMore := func(w ops.UsageWindow) bool {
		for _, p := range prior {
			if ops.SameUsageCycle(p, w) {
				w.ResetsAt = p.ResetsAt
			}
		}
		return slices.ContainsFunc(ops.MergeUsageWindows(at, prior, ops.UndatedUsageWindows([]ops.UsageWindow{w})), func(merged ops.UsageWindow) bool {
			return merged.UsedPercent != nil &&
				!slices.ContainsFunc(shown, func(s ops.UsageWindow) bool { return ops.SameUsageValue(s, merged) })
		})
	}
	measured := false
	for i := range a.Windows {
		w := &a.Windows[i]
		if !counted && saysMore(*w) {
			w.MeasuredAt, w.Basis, measured = a.ObservedAt, ops.UsageBasisSession, true
			continue
		}
		if previous.ObservedAt <= a.ObservedAt {
			w.MeasuredAt = previous.ObservedAt
		}
		for _, p := range previous.Windows {
			if p.MeasuredAt > 0 && p.MeasuredAt <= a.ObservedAt && ops.SameUsageValue(p, *w) {
				w.MeasuredAt, w.Basis = p.MeasuredAt, p.Basis
			}
		}
	}
	if !measured && previous.ObservedAt > 0 && previous.ObservedAt < a.ObservedAt {
		a.ObservedAt = previous.ObservedAt
	}
	return nil
}

// apiActivity compares what changes only when a session receives an API
// response, in two of its status lines: active when one of these counters
// moved, counted when both lines have one of them. A counter that only one
// line has says nothing: Claude Code leaves out the last response at times.
// The wall-clock duration grows while idle and is not part of it.
func apiActivity(old, now ops.UsageSession) (active, counted bool) {
	compare := func(known, same bool) {
		counted = counted || known
		active = active || known && !same
	}
	tokens := func(a, b *int64) { compare(a != nil && b != nil, a != nil && b != nil && *a == *b) }
	cost := func(a, b *float64) { compare(a != nil && b != nil, a != nil && b != nil && *a == *b) }
	tokens(old.APIDurationMS, now.APIDurationMS)
	cost(old.EstimatedCostUSD, now.EstimatedCostUSD)
	cost(old.CostUSD, now.CostUSD)
	if a, b := old.LastResponseUsage, now.LastResponseUsage; a != nil && b != nil {
		tokens(a.InputTokens, b.InputTokens)
		tokens(a.OutputTokens, b.OutputTokens)
		tokens(a.CacheReadTokens, b.CacheReadTokens)
		tokens(a.CacheWriteTokens, b.CacheWriteTokens)
	}
	return active, counted
}

// keepClaudeWindows merges the account windows that the newest status lines
// of the same verified account (any native session, same plan) reported into
// this one, per window (ops.MergeUsageWindows): Claude Code drops a window
// until it reads a new one, an idle session re-sends an old reading, and a
// capped account must not look uncapped. A carried window keeps its value and
// its reset time; once that time has passed it reads as reset (0% since the
// reset, reset time unchanged). It is never a fresh reading stamped with the
// time of this observation.
//
// It also returns the windows merged only from readings of operator-selected
// rows: a reading of an auto-discovered or older row may belong to another
// login.
func keepClaudeWindows(ctx context.Context, tx *sql.Tx, a *ops.UsageAccount, now time.Time, scope string) (explicit []ops.UsageWindow, err error) {
	if a.AuthMode != "subscription" {
		return a.Windows, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT account FROM usage_native WHERE json_extract(account,'$.id')=?
		AND coalesce(json_extract(account,'$.local_carried'),0)=0
		AND coalesce(json_extract(account,'$.local_claude_scope'),'')=? ORDER BY observed_at DESC LIMIT 16`, a.ID, scope)
	if err != nil {
		return nil, err
	}
	var previous []string
	for rows.Next() {
		var body sql.NullString
		if err := rows.Scan(&body); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if body.Valid {
			previous = append(previous, body.String)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	readings := [][]ops.UsageWindow{a.DatedWindows()}
	marked := [][]ops.UsageWindow{a.DatedWindows()}
	carrying := len(a.Windows) == 0
	var carriedAt int64
	for _, text := range previous {
		var old nativeUsageAccount
		if json.Unmarshal([]byte(text), &old) != nil || old.ID != a.ID || old.Source != "claude-statusline" || old.Plan != a.Plan || len(old.Windows) == 0 {
			continue // another plan: its limits no longer apply
		}
		if old.Explicit && len(old.ExplicitWindows) > 0 {
			marked = append(marked, ops.DateUsageWindows(old.ExplicitWindows, old.ObservedAt))
		}
		readings = append(readings, old.DatedWindows())
		carriedAt = max(carriedAt, old.ObservedAt)
	}
	explicit = a.Windows
	if len(marked) > 1 {
		explicit = ops.MergeUsageWindows(now, marked...)
	}
	if len(readings) > 1 {
		a.Windows = ops.MergeUsageWindows(now, readings...)
	}
	if len(a.Windows) > 0 {
		a.Source = "claude-statusline"
		if carrying && carriedAt > 0 {
			a.ObservedAt = min(a.ObservedAt, carriedAt)
		}
	}
	return explicit, nil
}
