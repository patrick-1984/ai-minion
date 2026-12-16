package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The Hub's update policy of a Worker: legacy manual by default, auto, off
// and an explicit manual stored with the administrator (AND-37), "" back to
// legacy manual, an unknown Worker and an unknown policy are refused.
func TestWorkerAppUpdate(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	w := f.worker(t, 1, f.u1, "tv", WorkerKindPrivate)
	other := f.worker(t, 2, f.u1, "phone", WorkerKindPrivate)
	if p, err := f.s.WorkerAppUpdatePolicy(ctx, w.ID); err != nil || p != WorkerAppUpdateManual {
		t.Fatalf("default = %q, %v", p, err)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, w.ID, WorkerAppUpdateAuto, f.admin); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, other.ID, WorkerAppUpdateOff, f.admin); err != nil {
		t.Fatal(err)
	}
	all, err := f.s.ListWorkerAppUpdates(ctx)
	if err != nil || len(all) != 2 || all[w.ID].Policy != "auto" || all[w.ID].UpdatedBy != f.admin || all[other.ID].Policy != "off" {
		t.Fatalf("list = %+v, %v", all, err)
	}
	if p, _ := f.s.WorkerAppUpdatePolicy(ctx, other.ID); p != "off" {
		t.Fatalf("off = %q", p)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, other.ID, "manual", f.admin); err != nil {
		t.Fatal(err)
	}
	if pols, _ := f.s.WorkerAppUpdatePolicies(ctx); len(pols) != 2 || pols[w.ID] != "auto" || pols[other.ID] != "manual" {
		t.Fatalf("after manual = %v", pols)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, other.ID); e.Source != AppUpdateSourceHubManual || e.UpdatedBy != f.admin {
		t.Fatalf("explicit manual = %+v", e)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, other.ID, "", f.admin); err != nil {
		t.Fatal(err)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, other.ID); e.Source != AppUpdateSourceLegacyManual || e.Policy != "manual" {
		t.Fatalf("cleared = %+v", e)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, NewID(), "auto", f.admin); !errors.Is(err, ErrWorkerNotFound) {
		t.Fatalf("unknown Worker: %v", err)
	}
	if err := f.s.SetWorkerAppUpdate(ctx, w.ID, "sometimes", f.admin); err == nil {
		t.Fatal("unknown policy accepted")
	}
}

