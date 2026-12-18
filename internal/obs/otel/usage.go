package otel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	scopeUsageMetrics = "github.com/patrick-1984/ai-minion/usage"
	usageReadTimeout  = 2 * time.Second
	usageMetricPrefix = "minion.usage."
	percentagePoints  = "{percentage_point}"
	// UsageMetricsKeyPurpose is the Hub's dedicated SecretBox derivation
	// purpose for stable subscription metric identifiers.
	UsageMetricsKeyPurpose = "otel-usage-metrics-v1"
)

type usageMetricSource struct {
	read func(context.Context, time.Time) ([]ops.UsageAccountRow, error)
	key  []byte
}

// SetUsage supplies the Hub's bounded stored projection and a dedicated Hub
// key for pseudonymous attributes. Call before enabling the metrics pipeline.
func (m *Metrics) SetUsage(read func(context.Context, time.Time) ([]ops.UsageAccountRow, error), key []byte) {
	if read != nil && len(key) > 0 {
		m.usage.Store(&usageMetricSource{read: read, key: slices.Clone(key)})
	}
}

type usageGauges struct {
	consumed, free, expected, elapsed, weekElapsed, resetIn, readingAge, windowDuration metric.Float64ObservableGauge
	budgetGap, relativeRate, forecastConsumed, forecastRisk, nativeCheckAge             metric.Float64ObservableGauge
	lookbackConsumed, lookbackExpected, lookbackGap, lookbackRate, lookbackCoverage     metric.Float64ObservableGauge
	lookbackComparedAge                                                                 metric.Float64ObservableGauge
	resetConsumed, resetDemand, resetRisk, resetCoverage                                metric.Float64ObservableGauge
}

func (m *Metrics) registerUsageMetrics(meter metric.Meter) error {
	var instruments []metric.Observable
	var instrumentErr error
	gauge := func(name, unit, description string) metric.Float64ObservableGauge {
		g, err := meter.Float64ObservableGauge(usageMetricPrefix+name, metric.WithUnit(unit), metric.WithDescription(description))
		if err != nil {
			instrumentErr = err
		} else {
			instruments = append(instruments, g)
		}
		return g
	}
	g := usageGauges{
		consumed:            gauge("consumed", "%", "Subscription allowance percentage consumed at the reading"),
		free:                gauge("free", "%", "Subscription allowance percentage remaining at the reading"),
		expected:            gauge("expected", "%", "Even-pace allowance percentage consumed at the reading"),
		elapsed:             gauge("elapsed", "%", "Percentage of the allowance window elapsed at export"),
		weekElapsed:         gauge("week_elapsed", "%", "Percentage of the weekly allowance window elapsed at export"),
		resetIn:             gauge("reset_in", "s", "Time until the provider-reported reset"),
		readingAge:          gauge("reading_age", "s", "Age of the stored allowance reading at export"),
		windowDuration:      gauge("window_duration", "s", "Provider-reported allowance window duration"),
		budgetGap:           gauge("budget_gap", percentagePoints, "Consumed minus expected percentage points at the reading"),
		relativeRate:        gauge("relative_rate", "%", "Signed relative change from an even pace at the reading"),
		forecastConsumed:    gauge("forecast_consumed", "%", "Projected allowance percentage consumed at the export horizon"),
		forecastRisk:        gauge("forecast_risk", "1", "Subscription forecast risk (1 green, 2 amber, 3 red)"),
		resetConsumed:       gauge("reset_forecast_consumed", "%", "Projected allowance percentage consumed immediately before reset, capped at 100"),
		resetDemand:         gauge("reset_forecast_demand", "%", "Projected demand as an uncapped percentage of the allowance immediately before reset"),
		resetRisk:           gauge("reset_forecast_risk", "1", "Allowance exhaustion risk at reset (1 green, 3 red)"),
		resetCoverage:       gauge("reset_forecast_coverage", "s", "Time between the comparable readings behind the allowance reset forecast"),
		nativeCheckAge:      gauge("native_check_age", "s", "Age of the matching native confirmation at export"),
		lookbackConsumed:    gauge("lookback_consumed", percentagePoints, "Allowance percentage points consumed over a comparable period"),
		lookbackExpected:    gauge("lookback_expected", percentagePoints, "Even-pace percentage points over a comparable period"),
		lookbackGap:         gauge("lookback_budget_gap", percentagePoints, "Consumed minus expected percentage points over a comparable period"),
		lookbackRate:        gauge("lookback_relative_rate", "%", "Signed relative change from an even pace over a comparable period"),
		lookbackCoverage:    gauge("lookback_coverage", "s", "Time between the two comparable readings"),
		lookbackComparedAge: gauge("lookback_compared_age", "s", "Age of the earlier response when a native check repeated its balance"),
	}
	if instrumentErr != nil {
		return instrumentErr
	}
	_, err := meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		source := m.usage.Load()
		if source == nil || ctx.Err() != nil {
			return nil
		}
		readCtx, cancel := context.WithTimeout(ctx, usageReadTimeout)
		defer cancel()
		now := time.Now()
		accounts, err := source.read(readCtx, now)
		if err == nil && readCtx.Err() == nil {
			g.observeAccounts(observer, accounts, source.key, now.UnixMilli())
		}
		// A failed usage read leaves this collection's usage series absent.
		// Traffic still exports through this reader.
		return nil
	}, instruments...)
	return err
}

