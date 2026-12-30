package server

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func startUsageHTTPHub(t *testing.T) (*dashHub, *fakeKeys) {
	t.Helper()
	return startUsageHTTPHubAt(t, t.TempDir())
}

// startUsageHTTPHubAt keeps the data directory, whose TLS certificate real
// client backends (the MCP tools) pin.
func startUsageHTTPHubAt(t *testing.T, dataDir string) (*dashHub, *fakeKeys) {
	t.Helper()
	return startUsageHTTPHubWithLogging(t, dataDir, nil)
}

func startUsageHTTPHubWithLogging(t *testing.T, dataDir string, live *logx.Live) (*dashHub, *fakeKeys) {
	t.Helper()
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", "usage-integration-pw-1")
	r := NewRegistry()
	for _, err := range []error{
		registerCore(r),
		registerStore(r),
		r.Register(settingsModuleName, settingsModuleOrder, initSettingsModule,
			DeclaresService[*SettingsService](), DeclaresService[config.PanelSource]()),
		r.Register("usage", 59, initUsage),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	registerAuditModule(r)
	registerAuthz(r)
	registerAuth(r)
	registerHubIDModule(r)
	registerWorkersModule(r)
	registerAPI(r, ops.Default)
	registerActAs(r)
	registerRouteModule(r)
	registerEventsModule(r)
	registerWeb(r, web.DefaultRegistry)
	if live != nil {
		for _, err := range []error{
			r.Register("obs", obsModuleOrder, initObs, DeclaresService[*ObsService]()),
			r.Register("logging", loggingModuleOrder, initLogging),
			r.Register("usage-fixture-settings", adminOpsModuleOrder, func(_ context.Context, e *Env) error {
				handlers, err := Require[*api.Registry](e)
				if err != nil {
					return err
				}
				settings, err := Require[*SettingsService](e)
				if err != nil {
					return err
				}
				return registerSettingsOps(handlers, settings)
			}),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	keys := &fakeKeys{known: map[string]api.KeyIdentity{}}
	d := &dashHub{t: t}
	if err := r.Register("usage-fixtures", 90, func(_ context.Context, env *Env) error {
		var err error
		if d.st, err = Require[*store.Store](env); err != nil {
			return err
		}
		if d.mgr, err = Require[*session.Manager](env); err != nil {
			return err
		}
		if d.wsv, err = Require[*workers.Service](env); err != nil {
			return err
		}
		n, err := Require[*api.Authenticator](env)
		if err != nil {
			return err
		}
		return n.SetKeyAuthenticator(keys)
	}); err != nil {
		t.Fatal(err)
	}
	d.h = startHub(t, &Config{DataDir: dataDir, LogLive: live}, r)
	d.hc = newHubClient(t, d.h, "https")
	return d, keys
}

func TestUsageHTTPPrivateBucketsAndSessionMetadata(t *testing.T) {
	d, keys := startUsageHTTPHub(t)
	bobID := d.user("bob")
	rootID := d.userID("root")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	rootWorker := d.enrol("root-workstation", rootID, store.WorkerKindPrivate)
	bobWorker := d.enrol("bob-laptop", bobID, store.WorkerKindPrivate)
	now := time.Now()
	sample := now.UnixMilli()
	sharedAccount := ops.UsageID("account", "shared subscription")
	for _, fixture := range []struct{ owner, worker, session string }{
		{rootID, rootWorker, "root-private-session"},
		{bobID, bobWorker, "bob-private-session"},
	} {
		report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: sample, Complete: true}
		report.Sessions = []ops.UsageSession{{
			ID: ops.UsageID("session", fixture.worker, fixture.session), Name: fixture.session, Provider: "OpenAI", AuthMode: "subscription", AccountID: sharedAccount,
			StartedAt: &sample, ObservedAt: sample, Source: "test-usage",
		}}
		report.Accounts = []ops.UsageAccount{{
			ID: sharedAccount, Provider: "OpenAI", Label: "Test subscription", AuthMode: "subscription", ObservedAt: sample, Source: "test-usage",
		}}
		if err := d.st.SaveUsage(context.Background(), fixture.worker, fixture.owner, report, now); err != nil {
			t.Fatal(err)
		}
	}

	call := func(headers map[string]string, op string, args any, want int, result any) string {
		t.Helper()
		code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+op, args, headers)
		if code != want {
			t.Fatalf("%s returned %d, want %d: %s", op, code, want, body)
		}
		if result != nil {
			if err := json.Unmarshal([]byte(body), result); err != nil {
				t.Fatalf("decode %s: %v", op, err)
			}
		}
		return body
	}
	var result ops.UsageListResult
	call(root, ops.OpUsageList, ops.UsageListArgs{Section: "sessions"}, http.StatusOK, &result)
	if len(result.Sessions) != 2 {
		t.Fatalf("domain metadata: %+v", result.Sessions)
	}
	result = ops.UsageListResult{}
	call(bob, ops.OpUsageList, ops.UsageListArgs{Section: "sessions"}, http.StatusOK, &result)
	if len(result.Sessions) != 1 || result.Sessions[0].Name != "bob-private-session" {
		t.Fatalf("Worker-owner metadata: %+v", result.Sessions)
	}
	bobSession := result.Sessions[0].ID
	result = ops.UsageListResult{}
	call(root, ops.OpUsageList, ops.UsageListArgs{Section: "sessions", WorkerID: bobWorker}, http.StatusOK, &result)
	if len(result.Sessions) != 1 || result.Sessions[0].ID != bobSession {
		t.Fatalf("Worker filter: %+v", result.Sessions)
	}
	if page := d.page("/usage", root); !strings.Contains(page, "Test subscription") {
		t.Fatal("the real Hub Usage page did not render the subscription")
	}

	var private ops.UsageBucketSetResult
	call(bob, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "save", Kind: "session", Label: "Bob private bucket"}, http.StatusOK, &private)
	call(bob, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "assign", Kind: "session", BucketID: private.ID, Members: []string{bobSession}}, http.StatusOK, nil)
	if body := call(root, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, http.StatusOK, nil); strings.Contains(body, private.ID) {
		t.Fatal("an administrator saw Bob's private buckets")
	}
	result = ops.UsageListResult{}
	call(root, ops.OpUsageList, ops.UsageListArgs{Section: "sessions", BucketID: private.ID}, http.StatusOK, &result)
	if len(result.Sessions) != 0 {
		t.Fatal("an administrator used a private bucket ID as a membership oracle")
	}
	call(root, ops.OpUsageBucketSet, ops.UsageBucketSetArgs{Action: "delete", Kind: "session", BucketID: private.ID}, http.StatusNotFound, nil)

	// One account can be observed on several Workers. The administrator may
	// clear a preferred source, while Bob cannot change a poll shared with
	// a Worker outside his authorized set.
	call(root, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: sharedAccount}, http.StatusOK, nil)
	call(root, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: sharedAccount, WorkerID: rootWorker}, http.StatusOK, nil)
	call(bob, ops.OpUsageCollectorSet, ops.UsageCollectorSetArgs{AccountID: sharedAccount}, http.StatusNotFound, nil)

	// The root Worker reported the account first, so root names it for both.
	// A label Bob saved before names were shared is his own and stays unseen.
	const oldLabel, sharedName = "Bob private label", "Research team plan"
	if _, err := d.st.DB().Exec(`INSERT INTO usage_account_prefs(owner_id,account_id,label,position) VALUES(?,?,?,0)`, bobID, sharedAccount, oldLabel); err != nil {
		t.Fatal(err)
	}
	account := func(headers map[string]string, name string, editable bool, position int) ops.UsageAccountRow {
		t.Helper()
		result = ops.UsageListResult{}
		body := call(headers, ops.OpUsageList, ops.UsageListArgs{Section: "accounts"}, http.StatusOK, &result)
		if len(result.Accounts) != 1 || result.Accounts[0].Alias != name || result.Accounts[0].AliasEditable != editable ||
			result.Accounts[0].AliasPrivate || result.Accounts[0].Position != position || strings.Contains(body, oldLabel) {
			t.Fatalf("account presentation, want %q / %v / %d: %s", name, editable, position, body)
		}
		return result.Accounts[0]
	}
	oldClient := ops.UsageAccountSetArgs{AccountID: sharedAccount, Label: oldLabel, Position: 7}
	call(bob, ops.OpUsageAccountSet, oldClient, http.StatusOK, nil)
	row := account(bob, "", false, 7)
	if c := row.Collector; c != nil && (c.LastSuccess != nil || c.NextDue != nil || c.PreferredWorker != "" || c.ActiveWorker != "") {
		t.Fatal("account viewer saw scheduler details from outside the viewer's scope")
	}
	account(root, "", true, 0)
	if body := call(bob, ops.OpUsageAccountSet, ops.UsageAccountSetArgs{AccountID: sharedAccount, Label: "Renamed by an old client"}, http.StatusBadRequest, nil); !strings.Contains(body, "description") {
		t.Fatalf("the refusal does not name the new field: %s", body)
	}
	if body := call(bob, ops.OpUsageAccountSet, ops.UsageAccountSetArgs{AccountID: sharedAccount, Description: new("Bob's name")}, http.StatusForbidden, nil); !strings.Contains(body, "only the person who set up this account can change its name") {
		t.Fatalf("refusal for a person who did not set up the account: %s", body)
	}
	call(root, ops.OpUsageAccountSet, ops.UsageAccountSetArgs{AccountID: sharedAccount, Description: new(sharedName), Position: 3}, http.StatusOK, nil)
	account(root, sharedName, true, 3)
	account(bob, sharedName, false, 7)
	call(bob, ops.OpUsageAccountSet, ops.UsageAccountSetArgs{AccountID: sharedAccount, Description: new(sharedName), Position: 7}, http.StatusOK, nil)

	keys.mu.Lock()
	keys.known["mn_usage_scoped_fixture"] = api.KeyIdentity{
		KeyID: "usage-scoped", Principal: authz.NewAPIKeyPrincipal(rootID,
			keyScope{"": {ops.ActionRead}, bobWorker: {ops.ActionRead}}, ""),
	}
	keys.mu.Unlock()
	key := asKey("mn_usage_scoped_fixture")
	result = ops.UsageListResult{}
	call(key, ops.OpUsageList, ops.UsageListArgs{Section: "sessions"}, http.StatusOK, &result)
	if len(result.Sessions) != 1 || result.Sessions[0].ID != bobSession || result.Sessions[0].BucketID != "" || result.Sessions[0].AccountAlias != sharedName {
		t.Fatalf("restricted key metadata scope: %+v", result.Sessions)
	}
	account(key, sharedName, false, 0)
	call(key, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, http.StatusForbidden, nil)

	// Act-as changes the metadata audience but does not open the target's
	// organization, even though the same browser holds the admin cookie.
	call(root, ops.OpActAsStart, map[string]any{"request_id": ops.NewUUIDv7(), "user_id": bobID, "duration_minutes": 5}, http.StatusOK, nil)
	result = ops.UsageListResult{}
	call(root, ops.OpUsageList, ops.UsageListArgs{Section: "sessions"}, http.StatusOK, &result)
	if len(result.Sessions) != 1 || result.Sessions[0].ID != bobSession || result.Sessions[0].BucketID != "" || result.Sessions[0].AccountAlias != sharedName {
		t.Fatalf("act-as metadata and membership: %+v", result.Sessions)
	}
	call(root, ops.OpUsageBucketList, ops.UsageBucketListArgs{}, http.StatusForbidden, nil)
	call(root, ops.OpUsageList, ops.UsageListArgs{Section: "sessions", BucketID: private.ID}, http.StatusForbidden, nil)
	call(root, ops.OpUsageAccountSet, oldClient, http.StatusForbidden, nil)
	account(root, sharedName, false, 0)
}