// The Android update attempt survives a reopen (a Hub restart), is replaced
// only by a writer that read its generation (a stale write fails), and goes
// with a reassignment cleanup.
func TestAndroidUpdateAttempt(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	w := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
	at := time.UnixMilli(1_800_000_000_000)
	a := AndroidUpdateAttempt{WorkerID: w.ID, Build: "v0.35.1", Tag: "v0.35.1", SHA256: "ab", State: AndroidAttemptReserved,
		Tries: 1, RequestID: "r1", StartedAt: at, SentAt: at, Actor: f.admin}
	a, err := f.s.PutAndroidUpdateAttempt(ctx, a)
	if err != nil || a.Generation != 1 {
		t.Fatalf("put = %+v, %v", a, err)
	}
	all, err := f.s.ListAndroidUpdateAttempts(ctx)
	got := all[w.ID]
	if err != nil || got.State != AndroidAttemptReserved || got.Tries != 1 || got.Actor != f.admin || got.RequestID != "r1" || got.Generation != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	stale := got
	got.State, got.NextAt = AndroidAttemptRetry, at.Add(time.Hour)
	if got, err = f.s.PutAndroidUpdateAttempt(ctx, got); err != nil || got.Generation != 2 {
		t.Fatalf("second put = %+v, %v", got, err)
	}
	if all, _ := f.s.ListAndroidUpdateAttempts(ctx); !all[w.ID].NextAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("next = %+v", all[w.ID])
	}
	stale.State = AndroidAttemptSent
	if _, err := f.s.PutAndroidUpdateAttempt(ctx, stale); !errors.Is(err, ErrAttemptChanged) {
		t.Fatalf("stale write: %v", err)
	}
	// An explicit Update removes the row; the scheduler's late write fails.
	if err := f.s.DeleteAndroidUpdateAttempt(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.PutAndroidUpdateAttempt(ctx, got); !errors.Is(err, ErrAttemptChanged) {
		t.Fatalf("write after delete: %v", err)
	}
	if _, err := f.s.PutAndroidUpdateAttempt(ctx, AndroidUpdateAttempt{WorkerID: NewID(), State: AndroidAttemptSent}); !errors.Is(err, ErrWorkerNotFound) {
		t.Fatalf("unknown Worker: %v", err)
	}
	got.Generation = 0
	if _, err := f.s.PutAndroidUpdateAttempt(ctx, got); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DeleteSessionControlOfWorker(ctx, nil, w.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := f.s.ListAndroidUpdateAttempts(ctx); len(all) != 0 {
		t.Fatalf("after cleanup = %+v", all)
	}
}

// AND-37: the precedence of the effective policy, as a table.
func TestEffectiveAppUpdatePrecedence(t *testing.T) {
	row := func(p string, migrated bool) WorkerAppUpdate {
		return WorkerAppUpdate{Policy: p, UpdatedBy: "admin", MigratedAsk: migrated}
	}
	un := &WorkerUnattended{By: "boss", At: 5}
	ask := appDeviceUpdate{legacyAsk: true}
	for _, c := range []struct {
		name       string
		row        WorkerAppUpdate
		ok         bool
		unattended *WorkerUnattended
		dev        appDeviceUpdate
		policy     string
		source     string
	}{
		{"legacy no row", WorkerAppUpdate{}, false, nil, appDeviceUpdate{}, "manual", AppUpdateSourceLegacyManual},
		{"preset", WorkerAppUpdate{}, false, un, appDeviceUpdate{}, "auto", AppUpdateSourceUnattended},
		{"explicit off wins", row("off", false), true, un, ask, "off", AppUpdateSourceHubOff},
		{"explicit manual over preset", row("manual", false), true, un, appDeviceUpdate{}, "manual", AppUpdateSourceHubManual},
		{"legacy ask over preset", WorkerAppUpdate{}, false, un, ask, "manual", AppUpdateSourceLegacyAsk},
		{"legacy ask over explicit auto", row("auto", false), true, nil, ask, "manual", AppUpdateSourceLegacyAsk},
		{"migrated ask keeps the admin's auto", row("auto", true), true, nil, ask, "auto", AppUpdateSourceHubAuto},
		{"preset over explicit auto", row("auto", false), true, un, appDeviceUpdate{}, "auto", AppUpdateSourceUnattended},
		{"explicit auto", row("auto", false), true, nil, appDeviceUpdate{}, "auto", AppUpdateSourceHubAuto},
	} {
		e := EffectiveAppUpdate("w", c.row, c.ok, c.unattended, c.dev)
		if e.Policy != c.policy || e.Source != c.source {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
	if e := EffectiveAppUpdate("w", WorkerAppUpdate{}, false, un, appDeviceUpdate{}); e.UpdatedBy != "boss" {
		t.Errorf("preset actor = %+v", e)
	}
}

// AND-37/38: assigning the Unattended preset makes an Android Worker
// Automatic with the real actor; a device on the legacy Ask is mapped once
// to an explicit Hub Manual (app Automatic, delivered to the device), which
// the device acknowledges; explicit Off and Manual stay; another Worker (no
// device status, no preset) is unchanged.
func TestUnattendedAssignmentAppliesThePrecedence(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	tab := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
	askDev := f.worker(t, 2, f.u1, "old-tablet", WorkerKindPrivate)
	offDev := f.worker(t, 3, f.u1, "off-tablet", WorkerKindPrivate)
	linux := f.worker(t, 4, f.u1, "server", WorkerKindPrivate)
	status := func(w WorkerRow, doc string) {
		t.Helper()
		if err := f.s.SaveWorkerDeviceStatus(ctx, w.ID, f.u1, []byte(doc), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	status(tab, `{"schema":1,"install":{"update_policy":"automatic"}}`)
	status(askDev, `{"schema":1,"install":{"update_policy":"ask"}}`)
	if err := f.s.SetWorkerAppUpdate(ctx, offDev.ID, WorkerAppUpdateOff, f.admin); err != nil {
		t.Fatal(err)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, askDev.ID); e.Policy != "manual" || e.Source != AppUpdateSourceLegacyAsk {
		t.Fatalf("legacy ask before assignment = %+v", e)
	}
	for _, w := range []WorkerRow{tab, askDev, offDev} {
		if _, _, err := f.s.SetWorkerUnattended(ctx, w.ID, true, false, f.admin); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, tab.ID); e.Policy != "auto" || e.Source != AppUpdateSourceUnattended || e.UpdatedBy != f.admin {
		t.Errorf("unattended tablet = %+v", e)
	}
	e, _ := f.s.EffectiveWorkerAppUpdate(ctx, askDev.ID)
	if e.Policy != "manual" || e.Source != AppUpdateSourceHubManual || !e.MigratedAsk || e.AskAcked || e.UpdatedBy != f.admin {
		t.Errorf("migrated ask = %+v", e)
	}
	if m, _ := f.s.WorkerAskMigrated(ctx, askDev.ID); !m {
		t.Error("the migration is not delivered to the device")
	}
	if del, ok, _ := f.s.WorkerPolicyDelivery(ctx, askDev.ID); !ok || !del.Pending() {
		t.Errorf("no delivery waits: %+v %v", del, ok)
	}
	// The app applied it and says so: acknowledged on both sides; the Hub keeps Manual.
	status(askDev, `{"schema":1,"install":{"update_policy":"automatic","ask_migrated":true}}`)
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, askDev.ID); e.Policy != "manual" || !e.AskAcked {
		t.Errorf("acknowledged = %+v", e)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, offDev.ID); e.Policy != "off" {
		t.Errorf("explicit off = %+v", e)
	}
	// A later explicit choice replaces the stored Hub choice.
	if err := f.s.SetWorkerAppUpdate(ctx, askDev.ID, WorkerAppUpdateAuto, f.admin); err != nil {
		t.Fatal(err)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, askDev.ID); e.Policy != "auto" {
		t.Errorf("after the admin's auto = %+v", e)
	}
	if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, linux.ID); e.Policy != "manual" || e.Source != AppUpdateSourceLegacyManual {
		t.Errorf("non-Android Worker changed: %+v", e)
	}
	if m, _ := f.s.WorkerAskMigrated(ctx, tab.ID); m {
		t.Error("a device without Ask was migrated")
	}
}

// Gate A #13: assigning the Unattended preset to a legacy-Ask device maps Ask
// to an explicit Hub Manual by that administrator, also over an earlier
// Automatic row; an explicit Off or Manual is kept; a deliberate Automatic
// chosen afterwards stays Automatic.
func TestPresetMigratesLegacyAskOverEveryStoredPolicy(t *testing.T) {
	for _, c := range []struct {
		before, want string
	}{
		{"", "manual"},
		{WorkerAppUpdateAuto, "manual"},
		{WorkerAppUpdateManual, "manual"},
		{WorkerAppUpdateOff, "off"},
	} {
		t.Run("before="+c.before, func(t *testing.T) {
			f := newKindFixture(t)
			ctx := context.Background()
			w := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
			if c.before != "" {
				// Stored before the device reported Ask, by an earlier administrator.
				if err := f.s.SetWorkerAppUpdate(ctx, w.ID, c.before, f.u2); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.s.SaveWorkerDeviceStatus(ctx, w.ID, f.u1, []byte(`{"schema":1,"install":{"update_policy":"ask"}}`), time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.s.SetWorkerUnattended(ctx, w.ID, true, false, f.admin); err != nil {
				t.Fatal(err)
			}
			e, err := f.s.EffectiveWorkerAppUpdate(ctx, w.ID)
			if err != nil || e.Policy != c.want || !e.MigratedAsk {
				t.Fatalf("effective = %+v, %v", e, err)
			}
			if c.before == WorkerAppUpdateAuto && e.UpdatedBy != f.admin {
				t.Errorf("the migration kept the old actor: %+v", e)
			}
			// The administrator deliberately chooses Automatic afterwards.
			if err := f.s.SetWorkerAppUpdate(ctx, w.ID, WorkerAppUpdateAuto, f.admin); err != nil {
				t.Fatal(err)
			}
			if e, _ := f.s.EffectiveWorkerAppUpdate(ctx, w.ID); e.Policy != "auto" {
				t.Errorf("deliberate auto = %+v", e)
			}
		})
	}
}

func TestManagedRecoveryProofBoundToSubmission(t *testing.T) {
	f := newKindFixture(t)
	ctx := context.Background()
	w := f.worker(t, 1, f.u1, "tablet", WorkerKindPrivate)
	now := time.Now()
	a := AndroidUpdateAttempt{WorkerID: w.ID, Build: "v0.35.10", Tag: "v0.35.10", SHA256: "ab", State: AndroidAttemptAttention, Actor: f.admin, SentAt: now, StartedAt: now, RecoveryID: NewID()}
	if _, err := f.s.PutAndroidUpdateAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	all, err := f.s.ListAndroidUpdateAttempts(ctx)
	if err != nil || all[w.ID].RecoveryID != a.RecoveryID {
		t.Fatalf("reservation lost: %v", err)
	}
	job := AppInstallJobRow{WorkerID: w.ID, JobID: NewID(), OwnerID: f.u1, Actor: f.admin, UserID: f.admin, PrincipalKind: "session", SHA256: a.SHA256, SubmissionID: a.RecoveryID}
	if err := f.s.PutAppInstallJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	check := func(candidate AndroidUpdateAttempt, want bool) {
		t.Helper()
		got, err := f.s.VerifiedAndroidRecovery(ctx, candidate)
		if err != nil || got != want {
			t.Fatalf("confirmed=%v want %v err=%v", got, want, err)
		}
	}
	check(a, false)
	if _, err := f.s.db.ExecContext(ctx, "UPDATE app_install_jobs SET controller='verified', phase='installed', outcome='installed' WHERE worker_id=?", w.ID); err != nil {
		t.Fatal(err)
	}
	check(a, false)
	if _, err := f.s.db.ExecContext(ctx, "UPDATE app_install_jobs SET controller_op='worker_update' WHERE worker_id=?", w.ID); err != nil {
		t.Fatal(err)
	}
	check(a, true)
	other := a
	other.RecoveryID = NewID()
	check(other, false)
	other = a
	other.Actor = "someone-else"
	check(other, false)
	other = a
	other.SHA256 = "cd"
	check(other, false)
}
