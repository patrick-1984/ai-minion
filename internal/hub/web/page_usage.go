package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // The minimal Hub image need not contain the IANA database.
	"unicode"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

const usagePath = "/usage"

// Keep the clock consistent across Workers, page fragments and clients.
// Use the date of the reading to choose the correct daylight saving offset.
var usageZone = func() *time.Location {
	zone, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		panic(err) // The zone is included in the embedded database.
	}
	return zone
}()

type usageView struct {
	Label, URL string
	Current    bool
}

type usagePage struct {
	Section, WorkerID, BucketID, Kind, NextURL, RefreshURL, ForUser, Notice string
	Private, Admin                                                          bool
	Buckets                                                                 []ops.UsageBucket
	Workers                                                                 []ops.WorkerInfo
	Rows                                                                    ops.UsageListResult
	Accounts                                                                []usageAccountCard
	Views, SessionViews                                                     []usageView
	BucketCards                                                             []usageBucketCard
	DomainSlots                                                             []usageDomainSlotView
	DomainUnavailable, AllowRepublish                                       bool
	Preview                                                                 usagePreview
	// Shared holds the buckets their owners made visible to everyone on
	// this Hub, as read-only aggregate slots.
	Shared usagePreview
	usageMonitors
	// ExporterMissing names the Workers with Claude Code but without the
	// Minion exporter; ExporterInstalled is true when any Worker has it.
	ExporterMissing   []string
	ExporterInstalled bool
	exporterAbsent    map[string]bool
	// exporterSeen holds, per Worker with an installed exporter, the time
	// its inventory reported that state.
	exporterSeen map[string]int64
	// ExporterRestart marks Workers that have a Claude Code session that has
	// never reported and started before the Worker reported the exporter as
	// installed: that session needs a restart.
	ExporterRestart map[string]bool
}

// usageExporterCommand installs the Claude Code usage exporter on a Worker.
const usageExporterCommand = "minion worker config usage integrate claude"

// StaleReason says why an Anthropic subscription card is stale.
func (p usagePage) staleWhy(c usageAccountCard) string {
	if c.Freshness != "Older reading" || c.Account.Provider != "Anthropic" || c.Account.AuthMode != "subscription" {
		return ""
	}
	if c.Account.Source == "claude-usage" {
		return "The last changed Claude Code quota was read on " + p.Time(&c.Account.ObservedAt) + ". A repeated value may come from the local cache."
	}
	return "No running Claude Code session of this account has reported since " + p.Time(&c.Account.ObservedAt) + "."
}

func (p usagePage) ExporterCommand() string { return usageExporterCommand }

// ExporterAbsentOn reports whether the Worker has Claude Code without the
// Minion exporter, so a session hint names the command only where it helps.
func (p usagePage) ExporterAbsentOn(workerID string) bool { return p.exporterAbsent[workerID] }

// ClaudeSilent reports whether a Claude session has never reported any
// exporter data (model, context, cost or tokens).
func (p usagePage) ClaudeSilent(s ops.UsageSessionRow) bool {
	c := s.UsageCounters
	return s.Harness == "claude" && s.Model == "" && len(s.Models) == 0 && c.ContextTokens == nil && c.EstimatedCostUSD == nil &&
		c.InputTokens == nil && c.OutputTokens == nil && c.CostUSD == nil && s.LastResponseUsage == nil && len(s.Windows) == 0
}

// NeedsRestart reports whether a running, silent Claude session started
// before its Worker reported the exporter as installed. A session that
// reports, or that started later, gets no restart advice.
func (p usagePage) NeedsRestart(s ops.UsageSessionRow) bool {
	seen, ok := p.exporterSeen[s.WorkerID]
	return ok && s.StoppedAt == nil && s.StartedAt != nil && *s.StartedAt < seen && p.ClaudeSilent(s)
}

// noteExporters records which Workers lack the Claude exporter, from the
// harness inventories the Workers reported.
func (p *usagePage) noteExporters(workers []ops.UsageWorkerRow) {
	p.ExporterMissing, p.ExporterInstalled, p.exporterAbsent, p.exporterSeen = nil, false, map[string]bool{}, map[string]int64{}
	for _, w := range workers {
		for _, h := range w.Inventory {
			if h.Name != "claude" || h.Status != "installed" {
				continue
			}
			switch h.Exporter {
			case ops.UsageExporterAbsent:
				p.ExporterMissing = append(p.ExporterMissing, p.WorkerName(w.ID))
				p.exporterAbsent[w.ID] = true
			case ops.UsageExporterInstalled:
				p.ExporterInstalled = true
				if w.InventoryAt != nil {
					p.exporterSeen[w.ID] = *w.InventoryAt
				}
			}
		}
	}
}

type usageAccountDisplay struct {
	ForUser, Section, WorkerID, BucketID string
}

type usageAccountCard struct {
	Display              *usageAccountDisplay
	SourceWorker         string
	Account              ops.UsageAccountRow
	Observed             template.HTML
	Freshness            string
	LimitNote, LimitHelp string
	// RefreshWorker is the Worker whose report the account's Refresh asks for.
	RefreshWorker   string
	Windows         []usageWindowView
	LiveWindows     []usageWindowView
	StaleWhy        string
	NoFiveHourLimit bool
	// FiveHourUnknown: the account shows no 5-hour window, but no recent
	// active report confirms that its plan has none.
	FiveHourUnknown bool
	Recent          *usageRecentView
}

type usageWindowView struct {
	ExampleUsed, ExampleBudget, ExampleRate       string
	RecheckedAt, OriginalBudget                   string
	BudgetText, Expected, ReadingNote             string
	Lookbacks                                     []usageLookbackView
	HasHistory                                    bool
	WeekPosition, WeekText, ResetIn               string
	Rate, RateState, ForecastBasis                string
	Forecasts                                     []usageForecastView
	ResetForecast                                 *usageResetForecastView
	Spark                                         *usageSpark // on the overview only
	ResetBrief                                    string
	Measured                                      string
	Brief, Bar                                    string
	Title, Scope, Period, Used, Pace, Reset, Tone string
	Elapsed, Projected, Unit, RemainingPercent    string
}

const usageLimitPreviewSize = 3

func (c usageAccountCard) PreviewWindows() []usageWindowView {
	return c.LiveWindows[:min(len(c.LiveWindows), usageLimitPreviewSize)]
}

func (c usageAccountCard) MoreWindows() int {
	return max(0, len(c.LiveWindows)-usageLimitPreviewSize)
}

func (p usagePage) At(ms int64) string { return p.Time(&ms) }

func (p usagePage) Time(ms *int64) string {
	if ms == nil || *ms == 0 {
		return "Unknown"
	}
	return time.UnixMilli(*ms).In(usageZone).Format("2 Jan 2006, 15:04 MST")
}

