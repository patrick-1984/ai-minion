package otel

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/patrick-1984/ai-minion/internal/ops"
	minionproto "github.com/patrick-1984/ai-minion/internal/proto"
)

// metricsReceiver is an in-process OTLP/HTTP metrics receiver.
type metricsReceiver struct {
	srv   *httptest.Server
	mu    sync.Mutex
	paths []string
	reqs  []*colmetrics.ExportMetricsServiceRequest
}

func newMetricsReceiver(t *testing.T) *metricsReceiver {
	r := &metricsReceiver{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body io.Reader = req.Body
		if req.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(req.Body)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			body = zr
		}
		data, _ := io.ReadAll(body)
		var m colmetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(data, &m); err != nil {
			w.WriteHeader(400)
			return
		}
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.reqs = append(r.reqs, &m)
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// point is one data point: the instrument, its attributes and its value.
type point struct {
	name  string
	attrs map[string]string
	value float64
}

func attrMap(kvs []*commonpb.KeyValue) map[string]string {
	m := map[string]string{}
	for _, kv := range kvs {
		switch v := kv.Value.Value.(type) {
		case *commonpb.AnyValue_StringValue:
			m[kv.Key] = v.StringValue
		case *commonpb.AnyValue_BoolValue:
			m[kv.Key] = strconv.FormatBool(v.BoolValue)
		case *commonpb.AnyValue_IntValue:
			m[kv.Key] = strconv.FormatInt(v.IntValue, 10)
		}
	}
	return m
}

// points returns the data points of the last export.
func (r *metricsReceiver) points() []point {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		return nil
	}
	var out []point
	for _, rm := range r.reqs[len(r.reqs)-1].ResourceMetrics {
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if s := m.GetSum(); s != nil {
					for _, dp := range s.DataPoints {
						out = append(out, point{m.Name, attrMap(dp.Attributes), float64(dp.GetAsInt())})
					}
				}
				if g := m.GetGauge(); g != nil {
					for _, dp := range g.DataPoints {
						out = append(out, point{m.Name, attrMap(dp.Attributes), float64(dp.GetAsInt()) + dp.GetAsDouble()})
					}
				}
				if h := m.GetHistogram(); h != nil {
					for _, dp := range h.DataPoints {
						out = append(out, point{m.Name, attrMap(dp.Attributes), float64(dp.Count)})
					}
				}
			}
		}
	}
	return out
}