func TestUsageHTTPMetadataDoesNotRouteOfflineConsole(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	bobID := d.user("bob")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	worker := d.enrol("bob-laptop", bobID, store.WorkerKindPrivate)
	ctx := context.Background()
	now := time.Now()
	report := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: now.UnixMilli(),
		Sessions: []ops.UsageSession{{ID: ops.UsageID("session", "offline"), Name: "offline-session", AuthMode: "unknown", Source: "fixture", ObservedAt: now.UnixMilli()}},
	}
	if err := d.st.SaveUsage(ctx, worker, bobID, report, now); err != nil {
		t.Fatal(err)
	}
	code, body, _ := d.hc.do(http.MethodGet, ops.RESTPrefix+ops.OpUsageList+"?section=sessions", nil, root)
	if code != http.StatusOK || !strings.Contains(body, "offline-session") {
		t.Fatalf("offline usage: %d %s", code, body)
	}
	for _, headers := range []map[string]string{root, bob} {
		code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpSessionSnapshot,
			map[string]any{"target": map[string]any{"worker_id": worker, "session_name": "offline-session"}}, headers)
		if code == http.StatusOK || !strings.Contains(body, "worker_offline") {
			t.Fatalf("console snapshot was not refused for an offline Worker: %d %s", code, body)
		}
	}
}

