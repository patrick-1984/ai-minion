package web

// Android release discovery on the pages (AND-04, AND-39): every page and
// action that needs the Android build to send asks the Hub's one shared
// Android catalog (updates.AndroidCatalog), wired in by the server, so the
// rows, the Update button, Update all outdated, the automatic updates and
// Add worker agree. Without a catalog (tests, a Hub assembled without the
// updates module) the image's own Android build counts, as before.

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/updates"
)

type androidCatalogFuncs struct {
	target func(installed string, component bool) updates.AndroidTarget
	status func() updates.AndroidStatus
}

var androidCatalog atomic.Pointer[androidCatalogFuncs]

// SetAndroidCatalog installs the shared Android catalog (nil removes it).
// target answers for a Worker that runs installed ("" for a fresh install);
// component is true when it announces self.update.component.v1.
func SetAndroidCatalog(target func(installed string, component bool) updates.AndroidTarget, status func() updates.AndroidStatus) {
	if target == nil || status == nil {
		androidCatalog.Store(nil)
		return
	}
	androidCatalog.Store(&androidCatalogFuncs{target: target, status: status})
}

// androidTarget is the Android target of a Worker that runs installed, from
// the catalog; ok is false without a catalog.
func androidTarget(installed string, component bool) (updates.AndroidTarget, bool) {
	f := androidCatalog.Load()
	if f == nil {
		return updates.AndroidTarget{}, false
	}
	return f.target(installed, component), true
}

// AndroidAttemptInfo is the Hub's automatic update attempt of one Worker.
type AndroidAttemptInfo struct {
	Build, Tag, State, Reason string
	Tries                     int
	NextAt, SentAt            time.Time
}

type androidAttemptFuncs struct {
	get   func(ctx context.Context, workerID string) (AndroidAttemptInfo, bool)
	reset func(ctx context.Context, workerID string) error
}

var androidAttempts atomic.Pointer[androidAttemptFuncs]

// SetAndroidAttempts installs how the pages read a Worker's automatic update
// attempt and how an explicit Update starts a new one (nil removes them).
func SetAndroidAttempts(get func(ctx context.Context, workerID string) (AndroidAttemptInfo, bool), reset func(ctx context.Context, workerID string) error) {
	if get == nil || reset == nil {
		androidAttempts.Store(nil)
		return
	}
	androidAttempts.Store(&androidAttemptFuncs{get: get, reset: reset})
}

// resetAndroidAttempt makes an explicit Update a new attempt: the stored one
// (with its retries or its block) is dropped.
func resetAndroidAttempt(ctx context.Context, workerID string) {
	if f := androidAttempts.Load(); f != nil {
		_ = f.reset(context.WithoutCancel(ctx), workerID)
	}
}

// AndroidUpdateReport is the update block of an Android Worker's page: what
// the Hub knows about Android releases and this Worker's attempt.
type AndroidUpdateReport struct {
	// Off is true while release discovery is off.
	Off bool
	// Channel, LastCheck (last successful check), NextCheck (next attempt)
	// and CheckReason (the last check's error, or why it does not run).
	Channel, LastCheck, NextCheck, CheckReason string
	// Target is the build the Hub would send now ("" when none), Reason
	// the exact reason when there is none, or where an unverified target
	// comes from.
	Target, Reason string
	// Attempt describes the automatic attempt ("" when none), NextAttempt
	// its next retry.
	Attempt, NextAttempt string
}

func formatUTC(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// androidUpdateReport builds the report for a Worker that runs build.
func androidUpdateReport(ctx context.Context, workerID, build string, component bool) (AndroidUpdateReport, bool) {
	f := androidCatalog.Load()
	if f == nil {
		return AndroidUpdateReport{}, false
	}
	st := f.status()
	t := f.target(build, component)
	rep := AndroidUpdateReport{Off: st.Off, Channel: st.Channel, LastCheck: formatUTC(st.LastSuccess),
		NextCheck: formatUTC(st.NextAttempt), CheckReason: st.Reason, Target: t.Tag, Reason: t.Reason}
	if a := androidAttempts.Load(); a != nil {
		if at, ok := a.get(ctx, workerID); ok {
			rep.Attempt = attemptText(at)
			if at.State == "retry" {
				rep.NextAttempt = formatUTC(at.NextAt)
			}
		}
	}
	return rep, true
}

// attemptText words a stored attempt.
func attemptText(a AndroidAttemptInfo) string {
	s := a.Tag
	switch a.State {
	case "reserved", "unknown":
		s += ": sent; the Hub is checking with the device whether it arrived"
	case "attention":
		s += ": did not install; press Update to try again"
	case "sent":
		s += ": sent, the device works on it"
	case "retry":
		s += ": failed for a passing reason; the Hub tries again by itself"
	case "exhausted":
		s += ": failed after every retry; press Update to try again"
	case "blocked":
		s += ": stopped; the Hub does not repeat it by itself (press Update to try again)"
	case "succeeded":
		if strings.HasPrefix(a.Reason, "up to date") {
			return s + ": " + upToDateText(a.Reason)
		}
		s += ": installed"
	default:
		s += ": " + a.State
	}
	if a.Reason != "" && a.State != "succeeded" {
		s += " (" + a.Reason + ")"
	}
	return s
}