func (p usagePage) Millis(ms int64) string { return p.Time(&ms) }

// Checked and CheckedMs render a moment of a check as a <time> element.
func (p usagePage) Checked(ms *int64) template.HTML {
	if ms == nil || *ms == 0 {
		return "Never"
	}
	stamp := time.UnixMilli(*ms).In(usageZone).Format(time.RFC3339)
	return template.HTML(`<time datetime="` + stamp + `" data-usage-time>` + p.Time(ms) + `</time>`)
}

func (p usagePage) CheckedMs(ms int64) template.HTML { return p.Checked(&ms) }

// LastChecked is the newest observation of the data on display, not the
// moment the Hub read its store: a page load never counts as a check. It is
// nil when the scope has no observation.
func (p usagePage) LastChecked() *int64 {
	var newest int64
	note := func(ms int64) { newest = max(newest, ms) }
	for _, a := range p.Accounts {
		note(a.CheckTime())
	}
	for _, a := range p.Rows.Accounts {
		note(a.ObservedAt)
	}
	for _, s := range p.Rows.Sessions {
		note(s.ObservedAt)
		note(s.LastSeen)
	}
	for _, e := range p.Rows.Events {
		note(e.ObservedAt)
	}
	for _, h := range p.Rows.History {
		note(h.ObservedAt)
	}
	for _, w := range p.Rows.Workers {
		if w.ObservedAt != nil {
			note(*w.ObservedAt)
		}
		if w.InventoryAt != nil {
			note(*w.InventoryAt)
		}
	}
	if newest == 0 {
		return nil
	}
	return &newest
}

func (p usagePage) Percent(n *float64) string {
	if n == nil {
		return "Unknown"
	}
	return fmt.Sprintf("%.1f%%", *n)
}

func (p usagePage) Number(n *int64) string {
	if n == nil {
		return "Unknown"
	}
	return strconv.FormatInt(*n, 10)
}

func (p usagePage) Dollars(v *float64) string {
	if v == nil {
		return "Unknown"
	}
	return fmt.Sprintf("$%.4f", *v)
}

func (p usagePage) Duration(v *int64) string {
	if v == nil {
		return "Unknown"
	}
	return (time.Duration(*v) * time.Millisecond).Round(time.Second).String()
}

func (p usagePage) Period(kind string, ms *int64) string {
	label := usageLabel(kind)
	if ms == nil {
		return label
	}
	hours := float64(*ms) / 3600000
	if hours >= 24 && *ms%86400000 == 0 {
		return fmt.Sprintf("%g days · %s", hours/24, label)
	}
	if hours >= 1 {
		return fmt.Sprintf("%g hours · %s", hours, label)
	}
	return fmt.Sprintf("%g minutes · %s", float64(*ms)/60000, label)
}

// usageWindowTitle combines the provider's allowance and its period.
func usageWindowTitle(provider string, w ops.UsageWindow) string {
	name := ops.UsageLimitName(w.DurationMS, w.Period)
	if ops.UsageProvider(provider) == "Anthropic" {
		switch w.Scope {
		case "general", "five_hour", "weekly", "seven_day":
			return "All models \u00b7 " + name
		case "seven_day_opus":
			return "Opus models \u00b7 Weekly limit"
		case "seven_day_sonnet":
			return "Sonnet models \u00b7 Weekly limit"
		case "seven_day_oauth_apps":
			return "OAuth apps \u00b7 Weekly limit"
		}
		if model, ok := strings.CutPrefix(w.Scope, "model "); ok && model != "" {
			return model + " \u00b7 " + name
		}
	}
	switch strings.ToLower(w.Scope) {
	case "", "general", "primary", "secondary", "codex.primary", "codex.secondary", "codex", "five_hour", "weekly", "seven_day":
		return name
	}
	return w.Scope + " · " + name
}

func (p usagePage) LimitGroupTitle(g ops.UsageWindowGroup) string {
	return usageWindowTitle(g.Provider, ops.UsageWindow{Scope: g.Scope, Period: g.Period, DurationMS: g.DurationMS})
}

func usageLabel(value string) string {
	if value == "" {
		return "Unknown"
	}
	v := strings.NewReplacer("_", " ", "-", " ").Replace(value)
	first, size := utf8.DecodeRuneInString(v)
	return string(unicode.ToUpper(first)) + v[size:]
}

func (p usagePage) Label(value string) string { return usageLabel(value) }

func (p usagePage) Access(value string) string {
	switch value {
	case "api":
		return "API key"
	case "subscription":
		return "Subscription"
	case "mixed":
		return "Multiple access methods"
	default:
		return usageLabel(value)
	}
}

func (p usagePage) Harness(value string) string {
	switch value {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "gemini":
		return "Gemini CLI"
	case "opencode":
		return "OpenCode"
	case "qwen":
		return "Qwen Code"
	case "cline":
		return "Cline"
	default:
		return usageLabel(value)
	}
}

type usageFact struct{ Label, Value string }

func (p usagePage) Counters(c ops.UsageCounters) []usageFact {
	facts := []usageFact{
		{"Input tokens", p.Number(c.InputTokens)},
		{"Output tokens", p.Number(c.OutputTokens)},
		{"Cache read / write", p.Number(c.CacheReadTokens) + " / " + p.Number(c.CacheWriteTokens)},
		{"Reasoning tokens", p.Number(c.ReasoningTokens)},
		{"Context / limit", p.Number(c.ContextTokens) + " / " + p.Number(c.ContextLimit)},
		{"Duration", p.Duration(c.DurationMS)},
		{"Reported cost", p.Dollars(c.CostUSD)},
		{"Estimated cost", p.Dollars(c.EstimatedCostUSD)},
		{"Tasks / subagents", p.Number(c.Tasks) + " / " + p.Number(c.Subagents)},
	}
	if c.APIDurationMS != nil {
		facts = append(facts, usageFact{"API wait", p.Duration(c.APIDurationMS)})
	}
	if c.LinesAdded != nil || c.LinesRemoved != nil {
		facts = append(facts, usageFact{"Lines added / removed", p.Number(c.LinesAdded) + " / " + p.Number(c.LinesRemoved)})
	}
	if c.CacheRequests != nil || c.CacheMisses != nil {
		facts = append(facts, usageFact{"Main conversation cache requests / misses", p.Number(c.CacheRequests) + " / " + p.Number(c.CacheMisses)})
	}
	if c.CacheHitRatio != nil {
		percent := 100 * *c.CacheHitRatio
		facts = append(facts, usageFact{"Main conversation cache hit ratio", p.Percent(&percent)})
	}
	return facts
}