func TestUsageMetricsRolloverAndSnapshotFailure(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "60000")
	receiver := newMetricsReceiver(t)
	m := NewMetrics()
	m.SetOnline(func() int64 { return 7 })
	var phase atomic.Int32
	m.SetUsage(func(_ context.Context, now time.Time) ([]ops.UsageAccountRow, error) {
		window := ops.UsageWindow{Scope: "general", Period: "rolling", UsedPercent: new(98.0),
			DurationMS: new((7 * 24 * time.Hour).Milliseconds()), ResetsAt: new(now.Add(48 * time.Hour).UnixMilli())}
		insight := ops.UsageWindowInsight{Reading: "current", MeasuredAt: now.UnixMilli(),
			Forecasts: []ops.UsageForecast{{Status: "estimated", Hours: 6, UsedPercent: new(100.0), Risk: "red"}}}
		insight.NativeCheck = &ops.UsageNativeCheck{CheckedAt: now.UnixMilli(), ExpectedUsedPercent: new(70.0),
			BudgetDeltaPoints: new(28.0), PaceDeltaPercent: new(40.0),
			Forecasts: []ops.UsageForecast{{Status: "if_unchanged", Hours: 6, UsedPercent: new(100.0), Risk: "red"}}}
		var err error
		switch phase.Load() {
		case 1:
			window.ResetsAt, insight.Reading = new(now.Add(-time.Hour).UnixMilli()), "reset"
			insight.Forecasts = nil
		case 2:
			window.ResetsAt, window.UsedPercent = new(now.Add(100*time.Hour).UnixMilli()), new(0.0)
			insight.Forecasts = []ops.UsageForecast{{Status: "estimated", Hours: 6, UsedPercent: new(0.0), Risk: "green"}}
		case 3:
			err = errors.New("synthetic usage snapshot failure")
		}
		return []ops.UsageAccountRow{{UsageAccount: ops.UsageAccount{ID: "synthetic-account", Provider: "Anthropic", AuthMode: "subscription",
			Windows: []ops.UsageWindow{window}}, WindowInsights: []ops.UsageWindowInsight{insight}}}, err
	}, []byte("synthetic Hub key for usage metric unit test"))
	if err := m.Configure(t.Context(), metricsConfig(t, receiver.srv.URL, MetricsBasic), nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Configure(context.Background(), MetricsConfig{Level: MetricsOff}, nil) })

	var windowKey string
	for i, tc := range []struct {
		present bool
		used    float64
		risk    float64
	}{{true, 98, 3}, {false, 0, 0}, {true, 0, 1}, {false, 0, 0}} {
		phase.Store(int32(i))
		if err := m.cur.Load().mp.ForceFlush(t.Context()); err != nil {
			t.Fatalf("phase %d failed to export: %v", i, err)
		}
		var seenUsed, seenRisk, seenTraffic bool
		for _, p := range receiver.points() {
			switch p.name {
			case "minion.worker.online":
				seenTraffic = p.value == 7
			case "minion.usage.consumed":
				seenUsed = true
				if p.value != tc.used {
					t.Errorf("phase %d exported %v used, want %v", i, p.value, tc.used)
				}
				key := p.attrs["minion.usage.window"]
				if i == 0 {
					windowKey = key
				}
				if key == "" || key != windowKey {
					t.Errorf("phase %d changed the allowance key at reset", i)
				}
			case "minion.usage.forecast_risk":
				seenRisk = true
				if p.value != tc.risk {
					t.Errorf("phase %d exported risk %v, want %v", i, p.value, tc.risk)
				}
			}
			if p.attrs["minion.usage.evidence"] == "if_unchanged" {
				t.Errorf("phase %d exported a conditional result at the actual measurement time", i)
			}
		}
		if seenUsed != tc.present || seenRisk != tc.present || !seenTraffic {
			t.Errorf("phase %d exported consumed=%t risk=%t traffic=%t", i, seenUsed, seenRisk, seenTraffic)
		}
	}
}

