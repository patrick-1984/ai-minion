package ops

import (
	"reflect"
	"strings"
)

const (
	OpUsageList       = "usage_list"
	OpUsageBucketList = "usage_bucket_list"
	OpUsageBucketSet  = "usage_bucket_set"
	OpWorkerUsage     = "worker_usage"
)

type WorkerUsageArgs struct {
	ClaudeQuota bool                `json:"claude_quota,omitempty"` // Hub-internal, with an account lease only
	Monitor     *UsageMonitorTarget `json:"monitor,omitempty"`      // internal monitor inspection only
	AfterEvent  int64               `json:"after_event,omitempty"`
	AccountID   string              `json:"account_id,omitempty"` // internal account lease only
	WorkerID    string              `json:"worker_id"`
	Inventory   bool                `json:"inventory,omitempty"`
	Fresh       bool                `json:"fresh,omitempty"` // request a cache bypass when Inventory is set
}

type UsageListArgs struct {
	Section          string `json:"section"` // sessions, accounts or workers
	WorkerID         string `json:"worker_id,omitempty"`
	BucketID         string `json:"bucket_id,omitempty"` // "unassigned" or a private bucket id
	SubscriptionOnly bool   `json:"subscription_only,omitempty"`
	// Recent adds to each subscription account how its allowances moved in the
	// last three hours. A page then holds fewer accounts.
	Recent bool   `json:"recent,omitempty"`
	After  string `json:"after,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	// LiveSession narrows the sessions section to the live (not ended) rows
	// of the session with this name on WorkerID, which it requires.
	LiveSession string `json:"live_session,omitempty"`
}

func (a UsageListArgs) Validate() error {
	if a.Section != "sessions" && a.Section != "accounts" && a.Section != "workers" && a.Section != "overview" && a.Section != "events" && a.Section != "history" {
		return invalid("section", "choose sessions, accounts, workers, overview, events or history")
	}
	if a.Limit < 0 || a.Limit > 200 {
		return invalid("limit", "choose 1 to 200")
	}
	for _, s := range []string{a.WorkerID, a.BucketID} {
		if !usageText(s, 128) {
			return invalid("filter", "invalid filter")
		}
	}
	for _, s := range []string{a.After} {
		// A session cursor holds a full sort key: Worker name, session name, ID.
		if !usageText(s, 1280) {
			return invalid("filter", "invalid filter")
		}
	}
	if a.LiveSession != "" && (a.Section != "sessions" || a.WorkerID == "" || !ValidSessionName(a.LiveSession)) {
		return invalid("live_session", "needs the sessions section, a worker_id and a valid session name")
	}
	if (a.SubscriptionOnly || a.Recent) && a.Section != "accounts" || a.BucketID != "" && a.Section == "workers" {
		return invalid("filter", "filter does not apply to this section")
	}
	return nil
}

type UsageSessionRow struct {
	DurationSource string `json:"duration_source,omitempty"`
	StopSource     string `json:"stop_source,omitempty"`
	UsageSession
	WorkerID    string `json:"worker_id"`
	NativeLabel string `json:"native_label,omitempty"`
	// AccountAlias is the name of the session's account, the same text as
	// UsageAccountRow.Alias of that account.
	AccountAlias string `json:"account_alias,omitempty"`
	LastSeen     int64  `json:"last_seen"` // successful full enumeration on this Worker for a live session
	BucketID     string `json:"bucket_id,omitempty"`
}

type UsageSource struct {
	WorkerID  string `json:"worker_id"`
	SessionID string `json:"session_id,omitempty"`
	Label     string `json:"label"`
}

// UsageForecast is the predicted percentage consumed at a horizon from
// UsageListResult.AsOf. A nil estimate has a reason and no risk colour.
type UsageForecast struct {
	Hours       int      `json:"hours"`
	UsedPercent *float64 `json:"used_percent"`
	Risk        string   `json:"risk,omitempty"` // green, amber, red
	Status      string   `json:"status"`         // estimated, if_unchanged, reset, stale, early, unknown
}

// UsageResetForecast projects an allowance's usage immediately before its
// current reset. It prefers six hours of comparable balance history, then
// the retained interval nearest to six hours, then the cycle average.
type UsageResetForecast struct {
	Status        string   `json:"status"`             // estimated, exhausted, insufficient_history, stale, reset, unknown
	Evidence      string   `json:"evidence,omitempty"` // measured, native_reported, if_unchanged
	LookbackHours int      `json:"lookback_hours"`
	Basis         string   `json:"basis,omitempty"` // six_hours, nearest_interval, cycle_average
	From          int64    `json:"from,omitempty"`
	To            int64    `json:"to,omitempty"`
	CoveredMS     int64    `json:"covered_ms,omitempty"`
	Partial       bool     `json:"partial,omitempty"`
	UsedPoints    *float64 `json:"used_points,omitempty"`
	UsedPercent   *float64 `json:"used_percent" openapi:"required,nullable"`
	DemandPercent *float64 `json:"demand_percent" openapi:"required,nullable"`
	Risk          string   `json:"risk,omitempty"` // green, red
}

// UsageLookback compares the measured change ending at the last reading
// with an even budget for the actual interval, not a calendar hour.
type UsageLookback struct {
	// When a native check returns the same balance, expose the date of
	// comparison without asserting a measured change in usage.
	ComparedAt  int64                `json:"compared_at,omitempty"`
	Hours       int                  `json:"hours"`
	Status      string               `json:"status"` // measured, reported, unchanged, reset_boundary, insufficient_history, unknown
	Observation *UsagePaceComparison `json:"observation,omitempty"`
}

type UsagePaceComparison struct {
	From              int64   `json:"from"`
	To                int64   `json:"to"`
	CoveredMS         int64   `json:"covered_ms"`
	UsedPoints        float64 `json:"used_points"`
	ExpectedPoints    float64 `json:"expected_points"`
	BudgetDeltaPoints float64 `json:"budget_delta_points"`
	PaceDeltaPercent  float64 `json:"pace_delta_percent"`
	Pace              string  `json:"pace"`
}

// UsageNativeCheck describes the latest matching result of an authorized
// native query. A repeat can be cached. Its estimates and changes in returned
// values are not new measurements or evidence for a monitor.
type UsageNativeCheck struct {
	WorkerID            string          `json:"worker_id"`
	CheckedAt           int64           `json:"checked_at"`
	ExpectedUsedPercent *float64        `json:"expected_used_percent"`
	BudgetDeltaPoints   *float64        `json:"budget_delta_points"`
	PaceDeltaPercent    *float64        `json:"pace_delta_percent"`
	Pace                string          `json:"pace"`
	Forecasts           []UsageForecast `json:"forecasts,omitempty"`
	Lookbacks           []UsageLookback `json:"lookbacks,omitempty"`
}

// UsageWindowInsight belongs to one window of an authorized account row,
// at the same index. It is never accepted from a Worker as a measurement.
type UsageWindowInsight struct {
	MetricWindow        string              `json:"metric_window,omitempty"` // opaque OpenTelemetry allowance key
	NativeCheck         *UsageNativeCheck   `json:"native_check,omitempty"`
	ResetForecast       *UsageResetForecast `json:"reset_forecast,omitempty"`
	Reading             string              `json:"reading"` // current, older, reset, unknown
	ExpectedUsedPercent *float64            `json:"expected_used_percent"`
	BudgetDeltaPoints   *float64            `json:"budget_delta_points"`
	Lookbacks           []UsageLookback     `json:"lookbacks"`
	MeasuredAt          int64               `json:"measured_at"`
	ResetInMS           *int64              `json:"reset_in_ms"`
	ElapsedPercent      *float64            `json:"elapsed_percent"`
	WeekPositionPercent *float64            `json:"week_position_percent,omitempty"`
	PaceDeltaPercent    *float64            `json:"pace_delta_percent"`
	Pace                string              `json:"pace"`            // too_fast, too_slow, on_target, exhausted, stale, early, unknown
	Basis               string              `json:"basis,omitempty"` // cycle_average, recent_trend, exhausted
	Forecasts           []UsageForecast     `json:"forecasts"`
}

type UsageAccountRow struct {
	MetricAccount  string               `json:"metric_account,omitempty"` // opaque OpenTelemetry account key
	WorkerShortID  string               `json:"worker_short_id,omitempty"`
	WorkerName     string               `json:"worker_name,omitempty"`
	WindowInsights []UsageWindowInsight `json:"window_insights,omitempty"`
	PlanLabel      string               `json:"plan_label,omitempty"`
	PlanDetail     string               `json:"plan_detail,omitempty"`
	// Alias is the name of the account. An individual account has one name for
	// everyone who can see it, set by the person who set up the account.
	Alias string `json:"alias,omitempty"`
	// AliasEditable: the caller set up this account and may change its name
	// (usage_account_set with description).
	AliasEditable bool `json:"alias_editable,omitempty"`
	// AliasPrivate: the name is, or would be, the caller's own and nobody else
	// sees it. That is the label of a row that groups the API-key or
	// custom-endpoint sessions of several people, and, together with
	// AliasEditable, the account owner's old private label until they save a
	// name for everyone.
	AliasPrivate bool            `json:"alias_private,omitempty"`
	Position     int             `json:"position"`
	Sources      []UsageSource   `json:"sources,omitempty"`
	Collector    *UsageCollector `json:"collector,omitempty"`
	UsageAccount
	WorkerID string `json:"worker_id"` // origin of the most recent authorized observation
	BucketID string `json:"bucket_id,omitempty"`
	// Totals sums the sessions of an API-key or custom-endpoint account (set
	// for no other kind): the sessions the Sessions view lists, running or
	// ended within the retention window.
	Totals *UsageAccountTotals `json:"totals,omitempty"`
	// Recent is how the allowances moved in the last three hours (set with
	// the argument recent).
	Recent *UsageRecent `json:"recent,omitempty"`
}

// UsageRecent divides the last hours into slots of equal length, the oldest
// first. The last slot is still running.
type UsageRecent struct {
	From    int64               `json:"from"`
	Until   int64               `json:"until"`
	SlotMS  int64               `json:"slot_ms"`
	Windows []UsageRecentWindow `json:"windows,omitempty"`
	// WorkUSD is the estimated API price of what the visible Claude Code
	// sessions of the account did in each slot. It moves with every response,
	// while a provider reports whole percentages. Absent when no session
	// reported a price.
	WorkUSD []float64 `json:"work_usd,omitempty"`
}

type UsageRecentWindow struct {
	Scope      string            `json:"scope"`
	Unit       string            `json:"unit,omitempty"`
	Period     string            `json:"period"`
	DurationMS *int64            `json:"duration_ms"`
	Slots      []UsageRecentSlot `json:"slots"`
}

// UsageRecentSlot is the balance at the end of a slot. A slot that was checked
// and gained nothing is known to be unchanged; one that was not checked shows
// the balance known before it.
type UsageRecentSlot struct {
	Used    *float64 `json:"used,omitempty"`
	Checked bool     `json:"checked,omitempty"`
	Gained  float64  `json:"gained,omitempty"` // percentage points used since the last known balance
	Reset   bool     `json:"reset,omitempty"`  // a new cycle began
}

// UsageAccountTotals is the sum of one account's sessions. A sum is nil when no
// session reported that counter, so unknown stays distinct from zero. The
// plain fields are the history: running sessions and those that ended within
// the retention window (90 days). The Live fields count only the sessions
// that are still running, so history is never read as current spend.
type UsageAccountTotals struct {
	Sessions             int      `json:"sessions"`
	InputTokens          *int64   `json:"input_tokens"`
	OutputTokens         *int64   `json:"output_tokens"`
	CostUSD              *float64 `json:"cost_usd"`
	EstimatedCostUSD     *float64 `json:"estimated_cost_usd"`
	LiveSessions         int      `json:"live_sessions"`
	LiveInputTokens      *int64   `json:"live_input_tokens"`
	LiveOutputTokens     *int64   `json:"live_output_tokens"`
	LiveCostUSD          *float64 `json:"live_cost_usd"`
	LiveEstimatedCostUSD *float64 `json:"live_estimated_cost_usd"`
}

// UsageProfileSummary counts current subscription sessions of one harness
// and account on a single authorized Worker. An unverified name stays empty.
type UsageProfileSummary struct {
	Harness      string `json:"harness"`
	NativeLabel  string `json:"native_label,omitempty"`
	AccountAlias string `json:"account_alias,omitempty"` // the name of the account, as in UsageAccountRow.Alias
	Sessions     int    `json:"sessions"`
}

type UsageWorkerRow struct {
	Profiles        []UsageProfileSummary `json:"profiles,omitempty"`
	ProfilesOmitted int                   `json:"profiles_omitted,omitempty"`
	LastIssue       string                `json:"last_issue,omitempty"`
	InventoryAt     *int64                `json:"inventory_at"`
	Online          bool                  `json:"online"`
	Status          string                `json:"status"` // ready, waiting, offline, unsupported, registration_required, unavailable

	ID         string         `json:"id"`
	Name       string         `json:"name"`
	ObservedAt *int64         `json:"observed_at"`
	Inventory  []UsageHarness `json:"inventory"`
	// HarnessUpdates is the Worker's last reported record of its scheduled
	// harness updates (harness_updates), absent before the first report.
	HarnessUpdates *HarnessUpdatesResult `json:"harness_updates,omitempty"`
	// HarnessUpdatesAt is when the Hub received that record.
	HarnessUpdatesAt *int64 `json:"harness_updates_at,omitempty"`
	// HarnessUpdatesOff is the Hub's per-Worker switch: true when an
	// administrator or the owner turned the scheduled updates off.
	HarnessUpdatesOff bool `json:"harness_updates_off,omitempty"`
}

type UsageEventRow struct {
	SessionName string `json:"session_name,omitempty"`
	UsageEvent
	WorkerID string `json:"worker_id"`
}
type UsageHistoryRow struct {
	SessionName string        `json:"session_name,omitempty"`
	SessionID   string        `json:"session_id"`
	WorkerID    string        `json:"worker_id"`
	Hour        int64         `json:"hour"` // UTC hour start, milliseconds
	ObservedAt  int64         `json:"observed_at"`
	Counters    UsageCounters `json:"counters"` // latest cumulative snapshot of this interval
}

type UsageListResult struct {
	Monitors []UsageMonitor    `json:"monitors,omitempty"`
	Events   []UsageEventRow   `json:"events,omitempty"`
	History  []UsageHistoryRow `json:"history,omitempty"`
	Overview *UsageOverview    `json:"overview,omitempty"`
	Version  int               `json:"version"`
	AsOf     int64             `json:"as_of"`
	Sessions []UsageSessionRow `json:"sessions,omitempty"`
	Accounts []UsageAccountRow `json:"accounts,omitempty"`
	Workers  []UsageWorkerRow  `json:"workers,omitempty"`
	Next     string            `json:"next,omitempty"`
}

type UsageBucket struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Position  int      `json:"position"`
	Nominated []string `json:"nominated,omitempty"` // "user" and/or "domain": where this bucket is published
	// Visibility is who may read the bucket's aggregate statistics:
	// "private" (only you) or "hub" (every signed-in user of this Hub).
	Visibility string `json:"visibility"`
}

// Values of UsageBucket.Visibility.
const (
	UsageBucketPrivate = "private"
	UsageBucketHub     = "hub"
)

type UsageBucketListArgs struct{}
type UsageBucketListResult struct {
	Buckets []UsageBucket `json:"buckets"`
	// AllowRepublish is your own setting: whether buckets published by
	// someone else may include observations of your sessions and accounts.
	AllowRepublish bool `json:"allow_republish"`
}

type UsageBucketSetArgs struct {
	Action    string   `json:"action"` // save, delete, assign
	Kind      string   `json:"kind"`
	BucketID  string   `json:"bucket_id,omitempty"` // empty on assign removes membership
	Label     string   `json:"label,omitempty"`
	Position  int      `json:"position,omitempty"`
	Members   []string `json:"members,omitempty"`    // canonical member IDs
	WorkerIDs []string `json:"worker_ids,omitempty"` // all visible members on these Workers
	All       bool     `json:"all,omitempty"`
	// Visibility on save: "private" or "hub"; empty keeps the current value
	// (a new bucket is private). A save of an existing bucket with a
	// visibility and no label changes only the visibility.
	Visibility string `json:"visibility,omitempty"`
}

func (a UsageBucketSetArgs) Validate() error {
	if a.Visibility != "" && a.Visibility != UsageBucketPrivate && a.Visibility != UsageBucketHub {
		return invalid("visibility", "choose private or hub")
	}
	if a.Kind != "session" && a.Kind != "provider" {
		return invalid("kind", "choose session or provider")
	}
	if !usageText(a.BucketID, 128) {
		return invalid("bucket_id", "invalid id")
	}
	if a.Position < 0 || a.Position > 1000000 {
		return invalid("position", "out of range")
	}
	switch a.Action {
	case "save":
		// An existing bucket's visibility alone changes without a label.
		if a.BucketID != "" && a.Visibility != "" && a.Label == "" {
			break
		}
		if strings.TrimSpace(a.Label) == "" || !usageText(a.Label, 80) {
			return invalid("label", "a name of at most 80 bytes is required")
		}
	case "delete":
		if a.BucketID == "" {
			return invalid("bucket_id", "is required")
		}
	case "assign":
		if len(a.Members) > 512 || len(a.WorkerIDs) > 256 || !a.All && len(a.Members)+len(a.WorkerIDs) == 0 {
			return invalid("members", "select all, workers, or up to 512 identities")
		}
		for _, id := range a.Members {
			if !usageIDValid(id) {
				return invalid("members", "invalid identity")
			}
		}
		for _, id := range a.WorkerIDs {
			if !usageText(id, 128) || id == "" {
				return invalid("worker_ids", "invalid Worker id")
			}
		}
	default:
		return invalid("action", "choose save, delete or assign")
	}
	return nil
}

// OpUsageSharedList lists the buckets shared with everyone on the Hub.
const OpUsageSharedList = "usage_shared_list"

type UsageSharedListArgs struct{}

// UsageSharedBucket is one shared bucket: the same aggregate slot a
// nomination publishes to Workers (slot scope "hub"). It names no owner.
type UsageSharedBucket struct {
	Yours bool         `json:"yours,omitempty"` // the caller's own bucket
	Slot  UsageSlotDoc `json:"slot"`
}

type UsageSharedListResult struct {
	GeneratedAt int64               `json:"generated_at"`
	Buckets     []UsageSharedBucket `json:"buckets"`
	// Truncated is true when more buckets are shared than one read returns.
	Truncated bool `json:"truncated,omitempty"`
}

type UsageBucketSetResult struct {
	ID      string `json:"id,omitempty"`
	Updated int64  `json:"updated"`
}

func init() {
	read := MustActionSet(ActionRead)
	Register(Op{Name: OpUsageList, Summary: "Read authorized Worker, session or account usage statistics, including metadata for unshared sessions on your Workers.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[UsageListArgs](), Result: reflect.TypeFor[UsageListResult]()})
	Register(Op{Name: OpUsageBucketList, Summary: "List your private usage buckets.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[UsageBucketListArgs](), Result: reflect.TypeFor[UsageBucketListResult]()})
	Register(Op{Name: OpUsageSharedList, Summary: "Read the usage buckets their owners made visible to everyone on this Hub: label, kind and aggregate meters only; no owner, session names, folders, account labels or member ids.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[UsageSharedListArgs](), Result: reflect.TypeFor[UsageSharedListResult]()})
	Register(Op{Name: OpUsageBucketSet, Summary: "Save, reorder, delete or assign members to your usage buckets, and set who may read a bucket's statistics (visibility private or hub).", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, Args: reflect.TypeFor[UsageBucketSetArgs](), Result: reflect.TypeFor[UsageBucketSetResult]()})
	Register(Op{Name: OpWorkerUsage, Summary: "Read registered Worker usage metadata and optionally refresh its installed harness inventory.", Scope: ScopeWorker, Actions: read, Args: reflect.TypeFor[WorkerUsageArgs](), Result: reflect.TypeFor[UsageReport]()})
}

const OpUsageCollectorSet = "usage_collector_set"

type UsageCollectorSetArgs struct {
	Start     bool   `json:"start,omitempty"` // queue one native query at first eligible instant
	AccountID string `json:"account_id"`
	WorkerID  string `json:"worker_id,omitempty"`  // empty restores automatic election
	SessionID string `json:"session_id,omitempty"` // passive metric source, never a console target
	// KeepSource queues the query against the source already saved for the
	// account, read in the same transaction; WorkerID and SessionID are ignored.
	// A Refresh uses it so a stale page cannot revert the saved collector.
	KeepSource bool `json:"keep_source,omitempty"`
}

func (a UsageCollectorSetArgs) Validate() error {
	if a.KeepSource {
		if a.WorkerID != "" || a.SessionID != "" || !usageIDValid(a.AccountID) {
			return invalid("collector", "keep_source takes only an account")
		}
		return nil
	}
	if a.Start && a.SessionID != "" {
		return invalid("start", "select a Worker or automatic election for a native background query")
	}
	if !usageIDValid(a.AccountID) || a.SessionID != "" && (!usageIDValid(a.SessionID) || a.WorkerID == "") || !usageText(a.WorkerID, 128) {
		return invalid("collector", "invalid account, Worker or session")
	}
	return nil
}

type UsageCollector struct {
	LastProbe        *int64 `json:"last_probe,omitempty"` // last attempt, independent of successful provider data
	CanStart         bool   `json:"can_start"`
	Mode             string `json:"mode"` // native_background or passive_events
	PreferredWorker  string `json:"preferred_worker,omitempty"`
	PreferredSession string `json:"preferred_session,omitempty"`
	ActiveWorker     string `json:"active_worker,omitempty"`
	Status           string `json:"status"`
	NextDue          *int64 `json:"next_due"`
	LastSuccess      *int64 `json:"last_success"`
}

func init() {
	Register(Op{Name: OpUsageCollectorSet, Summary: "Choose an available Worker or passive session source for this subscription account.", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, Args: reflect.TypeFor[UsageCollectorSetArgs](), Result: reflect.TypeFor[UsageCollector]()})
}

const OpUsageAccountSet = "usage_account_set"

// UsageAccountSetArgs changes the name of an account for everyone who can see
// it and the caller's own order.
type UsageAccountSetArgs struct {
	AccountID string `json:"account_id"`
	// Description is the name everyone sees who can see this account; nil
	// keeps it and an empty text removes it. Only the person who set up the
	// account may change it.
	Description *string `json:"description,omitempty"`
	// DescriptionIfUnset applies Description only while no name was saved for
	// everyone. A form that was opened before the first save uses it, so it
	// cannot replace a newer name.
	DescriptionIfUnset bool `json:"description_if_unset,omitempty"`
	// Label is the caller's private name for a row that groups the API-key or
	// custom-endpoint sessions of several people. It never changes the name of
	// any other account: a text that is not in use there is refused.
	Label    string `json:"label"`
	Position int    `json:"position"` // the caller's own order, 0 is automatic
}

func (a UsageAccountSetArgs) Validate() error {
	if !usageIDValid(a.AccountID) || !usageText(a.Label, 80) || a.Description != nil && !usageText(*a.Description, 80) || a.Position < 0 || a.Position > 1000000 {
		return invalid("account", "invalid account name, identity or position")
	}
	return nil
}

// ErrUsageAccountLabel refuses a private name for an account whose name is
// shared, ErrUsageAccountGroup a shared name for a row that is not one account.
var (
	ErrUsageAccountLabel = invalid("label", "everyone who can see this account sees the same name: send it as description (on an open Usage page, reload first)")
	ErrUsageAccountGroup = invalid("description", "this row groups the sessions of several people: send your own private name as label")
)

func init() {
	addMemberDocs(map[string]map[string]string{OpUsageAccountSet: {
		"description":          "The name of the account for everyone who can see it, at most 80 bytes. Only the person who set up the account can change it. Leave it out to keep the name, or send an empty text to remove it.",
		"description_if_unset": "Use the description only when no name was saved for everyone before.",
		"label":                "Your private name for a row that groups the API-key or custom-endpoint sessions of several people. For any other account use the description.",
		"position":             "Your own order: 1 to 1000000, lower first. 0, also when you leave it out, is automatic.",
	}})
	Register(Op{Name: OpUsageAccountSet, Summary: "Set the name of a provider account you set up, for everyone who can see the account, and your own order.", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, Args: reflect.TypeFor[UsageAccountSetArgs](), Result: reflect.TypeFor[UsageAccountSetArgs]()})
}

const (
	OpUsageNominationSet    = "usage_nomination_set"
	OpUsageNominationList   = "usage_nomination_list"
	OpUsagePublicationSet   = "usage_publication_set"
	UsageScopeUser          = "user"
	UsageScopeDomain        = "domain"
	UsageNominationNominate = "nominate"
	UsageNominationClear    = "clear"
)

// UsageNominationSetArgs publishes one of your own buckets to Workers or
// withdraws a slot. Scope user shows the bucket on your own Workers; scope
// domain shows it on every Worker of the Hub and needs the manage permission
// of an administrator. A domain clear needs no bucket: any such administrator
// can clear the slot another one filled. A bucket_id on a clear is a
// precondition: the slot is cleared only while that bucket still holds it.
type UsageNominationSetArgs struct {
	Action   string `json:"action"` // nominate or clear
	Scope    string `json:"scope"`  // user or domain
	Kind     string `json:"kind"`   // session or provider
	BucketID string `json:"bucket_id,omitempty"`
}

func (a UsageNominationSetArgs) Validate() error {
	if a.Scope != UsageScopeUser && a.Scope != UsageScopeDomain {
		return invalid("scope", "choose user or domain")
	}
	if a.Kind != "session" && a.Kind != "provider" {
		return invalid("kind", "choose session or provider")
	}
	if !usageText(a.BucketID, 128) {
		return invalid("bucket_id", "invalid id")
	}
	switch a.Action {
	case UsageNominationNominate:
		if a.BucketID == "" {
			return invalid("bucket_id", "is required")
		}
	case UsageNominationClear:
	default:
		return invalid("action", "choose nominate or clear")
	}
	return nil
}

type UsageNominationSetResult struct {
	Changed bool `json:"changed"`
	// Replaced is true when a different bucket held the slot before.
	Replaced bool `json:"replaced,omitempty"`
}

// UsageDomainSlot is one Hub-wide published slot with who put it there.
type UsageDomainSlot struct {
	Kind          string `json:"kind"`
	BucketID      string `json:"bucket_id"`
	Label         string `json:"label"`
	PublisherID   string `json:"publisher_id"`
	PublisherName string `json:"publisher_name"`
	UpdatedBy     string `json:"updated_by"`
	UpdatedAt     int64  `json:"updated_at"`
}

type UsageNominationListArgs struct{}
type UsageNominationListResult struct {
	Domain []UsageDomainSlot `json:"domain"`
}

// UsagePublicationSetArgs is the source owner's permission, default off.
type UsagePublicationSetArgs struct {
	AllowRepublish bool `json:"allow_republish"`
}

func init() {
	Register(Op{Name: OpUsageNominationSet, Summary: "Publish one of your usage buckets to your Workers, or to every Worker of the Hub (administrators with manage), or withdraw a slot.", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, Args: reflect.TypeFor[UsageNominationSetArgs](), Result: reflect.TypeFor[UsageNominationSetResult]()})
	Register(Op{Name: OpUsageNominationList, Summary: "Administrators: show the Hub-wide published usage slots and who published them.", Scope: ScopeHub, Actions: MustActionSet(ActionManage), Args: reflect.TypeFor[UsageNominationListArgs](), Result: reflect.TypeFor[UsageNominationListResult]()})
	Register(Op{Name: OpUsagePublicationSet, Summary: "Allow or refuse that buckets published by others include observations of your own sessions and accounts (default refuse).", Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Mutates: true, Args: reflect.TypeFor[UsagePublicationSetArgs](), Result: reflect.TypeFor[UsagePublicationSetArgs]()})
}

// ErrUsageCursor is the error of a session cursor that this Hub did not issue.
var ErrUsageCursor = invalid("after", "invalid cursor")