// SessionCounters is [usagePage.Counters] for a session row, with the two
// values that mislead when read without their source made honest: an
// estimated cost of zero next to unknown tokens is Unknown (a harness that has
// counted nothing has not measured zero), and the duration says whether the
// harness reported it (it can include earlier runs of a resumed conversation)
// or the Hub observed it from the first sighting to the last.
func (p usagePage) SessionCounters(s ops.UsageSessionRow) []usageFact {
	facts := p.Counters(s.UsageCounters)
	c := s.UsageCounters
	tokensUnknown := c.InputTokens == nil && c.OutputTokens == nil && c.CacheReadTokens == nil && c.CacheWriteTokens == nil
	for i := range facts {
		switch facts[i].Label {
		case "Estimated cost":
			if c.EstimatedCostUSD != nil && *c.EstimatedCostUSD == 0 && tokensUnknown {
				facts[i].Value = "Unknown"
			}
		case "Duration":
			switch s.DurationSource {
			case "native":
				facts[i].Label = "Duration (reported by the harness, may include earlier runs)"
			case "observed_host_lifetime":
				facts[i].Label = "Running time (observed by the Hub)"
			}
		}
	}
	return facts
}

// ModelText is the model of a session, or why it is unknown.
func (p usagePage) ModelText(s ops.UsageSessionRow) string {
	switch {
	case s.Model != "":
		return s.Model
	case s.Harness == "codex":
		return "Unknown (Codex does not report its model yet)"
	}
	return "Unknown"
}

func (p usagePage) WorkerName(id string) string {
	for _, w := range p.Workers {
		if w.ID != id {
			continue
		}
		return w.Name
	}
	if id == "" {
		return "Unknown"
	}
	return id
}

func (p usagePage) WorkerOwner(id string) string {
	if p.Admin {
		for _, w := range p.Workers {
			if w.ID == id {
				return w.Owner
			}
		}
	}
	return ""
}

func (p usagePage) WorkerOption(id string) string {
	name := p.WorkerName(id)
	if owner := p.WorkerOwner(id); owner != "" {
		return name + " (Hub owner " + owner + ")"
	}
	return name
}

func (p usagePage) NativeAccount(label string) string {
	if label == "" {
		return "Account unknown"
	}
	return label
}

// AccountName is the name of an account where one is set, else its login.
func (p usagePage) AccountName(alias, label string) string {
	if alias != "" {
		return alias
	}
	return p.NativeAccount(label)
}

// CanName reports whether the reader may change the name of the account: for
// everyone, or their own private name of a row that is not one account.
func (c usageAccountCard) CanName() bool { return c.Account.AliasEditable || c.Account.AliasPrivate }

func (p usagePage) BucketName(id string) string {
	for _, b := range p.Buckets {
		if b.ID == id {
			return b.Label
		}
	}
	return "Unassigned"
}

func (p usagePage) WorkerStatus(status string) string {
	switch status {
	case "ready":
		return "Monitoring active"
	case "waiting":
		return "Waiting for telemetry"
	case "registration_required":
		return "Monitoring acceptance required"
	case "unavailable":
		return "Collection temporarily unavailable"
	case "unsupported":
		return "Worker update required"
	default:
		return usageLabel(status)
	}
}

func (p usagePage) CollectorStatus(status string) string {
	switch status {
	case "ready":
		return "Ready"
	case "passive":
		return "Waiting for native observations"
	case "rate_limited", "backoff":
		return "Waiting to retry"
	case "querying", "leased":
		return "Query in progress"
	case "unavailable", "offline", "unsupported", "registration_required":
		return p.WorkerStatus(status)
	default:
		return usageLabel(status)
	}
}

// CollectorSummary names what the account's collector is doing. A passive
// collector that received limits within the freshness window is collecting,
// not waiting: it shows where the limits come from and when they last did.
func (p usagePage) CollectorSummary(a ops.UsageAccountRow) string {
	c := a.Collector
	if c == nil {
		return ""
	}
	if c.Status != "passive" {
		return p.CollectorStatus(c.Status)
	}
	if c.LastSuccess == nil || *c.LastSuccess <= 0 || p.Rows.AsOf-*c.LastSuccess > ops.UsageMeterMaxAge.Milliseconds() {
		return p.CollectorStatus(c.Status)
	}
	source := "native session reports"
	if ops.UsageProvider(a.Provider) == "Anthropic" {
		source = "Claude status line"
	}
	return "Passive · from " + source + " (last " + p.Time(c.LastSuccess) + ")"
}

func usageURL(section, worker, bucket, after string) string {
	q := url.Values{}
	if section != "overview" {
		q.Set("view", section)
	}
	if worker != "" {
		q.Set("worker", worker)
	}
	if bucket != "" {
		q.Set("bucket", bucket)
	}
	if after != "" {
		q.Set("after", after)
	}
	if len(q) == 0 {
		return usagePath
	}
	return usagePath + "?" + q.Encode()
}

func usagePrivate(r *http.Request) bool {
	s, ok := session.FromContext(r.Context())
	return ok && s.ActAs == nil
}