func TestUsageMetricsResetForecastEvidence(t *testing.T) {
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "60000")
	receiver := newMetricsReceiver(t)
	m := NewMetrics()
	var phase atomic.Int32
	m.SetUsage(func(_ context.Context, now time.Time) ([]ops.UsageAccountRow, error) {
		w := ops.UsageWindow{Scope: "general", Period: "rolling", UsedPercent: new(40.0),
			DurationMS: new((7 * 24 * time.Hour).Milliseconds()), ResetsAt: new(now.Add(48 * time.Hour).UnixMilli())}
		f := &ops.UsageResetForecast{Status: "estimated", Evidence: "native_reported", LookbackHours: 6, CoveredMS: 21600000,
			UsedPercent: new(56.0), DemandPercent: new(56.0), Risk: "green"}
		in := ops.UsageWindowInsight{Reading: "current", MeasuredAt: now.UnixMilli(), ResetForecast: f,
			Forecasts: []ops.UsageForecast{{Status: "estimated", Hours: 6, UsedPercent: new(42.0), Risk: "green"}}}
		switch phase.Load() {
		case 1:
			f.Status = "stale"
		case 2:
			f.Evidence = "private-unregistered-evidence"
		case 3:
			w.ResetsAt = new(now.UnixMilli())
		case 4:
			in.ResetForecast = nil
		}
		return []ops.UsageAccountRow{{UsageAccount: ops.UsageAccount{ID: "synthetic-account", Provider: "Anthropic", AuthMode: "subscription",
			Windows: []ops.UsageWindow{w}}, WindowInsights: []ops.UsageWindowInsight{in}}}, nil
	}, []byte("synthetic Hub key for reset forecast unit test"))
	if err := m.Configure(t.Context(), metricsConfig(t, receiver.srv.URL, MetricsBasic), nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Configure(context.Background(), MetricsConfig{Level: MetricsOff}, nil) })
	for i, desc := range []string{"native reported", "stale", "private evidence", "reset passed", "absent"} {
		phase.Store(int32(i))
		if err := m.cur.Load().mp.ForceFlush(t.Context()); err != nil {
			t.Fatalf("%s export: %v", desc, err)
		}
		want := map[string]float64{}
		if i == 0 {
			want = map[string]float64{"consumed": 56, "demand": 56, "risk": 1, "coverage": 21600}
		}
		for _, p := range receiver.points() {
			name, ok := strings.CutPrefix(p.name, "minion.usage.reset_forecast_")
			if !ok {
				continue
			}
			value, ok := want[name]
			if !ok || p.value != value || p.attrs["minion.usage.evidence"] != "native_reported" || p.attrs["minion.usage.hours"] != "" {
				t.Errorf("%s: unexpected or duplicate point %v", desc, p)
			}
			delete(want, name)
		}
		if len(want) != 0 {
			t.Errorf("%s: missing points %v", desc, want)
		}
	}
}

func TestMetricsIntervalRejectsOverflow(t *testing.T) {
	for _, value := range []string{"9223372036855", "9223372036854775807", "-1", "0"} {
		t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", value)
		if got := metricsInterval(); got != DefaultMetricsInterval {
			t.Errorf("interval %q = %s, want default %s", value, got, DefaultMetricsInterval)
		}
	}
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "1500")
	if got := metricsInterval(); got != 1500*time.Millisecond {
		t.Errorf("configured interval = %s", got)
	}
}

func metricsConfig(t *testing.T, url, level string) MetricsConfig {
	return MetricsConfig{Level: level, OTLP: resolveHub(t, nil, map[string]string{"otel": "on", "otel_endpoint": url, "otel_headers": "X-Key: k"})}
}

func record(m *Metrics) {
	m.ConnOpened()
	m.WSBytes("", false, 100) // handshake, unattributed
	m.WSBytes("w-1", true, 40)
	m.Frame("w-1", "op", true, 64)
	m.Op("w-1", "sessions_list", "ok", 20*time.Millisecond)
	m.Op("w-1", "made_up_op", "weird outcome", time.Millisecond)
	m.Call("pipe_send", "delivered")
	m.Admission("call", true)
	m.TurnIngest("busy")
	m.ConnClosed("w-1", true, time.Second)
}