func TestUsageHTTPLastKnownAveragesKeepScopeAndFreshMean(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	rootID, bobID := d.userID("root"), d.user("bob")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	rootWorker := d.enrol("root-workstation", rootID, store.WorkerKindPrivate)
	bobWorker := d.enrol("bob-laptop", bobID, store.WorkerKindPrivate)
	now := time.Now().Truncate(time.Millisecond)
	oldest, newest := now.Add(-time.Hour), now.Add(-30*time.Minute)
	window := func(scope string, reset time.Time, used *float64) ops.UsageWindow {
		return ops.UsageWindow{Scope: scope, Period: "rolling", DurationMS: new((7 * 24 * time.Hour).Milliseconds()),
			ResetsAt: new(reset.UnixMilli()), UsedPercent: used}
	}
	account := func(id string, at time.Time, windows ...ops.UsageWindow) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("weekly-fixture", id), Provider: "Anthropic", AuthMode: "subscription",
			Source: "claude-usage", ObservedAt: at.UnixMilli(), Windows: windows}
	}
	save := func(worker, owner string, accounts ...ops.UsageAccount) {
		t.Helper()
		if err := d.st.SaveUsage(t.Context(), worker, owner, ops.UsageReport{
			Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Accounts: accounts,
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	later := now.Add(48 * time.Hour)
	save(bobWorker, bobID,
		account("first", oldest, window("general", later, new(0.0)), window("model Fable", later, new(11.0))),
		account("second", newest, window("general", later, new(24.0)), window("model Fable", later, new(39.0))),
		account("expired", oldest, window("general", now.Add(-time.Minute), new(75.0))),
		account("unknown", oldest, window("general", later, nil)),
	)
	save(rootWorker, rootID, account("fresh", now, window("general", later, new(51.0)), window("model Fable", later, new(71.0))))

	read := func(headers map[string]string) map[string]ops.UsageWindowGroup {
		t.Helper()
		var got ops.UsageListResult
		code, body, _ := d.hc.do(http.MethodGet, ops.RESTPrefix+ops.OpUsageList+"?section=overview", nil, headers)
		if code != http.StatusOK {
			t.Fatalf("read overview: %d %s", code, body)
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if got.Overview == nil || len(got.Overview.Groups) != 2 {
			t.Fatalf("expected separate general and Fable cohorts: %s", body)
		}
		byScope := make(map[string]ops.UsageWindowGroup)
		for _, g := range got.Overview.Groups {
			byScope[g.Scope] = g
		}
		return byScope
	}
	bobGroups, rootGroups := read(bob), read(root)
	for _, w := range []struct {
		scope          string
		stale, unknown int
		last, fresh    float64
	}{
		{"general", 3, 1, 12, 51},
		{"model Fable", 2, 2, 25, 71},
	} {
		last := bobGroups[w.scope]
		want := ops.UsageLastKnownMean{MeanUsedPercent: w.last, Accounts: 2, OldestAt: oldest.UnixMilli(), NewestAt: newest.UnixMilli()}
		if last.Known != 0 || last.Stale != w.stale || last.Unknown != w.unknown ||
			last.MeanUsedPercent != nil || last.LatestKnown == nil || *last.LatestKnown != want {
			t.Fatalf("unexpected all-stale %s cohort in private view: %+v, last known %+v", w.scope, last, last.LatestKnown)
		}
		fresh := rootGroups[w.scope]
		if fresh.Known != 1 || fresh.Stale != w.stale || fresh.Unknown != w.unknown ||
			fresh.MeanUsedPercent == nil || *fresh.MeanUsedPercent != w.fresh || fresh.LatestKnown != nil {
			t.Fatalf("unexpected mixed %s cohort in domain view: %+v", w.scope, fresh)
		}
	}
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	formatTime := func(at time.Time) string { return at.In(warsaw).Format("2 Jan 15:04 MST") }
	for _, v := range []struct {
		headers   map[string]string
		want      []string
		without   string
		lastKnown int
	}{
		{bob, []string{"12.0%", "25.0%", "0 fresh · 3 older · 1 unknown", "0 fresh · 2 older · 2 unknown",
			formatTime(oldest) + " – " + formatTime(newest)}, "51.0%", 2},
		{root, []string{"51.0%", "71.0%"}, "", 0},
	} {
		_, table, found := strings.Cut(d.page("/usage", v.headers), `id="usage-limit-summary"`)
		if !found {
			t.Fatal("account averages table was not rendered")
		}
		table, _, _ = strings.Cut(table, "</table>")
		for _, want := range v.want {
			if !strings.Contains(table, want) {
				t.Errorf("account averages omitted %q: %s", want, table)
			}
		}
		if v.without != "" && strings.Contains(table, v.without) {
			t.Errorf("account averages included %q: %s", v.without, table)
		}
		if got := strings.Count(table, "Last known · 2 accounts"); got != v.lastKnown {
			t.Errorf("account averages labelled %d last-known results, want %d", got, v.lastKnown)
		}
	}
}

func TestUsageHTTPWindowInsights(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	bobID, rootID := d.user("bob"), d.userID("root")
	bob, _ := d.login("bob")
	root, _ := d.login("root")
	const workerName = "Fixture analysis workstation"
	bobWorker := d.enrol(workerName, bobID, store.WorkerKindPrivate)
	rootWorker := d.enrol("Fixture private peer", rootID, store.WorkerKindPrivate)
	oldWorker := d.connectReadbackWorker(bobWorker, bobID, nil, false, nil)
	bobAccount, rootAccount := ops.UsageID("insight", "member"), ops.UsageID("insight", "private peer")
	const week = 168 * time.Hour
	measured := time.Now().Add(-time.Minute).Truncate(time.Minute)
	reset := measured.Add(week / 2)
	fableMeasured, fableReset := measured.Add(-45*time.Minute), measured.Add(36*time.Hour)
	window := func(scope string, reset time.Time, used float64) ops.UsageWindow {
		return ops.UsageWindow{Scope: scope, Period: "rolling", DurationMS: new(week.Milliseconds()),
			ResetsAt: new(reset.UnixMilli()), UsedPercent: new(used)}
	}
	session := func(name string, at time.Time, counters ops.UsageCounters) ops.UsageSession {
		return ops.UsageSession{ID: ops.UsageID("insight-session", name), Name: name, AuthMode: "subscription",
			Provider: "Anthropic", ObservedAt: at.UnixMilli(), Source: "fixture", UsageCounters: counters}
	}
	save := func(worker, owner, id, label string, at time.Time, window ops.UsageWindow, sessions ...ops.UsageSession) {
		t.Helper()
		for i := range sessions {
			sessions[i].AccountID = id
		}
		r := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(), Sessions: sessions,
			Accounts: []ops.UsageAccount{{ID: id, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-usage",
				Label: label, NativeLabel: label, ObservedAt: at.UnixMilli(), Windows: []ops.UsageWindow{window}}}}
		if err := d.st.SaveUsage(t.Context(), worker, owner, r, at); err != nil {
			t.Fatal(err)
		}
	}
	const bobLabel, peerLabel = "analyst@example.test", "peer-canary@example.test"
	for _, point := range []struct{ hours, used int }{{24, 40}, {12, 45}, {6, 50}, {1, 56}} {
		at := measured.Add(-time.Duration(point.hours) * time.Hour)
		save(bobWorker, bobID, bobAccount, bobLabel, at, window("general", reset, float64(point.used)))
	}
	save(bobWorker, bobID, bobAccount, bobLabel, fableMeasured, window("model Fable", fableReset, 23))
	save(bobWorker, bobID, bobAccount, bobLabel, measured, window("general", reset, 57.5),
		session("input-only", measured, ops.UsageCounters{InputTokens: new(int64(12345)), CacheReadTokens: new(int64(43210))}),
		session("zero-output", measured, ops.UsageCounters{OutputTokens: new(int64(0)), ReasoningTokens: new(int64(43210))}))
	save(rootWorker, rootID, rootAccount, peerLabel, measured, window("general", reset, 99),
		session("peer", measured, ops.UsageCounters{InputTokens: new(int64(54321))}))

	read := func(headers map[string]string, query string) ops.UsageListResult {
		t.Helper()
		status, body, _ := d.hc.do(http.MethodGet, ops.RESTPrefix+ops.OpUsageList+"?"+query, nil, headers)
		if status != http.StatusOK {
			t.Fatalf("usage_list %s returned %d: %s", query, status, body)
		}
		for _, key := range []string{`"quota_trends"`, `"weight"`, `"points"`, `"rate"`} {
			if strings.Contains(body, key) {
				t.Errorf("usage_list exposed private trend field %s", key)
			}
		}
		var result ops.UsageListResult
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	accountQuery := "section=accounts&subscription_only=true&worker_id=" + bobWorker
	account := read(bob, accountQuery)
	if len(account.Accounts) != 1 || account.Accounts[0].ID != bobAccount {
		t.Fatalf("the filtered member view returned %+v", account.Accounts)
	}
	row := account.Accounts[0]
	short := bobWorker[len(bobWorker)-8:]
	if row.WorkerID != bobWorker || row.WorkerShortID != short || row.WorkerName != workerName || row.NativeLabel != bobLabel {
		t.Fatalf("account source and identity = %+v", row)
	}
	insights := func(r ops.UsageAccountRow) map[string]ops.UsageWindowInsight {
		t.Helper()
		if len(r.Windows) != 2 || len(r.WindowInsights) != len(r.Windows) {
			t.Fatalf("expected two independently annotated allowances, got %v / %v", r.Windows, r.WindowInsights)
		}
		byScope := make(map[string]ops.UsageWindowInsight)
		for i, w := range r.Windows {
			byScope[w.Scope] = r.WindowInsights[i]
		}
		return byScope
	}
	byScope := insights(row)
	general, fable := byScope["general"], byScope["model Fable"]
	checkClock := func(in ops.UsageWindowInsight, resets, at time.Time) {
		t.Helper()
		remaining := resets.UnixMilli() - account.AsOf
		wantPosition := 100 * float64(week.Milliseconds()-remaining) / float64(week.Milliseconds())
		if in.MeasuredAt != at.UnixMilli() || in.ResetInMS == nil || *in.ResetInMS != remaining ||
			in.WeekPositionPercent == nil || math.Abs(*in.WeekPositionPercent-wantPosition) > 1e-8 {
			t.Fatalf("allowance clock for %s / %s: %+v", resets, at, in)
		}
	}
	checkClock(general, reset, measured)
	checkClock(fable, fableReset, fableMeasured)
	if general.Reading != "current" || general.Pace != "too_fast" || general.Basis != "recent_trend" ||
		general.ExpectedUsedPercent == nil || *general.ExpectedUsedPercent != 50 ||
		general.BudgetDeltaPoints == nil || *general.BudgetDeltaPoints != 7.5 || general.PaceDeltaPercent == nil || *general.PaceDeltaPercent != 15 {
		t.Fatalf("midweek budget projection: %+v", general)
	}
	if fable.Reading != "older" || fable.Pace != "stale" || fable.Basis != "" {
		t.Fatalf("an old Fable reading supplies no current risk: %+v", fable)
	}
	if len(general.Lookbacks) != 4 || len(fable.Lookbacks) != 4 || len(general.Forecasts) != 3 || len(fable.Forecasts) != 3 {
		t.Fatalf("unexpected lookback or forecast horizons: %+v / %+v", general, fable)
	}
	for i, want := range []struct {
		hours                            int
		used, expected, difference, rate float64
	}{{1, 1.5, 0.60, 0.90, 152}, {6, 7.5, 3.57, 3.93, 110}, {12, 12.5, 7.14, 5.36, 75}, {24, 17.5, 14.29, 3.21, 22.5}} {
		look := general.Lookbacks[i]
		observation := ops.UsagePaceComparison{From: measured.Add(-time.Duration(want.hours) * time.Hour).UnixMilli(), To: measured.UnixMilli(),
			CoveredMS: (time.Duration(want.hours) * time.Hour).Milliseconds(), UsedPoints: want.used, ExpectedPoints: want.expected,
			BudgetDeltaPoints: want.difference, PaceDeltaPercent: want.rate, Pace: "too_fast"}
		if look.Hours != want.hours || look.Status != "measured" || look.Observation == nil || *look.Observation != observation {
			t.Fatalf("%dh lookback = %+v / %+v, want %+v", want.hours, look, look.Observation, observation)
		}
		if old := fable.Lookbacks[i]; old.Hours != want.hours || old.Status != "insufficient_history" || old.Observation != nil {
			t.Fatalf("Fable %dh borrowed unsupported history: %+v", want.hours, old)
		}
	}
	last := 57.5
	for i, hours := range []int{6, 12, 24} {
		f := general.Forecasts[i]
		if f.Hours != hours || f.Status != "estimated" || f.Risk != "amber" || f.UsedPercent == nil || *f.UsedPercent <= last || *f.UsedPercent >= 100 {
			t.Fatalf("%dh forecast for general: %+v", hours, f)
		}
		last = *f.UsedPercent
		if old := fable.Forecasts[i]; old.Hours != hours || old.Status != "stale" || old.UsedPercent != nil || old.Risk != "" {
			t.Fatalf("%dh stale Fable forecast: %+v", hours, old)
		}
	}
	allBob := read(bob, "section=accounts")
	if len(allBob.Accounts) != 1 || allBob.Accounts[0].ID != bobAccount || len(read(bob, "section=accounts&worker_id="+rootWorker).Accounts) != 0 {
		t.Fatal("member gained the other owner's account or history")
	}
	if peer := read(root, "section=accounts&worker_id="+rootWorker); len(peer.Accounts) != 1 || peer.Accounts[0].NativeLabel != peerLabel {
		t.Fatalf("peer was absent even from its authorized view: %+v", peer.Accounts)
	}
	view := read(bob, "section=overview&worker_id="+bobWorker).Overview
	if view == nil || view.Accounts != 1 || view.Budget == nil || view.Budget.Ahead != 1 || view.Budget.Older != 0 || view.Tokens == nil {
		t.Fatalf("member overview = %+v", view)
	}
	if token := view.Tokens; token.Sessions != 2 || token.InputSessions != 1 || token.OutputSessions != 1 ||
		token.InputTokens == nil || *token.InputTokens != 12345 || token.OutputTokens == nil || *token.OutputTokens != 0 ||
		token.ObservedAt != measured.UnixMilli() || token.OldestObservedAt != measured.UnixMilli() {
		t.Fatalf("overview token coverage = %+v", token)
	}
	if peer := read(bob, "section=overview&worker_id="+rootWorker).Overview; peer == nil || peer.Accounts != 0 || peer.Tokens == nil || peer.Tokens.Sessions != 0 {
		t.Fatalf("guessed Worker ID exposed the peer overview: %+v", peer)
	}
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	formatReading := func(at time.Time) string { return at.In(warsaw).Format("2 Jan 15:04 MST") }

	for _, page := range []struct{ url, key string }{{"/usage?worker=" + bobWorker, "subscription-"}, {"/usage?view=accounts&worker=" + bobWorker, "account-"}} {
		body := d.page(page.url, bob)
		_, memberRow, found := strings.Cut(body, `data-key="`+page.key+bobAccount+`"`)
		memberRow, _, _ = strings.Cut(memberRow, "</tr>")
		memberRow = html.UnescapeString(memberRow)
		if !found || strings.Contains(body, peerLabel) || strings.Contains(body, rootAccount) || strings.Contains(body, "Stale window") {
			t.Fatalf("%s is missing the member row, exposed the private peer, or used ambiguous stale language", page.url)
		}
		for _, want := range []string{bobLabel, `aria-label="Worker ` + workerName + ` · ` + short + `">` + short, `role="tooltip">` + workerName,
			"15% too fast", "7.5 pts ahead", "Waiting for comparable readings from this allowance.", "Forecasts resume when a new reading arrives",
			"+0.90", "+3.93", "+5.36", "+3.21", "+152.0% rate", "+22.5% rate",
			formatReading(measured.Add(-24*time.Hour)) + " – " + formatReading(measured)} {
			if !strings.Contains(memberRow, want) {
				t.Errorf("%s: member row omitted %q", page.url, want)
			}
		}
		generalHTML, fableHTML := "", ""
		for _, limit := range strings.Split(memberRow, `<li class="usage-limit">`)[1:] {
			limit, _, _ = strings.Cut(limit, "</li>")
			switch {
			case strings.Contains(limit, `>All models · Weekly</span>`):
				generalHTML = limit
			case strings.Contains(limit, `>Fable · Weekly</span>`):
				fableHTML = limit
			}
		}
		for _, marker := range []struct {
			html, countdown string
			in              ops.UsageWindowInsight
		}{{generalHTML, "in 3d 11h", general}, {fableHTML, "in 1d 11h", fable}} {
			_, position, present := strings.Cut(marker.html, `<line x1="`)
			position, _, _ = strings.Cut(position, `%"`)
			got, err := strconv.ParseFloat(position, 64)
			if !present || err != nil || math.Abs(got-*marker.in.WeekPositionPercent) > 0.01 {
				t.Errorf("%s: marker %q disagrees with API %.4f%%", page.url, position, *marker.in.WeekPositionPercent)
			}
			if !strings.Contains(marker.html, marker.countdown) {
				t.Errorf("%s: allowance omitted countdown %q", page.url, marker.countdown)
			}
		}
		laterRows := read(bob, accountQuery).Accounts
		if len(laterRows) != 1 || laterRows[0].ID != bobAccount {
			t.Fatalf("%s: subsequent API read lost the member account", page.url)
		}
		later := insights(laterRows[0])["general"]
		if len(later.Forecasts) != len(general.Forecasts) {
			t.Fatalf("%s: subsequent API read lost forecast horizons", page.url)
		}
		for i, before := range general.Forecasts {
			wantEstimate := func(f ops.UsageForecast) string {
				return fmt.Sprintf(`<span class="usage-horizon">+%dh </span><span class="usage-estimate">%.1f%%</span>`, f.Hours, *f.UsedPercent)
			}
			after := later.Forecasts[i]
			if after.UsedPercent == nil || !strings.Contains(generalHTML, wantEstimate(before)) && !strings.Contains(generalHTML, wantEstimate(after)) {
				t.Errorf("%s: %dh forecast differs from both surrounding API readings", page.url, before.Hours)
			}
		}
		if page.key == "subscription-" {
			for _, value := range []string{"Running sessions · tokens", "<b>12\u202f345</b> in (1/2)", "<b>0</b> out (1/2)"} {
				if !strings.Contains(body, value) {
					t.Errorf("%s: token summary omitted %q", page.url, value)
				}
			}
		}
	}
	if n := oldWorker.opened(); n != 0 {
		t.Fatalf("reading Hub projections opened %d streams to the older Worker", n)
	}
}

func TestUsageHTTPPlanDisplay(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	rootID, bobID := d.userID("root"), d.user("bob")
	root, _ := d.login("root")
	bob, _ := d.login("bob")
	rootWorker := d.enrol("root-workstation", rootID, store.WorkerKindPrivate)
	bobWorker := d.enrol("bob-laptop", bobID, store.WorkerKindPrivate)
	now := time.Now()
	save := func(worker, owner, provider, plan string) string {
		t.Helper()
		account := ops.UsageAccount{
			ID: ops.UsageID("plan-display", provider, plan), Provider: provider, Plan: plan,
			AuthMode: "subscription", Source: "native-account", NativeLabel: plan + "@example.test", ObservedAt: now.UnixMilli(),
		}
		report := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: now.UnixMilli(), Accounts: []ops.UsageAccount{account}}
		if err := d.st.SaveUsage(t.Context(), worker, owner, report, now); err != nil {
			t.Fatal(err)
		}
		return account.ID
	}
	pro := save(rootWorker, rootID, "OpenAI", "pro")
	ultra := save(bobWorker, bobID, "Anthropic", "ultra")
	const alias = "Research subscription"
	code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageAccountSet, ops.UsageAccountSetArgs{AccountID: ultra, Description: new(alias)}, bob)
	if code != http.StatusOK {
		t.Fatalf("save alias: %d %s", code, body)
	}
	read := func(headers map[string]string, worker string) []ops.UsageAccountRow {
		t.Helper()
		path := ops.RESTPrefix + ops.OpUsageList + "?section=accounts"
		if worker != "" {
			path += "&worker_id=" + worker
		}
		code, body, _ := d.hc.do(http.MethodGet, path, nil, headers)
		if code != http.StatusOK {
			t.Fatalf("list accounts: %d %s", code, body)
		}
		var result ops.UsageListResult
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		return result.Accounts
	}
	check := func(rows []ops.UsageAccountRow, id, plan, label, detail, name string) {
		t.Helper()
		if len(rows) != 1 || rows[0].ID != id {
			t.Fatalf("expected just account %s, got %+v", id, rows)
		}
		got := rows[0]
		if got.Plan != plan || got.PlanLabel != label || !strings.Contains(got.PlanDetail, detail) || got.Alias != name {
			t.Errorf("account plan/display/detail/alias = %q / %q / %q / %q, want %q / %q / detail containing %q / %q",
				got.Plan, got.PlanLabel, got.PlanDetail, got.Alias, plan, label, detail, name)
		}
	}
	check(read(root, rootWorker), pro, "pro", "Pro 200", "Codex subscription tier", "")
	check(read(bob, ""), ultra, "ultra", "Ultra 10×", "20×", alias)
	check(read(root, bobWorker), ultra, "ultra", "Ultra 10×", "20×", alias)
	if rows := read(bob, rootWorker); len(rows) != 0 {
		t.Fatalf("member's account query exposed another owner's plan: %+v", rows)
	}
}

func TestUsageHTTPResetForecast(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	ownerID, otherID := d.userID("root"), d.user("member")
	owner, _ := d.login("root")
	other, _ := d.login("member")
	worker := d.enrol("Forecast worker", ownerID, store.WorkerKindPrivate)
	otherWorker := d.enrol("Independent reader", otherID, store.WorkerKindPrivate)
	connected := d.connectReadbackWorker(worker, ownerID, nil, false, nil)
	account := ops.UsageID("forecast", "subscription")
	end := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	reset := end.Add(90 * time.Minute)
	// Both owners see the same provider account ID, but only one Worker
	// has a six-hour history. The other must never supply or inherit a rate.
	save := func(worker, owner string, at time.Time, used float64) {
		t.Helper()
		w := ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: new((168 * time.Hour).Milliseconds()),
			ResetsAt: new(reset.UnixMilli()), UsedPercent: new(used)}
		a := ops.UsageAccount{ID: account, Provider: "OpenAI", Plan: "pro", AuthMode: "subscription",
			Source: "codex-app-server", ObservedAt: at.UnixMilli(), Windows: []ops.UsageWindow{w}}
		r := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: at.UnixMilli(), Accounts: []ops.UsageAccount{a}}
		if err := d.st.SaveUsage(t.Context(), worker, owner, r, at); err != nil {
			t.Fatal(err)
		}
	}
	save(worker, ownerID, end.Add(-6*time.Hour), 20)
	save(worker, ownerID, end.Add(-time.Hour), 31.75)
	save(worker, ownerID, end, 32)
	save(otherWorker, otherID, end, 32)
	read := func(headers map[string]string, worker string) ops.UsageWindowInsight {
		t.Helper()
		status, body, _ := d.hc.do(http.MethodGet, ops.RESTPrefix+ops.OpUsageList+"?section=accounts&worker_id="+worker, nil, headers)
		var data ops.UsageListResult
		if status != http.StatusOK || json.Unmarshal([]byte(body), &data) != nil || len(data.Accounts) != 1 ||
			data.Accounts[0].ID != account || len(data.Accounts[0].WindowInsights) != 1 || strings.Count(body, `"reset_forecast":`) != 1 ||
			strings.Contains(body, `"points":`) || strings.Contains(body, `"quota_trends":`) {
			t.Fatalf("unexpected scoped usage response (%d) %s", status, body)
		}
		return data.Accounts[0].WindowInsights[0]
	}
	in := read(owner, worker)
	got := in.ResetForecast
	if got == nil || got.Status != "estimated" || got.Evidence != "measured" || got.LookbackHours != 6 || got.Partial ||
		got.CoveredMS != (6*time.Hour).Milliseconds() || got.From != end.Add(-6*time.Hour).UnixMilli() || got.To != end.UnixMilli() ||
		got.UsedPoints == nil || *got.UsedPoints != 12 || got.UsedPercent == nil || *got.UsedPercent != 35 ||
		got.DemandPercent == nil || *got.DemandPercent != 35 || got.Risk != "green" {
		t.Fatalf("reset estimate should be 32 + 12 × 1.5 / 6 = 35, got %+v", got)
	}
	if len(in.Forecasts) != 3 {
		t.Fatalf("fixed forecast count changed: %+v", in.Forecasts)
	}
	for i, f := range in.Forecasts {
		if f.Hours != []int{6, 12, 24}[i] || f.Status != "reset" || f.UsedPercent != nil {
			t.Fatalf("fixed horizon changed: %+v", f)
		}
	}
	// Without its own pair of readings the other owner gets only the average
	// of its own balance since the cycle started, never the first owner's rate.
	if missing := read(other, otherWorker).ResetForecast; missing == nil || missing.Status != "estimated" ||
		missing.Basis != "cycle_average" || !missing.Partial || missing.To-missing.From != missing.CoveredMS ||
		missing.DemandPercent == nil || *missing.DemandPercent == 35 || missing.UsedPoints == nil || *missing.UsedPoints == 12 {
		t.Fatalf("absent history borrowed a forecast: %+v", missing)
	}
	for _, view := range []string{"overview", "accounts"} {
		url := "/usage?view=" + view + "&worker="
		body := d.page(url+worker, owner)
		if !strings.Contains(body, `class="usage-reset-forecast" data-status="estimated"`) ||
			!strings.Contains(body, `class="usage-reset-forecast-details"`) ||
			!strings.Contains(body, "35% used") || !strings.Contains(body, "At reset") {
			t.Errorf("%s omitted the same per-allowance reset result in the row or its details", view)
		}
		limited := d.page(url+otherWorker, other)
		if !strings.Contains(limited, `class="usage-reset-forecast" data-status="estimated" data-evidence="measured" data-basis="cycle_average"`) ||
			!strings.Contains(limited, "32.29% used") || !strings.Contains(limited, "Average since this allowance started") || strings.Contains(limited, "35% used") {
			t.Errorf("%s did not respect the selected Worker's history", view)
		}
	}
	if n := connected.opened(); n != 0 {
		t.Fatalf("forecast reads opened %d Worker streams", n)
	}
}