func usagePageData(r *http.Request, c OpCaller, u pageUser) (any, error) {
	q := r.URL.Query()
	section := q.Get("view")
	switch section {
	case "", "overview":
		section = "overview"
	case "sessions", "history", "events", "accounts", "workers", "buckets", "monitors":
	default:
		return nil, ErrNotFound()
	}

	p := usagePage{
		Section: section, WorkerID: q.Get("worker"), BucketID: q.Get("bucket"),
		ForUser: u.ID, Admin: u.Admin, Notice: ops.UsageDisclosure, Private: usagePrivate(r),
	}
	if section == "monitors" && !p.Private {
		return nil, ErrNotFound()
	}
	if p.Private {
		var result ops.UsageBucketListResult
		if err := c.CallOp(r, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, &result); err != nil {
			return nil, err
		}
		p.Buckets, p.AllowRepublish = result.Buckets, result.AllowRepublish
	}
	sessionView := section == "sessions" || section == "events" || section == "history"
	p.Kind = "provider"
	if sessionView {
		p.Kind = "session"
	}
	if !p.Private || section == "workers" || section == "buckets" || section == "monitors" {
		p.BucketID = ""
	}
	p.Views = []usageView{
		{"Subscriptions", usageURL("overview", p.WorkerID, "", ""), section == "overview"},
		{"Accounts", usageURL("accounts", p.WorkerID, "", ""), section == "accounts"},
		{"Sessions", usageURL("sessions", p.WorkerID, "", ""), sessionView},
		{"Workers", usageURL("workers", p.WorkerID, "", ""), section == "workers"},
	}
	if p.Private {
		p.Views = append(p.Views,
			usageView{"Subscription monitors", usageURL("monitors", p.WorkerID, "", ""), section == "monitors"},
			usageView{"Token buckets", usagePath + "?view=buckets", section == "buckets"})
	}
	if sessionView {
		for _, v := range []struct{ section, label string }{{"sessions", "Sessions"}, {"events", "Activity"}, {"history", "Hourly snapshots"}} {
			p.SessionViews = append(p.SessionViews, usageView{v.label, usageURL(v.section, p.WorkerID, p.BucketID, ""), section == v.section})
		}
	}
	if section == "buckets" {
		if p.Private {
			var domain ops.UsageNominationListResult
			if p.Admin {
				if err := c.CallOp(r, ops.OpUsageNominationList, ops.UsageNominationListArgs{}, &domain); err != nil {
					p.DomainUnavailable = true
				}
			}
			p.buildBuckets(domain.Domain)
			var doc ops.UsageMeters
			if err := c.CallOp(r, ops.OpUsageReadback, ops.UsageReadbackArgs{}, &doc); err != nil {
				p.Preview.Unavailable = true
			} else {
				p.Preview = buildUsagePreview(doc, usagePreviewNow())
			}
			var shared ops.UsageSharedListResult
			if err := c.CallOp(r, ops.OpUsageSharedList, ops.UsageSharedListArgs{}, &shared); err != nil {
				p.Shared.Unavailable = true
			} else {
				p.Shared = buildUsageShared(shared, usagePreviewNow())
			}
		}
		return p, nil
	}
	var workers ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: true}, &workers); err != nil {
		return nil, err
	}
	for _, w := range workers.Workers {
		if !w.Pending {
			p.Workers = append(p.Workers, w)
		}
	}

	args := ops.UsageListArgs{Section: section, WorkerID: p.WorkerID, BucketID: p.BucketID, After: q.Get("after"), Limit: 50}
	if section == "monitors" {
		// Start with a larger comparison page and keep the existing cursor.
		// Actual eligibility and ownership are evaluated below.
		args.Section, args.Limit = "sessions", 200
	}
	if err := c.CallOp(r, ops.OpUsageList, args, &p.Rows); err != nil {
		return nil, err
	}
	var review map[usageMonitorKey]bool
	focus := q.Get("review")
	paginatedMonitors := p.Private && section == "monitors" && (args.After != "" || p.Rows.Next != "")
	if paginatedMonitors {
		review = p.readOffPageMonitorSessions(r, c, u.ID, focus)
	}
	p.usageMonitors = newUsageMonitors(p.Private, u.ID, p.Workers, p.Rows, review)
	accounts, next := p.Rows.Accounts, p.Rows.Next
	switch section {
	case "workers":
		p.noteExporters(p.Rows.Workers)
		var live ops.UsageListResult
		if err := c.CallOp(r, ops.OpUsageList, ops.UsageListArgs{Section: "sessions", WorkerID: p.WorkerID, Limit: 50}, &live); err == nil {
			p.ExporterRestart = map[string]bool{}
			for _, s := range live.Sessions {
				if p.NeedsRestart(s) {
					p.ExporterRestart[s.WorkerID] = true
				}
			}
		}
	case "sessions", "accounts":
		var inv ops.UsageListResult
		if err := c.CallOp(r, ops.OpUsageList, ops.UsageListArgs{Section: "workers", WorkerID: p.WorkerID, Limit: 50}, &inv); err == nil {
			p.noteExporters(inv.Workers)
		}
	}
	p.RefreshURL = usageURL(section, p.WorkerID, p.BucketID, q.Get("after"))
	if paginatedMonitors && focus != "" {
		p.RefreshURL += "&review=" + url.QueryEscape(focus)
	}
	if section == "overview" {
		var subscriptions ops.UsageListResult
		args.Section, args.SubscriptionOnly, args.Recent = "accounts", true, true
		if err := c.CallOp(r, ops.OpUsageList, args, &subscriptions); err != nil {
			return nil, err
		}
		accounts, next = subscriptions.Accounts, subscriptions.Next
	}
	if next != "" {
		p.NextURL = usageURL(section, p.WorkerID, p.BucketID, next)
	}
	var missingFiveHours []int
	for _, a := range accounts {
		card := p.accountCard(a)
		if missing, _ := card.missingFiveHourLimit(p.Rows.AsOf); missing {
			missingFiveHours = append(missingFiveHours, len(p.Accounts))
		}
		p.Accounts = append(p.Accounts, card)
	}
	if len(missingFiveHours) > 0 {
		overview := p.Rows.Overview
		if section == "accounts" && overview == nil {
			// A comparable account may be on a different page of this scope.
			var limits ops.UsageListResult
			if err := c.CallOp(r, ops.OpUsageList, ops.UsageListArgs{Section: "overview", WorkerID: args.WorkerID, BucketID: args.BucketID}, &limits); err == nil {
				overview = limits.Overview
			}
		}
		p.noteFiveHourLimits(missingFiveHours, overview)
	}
	return p, nil
}

func usageFiveHourLimit(duration *int64) bool {
	return duration != nil && *duration == (5*time.Hour).Milliseconds()
}

// missingFiveHourLimit reports a subscription account that shows limits but
// no 5-hour window. confirmed means its freshest reports are active ones (the
// limits changed or the sessions made API calls within the freshness window;
// Workers and the Hub merge every session's windows, so all of them lack it)
// and still carry a current window. Otherwise the window is only unknown: an
// idle session re-sends its last reading, which can lack a 5-hour window that
// the account has.
func (c usageAccountCard) missingFiveHourLimit(nowMS int64) (missing, confirmed bool) {
	if c.Account.AuthMode != "subscription" || len(c.Account.Windows) == 0 {
		return false, false
	}
	current := false
	for _, w := range c.Account.Windows {
		if usageFiveHourLimit(w.DurationMS) {
			return false, false
		}
		if w.UsedPercent != nil && (w.ResetsAt == nil || *w.ResetsAt > nowMS) {
			current = true
		}
	}
	return true, current && c.Freshness == "Fresh"
}

// noteFiveHourLimits marks the cards without a 5-hour window of a provider
// that has 5-hour windows (Anthropic, or another account of the provider
// shows one): "No 5-hour window reported" only when active reports
// confirm it, "unknown" otherwise. Plans without a 5-hour limit exist, so
// absence stays a valid state.
func (p *usagePage) noteFiveHourLimits(candidates []int, overview *ops.UsageOverview) {
	providers := map[string]bool{"Anthropic": true}
	if overview != nil {
		for _, group := range overview.Groups {
			if group.Known > 0 && usageFiveHourLimit(group.DurationMS) {
				providers[group.Provider] = true
			}
		}
	}
	for _, i := range candidates {
		card := &p.Accounts[i]
		if !providers[ops.UsageProvider(card.Account.Provider)] {
			continue
		}
		_, confirmed := card.missingFiveHourLimit(p.Rows.AsOf)
		card.NoFiveHourLimit, card.FiveHourUnknown = confirmed, !confirmed
	}
}