func TestMetricsBasicAndDetailed(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	m.SetOnline(func() int64 { return 3 })
	if err := m.Configure(context.Background(), metricsConfig(t, rcv.srv.URL, MetricsBasic), nil); err != nil {
		t.Fatal(err)
	}
	record(m)
	if err := m.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range rcv.points() {
		names[p.name] = true
		if _, ok := p.attrs["minion.worker.id"]; ok {
			t.Fatalf("basic carries a Worker id: %+v", p)
		}
		if p.attrs["minion.op"] == "made_up_op" || p.attrs["minion.outcome"] == "weird outcome" {
			t.Fatalf("unbounded attribute: %+v", p)
		}
		if p.name == "minion.worker.online" && p.value != 3 {
			t.Fatalf("online = %v", p.value)
		}
	}
	for _, n := range []string{"minion.worker.connection.opened", "minion.worker.connection.closed", "minion.worker.online", "minion.worker.ws.io",
		"minion.worker.frame.io", "minion.worker.frame.count", "minion.worker.op.count", "minion.worker.call.count",
		"minion.worker.stream.admission", "minion.pipe.turn.ingest"} {
		if !names[n] {
			t.Errorf("basic lacks %s (got %v)", n, names)
		}
	}
	if names["minion.worker.op.duration"] || names["minion.worker.connection.duration"] {
		t.Error("basic has the detailed histograms")
	}
	if rcv.paths[0] != "/v1/metrics" {
		t.Fatalf("path %q", rcv.paths[0])
	}

	rcv2 := newMetricsReceiver(t)
	d := NewMetrics()
	if err := d.Configure(context.Background(), metricsConfig(t, rcv2.srv.URL, MetricsDetailed), nil); err != nil {
		t.Fatal(err)
	}
	record(d)
	_ = d.Shutdown(context.Background())
	got := map[string]bool{}
	for _, p := range rcv2.points() {
		got[p.name] = true
		if p.name == "minion.worker.ws.io" && p.attrs["minion.connection.authenticated"] == "false" && p.attrs["minion.worker.id"] != "" {
			t.Fatalf("unauthenticated bytes attributed: %+v", p)
		}
		if p.name == "minion.worker.frame.io" && p.attrs["minion.worker.id"] != "w-1" {
			t.Fatalf("detailed frame.io = %+v", p)
		}
	}
	if !got["minion.worker.op.duration"] || !got["minion.worker.connection.duration"] {
		t.Fatalf("detailed lacks the histograms: %v", got)
	}
}

// Beyond MaxMetricWorkers Workers, the further ones share one overflow series.
func TestMetricsWorkerOverflow(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	if err := m.Configure(context.Background(), metricsConfig(t, rcv.srv.URL, MetricsDetailed), nil); err != nil {
		t.Fatal(err)
	}
	for i := range MaxMetricWorkers + 20 {
		m.Frame("w-"+strconv.Itoa(i), "ev", false, 10)
	}
	_ = m.Shutdown(context.Background())
	workers, overflow := 0, 0.0
	for _, p := range rcv.points() {
		if p.name != "minion.worker.frame.count" {
			continue
		}
		if p.attrs["otel.metric.overflow"] == "true" {
			overflow += p.value
		} else if p.attrs["minion.worker.id"] != "" {
			workers++
		}
	}
	if workers != MaxMetricWorkers || overflow != 20 {
		t.Fatalf("workers %d overflow %v", workers, overflow)
	}
}

