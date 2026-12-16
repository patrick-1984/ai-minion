package web

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// An Android Worker offers Update (when idle) and Update now, both warning
// that its sessions restart and kept sessions come back; a Worker whose
// updates from the Hub are off offers no Update and says why.
func TestAndroidWorkerUpdateWarnsAboutSessions(t *testing.T) {
	withHubVersion(t, "v0.24.0")
	tv := wOld
	tv.ID, tv.Name, tv.Build, tv.Android = "w1", "tv", "v0.23.0", true
	off := tv
	off.ID, off.Name, off.AppUpdate = "w2", "phone", ops.WorkerAppUpdateOff
	admin := Dashboard{Admin: true, Workers: []WorkerRow{tv, off}}
	s, _ := listServer(t, Dashboard{}, admin)
	body := get(t, s, "/workers?scope=all", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `action="/workers/w1/update"`, `data-control="update-now"`, `sessions end; kept sessions come back`, `data-restart-impact`,
		`(updates from the Hub are off for this worker)`)
	mustNotHave(t, body, `action="/workers/w2/update"`)
	// AND-38: the restart impact is inline; neither Update nor Update now asks a second time.
	mustNotHave(t, body, `hx-confirm="Update the Minion app`)
}

// Update now sends now=true.
func TestAndroidUpdateNowSendsNow(t *testing.T) {
	withHubVersion(t, "v0.24.0")
	f := newFakeOps().reply(ops.OpWorkerUpdate, ops.WorkerUpdateResult{Accepted: true, From: "v0.23.0", To: "v0.24.0"}).
		reply(ops.OpWorkersList, listing(ops.WorkerInfo{ID: "w1", Online: true, Build: "v0.23.0", OS: "android"}))
	connect(t, f)
	rec := post(t, adminServer(t), "/workers/w1/update", adminHeader, url.Values{"android": {"1"}, "now": {"1"}})
	if rec.Code != 200 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	calls := f.called(ops.OpWorkerUpdate)
	if len(calls) != 1 || calls[0].Args["now"] != true {
		t.Fatalf("calls = %+v", calls)
	}
}

// The states of an Android app update are progress, not failures.
func TestUpdateStatusTextAndroidStates(t *testing.T) {
	const to = "v0.24.0"
	for state, want := range map[string]string{
		ops.UpdateStateDownloading:       "downloading and verifying",
		ops.UpdateStateStaged:            "verified (verified minion-android-0.24.0.apk)",
		ops.UpdateStateWaitingIdle:       "waiting until no client is attached and no agent is busy (verified minion-android-0.24.0.apk)",
		ops.UpdateStateInstalling:        "installing on the device",
		ops.UpdateStateNeedsConfirmation: "Android asks to confirm the update on the device",
		ops.UpdateStateWaitingApproval:   "waits for Install update in the Minion app",
	} {
		got := updateStatusText(ops.WorkerUpdateStatus{State: state, To: to, Detail: "verified minion-android-0.24.0.apk"}, to)
		if !isUpdateProgress(got) || !strings.Contains(got, want) {
			t.Errorf("%s: %q", state, got)
		}
	}
	got := updateStatusText(ops.WorkerUpdateStatus{State: ops.UpdateStateFailed, To: to, Error: "the app did not install the update (declined): "}, to)
	if isUpdateProgress(got) || !strings.HasPrefix(got, "Update to v0.24.0 failed") {
		t.Errorf("failed: %q", got)
	}
	// Held back in the background: the app's own reason (unlock once, then open the app), else a plain fallback.
	again := "Android held the update back again while Minion was in the background; open Minion (tap its notification) to install it"
	held := updateStatusText(ops.WorkerUpdateStatus{State: ops.UpdateStateNeedsConfirmation, To: to,
		Attempt: &ops.AndroidUpdateAttempt{State: "needs_confirmation_on_device", ReasonCode: "os_blocked_background", Reason: again}}, to)
	if !isUpdateProgress(held) || !strings.Contains(held, again) {
		t.Errorf("held back in the background: %q", held)
	}
	held = updateStatusText(ops.WorkerUpdateStatus{State: ops.UpdateStateNeedsConfirmation, To: to,
		Attempt: &ops.AndroidUpdateAttempt{State: "needs_confirmation_on_device", ReasonCode: "os_blocked_background"}}, to)
	if !isUpdateProgress(held) || !strings.Contains(held, "held the install back while the device was locked") {
		t.Errorf("held back, no reason: %q", held)
	}
	if got := updateStatusText(ops.WorkerUpdateStatus{State: ops.UpdateStateInstalling, To: "v0.23.5"}, to); got != "" {
		t.Errorf("other target: %q", got)
	}
}