func (p usagePage) accountCard(a ops.UsageAccountRow) usageAccountCard {
	now := time.UnixMilli(p.Rows.AsOf)
	stale := now.Sub(time.UnixMilli(a.ObservedAt)) > ops.UsageMeterMaxAge
	if a.WorkerShortID == "" {
		a.WorkerShortID = quota.WorkerIDs(p.Workers)[a.WorkerID]
		if a.WorkerShortID == "" {
			a.WorkerShortID = a.WorkerID
		}
	}
	if a.WorkerName == "" {
		a.WorkerName = p.WorkerName(a.WorkerID)
	}
	card := usageAccountCard{Account: a, SourceWorker: a.WorkerName, Observed: p.Checked(&a.ObservedAt), Freshness: "Fresh", RefreshWorker: a.WorkerID}
	if p.Private {
		card.Display = &usageAccountDisplay{ForUser: p.ForUser, Section: p.Section, WorkerID: p.WorkerID, BucketID: p.BucketID}
	}
	if a.Collector != nil && a.Collector.ActiveWorker != "" {
		card.RefreshWorker = a.Collector.ActiveWorker
	}
	if stale {
		card.Freshness = "Older reading"
	}
	if a.ObservedAt == 0 {
		card.Freshness = "Unknown"
	}
	card.StaleWhy = p.staleWhy(card)
	if a.AuthMode == "subscription" {
		card.Recent = describeUsageRecent(a)
		// Expired windows may look like an inferred zero on older Workers.
		// Display only measured current values in the comparison columns.
		card.Windows = p.windowViews(a.Windows, a.ObservedAt, a.Provider, a.WindowInsights)
		for i, w := range a.Windows {
			var forecast *ops.UsageResetForecast
			if i < len(a.WindowInsights) {
				forecast = a.WindowInsights[i].ResetForecast
			}
			card.Windows[i].ResetForecast = new(describeUsageResetForecast(forecast))
			if p.Section == "overview" {
				card.Windows[i].Spark = card.Recent.spark(w)
			}
			if w.ResetsAt != nil && *w.ResetsAt <= now.UnixMilli() {
				continue
			}
			if w.UsedPercent != nil || w.Limit != nil && *w.Limit > 0 && (w.Used != nil || w.Remaining != nil) {
				card.LiveWindows = append(card.LiveWindows, card.Windows[i])
			}
		}
		var older, checked bool
		for _, w := range card.LiveWindows {
			older = older || w.RateState == "stale"
			checked = checked || w.RecheckedAt != ""
		}
		switch {
		case checked && older:
			card.Freshness, card.StaleWhy = "Some limits rechecked", ""
		case checked:
			card.Freshness, card.StaleWhy = "Checked again", ""
		case older:
			card.Freshness = "Older readings"
		case len(card.LiveWindows) > 0 && a.Collector != nil && a.Source == "claude-usage" && a.Collector.Status == "ready" && a.Collector.LastProbe != nil &&
			*a.Collector.LastProbe > a.ObservedAt && *a.Collector.LastProbe >= p.Rows.AsOf-ops.UsageMeterMaxAge.Milliseconds():
			card.Freshness = "Unchanged"
		}
		if len(card.LiveWindows) == 0 {
			card.LimitNote, card.LimitHelp = usageMissingLimits(a)
			if a.Source == "native-account" || a.Source == "claude-account" || a.Source == "codex-account" {
				card.Freshness = "Login only"
			} else if !stale {
				card.Freshness = "No reading"
			}
		}
	}
	return card
}

func (p usagePage) WindowViews(windows []ops.UsageWindow, observedAt int64, provider string) []usageWindowView {
	return p.windowViews(windows, observedAt, provider, nil)
}

func (p usagePage) windowViews(windows []ops.UsageWindow, observedAt int64, provider string, insights []ops.UsageWindowInsight) []usageWindowView {
	views := make([]usageWindowView, 0, len(windows))
	for idx, w := range windows {
		var insight ops.UsageWindowInsight
		if idx < len(insights) {
			insight = insights[idx]
		} else {
			// Session details and older snapshots lack account projections.
			// Use the very same Hub method without a stored trend.
			insight = quota.Insight(w, observedAt, p.Rows.AsOf, quota.Trend{})
		}
		measured := insight.MeasuredAt
		view := usageWindowView{Measured: p.At(measured), Title: usageWindowTitle(provider, w), Scope: w.Scope, Period: p.Period(w.Period, w.DurationMS), Used: p.Percent(w.UsedPercent), Reset: p.Time(w.ResetsAt), Unit: w.Unit}
		view.ResetBrief = "Unknown"
		if w.ResetsAt != nil {
			view.ResetBrief = p.ShortTime(*w.ResetsAt)
		}
		view.RemainingPercent = "Unknown"
		if w.UsedPercent != nil {
			remaining := 100 - *w.UsedPercent
			view.RemainingPercent = p.Percent(&remaining)
		}

		// Keep the original reading in Details. For an older value only,
		// render the separately qualified comparison supplied by the Hub.
		if checked := insight.NativeCheck; checked != nil && insight.Reading == "older" {
			view.RecheckedAt = p.At(checked.CheckedAt)
			if insight.BudgetDeltaPoints != nil && insight.ExpectedUsedPercent != nil {
				view.OriginalBudget = p.Percent(insight.ExpectedUsedPercent) + " · " + budgetText(*insight.BudgetDeltaPoints)
			}
			view.ReadingNote = "Checked again " + view.RecheckedAt + ". Claude returned the same amount, which may be cached. Pace and forecasts assume it was still accurate at this check."
			insight.Pace, insight.PaceDeltaPercent = checked.Pace, checked.PaceDeltaPercent
			insight.ExpectedUsedPercent, insight.BudgetDeltaPoints = checked.ExpectedUsedPercent, checked.BudgetDeltaPoints
			insight.Forecasts, insight.Lookbacks = checked.Forecasts, checked.Lookbacks
			insight.Basis, insight.Reading = "native_repeat", "rechecked"
		}
		switch insight.Pace {
		case "too_fast":
			view.Pace, view.Tone = "Ahead of pace", "warning"
		case "too_slow":
			view.Pace, view.Tone = "Within pace", "positive"
		case "on_target":
			view.Pace, view.Tone = "On pace", "info"
		case "exhausted":
			view.Pace, view.Tone = "Limit reached", "warning"
		case "early":
			view.Pace, view.Tone = "Just started", "info"
		case "stale":
			view.Pace, view.Tone = usageReadingAge(p.Rows.AsOf-measured), "warning"
			view.ReadingNote = "This is the last known usage. Forecasts resume when a new reading arrives. Use Refresh to check again."
			if insight.Reading == "reset" {
				view.Pace = "Allowance reset"
				view.ReadingNote = "This reading belongs to the previous allowance. Waiting for the first new reading."
			}
		default:
			view.Pace, view.Tone = "Unknown pace", "info"
		}
		if insight.Reading == "current" && insight.ElapsedPercent != nil && insight.Pace != "exhausted" && insight.Pace != "unknown" {
			view.Elapsed = p.Percent(insight.ElapsedPercent)
			if insight.PaceDeltaPercent != nil && insight.ExpectedUsedPercent != nil && *insight.ExpectedUsedPercent >= 5 {
				// Even-rate projection through the end of this allowance.
				view.Projected = p.Percent(new(100 + *insight.PaceDeltaPercent))
			}
		}
		n := 1
		for _, prev := range views {
			if strings.HasPrefix(prev.Title, view.Title) && (prev.Title == view.Title || strings.HasPrefix(prev.Title, view.Title+" (")) {
				n++
			}
		}
		if n > 1 {
			view.Title = fmt.Sprintf("%s (%d)", view.Title, n)
		}
		view.Brief = strings.TrimSuffix(view.Title, " limit")
		if w.UsedPercent != nil {
			view.Bar = fmt.Sprintf("%.2f", *w.UsedPercent)
		}
		view.describeInsight(insight)
		views = append(views, view)
	}
	return views
}