func usagePseudonym(key []byte, kind, value string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(kind))
	mac.Write([]byte{0})
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// UsageMetricAccountKey returns the opaque account label exported to the
// collector. key is derived from the Hub's data key using UsageMetricsKeyPurpose.
func UsageMetricAccountKey(key []byte, accountID string) string {
	return usagePseudonym(key, "account", accountID)
}

// UsageMetricWindowKey returns the opaque allowance label within an account.
// It identifies an allowance across readings and provider resets.
func UsageMetricWindowKey(key []byte, accountID string, w ops.UsageWindow) string {
	var duration int64
	if w.DurationMS != nil {
		duration = *w.DurationMS
	}
	identity := fmt.Sprintf("%q/%q/%q/%q/%d", accountID, w.Scope, w.Period, w.Unit, duration)
	return usagePseudonym(key, "window", identity)
}

func usageProviderLabel(provider string) string {
	switch ops.UsageProvider(provider) {
	case "Anthropic":
		return "anthropic"
	case "OpenAI":
		return "openai"
	case "Google":
		return "google"
	case "OpenRouter":
		return "openrouter"
	case "DeepSeek":
		return "deepseek"
	case "Amazon Bedrock":
		return "amazon-bedrock"
	case "OpenCode Go":
		return "opencode-go"
	case "OpenCode Zen":
		return "opencode-zen"
	default:
		return "other"
	}
}

func usageScopeLabel(scope string) string {
	switch scope {
	case "general", "codex.primary", "codex.secondary":
		return scope
	default:
		return "other"
	}
}

func (g usageGauges) observeAccounts(observer metric.Observer, accounts []ops.UsageAccountRow, key []byte, now int64) {
	for _, a := range accounts {
		account := UsageMetricAccountKey(key, a.ID)
		provider := usageProviderLabel(a.Provider)
		for i, w := range a.Windows[:min(len(a.Windows), len(a.WindowInsights))] {
			in := a.WindowInsights[i]
			if !exportableUsageReading(w, in, now) {
				continue
			}
			attrs := []attribute.KeyValue{
				attribute.String(usageMetricPrefix+"account", account),
				attribute.String(usageMetricPrefix+"window", UsageMetricWindowKey(key, a.ID, w)),
				attribute.String(usageMetricPrefix+"provider", provider),
				attribute.String(usageMetricPrefix+"scope", usageScopeLabel(w.Scope)),
			}
			g.observeWindow(observer, w, in, attrs, now)
		}
	}
}

func exportableUsageReading(w ops.UsageWindow, in ops.UsageWindowInsight, now int64) bool {
	if (in.Reading != "current" && in.Reading != "older") || in.MeasuredAt <= 0 || in.MeasuredAt > now ||
		w.UsedPercent == nil || !finite(*w.UsedPercent) || *w.UsedPercent < 0 || *w.UsedPercent > 100 {
		return false
	}
	// An explicitly dated reading from before a known cycle does not
	// describe the allowance for that cycle. Undated resets and durations can
	// still accompany a real balance, with no cycle-derived calculations.
	return w.Period == "total" || w.ResetsAt == nil || w.DurationMS == nil || w.InMeasuredCycle(in.MeasuredAt, now)
}

func (g usageGauges) observeWindow(o metric.Observer, w ops.UsageWindow, in ops.UsageWindowInsight, attrs []attribute.KeyValue, now int64) {
	obs := newUsageObserver(o, attrs)
	obs.emit(g.consumed, w.UsedPercent)
	obs.emit(g.free, new(100-*w.UsedPercent))
	obs.emit(g.elapsed, in.ElapsedPercent)
	obs.emit(g.weekElapsed, in.WeekPositionPercent)
	obs.emit(g.readingAge, seconds(now-in.MeasuredAt))
	if w.DurationMS != nil && *w.DurationMS > 0 {
		obs.emit(g.windowDuration, seconds(*w.DurationMS))
	}
	if in.ResetInMS != nil && *in.ResetInMS > 0 {
		obs.emit(g.resetIn, seconds(*in.ResetInMS))
	}
	measured := newUsageObserver(o, usageEvidence(attrs, "measured"))
	measured.emit(g.expected, in.ExpectedUsedPercent)
	measured.emit(g.budgetGap, in.BudgetDeltaPoints)
	measured.emit(g.relativeRate, in.PaceDeltaPercent)
	g.observeForecasts(o, attrs, "measured", "estimated", in.Forecasts)
	g.observeResetForecast(o, attrs, in.ResetForecast)
	g.observeLookbacks(o, attrs, "measured", in.Lookbacks, now)
	if n := in.NativeCheck; n != nil && n.CheckedAt > 0 && n.CheckedAt <= now {
		obs.emit(g.nativeCheckAge, seconds(now-n.CheckedAt))
		if n.CheckedAt > in.MeasuredAt {
			g.observeForecasts(o, attrs, "if_unchanged", "if_unchanged", n.Forecasts)
			if in.Reading == "older" {
				conditional := newUsageObserver(o, usageEvidence(attrs, "if_unchanged"))
				conditional.emit(g.expected, n.ExpectedUsedPercent)
				conditional.emit(g.budgetGap, n.BudgetDeltaPoints)
				conditional.emit(g.relativeRate, n.PaceDeltaPercent)
			}
		}
		g.observeLookbacks(o, attrs, "native_reported", n.Lookbacks, now)
	}
}