// Off records nothing and exports nothing; a level switch keeps the
// pipeline, a destination change builds a new one.
func TestMetricsOffAndSwitches(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	record(m) // off: no pipeline, nothing happens
	cfg := metricsConfig(t, rcv.srv.URL, MetricsBasic)
	if err := m.Configure(context.Background(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	first := m.cur.Load()
	cfg.Level = MetricsDetailed
	_ = m.Configure(context.Background(), cfg, nil)
	if m.cur.Load().mp == first.mp || !m.cur.Load().detailed {
		t.Fatal("a level switch kept the pipeline")
	}
	other := newMetricsReceiver(t)
	_ = m.Configure(context.Background(), metricsConfig(t, other.srv.URL, MetricsDetailed), nil)
	if m.cur.Load().mp == first.mp {
		t.Fatal("a new destination kept the old pipeline")
	}
	_ = m.Configure(context.Background(), MetricsConfig{Level: MetricsOff}, nil)
	if m.cur.Load() != nil {
		t.Fatal("off kept a pipeline")
	}
	if len(rcv.points()) != 0 {
		t.Fatal("a retired pipeline exported")
	}
}

// After a change from detailed to basic, no export carries a Worker id or a
// detailed histogram any more: the detailed pipeline is retired unexported.
func TestDowngradeDropsWorkerSeries(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	cfg := metricsConfig(t, rcv.srv.URL, MetricsDetailed)
	if err := m.Configure(context.Background(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	record(m)
	cfg.Level = MetricsBasic
	if err := m.Configure(context.Background(), cfg, nil); err != nil {
		t.Fatal(err)
	}
	m.Frame("w-1", "op", true, 10)
	_ = m.Shutdown(context.Background())
	pts := rcv.points()
	if len(pts) == 0 {
		t.Fatal("no export")
	}
	for _, p := range pts {
		if _, ok := p.attrs["minion.worker.id"]; ok || p.name == "minion.worker.op.duration" || p.name == "minion.worker.connection.duration" {
			t.Fatalf("detailed data after the downgrade: %+v", p)
		}
	}
}

// 400 Workers with every stream kind and direction keep their own frame
// series (the SDK's default limit of 2000 would merge them).
func TestFrameSeriesFitTheWorkerCap(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	if err := m.Configure(context.Background(), metricsConfig(t, rcv.srv.URL, MetricsDetailed), nil); err != nil {
		t.Fatal(err)
	}
	for i := range 400 {
		for _, k := range []string{"op", "ca", "ev"} {
			m.Frame("w-"+strconv.Itoa(i), k, true, 1)
			m.Frame("w-"+strconv.Itoa(i), k, false, 1)
		}
	}
	_ = m.Shutdown(context.Background())
	n := 0
	for _, p := range rcv.points() {
		if p.name != "minion.worker.frame.count" {
			continue
		}
		if p.attrs["otel.metric.overflow"] == "true" || p.attrs["minion.worker.id"] == "" {
			t.Fatalf("merged series: %+v", p)
		}
		n++
	}
	if n != 2400 {
		t.Fatalf("%d series, want 2400", n)
	}
}

// 500 Workers, every op the Hub sends and every error code that can come back
// keep their own series in detailed mode (the op counter and the duration
// histogram), none merges into the SDK overflow point.
func TestDetailedOpSeriesFitTheWorkerCap(t *testing.T) {
	if raceEnabled {
		// One export of 25,500 series outlasts the fixed export timeout
		// under the race detector; the count is deterministic, the normal
		// test run checks it.
		t.Skip("series budget is checked without -race")
	}
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	if err := m.Configure(context.Background(), metricsConfig(t, rcv.srv.URL, MetricsDetailed), nil); err != nil {
		t.Fatal(err)
	}
	var workerOps []string
	for _, o := range ops.All() {
		if o.Scope == ops.ScopeWorker {
			workerOps = append(workerOps, o.Name)
		}
	}
	codes := []string{"ok", "delivered", "unknown", string(minionproto.CodeForbidden), string(minionproto.CodeWorkerOffline), string(minionproto.CodeInternal), string(minionproto.CodeConnectionLost)}
	for i := range MaxMetricWorkers {
		for _, op := range workerOps {
			for _, c := range codes {
				m.Op("w-"+strconv.Itoa(i), op, c, time.Millisecond)
			}
		}
	}
	_ = m.Shutdown(context.Background())
	for _, p := range rcv.points() {
		if p.attrs["otel.metric.overflow"] == "true" {
			t.Fatalf("merged series: %s %+v", p.name, p.attrs)
		}
	}
	n := 0
	for _, p := range rcv.points() {
		if p.name == "minion.worker.op.count" {
			n++
		}
	}
	if want := MaxMetricWorkers * len(workerOps) * 3; n != want {
		t.Fatalf("%d op series, want %d", n, want)
	}
}

// Sequential configuration changes never see an earlier completed build as
// still outstanding.
func TestSequentialConfigureNeverReportsABlockedBuild(t *testing.T) {
	rcv := newMetricsReceiver(t)
	m := NewMetrics()
	defer func() { _ = m.Shutdown(context.Background()) }()
	for i := range 200 {
		lvl := MetricsBasic
		if i%2 == 1 {
			lvl = MetricsDetailed
		}
		if err := m.Configure(context.Background(), metricsConfig(t, rcv.srv.URL, lvl), nil); err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
	}
}