func usagePost(w http.ResponseWriter, r *http.Request, c OpCaller, u pageUser) {
	if r.PostFormValue("for_user") != u.ID {
		writeResultError(w, "The signed-in account changed. Reload the Usage page.")
		return
	}
	view := r.PostFormValue("view")
	switch view {
	case "accounts", "sessions", "workers", "buckets", "monitors", "events", "history":
	default:
		view = "overview"
	}
	switch r.PathValue("action") {
	case "monitor":
		if r.PostFormValue("monitor_action") == "saved" {
			applySavedMonitors(w, r, c)
			return
		}
		message, clearUnresolved := setUsageMonitor(r, c)
		if message != "" {
			writeResultError(w, message)
			return
		}
		if view == "monitors" && r.Header.Get("HX-Request") == "true" {
			message := "Monitoring started."
			switch r.PostFormValue("monitor_action") {
			case "disable":
				message = "Monitoring stopped."
			case "resume":
				message = "Monitoring resumed. Automatic updates are off."
				if r.PostFormValue("monitor_private_prompt") == "yes" {
					message = "Haiku fallback allowed for this monitor. Your interactive model and console sharing are unchanged."
				}
			case "context":
				message = "Keep context small turned off. The conversation keeps its context."
				if r.PostFormValue("monitor_keep_small") == "yes" {
					message = "Keep context small turned on. The Worker clears the idle conversation about every 12 hours."
				}
			case "maintenance":
				message = "Automatic harness update and restart turned off."
				if r.PostFormValue("monitor_auto_update") == "yes" {
					message = "Update preference saved. The Worker will check whether it can update and restart this harness."
				}
			}
			if clearUnresolved {
				message += " " + clearUnresolvedNotice
			}
			w.Header().Set("HX-Trigger", "usage-monitor-changed")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, `<p class="notice notice-positive">`+template.HTMLEscapeString(message)+`</p>`)
			return
		}
		if clearUnresolved {
			// A plain form (Stop managing, the no-script checkbox) is
			// redirected: the next page shows the notice.
			AddFlash(w, r, FlashWarning, clearUnresolvedNotice)
		}
	case "refresh":
		usageRefresh(w, r, c)
		return
	case "scan":
		// The row action is the shared refresh of one Worker: the same
		// cooldown, and a cached inventory is reported as cached.
		r.PostForm.Set("view", "workers")
		usageRefreshThen(w, r, c, func() {
			usageReload(w, r, usageURL(view, r.PostFormValue("filter_worker"), r.PostFormValue("filter_bucket"), ""))
		})
		return
	case "account":
		if !usagePrivate(r) {
			writeResultError(w, "Account names and order are available in your own signed-in account.")
			return
		}
		position, err := usagePosition(r.PostFormValue("position"))
		if err != nil {
			writeResultError(w, err.Error())
			return
		}
		args := ops.UsageAccountSetArgs{AccountID: r.PostFormValue("account"), Label: r.PostFormValue("label"), Position: position}
		// The form carries the name it was opened with. A name that was not
		// edited is not sent: saving the order in an older tab cannot undo a
		// newer name, and it publishes no name that only its owner sees. That
		// one has its own button, which gives no older name back either.
		name, same := r.PostFormValue("description"), r.PostFormValue("description") == r.PostFormValue("description_shown")
		if r.PostForm.Has("description") && (!same || r.PostFormValue("description_share") == "yes") {
			args.Description, args.DescriptionIfUnset = &name, same
		}
		if err := c.CallOp(r, ops.OpUsageAccountSet, args, nil); err != nil {
			writeResultError(w, failureText(err))
			return
		}
	case "collector":
		if !usagePrivate(r) {
			writeResultError(w, "Collector settings are available in your own signed-in account.")
			return
		}
		worker, sid, _ := strings.Cut(r.PostFormValue("source"), "|")
		var res ops.UsageCollector
		err := c.CallOp(r, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: r.PostFormValue("account"), WorkerID: worker, SessionID: sid, Start: r.PostFormValue("run") == "native"}, &res)
		if err != nil {
			writeResultError(w, failureText(err))
			return
		}
	case "bucket":
		if !usagePrivate(r) {
			writeResultError(w, "Token buckets are available in your own signed-in account.")
			return
		}
		args, err := usageBucketForm(r)
		if err != nil {
			writeResultError(w, err.Error())
			return
		}
		var res ops.UsageBucketSetResult
		if err := c.CallOp(r, ops.OpUsageBucketSet, args, &res); err != nil {
			writeResultError(w, failureText(err))
			return
		}
	case "nominate":
		if !usagePrivate(r) {
			writeResultError(w, "Publishing buckets is available in your own signed-in account.")
			return
		}
		args, err := usageNominationForm(r)
		if err != nil {
			writeResultError(w, err.Error())
			return
		}
		if args.Scope == ops.UsageScopeDomain && !u.Admin {
			writeResultError(w, "Only administrators can publish to every Worker.")
			return
		}
		var res ops.UsageNominationSetResult
		if err := c.CallOp(r, ops.OpUsageNominationSet, args, &res); err != nil {
			writeResultError(w, failureText(err))
			return
		}
	case "publication":
		if !usagePrivate(r) {
			writeResultError(w, "Publication consent is available in your own signed-in account.")
			return
		}
		args := ops.UsagePublicationSetArgs{AllowRepublish: r.PostFormValue("allow_republish") == "yes"}
		if err := c.CallOp(r, ops.OpUsagePublicationSet, args, nil); err != nil {
			writeResultError(w, failureText(err))
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	usageReload(w, r, usageURL(view, r.PostFormValue("filter_worker"), r.PostFormValue("filter_bucket"), ""))
}

func usageReload(w http.ResponseWriter, r *http.Request, location string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", location)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, location, http.StatusSeeOther)
}