func (g usageGauges) observeForecasts(o metric.Observer, attrs []attribute.KeyValue, evidence, status string, forecasts []ops.UsageForecast) {
	for _, f := range forecasts {
		if f.Status != status || f.UsedPercent == nil || !finite(*f.UsedPercent) || (f.Hours != 6 && f.Hours != 12 && f.Hours != 24) {
			continue
		}
		obs := usageHorizon(o, attrs, evidence, f.Hours)
		obs.emit(g.forecastConsumed, f.UsedPercent)
		switch f.Risk {
		case "green":
			obs.emit(g.forecastRisk, new(1.0))
		case "amber":
			obs.emit(g.forecastRisk, new(2.0))
		case "red":
			obs.emit(g.forecastRisk, new(3.0))
		}
	}
}

func (g usageGauges) observeResetForecast(o metric.Observer, attrs []attribute.KeyValue, f *ops.UsageResetForecast) {
	if f == nil || (f.Status != "estimated" && f.Status != "exhausted") || f.UsedPercent == nil || !finite(*f.UsedPercent) {
		return
	}
	switch f.Evidence {
	case "measured", "native_reported", "if_unchanged":
	default:
		return
	}
	obs := newUsageObserver(o, usageEvidence(attrs, f.Evidence))
	obs.emit(g.resetConsumed, f.UsedPercent)
	obs.emit(g.resetDemand, f.DemandPercent)
	// Coverage is the time between two comparable readings. A cycle average
	// has one reading, so it exports the estimate without a coverage.
	if f.CoveredMS > 0 && f.Basis != "cycle_average" {
		obs.emit(g.resetCoverage, seconds(f.CoveredMS))
	}
	switch f.Risk {
	case "green":
		obs.emit(g.resetRisk, new(1.0))
	case "red":
		obs.emit(g.resetRisk, new(3.0))
	}
}

func (g usageGauges) observeLookbacks(o metric.Observer, attrs []attribute.KeyValue, evidence string, lookbacks []ops.UsageLookback, now int64) {
	for _, l := range lookbacks {
		if l.Hours != 1 && l.Hours != 6 && l.Hours != 12 && l.Hours != 24 {
			continue
		}
		if l.Status == "unchanged" && evidence == "native_reported" && l.ComparedAt > 0 && l.ComparedAt <= now {
			usageHorizon(o, attrs, "if_unchanged", l.Hours).emit(g.lookbackComparedAge, seconds(now-l.ComparedAt))
		}
		if l.Observation == nil || l.Observation.CoveredMS <= 0 || (l.Status != "measured" && l.Status != "reported") {
			continue
		}
		obs := usageHorizon(o, attrs, evidence, l.Hours)
		p := l.Observation
		obs.emit(g.lookbackConsumed, &p.UsedPoints)
		obs.emit(g.lookbackExpected, &p.ExpectedPoints)
		obs.emit(g.lookbackGap, &p.BudgetDeltaPoints)
		obs.emit(g.lookbackRate, &p.PaceDeltaPercent)
		obs.emit(g.lookbackCoverage, seconds(p.CoveredMS))
	}
}

type usageObserver struct {
	o   metric.Observer
	opt metric.ObserveOption
}

func newUsageObserver(o metric.Observer, attrs []attribute.KeyValue) usageObserver {
	return usageObserver{o: o, opt: metric.WithAttributes(attrs...)}
}

func usageEvidence(attrs []attribute.KeyValue, evidence string) []attribute.KeyValue {
	return append(attrs, attribute.String(usageMetricPrefix+"evidence", evidence))
}

func usageHorizon(o metric.Observer, attrs []attribute.KeyValue, evidence string, hours int) usageObserver {
	return newUsageObserver(o, append(usageEvidence(attrs, evidence), attribute.Int(usageMetricPrefix+"hours", hours)))
}

func (o usageObserver) emit(g metric.Float64ObservableGauge, value *float64) {
	if value != nil && finite(*value) {
		o.o.ObserveFloat64(g, *value, o.opt)
	}
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func seconds(ms int64) *float64 { return new(float64(ms) / 1000) }
