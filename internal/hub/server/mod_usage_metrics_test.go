package server

import (
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/obs/otlptest"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type usageMetricReceiver struct {
	url      string
	requests atomic.Int64
	wrong    atomic.Int64
	metrics  chan otlptest.MetricBatch
}

func startUsageMetricReceiver(t *testing.T, header string) *usageMetricReceiver {
	t.Helper()
	r := &usageMetricReceiver{metrics: make(chan otlptest.MetricBatch, 32)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("X-Usage-Test") != header {
			r.wrong.Add(1)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		if req.URL.Path == "/v1/logs" {
			_, _ = io.Copy(io.Discard, req.Body)
			return
		}
		if req.URL.Path != "/v1/metrics" || req.Method != http.MethodPost || req.Header.Get("Content-Encoding") != "gzip" {
			r.wrong.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.requests.Add(1)
		zr, err := gzip.NewReader(req.Body)
		if err != nil {
			r.wrong.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer func() { _ = zr.Close() }()
		msg, err := otlptest.ReadMetrics(zr)
		if err != nil {
			r.wrong.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case r.metrics <- msg:
		default:
		}
	}))
	r.url = srv.URL
	t.Cleanup(srv.Close)
	return r
}

func (r *usageMetricReceiver) next(t *testing.T) otlptest.MetricBatch {
	t.Helper()
	select {
	case msg := <-r.metrics:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatalf("no OTLP export (%d metric requests, %d invalid requests)", r.requests.Load(), r.wrong.Load())
		return otlptest.MetricBatch{}
	}
}

type usageMetricsHub struct {
	*dashHub
	settings *SettingsService
	obs      *ObsService
}

func startUsageMetricsHub(t *testing.T, dir string, overrides env) *usageMetricsHub {
	t.Helper()
	d := &usageMetricsHub{dashHub: &dashHub{t: t}}
	r := NewRegistry()
	registerAuditModule(r)
	for _, err := range []error{
		registerCore(r), registerStore(r),
		r.Register("obs", obsModuleOrder, initObs, DeclaresService[*ObsService]()),
		r.Register(settingsModuleName, settingsModuleOrder, func(ctx context.Context, e *Env) error {
			var err error
			d.st, err = Require[*store.Store](e)
			if err != nil {
				return err
			}
			aud, err := Require[SettingsAuditor](e)
			if err != nil {
				return err
			}
			d.settings, err = NewSettingsService(ctx, SettingsDeps{Store: d.st, Auditor: aud, LookupEnv: overrides.lookup})
			if err != nil {
				return err
			}
			return Provide(e, d.settings)
		}, DeclaresService[*SettingsService]()),
		r.Register("logging", loggingModuleOrder, func(ctx context.Context, e *Env) error {
			var err error
			d.obs, err = Require[*ObsService](e)
			if err != nil {
				return err
			}
			return initLogging(ctx, e)
		}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, live, err := logx.NewLiveLocal(logx.Options{Level: "info", Format: logx.FormatText, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	d.h = startHub(t, &Config{DataDir: dir, LogLive: live}, r)
	return d
}

func (d *usageMetricsHub) settingsSet(t *testing.T, changes ...ops.SettingChange) {
	t.Helper()
	if _, err := d.settings.Set(t.Context(), admin, batchArgs(changes...)); err != nil {
		t.Fatal(err)
	}
}

func (d *usageMetricsHub) useSink(t *testing.T, r *usageMetricReceiver, header string) {
	t.Helper()
	d.settingsSet(t, ops.SettingChange{Key: "otel", Value: "on"}, ops.SettingChange{Key: "otel_endpoint", Value: r.url},
		ops.SettingChange{Key: "otel_headers", Value: "X-Usage-Test: " + header})
}

func (d *usageMetricsHub) saveTrend(t *testing.T, now time.Time) []string {
	t.Helper()
	owner := d.user("private-metrics-user")
	worker := d.enrol("private-metrics-worker", owner, store.WorkerKindPrivate)
	const privateModel = "private-export-model-name"
	id := ops.UsageID("metrics", "trend")
	for i, hours := range []time.Duration{24, 12, 6, 1, 0} {
		at, balance := now.Add(-hours*time.Hour), []float64{8, 15, 21, 26, 30}[i]
		weekReset := now.Add(120 * time.Hour)
		account := ops.UsageAccount{ID: id, Provider: "OpenAI", Label: "private-metrics-alias", AuthMode: "subscription",
			Source: "codex-app-server", ObservedAt: at.UnixMilli(), Windows: []ops.UsageWindow{
				nativeCheckQuota("general", weekReset, balance),
				nativeCheckQuota("model "+privateModel, weekReset, balance+1),
			}}
		if hours == 0 {
			expired := nativeCheckQuota("expired quota", now.Add(-time.Hour), 60)
			unknown := nativeCheckQuota("missing quota", weekReset, 60)
			unknown.UsedPercent = nil
			small := nativeCheckQuota("codex.secondary", now.Add(2*time.Hour), 7)
			small.DurationMS = new((5 * time.Hour).Milliseconds())
			account.Windows = append(account.Windows, expired, unknown, small)
		}
		nativeCheckSave(t, d.dashHub, worker, owner, at, account, false)
	}
	return []string{owner, worker, id, privateModel, "private-metrics-user", "private-metrics-worker", "private-metrics-alias"}
}

func TestHubUsageMetricsOTLPProjection(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "65")
	const credential = "private-otlp-header-only"
	r := startUsageMetricReceiver(t, credential)
	d := startUsageMetricsHub(t, t.TempDir(), nil)
	now := time.Now().UTC().Truncate(time.Millisecond)
	private := d.saveTrend(t, now)
	owner := d.user("native-metrics-user")
	worker := d.enrol("native-metrics-worker", owner, store.WorkerKindPrivate)
	id := ops.UsageID("metrics", "native")
	before := now.Add(-time.Hour)
	nativeCheckSave(t, d.dashHub, worker, owner, before.Add(-time.Minute), nativeCheckFixtureAccount(id, before.Add(-time.Minute), "claude-account"), true)
	weekly := nativeCheckQuota("general", now.Add(120*time.Hour), 45)
	nativeCheckRun(t, d.dashHub, worker, owner, id, before, weekly)
	nativeCheckRun(t, d.dashHub, worker, owner, id, now, weekly)
	const privateProvider = "private-unregistered-provider"
	otherWorker := d.enrol("unknown-provider-worker", owner, store.WorkerKindPrivate)
	otherID := ops.UsageID("metrics", "unregistered")
	nativeCheckSave(t, d.dashHub, otherWorker, owner, now, ops.UsageAccount{
		ID: otherID, Provider: privateProvider, AuthMode: "subscription", Source: "gemini-quota", ObservedAt: now.UnixMilli(),
		Windows: []ops.UsageWindow{nativeCheckQuota("general", now.Add(100*time.Hour), 17)},
	}, false)
	d.useSink(t, r, credential)
	msg := r.next(t)
	if r.wrong.Load() != 0 {
		t.Fatal("an OTLP request carried the wrong path or credential")
	}
	wire := msg.Text
	for _, sentinel := range append(private, owner, worker, id, credential, "fixture@example.test", "fixture-quota-pane", privateProvider, otherWorker, otherID) {
		if strings.Contains(wire, sentinel) {
			t.Fatal("private data reached the metric payload")
		}
	}
	type pointKey struct{ provider, scope, name, evidence, hours string }
	points := map[pointKey]otlptest.MetricPoint{}
	for _, p := range msg.Gauges {
		if !strings.HasPrefix(p.Name, "minion.usage.") {
			t.Fatalf("auto exported a non-usage gauge: %s", p.Name)
		}
		for name, value := range p.Attrs {
			switch name {
			case "minion.usage.account", "minion.usage.window":
				if raw, err := hex.DecodeString(value); err != nil || len(raw) != 16 {
					t.Fatalf("attribute %s is not an opaque 128-bit key", name)
				}
			case "minion.usage.provider", "minion.usage.scope", "minion.usage.evidence", "minion.usage.hours":
			default:
				t.Fatalf("unexpected usage attribute %s", name)
			}
		}
		k := pointKey{p.Attrs["minion.usage.provider"], p.Attrs["minion.usage.scope"], strings.TrimPrefix(p.Name, "minion.usage."),
			p.Attrs["minion.usage.evidence"], p.Attrs["minion.usage.hours"]}
		if _, ok := points[k]; ok {
			t.Fatalf("unexpected duplicate series for projection %+v", k)
		}
		points[k] = p
	}
	assert := func(provider, scope, name, evidence, hours, unit string, value, tolerance float64) {
		t.Helper()
		p, ok := points[pointKey{provider, scope, name, evidence, hours}]
		if !ok || p.Unit != unit || math.Abs(p.Value-value) > tolerance {
			t.Errorf("%s %s %s(%s/%s): got %v %s (present=%t), want %v ± %v %s", provider, scope, name, evidence, hours, p.Value, p.Unit, ok, value, tolerance, unit)
		}
	}
	assert("openai", "general", "consumed", "", "", "%", 30, 0)
	assert("openai", "general", "free", "", "", "%", 70, 0)
	assert("openai", "general", "expected", "measured", "", "%", 28.57, 0)
	assert("openai", "general", "week_elapsed", "", "", "%", 28.57, .02)
	assert("openai", "general", "reset_in", "", "", "s", 432000, 10)
	assert("openai", "general", "budget_gap", "measured", "", "{percentage_point}", 1.43, 0)
	assert("openai", "general", "relative_rate", "measured", "", "%", 5, 0)
	assert("openai", "other", "consumed", "", "", "%", 31, 0)
	assert("openai", "codex.secondary", "consumed", "", "", "%", 7, 0)
	assert("other", "general", "consumed", "", "", "%", 17, 0)
	for i, hours := range []string{"1", "6", "12", "24"} {
		assert("openai", "general", "lookback_consumed", "measured", hours, "{percentage_point}", []float64{4, 9, 15, 22}[i], 0)
		assert("openai", "general", "lookback_budget_gap", "measured", hours, "{percentage_point}", []float64{3.4, 5.43, 7.86, 7.71}[i], 0)
		assert("openai", "general", "lookback_relative_rate", "measured", hours, "%", []float64{572, 152, 110, 54}[i], 0)
		assert("openai", "general", "lookback_coverage", "measured", hours, "s", []float64{3600, 21600, 43200, 86400}[i], 0)
	}
	for i, hours := range []string{"6", "12", "24"} {
		assert("openai", "general", "forecast_consumed", "measured", hours, "%", []float64{36.71, 41.55, 49.60}[i], .15)
		assert("openai", "general", "forecast_risk", "measured", hours, "1", 2, 0)
		assert("anthropic", "general", "forecast_consumed", "if_unchanged", hours, "%", []float64{50.625, 56.25, 67.5}[i], .03)
	}
	assert("anthropic", "general", "reading_age", "", "", "s", 3600, 10)
	assert("anthropic", "general", "native_check_age", "", "", "s", 0, 10)
	assert("anthropic", "general", "expected", "measured", "", "%", 27.98, 0)
	assert("anthropic", "general", "expected", "if_unchanged", "", "%", 28.57, 0)
	assert("anthropic", "general", "budget_gap", "measured", "", "{percentage_point}", 17.02, 0)
	assert("anthropic", "general", "budget_gap", "if_unchanged", "", "{percentage_point}", 16.43, 0)
	assert("anthropic", "general", "relative_rate", "measured", "", "%", 60.85, 0)
	assert("anthropic", "general", "relative_rate", "if_unchanged", "", "%", 57.5, 0)
	assert("anthropic", "general", "lookback_compared_age", "if_unchanged", "1", "s", 3600, 10)
	for _, k := range []pointKey{
		{"anthropic", "general", "forecast_consumed", "measured", "6"},
		{"anthropic", "general", "lookback_consumed", "native_reported", "1"},
		{"anthropic", "general", "lookback_consumed", "if_unchanged", "1"},
		{"openai", "codex.secondary", "forecast_consumed", "measured", "6"},
	} {
		if _, ok := points[k]; ok {
			t.Errorf("unexpected projection for unavailable evidence: %+v", k)
		}
	}
}

func TestHubUsageMetricsOTLPResetForecast(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "65")
	for _, key := range []string{"MINION_OTEL", "MINION_OTEL_ENDPOINT", "MINION_OTEL_METRICS", "MINION_OTEL_HEADERS_FILE"} {
		t.Setenv(key, "")
	}
	const credential = "private-reset-receiver-credential"
	r := startUsageMetricReceiver(t, credential)
	_, live, err := logx.NewLiveLocal(logx.Options{Level: "info", Format: logx.FormatText, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := startUsageHTTPHubWithLogging(t, t.TempDir(), live)
	root, _ := d.login("root")
	owner := d.user("private-reset-owner")
	reader := d.enrol("private-reset-reader", owner, store.WorkerKindPrivate)
	peer := d.enrol("private-reset-peer", owner, store.WorkerKindPrivate)
	native := d.enrol("private-reset-native", owner, store.WorkerKindPrivate)
	measuredID, nativeID, staleID := ops.UsageID("reset", "measured"), ops.UsageID("reset", "native"), ops.UsageID("reset", "stale")
	end := time.Now().UTC().Truncate(time.Millisecond).Add(-10 * time.Minute)
	reset := end.Add(90 * time.Minute)
	short := func(used float64) ops.UsageWindow {
		w := nativeCheckQuota("codex.secondary", end.Add(2*time.Hour), used)
		w.DurationMS = new((5 * time.Hour).Milliseconds())
		return w
	}
	save := func(worker, id string, at time.Time, windows ...ops.UsageWindow) {
		t.Helper()
		nativeCheckSave(t, d, worker, owner, at, ops.UsageAccount{ID: id, Provider: "OpenAI", Label: "private-reset-alias",
			AuthMode: "subscription", Source: "codex-app-server", ObservedAt: at.UnixMilli(), Windows: windows}, false)
	}
	save(reader, staleID, end.Add(-8*time.Hour), nativeCheckQuota("general", reset, 17))
	save(reader, measuredID, end.Add(-6*time.Hour), nativeCheckQuota("general", reset, 20), nativeCheckQuota("codex.primary", reset, 80),
		nativeCheckQuota("private-full-history", reset, 80))
	save(reader, measuredID, end.Add(-2*time.Hour), nativeCheckQuota("general", reset, 27), nativeCheckQuota("codex.primary", reset, 91), short(11),
		nativeCheckQuota("private-full-history", reset, 92))
	save(reader, staleID, end.Add(-2*time.Hour+time.Second), nativeCheckQuota("general", reset, 19))
	save(reader, measuredID, end, nativeCheckQuota("general", reset, 32), nativeCheckQuota("codex.primary", reset, 98), short(15),
		nativeCheckQuota("private-exhausted-window", reset, 100), nativeCheckQuota("private-full-history", reset, 100),
		nativeCheckQuota("private-missing-history", reset, 21),
		nativeCheckQuota("private-reset-expired", end.Add(-time.Hour), 61))
	save(peer, measuredID, end.Add(-6*time.Hour-time.Minute), nativeCheckQuota("general", reset, 2))
	save(peer, measuredID, end.Add(-time.Minute), nativeCheckQuota("general", reset, 8))
	before := end.Add(-6 * time.Hour)
	nativeCheckSave(t, d, native, owner, before.Add(-time.Minute), nativeCheckFixtureAccount(nativeID, before.Add(-time.Minute), "claude-account"), true)
	weekly := nativeCheckQuota("general", end.Add(120*time.Hour), 45)
	nativeCheckRun(t, d, native, owner, nativeID, before, weekly, nativeCheckQuota("private-native-omitted", end.Add(120*time.Hour), 16))
	nativeCheckRun(t, d, native, owner, nativeID, end, weekly)

	code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpSettingsSet, batchArgs(ops.SettingChange{Key: "otel", Value: "on"},
		ops.SettingChange{Key: "otel_endpoint", Value: r.url}, ops.SettingChange{Key: "otel_headers", Value: "X-Usage-Test: " + credential}), root)
	if code != http.StatusOK {
		t.Fatalf("enable metrics: %d %s", code, body)
	}
	code, body, _ = d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageList, ops.UsageListArgs{Section: "accounts"}, root)
	var result ops.UsageListResult
	if err := json.Unmarshal([]byte(body), &result); code != http.StatusOK || err != nil {
		t.Fatalf("read forecasts: status %d, decode %v", code, err)
	}
	type forecast struct {
		used, risk, coverage float64
		demand               *float64
		evidence             string
	}
	checks := map[[2]string]forecast{
		{measuredID, "general"}:                  {35, 1, 21600, new(35.0), "measured"},
		{measuredID, "codex.primary"}:            {100, 3, 21600, new(102.5), "measured"},
		{measuredID, "codex.secondary"}:          {19, 1, 7200, new(19.0), "measured"},
		{measuredID, "private-exhausted-window"}: {100, 3, 0, nil, "measured"},
		{measuredID, "private-full-history"}:     {100, 3, 21600, new(105.0), "measured"},
		{measuredID, "private-missing-history"}:  {21.19, 1, 0, new(21.19), "measured"}, // cycle average: one reading, no coverage
		{nativeID, "general"}:                    {45, 1, 21600, new(45.0), "if_unchanged"},
	}
	series := map[[2]string]forecast{}
	for _, a := range result.Accounts {
		for i, w := range a.Windows {
			key := [2]string{a.ID, w.Scope}
			want, ok := checks[key]
			if !ok {
				continue
			}
			insight := a.WindowInsights[i]
			f := insight.ResetForecast
			if f == nil || f.UsedPercent == nil || *f.UsedPercent != want.used ||
				(f.DemandPercent == nil) != (want.demand == nil) || want.demand != nil && *f.DemandPercent != *want.demand ||
				f.CoveredMS != int64(want.coverage*1000) && f.Basis != "cycle_average" || f.Evidence != want.evidence {
				t.Fatalf("API allowance %s %s did not resolve to the expected forecast: %+v", a.Provider, w.Scope, f)
			}
			if a.MetricAccount == "" || insight.MetricWindow == "" {
				t.Fatal("an API allowance has no opaque metric keys")
			}
			series[[2]string{a.MetricAccount, insight.MetricWindow}] = want
			delete(checks, key)
		}
	}
	if len(checks) != 0 {
		t.Fatalf("%d forecast fixtures were missing in the API", len(checks))
	}
	for range 2 {
		msg := r.next(t)
		for _, secret := range []string{credential, owner, reader, peer, native, measuredID, nativeID, staleID, "private-reset-", "private-exhausted-window", "private-full-history", "private-missing-history", "private-native-omitted", "fixture@example.test", "fixture-quota-pane"} {
			if strings.Contains(msg.Text, secret) {
				t.Fatal("private data reached the OTLP receiver")
			}
		}
		type value struct {
			amount float64
			unit   string
		}
		wantPoints := map[[3]string]value{}
		for key, f := range series {
			wantPoints[[3]string{key[0], key[1], "consumed"}] = value{f.used, "%"}
			if f.demand != nil {
				wantPoints[[3]string{key[0], key[1], "demand"}] = value{*f.demand, "%"}
			}
			wantPoints[[3]string{key[0], key[1], "risk"}] = value{f.risk, "1"}
			if f.coverage > 0 {
				wantPoints[[3]string{key[0], key[1], "coverage"}] = value{f.coverage, "s"}
			}
		}
		for _, p := range msg.Gauges {
			kind, ok := strings.CutPrefix(p.Name, "minion.usage.reset_forecast_")
			if !ok {
				continue
			}
			id := [2]string{p.Attrs["minion.usage.account"], p.Attrs["minion.usage.window"]}
			key := [3]string{id[0], id[1], kind}
			want, ok := wantPoints[key]
			if !ok || p.Value != want.amount || p.Unit != want.unit || p.Attrs["minion.usage.evidence"] != series[id].evidence ||
				len(p.Attrs) != 5 || p.Attrs["minion.usage.provider"] == "" || p.Attrs["minion.usage.scope"] == "" {
				t.Errorf("unexpected or duplicate point for %s: %v %s with %v", p.Name, p.Value, p.Unit, p.Attrs)
			}
			delete(wantPoints, key)
		}
		if len(wantPoints) != 0 || r.wrong.Load() != 0 {
			t.Fatalf("collector missed %d forecast points and received %d invalid requests", len(wantPoints), r.wrong.Load())
		}
	}
}

func usageTrendIdentity(t *testing.T, msg otlptest.MetricBatch) [2]string {
	t.Helper()
	for _, p := range msg.Gauges {
		if p.Name == "minion.usage.consumed" && p.Attrs["minion.usage.provider"] == "openai" && p.Attrs["minion.usage.scope"] == "general" {
			id := [2]string{p.Attrs["minion.usage.account"], p.Attrs["minion.usage.window"]}
			if id[0] == "" || id[1] == "" {
				t.Fatal("allowance identity is missing")
			}
			return id
		}
	}
	t.Fatal("the stored allowance did not reach the collector")
	return [2]string{}
}

func TestHubUsageMetricsOTLPLiveSettings(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "65")
	a, b := startUsageMetricReceiver(t, "test-first-header"), startUsageMetricReceiver(t, "test-rotated-header")
	d := startUsageMetricsHub(t, t.TempDir(), nil)
	d.saveTrend(t, time.Now())
	d.obs.Metrics.SetOnline(func() int64 { return 1 })
	d.obs.Metrics.ConnOpened()
	d.useSink(t, a, "test-first-header")
	// An actual traffic event in auto mode cannot turn on traffic series.
	d.obs.Metrics.ConnOpened()
	first := a.next(t)
	identity := usageTrendIdentity(t, first)
	if strings.Contains(first.Text, "minion.worker.") {
		t.Fatal("auto enabled traffic export")
	}

	d.useSink(t, b, "test-rotated-header")
	oldCount := a.requests.Load()
	if got := usageTrendIdentity(t, b.next(t)); got != identity {
		t.Fatal("endpoint and credential rotation changed the allowance identity")
	}

	// Traffic opt-ins retain automatic usage export. The online gauge is
	// emitted without needing a Worker connection or a traffic event.
	for _, level := range []string{"basic", "detailed"} {
		d.settingsSet(t, ops.SettingChange{Key: "otel_metrics", Value: level})
		d.obs.Metrics.Op("synthetic-traffic-worker", "sessions_list", "ok", time.Millisecond)
		deadline := time.After(5 * time.Second)
		wait := true
		for wait {
			select {
			case msg := <-b.metrics:
				wire := msg.Text
				if strings.Contains(wire, "minion.worker.online") && strings.Contains(wire, "minion.worker.op.count") &&
					strings.Contains(wire, "minion.worker.op.duration") == (level == "detailed") {
					if got := usageTrendIdentity(t, msg); got != identity {
						t.Fatalf("%s changed the allowance identity", level)
					}
					wait = false
				}
			case <-deadline:
				t.Fatalf("%s did not export traffic with usage", level)
			}
		}
	}
	d.settingsSet(t, ops.SettingChange{Key: "otel_metrics", Value: "off"})
	quiet := func() {
		t.Helper()
		before := b.requests.Load()
		time.Sleep(220 * time.Millisecond)
		if got := b.requests.Load(); got != before {
			t.Fatalf("disabled metrics reached the configured destination (%d requests after switch)", got-before)
		}
	}
	quiet()
	for len(b.metrics) > 0 {
		<-b.metrics
	}
	d.settingsSet(t, ops.SettingChange{Key: "otel_metrics", Value: "auto"})
	usageTrendIdentity(t, b.next(t))
	d.settingsSet(t, ops.SettingChange{Key: "otel", Value: "off"})
	quiet()
	if got := a.requests.Load(); got != oldCount || a.wrong.Load() != 0 || b.wrong.Load() != 0 {
		t.Fatalf("rotation left %d requests on the retired destination, invalid requests %d and %d", got-oldCount, a.wrong.Load(), b.wrong.Load())
	}
}

func TestHubUsageMetricsOTLPShutdown(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "60000")
	r := startUsageMetricReceiver(t, "test-startup-header")
	credential := filepath.Join(t.TempDir(), "otlp-headers")
	if err := os.WriteFile(credential, []byte("X-Usage-Test: test-startup-header"), 0o600); err != nil {
		t.Fatal(err)
	}
	overrides := env{"MINION_OTEL": "on", "MINION_OTEL_ENDPOINT": r.url, "MINION_OTEL_HEADERS_FILE": credential}
	dir := t.TempDir()
	d := startUsageMetricsHub(t, dir, overrides)
	d.saveTrend(t, time.Now())
	if r.requests.Load() != 0 {
		t.Fatal("usage exported before the configured periodic interval")
	}
	d.h.stop(t)
	first := usageTrendIdentity(t, r.next(t))
	d = startUsageMetricsHub(t, dir, overrides)
	d.h.stop(t)
	if got := usageTrendIdentity(t, r.next(t)); got != first {
		t.Fatal("restart changed the stored allowance identity")
	}
	otherHub := startUsageMetricsHub(t, t.TempDir(), overrides)
	otherHub.saveTrend(t, time.Now())
	otherHub.h.stop(t)
	if got := usageTrendIdentity(t, r.next(t)); got[0] == first[0] || got[1] == first[1] {
		t.Fatal("independent Hubs exported a common private identifier")
	}
	if r.wrong.Load() != 0 {
		t.Fatal("the final metrics export used the wrong endpoint or credential")
	}
}

func TestUsageHTTPMetricKeysRequireDomainAdminAndActiveExport(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "65")
	for _, key := range []string{"MINION_OTEL", "MINION_OTEL_ENDPOINT", "MINION_OTEL_METRICS", "MINION_OTEL_HEADERS_FILE"} {
		t.Setenv(key, "")
	}
	_, live, err := logx.NewLiveLocal(logx.Options{Level: "info", Format: logx.FormatText, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	const credential = "usage-api-collector-key"
	receiver := startUsageMetricReceiver(t, credential)
	d, keys := startUsageHTTPHubWithLogging(t, t.TempDir(), live)
	ownerID := d.user("usage-key-owner")
	adminID := d.userID("root")
	root, _ := d.login("root")
	owner, _ := d.login("usage-key-owner")
	worker := d.enrol("usage-key-worker", ownerID, store.WorkerKindPrivate)
	pending := d.enrol("usage-key-pending", ownerID, store.WorkerKindPrivate)
	now := time.Now()
	account := func(name, mode string) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("http-metric-key", name), Provider: "OpenAI", AuthMode: mode,
			ObservedAt: now.UnixMilli(), Source: "codex-app-server", Windows: []ops.UsageWindow{nativeCheckQuota("general", now.Add(100*time.Hour), 30)}}
	}
	subscription, apiAccount, custom := account("subscription", "subscription"), account("api", "api"), account("custom", "subscription")
	apiAccount.Windows = nil
	custom.CustomEndpoint = true
	if err := d.st.SaveUsage(t.Context(), worker, ownerID, ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(),
		Accounts: []ops.UsageAccount{subscription, apiAccount, custom}}, now); err != nil {
		t.Fatal(err)
	}
	pendingAccount := account("pending", "subscription")
	nativeCheckSave(t, d, pending, ownerID, now, pendingAccount, false)
	if _, err := d.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='pending' WHERE id=?`, pending); err != nil {
		t.Fatal(err)
	}
	all := nominationScope{all: true, actions: []ops.Action{ops.ActionRead, ops.ActionManage}}
	keys.mu.Lock()
	keys.known["mn_usage_metric_admin"] = api.KeyIdentity{KeyID: "metric-admin", Principal: authz.NewAPIKeyPrincipal(adminID, all, "")}
	keys.known["mn_usage_metric_read"] = api.KeyIdentity{KeyID: "metric-read", Principal: authz.NewAPIKeyPrincipal(adminID,
		nominationScope{all: true, actions: []ops.Action{ops.ActionRead}}, "")}
	keys.known["mn_usage_metric_worker"] = api.KeyIdentity{KeyID: "metric-worker", Principal: authz.NewAPIKeyPrincipal(adminID,
		keyScope{worker: {ops.ActionRead, ops.ActionManage}}, "")}
	keys.mu.Unlock()
	call := func(headers map[string]string, op string, args any) string {
		t.Helper()
		code, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+op, args, headers)
		if code != http.StatusOK {
			t.Fatalf("%s: HTTP %d: %s", op, code, body)
		}
		return body
	}
	check := func(headers map[string]string, filter string, want [2]string) {
		t.Helper()
		body := call(headers, ops.OpUsageList, ops.UsageListArgs{Section: "accounts", WorkerID: filter})
		var result ops.UsageListResult
		if err := json.Unmarshal([]byte(body), &result); err != nil || len(result.Accounts) != 3 {
			t.Fatalf("wanted three approved account rows, got %d: %v", len(result.Accounts), err)
		}
		if want[0] == "" && (strings.Contains(body, `"metric_account"`) || strings.Contains(body, `"metric_window"`)) {
			t.Fatal("the response exposes an unauthorized metric key")
		}
		found := false
		for _, row := range result.Accounts {
			if row.ID == pendingAccount.ID {
				t.Fatal("a pending Worker's account reached the API")
			}
			if row.ID != subscription.ID {
				if row.MetricAccount != "" || len(row.WindowInsights) > 0 && row.WindowInsights[0].MetricWindow != "" {
					t.Fatal("an API or custom-endpoint account received a metric key")
				}
				continue
			}
			found = true
			if len(row.WindowInsights) != 1 || [2]string{row.MetricAccount, row.WindowInsights[0].MetricWindow} != want {
				t.Fatal("the API metric keys did not agree with the collector")
			}
		}
		if !found {
			t.Fatal("the approved subscription was absent from the response")
		}
	}
	check(root, "", [2]string{})
	call(root, ops.OpSettingsSet, batchArgs(ops.SettingChange{Key: "otel", Value: "on"},
		ops.SettingChange{Key: "otel_endpoint", Value: receiver.url}, ops.SettingChange{Key: "otel_headers", Value: "X-Usage-Test: " + credential}))
	opaque := usageTrendIdentity(t, receiver.next(t))
	if opaque[0] == subscription.ID || opaque[1] == subscription.Windows[0].Scope || receiver.wrong.Load() != 0 {
		t.Fatal("collector received an unprotected key or an unexpected credential")
	}
	check(root, "", opaque)
	checkPage := func(headers map[string]string, visible bool) {
		t.Helper()
		for _, path := range []string{"/usage", "/usage?view=accounts"} {
			body := d.page(path, headers)
			for _, value := range []string{"OpenTelemetry series", opaque[0], opaque[1]} {
				if strings.Contains(body, value) != visible {
					t.Errorf("%s unexpected telemetry mapping visibility, want %t", path, visible)
				}
			}
		}
	}
	checkPage(root, true)
	checkPage(owner, false)
	check(asKey("mn_usage_metric_admin"), worker, opaque)
	check(asKey("mn_usage_metric_read"), "", [2]string{})
	check(asKey("mn_usage_metric_worker"), worker, [2]string{})
	check(owner, "", [2]string{})
	if body := call(root, ops.OpUsageList, ops.UsageListArgs{Section: "overview"}); strings.Contains(body, `"metric_account"`) || strings.Contains(body, `"metric_window"`) {
		t.Fatal("metric keys reached the usage overview")
	}
	call(root, ops.OpActAsStart, map[string]any{"request_id": ops.NewUUIDv7(), "user_id": ownerID, "duration_minutes": 5})
	check(root, "", [2]string{})
	call(root, ops.OpActAsStop, map[string]any{})
	call(root, ops.OpSettingsSet, setArgs("otel_metrics", "off"))
	check(root, "", [2]string{})
	checkPage(root, false)
}