// usageRefresh asks Workers for a fresh report: the one named in the form, or
// every online Worker the person sees (narrowed to the filtered Worker). A
// Worker refreshed less than refreshEvery ago is not asked again.
func usageRefresh(w http.ResponseWriter, r *http.Request, c OpCaller) {
	usageRefreshThen(w, r, c, nil)
}

// usageRefreshThen is usageRefresh; when every asked Worker really refreshed it
// calls done (a page reload) instead of writing the confirmation line.
func usageRefreshThen(w http.ResponseWriter, r *http.Request, c OpCaller, done func()) {
	var list ops.WorkersListResult
	if err := c.CallOp(r, ops.OpWorkersList, ops.WorkersListArgs{All: true}, &list); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	only := r.PostFormValue("worker")
	explicit := only != ""
	if !explicit {
		only = r.PostFormValue("filter_worker")
	}
	var targets []ops.WorkerInfo
	for _, wk := range list.Workers {
		if !wk.Pending && (only == "" || wk.ID == only) {
			targets = append(targets, wk)
		}
	}
	if explicit && len(targets) == 0 {
		writeResultError(w, "That Worker is not available to refresh.")
		return
	}
	view := r.PostFormValue("view")
	inventory := view == "workers"
	// Refresh on the account and monitor views must also retry local
	// profile discovery. The separate native lease controls quota polling.
	rediscover := inventory || view == "monitors" || view == "overview" || view == "accounts"
	before := map[string]int64{}
	if inventory {
		// A Worker counts as refreshed only when the Hub records an inventory
		// time newer than the one it had: a cached reply is not a refresh.
		rows, err := harnessInventory(r, c)
		if err != nil {
			writeResultError(w, failureText(err))
			return
		}
		for id, row := range rows {
			if row.InventoryAt != nil {
				before[id] = *row.InventoryAt
			}
		}
	}
	quota, queued := usageQueueQuota(r, c)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	var failed []string
	refreshed, recent, cached := 0, 0, 0
	for _, wk := range targets {
		if !wk.Online || !slices.Contains(wk.Ops, ops.OpWorkerUsage) {
			if explicit {
				failed = append(failed, wk.Name+" is offline or needs an update")
			}
			continue
		}
		// Take a fan-out slot first: the cooldown starts at dispatch, so a
		// Worker waiting for a slot cannot lose its reservation meanwhile.
		select {
		case sem <- struct{}{}:
		case <-r.Context().Done():
			wg.Wait()
			return
		}
		if !workerRefresh.allow(wk.ID) {
			<-sem
			recent++
			continue
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			var report ops.UsageReport
			err := c.CallOp(r, ops.OpWorkerUsage, ops.WorkerUsageArgs{WorkerID: wk.ID, Inventory: rediscover, Fresh: rediscover}, &report)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				workerRefresh.forget(wk.ID) // a failed attempt does not use the cooldown
				failed = append(failed, wk.Name+": "+failureText(err))
			case inventory && (report.InventoryAt == nil || *report.InventoryAt <= before[wk.ID]):
				cached++
			default:
				refreshed++
			}
		}()
	}
	wg.Wait()
	// An explicit read starts after the POST settles. An immediate
	// HX-Trigger races the form guard and can leave an expanded view frozen.
	switch {
	case done != nil:
		w.Header().Set("HX-Trigger", "usage-refreshed")
	case queued:
		w.Header().Set("X-Usage-Refresh", "queued")
	default:
		w.Header().Set("X-Usage-Refresh", "ready")
	}
	switch {
	case len(failed) > 0:
		slices.Sort(failed)
		writeResultError(w, "Could not refresh "+strings.Join(failed, "; ")+".")
	case refreshed == 0 && cached > 0:
		writeResultInfo(w, "The Worker answered with a cached or older scan, so nothing was refreshed ("+pluralWorkers(cached)+"). A Worker that needs an update cannot scan on demand."+quota)
	case refreshed == 0 && recent > 0:
		writeResultInfo(w, "Refreshed less than "+strconv.Itoa(int(refreshEvery/time.Second))+" seconds ago. Showing the latest data."+quota)
	case refreshed == 0:
		writeResultInfo(w, "No online Worker to refresh."+quota)
	case done != nil && cached == 0:
		done()
	default:
		text := "Refreshed " + pluralWorkers(refreshed) + "."
		if cached > 0 {
			text += " " + pluralWorkers(cached) + " answered with a cached scan."
		}
		writeResultInfo(w, text+quota)
	}
}

// usageQueueQuota handles Refresh's native quota queries. With an account in
// the form (the account card) it queues that account; on the Subscriptions
// or Accounts view it queues eligible native collectors. The
// Hub schedules and rate limits the queries; the collector source is read from
// the stored settings, never from the page. Other refreshes return no text.
func usageQueueQuota(r *http.Request, c OpCaller) (string, bool) {
	if !usagePrivate(r) {
		return "", false
	}
	if account := r.PostFormValue("account"); account != "" {
		return usageQueueAccount(r, c, account)
	}
	if view := r.PostFormValue("view"); view != "overview" && view != "accounts" {
		return "", false
	}
	var rows ops.UsageListResult
	args := ops.UsageListArgs{Section: "accounts", SubscriptionOnly: true, WorkerID: r.PostFormValue("filter_worker"), BucketID: r.PostFormValue("filter_bucket"), Limit: 50}
	if err := c.CallOp(r, ops.OpUsageList, args, &rows); err != nil {
		return " The quota queries were not queued: " + failureText(err) + ".", false
	}
	queued, limited := 0, 0
	var failure string
	for _, a := range rows.Accounts {
		if a.Collector == nil || !a.Collector.CanStart || a.Collector.Mode != "native_background" {
			continue
		}
		var res ops.UsageCollector
		if err := c.CallOp(r, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: a.ID, KeepSource: true, Start: true}, &res); err != nil {
			failure = failureText(err)
			continue
		}
		if res.NextDue != nil && *res.NextDue > refreshNow().UnixMilli() {
			limited++
		} else {
			queued++
		}
	}
	switch {
	case failure != "":
		return " Some quota queries were not queued: " + failure + ".", queued > 0
	case queued+limited == 0:
		return " No native query is available for these accounts. The Hub can still receive limits from running sessions.", false
	case limited > 0:
		return " " + strconv.Itoa(queued) + " quota queries queued, " + strconv.Itoa(limited) + " waiting for their next eligible check.", queued > 0
	}
	return " " + strconv.Itoa(queued) + " quota " + map[bool]string{true: "query is", false: "queries are"}[queued == 1] + " queued for the next check.", true
}