// The App updates panel of an Android Worker reports the release check
// (last check, channel, next attempt, reason), the newest build for this
// Worker or the exact reason there is none, and the Hub's automatic attempt
// with its next retry.
func TestAppUpdatePanelReportsDiscovery(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS, w.Online, w.Build = "android", true, "v0.35.0"
	f := newFakeOps().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}})
	connect(t, f)
	checked := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	withAndroidCatalog(t, func(string) updates.AndroidTarget {
		return updates.AndroidTarget{Reason: "v0.35.6 cannot be installed: v0.35.6 speaks protocol 4.0..4.0 and this Hub 3.0..3.0; update the Hub first"}
	}, updates.AndroidStatus{Channel: "minor", LastSuccess: checked, NextAttempt: checked.Add(time.Hour), Reason: "listing releases: HTTP 503 from the release host"})
	SetAndroidAttempts(func(context.Context, string) (AndroidAttemptInfo, bool) {
		return AndroidAttemptInfo{Tag: "v0.35.1", State: "retry", Reason: "network is unreachable", NextAt: checked.Add(6 * time.Hour)}, true
	}, func(context.Context, string) error { return nil })
	t.Cleanup(func() { SetAndroidAttempts(nil, nil) })
	s, _ := listServer(t, d, d)
	body := get(t, s, "/w/w1/app-update", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, `data-android-releases`, "last 2026-12-01 10:00 UTC, channel minor; next 2026-12-01 11:00 UTC",
		"HTTP 503 from the release host", "update the Hub first",
		"v0.35.1: failed for a passing reason; the Hub tries again by itself (network is unreachable); next attempt 2026-12-01 16:00 UTC")

	// Discovery off says so.
	withAndroidCatalog(t, func(string) updates.AndroidTarget {
		return updates.AndroidTarget{Tag: "v0.35.1", Build: "v0.35.1", Reason: "release discovery is off (update_check off): the Android build shipped with this Hub (v0.35.1) can be sent with Update"}
	}, updates.AndroidStatus{Off: true, Reason: "release discovery is off (update_check off)"})
	body = get(t, s, "/w/w1/app-update", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, "off (update_check)", "can be sent with Update")
}

// AND-37/38: the App updates panel shows the effective policy, what decides
// it and whose choice it is, to the owner too (with who can change it), and
// the legacy Ask migration with its acknowledgement.
func TestWorkerAppUpdatePanelShowsTheEffectivePolicy(t *testing.T) {
	render := func(v WorkerAppUpdateView) string {
		t.Helper()
		var b strings.Builder
		if err := workerAppUpdateTemplates().ExecuteTemplate(&b, "worker_app_update_panel", v); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	owner := render(WorkerAppUpdateView{WorkerID: "w1", Worker: "tablet", URL: "/w/w1/app-update", Policy: "auto", Source: "unattended", By: "alice"})
	for _, want := range []string{"<strong>automatic</strong>", "from the Unattended preset", "by alice", "Only an administrator can change this"} {
		if !strings.Contains(owner, want) {
			t.Errorf("owner view lacks %q: %s", want, owner)
		}
	}
	if strings.Contains(owner, "<form") {
		t.Error("the owner gets the form")
	}
	ask := render(WorkerAppUpdateView{WorkerID: "w1", Worker: "tablet", URL: "/w/w1/app-update", Policy: "manual", Source: "legacy_ask", Admin: true})
	if !strings.Contains(ask, "Ask setting keeps it manual") || !strings.Contains(ask, "<form") || strings.Contains(ask, "Only an administrator") {
		t.Errorf("legacy ask view: %s", ask)
	}
	migrated := render(WorkerAppUpdateView{WorkerID: "w1", Policy: "manual", Source: "hub_manual", By: "bob", AskMigrated: true, AskAcked: true, Admin: true})
	if !strings.Contains(migrated, "moved to Hub Manual and the app confirmed it") || !strings.Contains(migrated, `value="manual" checked`) {
		t.Errorf("migrated view: %s", migrated)
	}
}