func usageQueueAccount(r *http.Request, c OpCaller, account string) (string, bool) {
	var res ops.UsageCollector
	if err := c.CallOp(r, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: account, KeepSource: true, Start: true}, &res); err != nil {
		return " The quota query was not queued: " + failureText(err) + ".", false
	}
	if !res.CanStart || res.Mode != "native_background" {
		return " This account has no background query. It receives readings from running sessions.", false
	}
	if res.NextDue != nil && *res.NextDue > refreshNow().UnixMilli() {
		if res.Status == "rate_limited" {
			return " The quota query is rate-limited until " + usagePage{}.Time(res.NextDue) + ".", false
		}
		return " Next eligible quota check " + usagePage{}.Time(res.NextDue) + ".", false
	}
	return " The quota query is queued and runs at the next collection round.", true
}

func usageBucketForm(r *http.Request) (ops.UsageBucketSetArgs, error) {
	a := ops.UsageBucketSetArgs{Action: r.PostFormValue("action"), Kind: r.PostFormValue("kind"), BucketID: r.PostFormValue("bucket"), Label: r.PostFormValue("label")}
	if a.Action == "save" {
		a.Visibility = r.PostFormValue("visibility")
	}
	position, err := usagePosition(r.PostFormValue("position"))
	if err != nil {
		return a, err
	}
	a.Position = position
	if a.Action != "assign" {
		return a, nil
	}
	if a.BucketID == "__unassigned__" {
		a.BucketID = ""
	}
	switch r.PostFormValue("selection") {
	case "selected":
		a.Members = r.PostForm["member"]
		if len(a.Members) == 0 {
			return a, fmt.Errorf("select at least one row to move")
		}
	case "worker":
		if id := strings.TrimSpace(r.PostFormValue("worker")); id != "" {
			a.WorkerIDs = []string{id}
		} else {
			return a, fmt.Errorf("choose a Worker to move all its members")
		}
	case "all":
		a.All = true
	default:
		return a, fmt.Errorf("choose selected rows, a Worker, or all Workers")
	}
	return a, nil
}

func usagePosition(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 || v > 1000000 {
		return 0, fmt.Errorf("enter a whole number from 0 to 1,000,000 for the order")
	}
	return v, nil
}

func init() {
	RegisterPage(Page{Pattern: usagePath, Title: "Usage", Template: "usage.html", Data: userPageData(usagePageData)})
	RegisterNav(NavItem{Label: "Usage", Path: usagePath, Order: 125, Group: NavGroupWorkspace, Icon: "i-audit"})
	RegisterRoute(Route{Pattern: "POST " + usagePath + "/{action}", Handler: userRoute(usagePost)})
}

func (p usagePage) ShortTime(ms int64) string {
	if ms <= 0 {
		return "Unknown"
	}
	return time.UnixMilli(ms).In(usageZone).Format("2 Jan 15:04 MST")
}

// Only the authorized account read supplies these opaque series keys.
// Keep the full label values copyable without repeating them in list rows.
func (a usageAccountCard) AccountMetric() FoldBlock {
	return foldBlock("metric-account-"+a.Account.ID, "Copy OpenTelemetry account key", a.Account.MetricAccount)
}

func (a usageAccountCard) WindowMetric(index int) FoldBlock {
	if index < 0 || index >= len(a.Account.WindowInsights) || index >= len(a.Windows) {
		return FoldBlock{}
	}
	return foldBlock(fmt.Sprintf("metric-window-%s-%d", a.Account.ID, index), "Copy OpenTelemetry key for "+a.Windows[index].Brief, a.Account.WindowInsights[index].MetricWindow)
}

func (a usageAccountCard) LastNativeReply() int64 {
	var at int64
	for _, in := range a.Account.WindowInsights {
		if in.NativeCheck != nil {
			at = max(at, in.NativeCheck.CheckedAt)
		}
	}
	return at
}

func (a usageAccountCard) CheckTime() int64 {
	// An in-flight query has only an attempt time. Keep that separate in
	// collector details until the Worker has actually answered.
	at := max(a.Account.ObservedAt, a.LastNativeReply())
	if c := a.Account.Collector; c != nil && c.LastProbe != nil && c.Status != "querying" {
		at = max(at, *c.LastProbe)
	}
	return at
}

func (a usageAccountCard) ShortTime() string {
	return (usagePage{}).ShortTime(a.CheckTime())
}

// A refreshed login is not a new account limit. Show the real collector
// deadline instead of implying another chat message is required.
func (a usageAccountCard) NextRead() string {
	c := a.Account.Collector
	if c == nil || c.Mode != "native_background" || !c.CanStart || c.PreferredSession != "" || c.NextDue == nil ||
		c.Status == "querying" || c.Status == "unsupported" || c.Status == "account_changed" || *c.NextDue <= 0 {
		return ""
	}
	return "Next eligible check " + (usagePage{}).ShortTime(*c.NextDue)
}

func (a usageAccountCard) SourceLabel() string {
	switch a.Account.Source {
	case "claude-statusline", "claude-usage":
		return "Claude Code"
	case "codex-app-server":
		return "Codex"
	case "native-event":
		return "Native event"
	case "discovery", "native-account", "claude-account", "codex-account":
		switch a.Account.Provider {
		case "Anthropic":
			return "Claude Code"
		case "OpenAI":
			return "Codex"
		}
		return "Account scan"
	}
	return usageLabel(a.Account.Source)
}

// usageMissingLimits makes the next useful action visible without guessing
// at the status of the remote subscription or forcing a conversation.
func usageMissingLimits(a ops.UsageAccountRow) (string, string) {
	if c := a.Collector; c != nil {
		switch {
		case c.Status == "account_changed":
			return "Login changed", "The current profile no longer matches this account. Check the harness login on the Worker."
		case c.Status == "rate_limited" || c.Status == "backoff":
			return "Waiting to retry", "The provider limited quota requests. The Hub respects the retry time."
		case c.PreferredSession != "":
			return "Waiting for session", "This account uses a passive session. Choose Automatic as the preferred source in Accounts to allow a supported background query."
		case c.Status == "unsupported" && a.Provider == "Anthropic":
			return "Update Claude Code", "This CLI does not offer a compatible background usage check. The status-line exporter can also supply windows after a response."
		case c.Status == "querying" || c.Status == "leased":
			return "Checking limits", "The Worker is querying this profile. A login alone does not establish a quota."
		case c.CanStart && c.Status == "unavailable":
			return "Limits unavailable", "The last query returned no usable limits. The Hub retries automatically while this profile is active. You do not need to send a message."
		case c.CanStart && c.Status != "unsupported":
			return "Awaiting limits", "The next eligible check will ask the matching Worker for this subscription's limits."
		}
	}
	if a.Provider == "Anthropic" {
		return "No Claude reading", "Keep a Claude Code subscription session open on a compatible Linux Worker. Its native usage reader needs no console sharing. On older versions, a configured status line can report limits after a response."
	}
	return "Limits unavailable", "The Worker has not reported a usable quota window for this account."
}
